package webdrop

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWebDropTokenProtectionAndDownload(t *testing.T) {
	src := filepath.Join(t.TempDir(), "hello.txt")
	want := "SynAck Browser Receive Content"
	if err := os.WriteFile(src, []byte(want), 0o644); err != nil {
		t.Fatal(err)
	}

	srv, err := Start(src, 0, nil)
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Stop(ctx)
	}()

	// Wrong token path MUST return 404.
	respBad, err := http.Get("http://127.0.0.1:" + strings.Split(srv.ShareURL("127.0.0.1"), ":")[2][:strings.Index(strings.Split(srv.ShareURL("127.0.0.1"), ":")[2], "/")] + "/d/wrong-token")
	if err != nil {
		t.Fatal(err)
	}
	_ = respBad.Body.Close()
	if respBad.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for wrong token, got %d", respBad.StatusCode)
	}

	// Valid landing page returns 200 HTML containing filename.
	respPage, err := http.Get(srv.ShareURL("127.0.0.1"))
	if err != nil {
		t.Fatal(err)
	}
	pageBody, _ := io.ReadAll(respPage.Body)
	_ = respPage.Body.Close()
	if respPage.StatusCode != http.StatusOK || !strings.Contains(string(pageBody), "hello.txt") {
		t.Fatalf("unexpected landing response: status=%d body=%s", respPage.StatusCode, string(pageBody))
	}

	// Valid download returns exact file bytes.
	respDL, err := http.Get(srv.DownloadURL("127.0.0.1"))
	if err != nil {
		t.Fatal(err)
	}
	dlBody, _ := io.ReadAll(respDL.Body)
	_ = respDL.Body.Close()
	if respDL.StatusCode != http.StatusOK || string(dlBody) != want {
		t.Fatalf("unexpected download: status=%d body=%q", respDL.StatusCode, string(dlBody))
	}
}
