package diag

import (
	"archive/zip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"synack/internal/platform"
	"synack/internal/store"
)

func TestExportBundleExcludesPrivateKeysAndIncludesLogs(t *testing.T) {
	base := t.TempDir()
	logDir := filepath.Join(base, "logs")
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// Plant a normal log file AND a simulated private key file to ensure the key is NEVER packed!
	if err := os.WriteFile(filepath.Join(logDir, "synack.log"), []byte(`{"msg":"hello"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(logDir, "identity.key.dpapi"), []byte("TOP-SECRET-KEY-BYTES"), 0o600); err != nil {
		t.Fatal(err)
	}

	outZip := filepath.Join(base, "diag-out.zip")
	gotPath, err := ExportBundle(ExportOptions{
		OutputPath: outZip,
		Paths:      platform.DataPaths{ConfigDir: base, LogDir: logDir, Portable: true},
		DeviceID:   "dev-1234",
		PubKeyFP:   "abcd1234",
		Config:     store.DefaultConfig(),
	})
	if err != nil {
		t.Fatalf("ExportBundle failed: %v", err)
	}
	if gotPath != outZip {
		t.Fatalf("got path %q want %q", gotPath, outZip)
	}

	zr, err := zip.OpenReader(outZip)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()

	var hasSysInfo, hasLog bool
	for _, f := range zr.File {
		if strings.Contains(strings.ToLower(f.Name), "key") || strings.Contains(strings.ToLower(f.Name), "dpapi") {
			t.Fatalf("privacy violation: diagnostics zip included key file %q", f.Name)
		}
		if f.Name == "system_info.json" {
			hasSysInfo = true
		}
		if f.Name == "logs/synack.log" {
			hasLog = true
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(rc)
		_ = rc.Close()
		if strings.Contains(string(body), "TOP-SECRET-KEY-BYTES") {
			t.Fatalf("privacy violation: key bytes leaked inside %q", f.Name)
		}
	}
	if !hasSysInfo || !hasLog {
		t.Fatalf("expected system_info.json and logs/synack.log in zip; hasSysInfo=%v hasLog=%v", hasSysInfo, hasLog)
	}
}
