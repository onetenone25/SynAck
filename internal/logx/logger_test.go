package logx

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrivacyRedaction(t *testing.T) {
	var buf bytes.Buffer
	l, err := New(Config{AlsoWriteTo: &buf})
	if err != nil {
		t.Fatalf("New logger failed: %v", err)
	}

	l.Info("crypto", "test secrets", map[string]any{
		"private_key": "SUPER-SECRET-PRIVATE-KEY",
		"session_key": "SUPER-SECRET-SESSION-KEY",
		"chunk_data":  "RAW-FILE-CONTENT",
		"pubkey_fp":   "abcd1234",
		"file_name":   "secret-doc.pdf",
	})

	if err := l.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	raw := buf.String()
	for _, forbidden := range []string{"SUPER-SECRET-PRIVATE-KEY", "SUPER-SECRET-SESSION-KEY", "RAW-FILE-CONTENT"} {
		if strings.Contains(raw, forbidden) {
			t.Fatalf("log leaked forbidden secret %q in: %s", forbidden, raw)
		}
	}
	if !strings.Contains(raw, "abcd1234") {
		t.Fatalf("expected pubkey_fp to be preserved in: %s", raw)
	}
	if !strings.Contains(raw, "secret-doc.pdf") {
		t.Fatalf("expected file_name to be visible when SanitizeSensitive is false: %s", raw)
	}

	var entry Entry
	if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &entry); err != nil {
		t.Fatalf("expected valid JSON line, got error: %v", err)
	}
	if entry.Fields["private_key"] != "[REDACTED]" {
		t.Fatalf("expected private_key to be [REDACTED], got %v", entry.Fields["private_key"])
	}
}

func TestOptionalSanitizationAndRotation(t *testing.T) {
	dir := t.TempDir()
	l, err := New(Config{
		Dir:               dir,
		MaxFileSize:       300,
		MaxFiles:          3,
		SanitizeSensitive: true,
	})
	if err != nil {
		t.Fatalf("New logger failed: %v", err)
	}

	for i := 0; i < 20; i++ {
		l.Info("transfer", "chunk done", map[string]any{
			"file_name":   "confidential.zip",
			"remote_addr": "192.168.1.50:50000",
			"chunk_index": i,
		})
	}
	l.MarkRepro("before failure")
	if err := l.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir failed: %v", err)
	}
	if len(entries) > 3 {
		t.Fatalf("expected at most 3 rotated+active files, got %d", len(entries))
	}

	data, err := os.ReadFile(filepath.Join(dir, "synack.log"))
	if err != nil {
		t.Fatalf("ReadFile synack.log failed: %v", err)
	}
	text := string(data)
	if strings.Contains(text, "confidential.zip") || strings.Contains(text, "192.168.1.50") {
		t.Fatalf("expected sensitive fields masked, got: %s", text)
	}
	if !strings.Contains(text, "USER REPRO MARKER") {
		t.Fatalf("expected repro marker in log: %s", text)
	}
}
