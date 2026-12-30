package updater

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCheckForUpdateDetectsNewerVersion(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"tag_name": "v1.2.0",
			"body": "支持跨平台图形界面与新特性",
			"html_url": "https://github.com/synack-transfer/synack/releases/tag/v1.2.0",
			"published_at": "2026-12-30T12:00:00Z"
		}`))
	}))
	defer srv.Close()

	info, err := CheckForUpdate(context.Background(), srv.URL)
	if err != nil {
		t.Fatalf("CheckForUpdate failed: %v", err)
	}
	if !info.HasUpdate {
		t.Fatalf("expected HasUpdate=true for v1.2.0 vs current %s", info.CurrentVersion)
	}
	if info.LatestVersion != "v1.2.0" || info.DownloadURL == "" {
		t.Fatalf("unexpected ReleaseInfo: %+v", info)
	}
}
