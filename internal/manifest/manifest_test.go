package manifest

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"synack/internal/store"
)

func TestSanitizeRelPathBlocksTraversal(t *testing.T) {
	bad := []string{
		"",
		"../secret.txt",
		`..\..\Windows\System32\evil.dll`,
		"a/../../b.txt",
		"/etc/passwd",
		`C:\Users\victim\file.exe`,
		"bad\x00name.txt",
		"evil<name>.txt",
	}
	for _, p := range bad {
		if _, err := SanitizeRelPath(p); err == nil {
			t.Fatalf("expected path %q to be rejected", p)
		}
	}

	good := map[string]string{
		"hello.txt":            "hello.txt",
		"中文 文件 (1).pdf":        "中文 文件 (1).pdf",
		`sub\folder\video.mp4`: "sub/folder/video.mp4",
	}
	for in, want := range good {
		got, err := SanitizeRelPath(in)
		if err != nil {
			t.Fatalf("expected %q to succeed, got error: %v", in, err)
		}
		if got != want {
			t.Fatalf("SanitizeRelPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestResolveTargetPathAutoRename(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "report.txt")
	if err := os.WriteFile(first, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := ResolveTargetPath(dir, "report.txt", store.ConflictRename)
	if err != nil {
		t.Fatalf("ResolveTargetPath failed: %v", err)
	}
	want := filepath.Join(dir, "report (1).txt")
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	gotOverwrite, err := ResolveTargetPath(dir, "report.txt", store.ConflictOverwrite)
	if err != nil {
		t.Fatalf("ResolveTargetPath overwrite failed: %v", err)
	}
	if gotOverwrite != first {
		t.Fatalf("got %q, want %q", gotOverwrite, first)
	}
}

func TestBuildManifestZeroByteAndMultiChunk(t *testing.T) {
	m0, err := BuildManifestFromReaderAt("empty.bin", 0, 1024, bytes.NewReader(nil))
	if err != nil {
		t.Fatalf("zero-byte manifest failed: %v", err)
	}
	if err := ValidateManifest(m0); err != nil {
		t.Fatalf("ValidateManifest zero-byte failed: %v", err)
	}
	if m0.Files[0].ChunkCount() != 0 {
		t.Fatalf("expected 0 chunks for empty file, got %d", m0.Files[0].ChunkCount())
	}

	data := bytes.Repeat([]byte("SynAck1234"), 250) // 2500 bytes
	m1, err := BuildManifestFromReaderAt("sample.dat", int64(len(data)), 1024, bytes.NewReader(data))
	if err != nil {
		t.Fatalf("multi-chunk manifest failed: %v", err)
	}
	if err := ValidateManifest(m1); err != nil {
		t.Fatalf("ValidateManifest multi-chunk failed: %v", err)
	}
	if len(m1.Files[0].ChunkHashes) != 3 {
		t.Fatalf("expected 3 chunks (1024+1024+452), got %d", len(m1.Files[0].ChunkHashes))
	}
}
