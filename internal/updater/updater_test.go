package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckForUpdateDetectsNewerVersionAndMatchesAsset(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"tag_name": "v1.2.0",
			"body": "支持跨平台图形界面与新特性",
			"html_url": "https://github.com/onetenone25/SynAck/releases/tag/v1.2.0",
			"published_at": "2026-12-30T12:00:00Z",
			"assets": [
				{"name": "synack-1.2.0-windows-amd64.exe", "browser_download_url": "https://example.invalid/win.exe", "size": 22000000},
				{"name": "synack-1.2.0-windows-amd64-setup.exe", "browser_download_url": "https://example.invalid/setup.exe", "size": 8500000},
				{"name": "synack_1.2.0_amd64.deb", "browser_download_url": "https://example.invalid/app.deb", "size": 10000000},
				{"name": "synack-1.2.0-1.x86_64.rpm", "browser_download_url": "https://example.invalid/app.rpm", "size": 10000000},
				{"name": "synack-1.2.0-android-universal.apk", "browser_download_url": "https://example.invalid/app.apk", "size": 44000000},
				{"name": "SHA256SUMS.txt", "browser_download_url": "https://example.invalid/SHA256SUMS.txt", "size": 512}
			]
		}`))
	}))
	defer srv.Close()

	// Portable Windows picks single exe
	info, err := CheckForUpdateForTarget(context.Background(), srv.URL, TargetSpec{GOOS: "windows", GOARCH: "amd64", IsPortable: true})
	if err != nil {
		t.Fatalf("CheckForUpdateForTarget failed: %v", err)
	}
	if !info.HasUpdate {
		t.Fatalf("expected HasUpdate=true for v1.2.0 vs current %s", info.CurrentVersion)
	}
	if info.MatchedAsset == nil || info.MatchedAsset.Name != "synack-1.2.0-windows-amd64.exe" {
		t.Fatalf("portable windows matched = %+v, want synack-1.2.0-windows-amd64.exe", info.MatchedAsset)
	}
	if info.ChecksumsURL == "" {
		t.Fatal("expected ChecksumsURL to be populated")
	}

	// Installed Windows picks setup exe
	infoInst, err := CheckForUpdateForTarget(context.Background(), srv.URL, TargetSpec{GOOS: "windows", GOARCH: "amd64", IsPortable: false})
	if err != nil {
		t.Fatalf("CheckForUpdateForTarget(installed) failed: %v", err)
	}
	if infoInst.MatchedAsset == nil || infoInst.MatchedAsset.Name != "synack-1.2.0-windows-amd64-setup.exe" {
		t.Fatalf("installed windows matched = %+v, want setup exe", infoInst.MatchedAsset)
	}

	// Android picks universal apk
	infoAnd, err := CheckForUpdateForTarget(context.Background(), srv.URL, TargetSpec{GOOS: "android", GOARCH: "arm64"})
	if err != nil {
		t.Fatalf("CheckForUpdateForTarget(android) failed: %v", err)
	}
	if infoAnd.MatchedAsset == nil || infoAnd.MatchedAsset.Name != "synack-1.2.0-android-universal.apk" {
		t.Fatalf("android matched = %+v, want apk", infoAnd.MatchedAsset)
	}
}

func TestDownloadAndVerifySHA256AndCleanOnMismatch(t *testing.T) {
	goodPayload := []byte("synack-release-binary-payload-v1.2.0")
	goodSum := sha256.Sum256(goodPayload)
	goodHex := hex.EncodeToString(goodSum[:])

	var serveBadHash bool
	mux := http.NewServeMux()
	mux.HandleFunc("/pkg.exe", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(goodPayload)
	})
	mux.HandleFunc("/SHA256SUMS.txt", func(w http.ResponseWriter, r *http.Request) {
		h := goodHex
		if serveBadHash {
			h = strings.Repeat("0", 64)
		}
		_, _ = fmt.Fprintf(w, "%s  synack-1.2.0-windows-amd64.exe\n", h)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	info := ReleaseInfo{
		LatestVersion: "v1.2.0",
		HasUpdate:     true,
		ChecksumsURL:  srv.URL + "/SHA256SUMS.txt",
		MatchedAsset: &ReleaseAsset{
			Name:        "synack-1.2.0-windows-amd64.exe",
			DownloadURL: srv.URL + "/pkg.exe",
			Size:        int64(len(goodPayload)),
		},
	}

	// 1. Valid SHA-256 succeeds cleanly
	stage := filepath.Join(t.TempDir(), "updates")
	var lastDL int64
	gotPath, err := DownloadAndVerify(context.Background(), info, stage, func(dl, total int64) {
		lastDL = dl
	})
	if err != nil {
		t.Fatalf("DownloadAndVerify(valid) failed: %v", err)
	}
	if lastDL != int64(len(goodPayload)) {
		t.Errorf("progress downloaded = %d, want %d", lastDL, len(goodPayload))
	}
	gotBytes, err := os.ReadFile(gotPath)
	if err != nil || string(gotBytes) != string(goodPayload) {
		t.Fatalf("downloaded file mismatch: err=%v len=%d", err, len(gotBytes))
	}

	// 2. Corrupted/mismatched SHA-256 MUST fail and leave zero temp files behind
	serveBadHash = true
	stageBad := filepath.Join(t.TempDir(), "updates-bad")
	if _, err := DownloadAndVerify(context.Background(), info, stageBad, nil); err == nil {
		t.Fatal("expected DownloadAndVerify to fail on SHA-256 mismatch")
	}
	entries, _ := os.ReadDir(stageBad)
	if len(entries) != 0 {
		t.Fatalf("expected staging dir to be clean after hash mismatch, found %d files", len(entries))
	}
}

func TestReplaceBinaryAtomicallyAndCleanup(t *testing.T) {
	dir := t.TempDir()
	origExe := filepath.Join(dir, "synack.exe")
	newPkg := filepath.Join(dir, "updates", "synack-0.1.1-windows-amd64.exe")
	if err := os.MkdirAll(filepath.Dir(newPkg), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(origExe, []byte("old-version"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newPkg, []byte("new-version"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := replaceBinaryAtomically(origExe, newPkg); err != nil {
		t.Fatalf("replaceBinaryAtomically failed: %v", err)
	}
	got, err := os.ReadFile(origExe)
	if err != nil || string(got) != "new-version" {
		t.Fatalf("replaced binary content = %q (err=%v), want new-version", string(got), err)
	}

	// Cleanup should remove staging dir cleanly when empty.
	CleanupStaleUpdateFiles(filepath.Dir(newPkg))
	if _, err := os.Stat(filepath.Dir(newPkg)); !os.IsNotExist(err) {
		t.Fatalf("expected empty staging dir to be removed cleanly")
	}
}
