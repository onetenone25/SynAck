package ui

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/lang"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"synack/internal/handshake"
	"synack/internal/i18n"
	"synack/internal/logx"
	"synack/internal/manifest"
	"synack/internal/service"
	"synack/internal/transfer"
)

func newTestGUI(t *testing.T, langCode i18n.Lang) *GUI {
	t.Helper()
	registerFyneTranslations()

	fapp := test.NewTempApp(t)
	svc, err := service.NewApp(t.TempDir())
	if err != nil {
		t.Fatalf("service.NewApp failed: %v", err)
	}
	t.Cleanup(func() {
		_ = svc.Close()
	})

	win := fapp.NewWindow(i18n.T(langCode, "app.title"))
	win.Resize(fyne.NewSize(900, 660))

	g := &GUI{
		svc:          svc,
		fapp:         fapp,
		win:          win,
		lang:         langCode,
		statusLabel:  widget.NewLabel(i18n.T(langCode, "status.idle")),
		progressBar:  widget.NewProgressBar(),
		progressText: widget.NewLabel(""),
	}
	g.progressBar.Hide()
	g.progressText.Hide()
	g.rebuildUI()
	return g
}

func walkOverlayObjects(root fyne.CanvasObject, visit func(fyne.CanvasObject)) {
	if root == nil {
		return
	}
	visit(root)
	if c, ok := root.(*fyne.Container); ok {
		for _, child := range c.Objects {
			walkOverlayObjects(child, visit)
		}
	}
	if w, ok := root.(fyne.Widget); ok {
		for _, child := range test.WidgetRenderer(w).Objects() {
			walkOverlayObjects(child, visit)
		}
	}
}

func TestRegisterFyneTranslations(t *testing.T) {
	registerFyneTranslations()
	got := lang.L("(Select one)")
	if strings.TrimSpace(got) == "" {
		t.Fatal("expected non-empty localized placeholder for (Select one)")
	}
}

func TestGUIInitialStateDiscoverableOffAndBilingualSwitch(t *testing.T) {
	g := newTestGUI(t, i18n.LangZH)

	if g.tabs == nil || len(g.tabs.Items) != 3 {
		t.Fatalf("expected 3 primary tabs (Devices/Files/Settings), got %v", g.tabs)
	}
	if g.tabs.Items[0].Text != "设备" || g.tabs.Items[1].Text != "文件" || g.tabs.Items[2].Text != "设置" {
		t.Fatalf("unexpected zh tab titles: %q, %q, %q",
			g.tabs.Items[0].Text, g.tabs.Items[1].Text, g.tabs.Items[2].Text)
	}

	// Hard requirement (Sections 5, 10, 14): "Discoverable" toggle MUST default to OFF.
	foundDiscover := false
	walkOverlayObjects(g.tabs.Items[0].Content, func(obj fyne.CanvasObject) {
		if chk, ok := obj.(*widget.Check); ok && chk.Text == g.t("devices.discoverable") {
			foundDiscover = true
			if chk.Checked {
				t.Error("discoverable checkbox MUST default to unchecked (OFF)")
			}
		}
	})
	if !foundDiscover {
		t.Fatal("could not find discoverable checkbox on Devices tab")
	}

	// Switch language to English and verify rebuildUI updates window & tab titles.
	g.lang = i18n.LangEN
	g.rebuildUI()
	if g.win.Title() != "SynAck" {
		t.Errorf("en window title = %q, want SynAck", g.win.Title())
	}
	if g.tabs.Items[0].Text != "Devices" || g.tabs.Items[1].Text != "Files" || g.tabs.Items[2].Text != "Settings" {
		t.Errorf("unexpected en tab titles: %q, %q, %q",
			g.tabs.Items[0].Text, g.tabs.Items[1].Text, g.tabs.Items[2].Text)
	}
}

func TestGUIHandleServiceEvents(t *testing.T) {
	g := newTestGUI(t, i18n.LangZH)

	g.handleEvent(service.Event{
		Kind:    service.EventStateChanged,
		State:   service.StateHandshaking,
		Message: "正在与对端建立 TLS 1.3 握手",
	})
	if !strings.Contains(g.statusLabel.Text, string(service.StateHandshaking)) {
		t.Errorf("statusLabel did not reflect state change: %q", g.statusLabel.Text)
	}

	g.handleEvent(service.Event{
		Kind: service.EventProgress,
		Progress: &transfer.Progress{
			State:       "transferring",
			FileName:    "video.mkv",
			Percent:     42.5,
			SpeedBPS:    120 * 1024 * 1024,
			ActiveConns: 4,
		},
	})
	if !g.progressBar.Visible() || !g.progressText.Visible() {
		t.Error("progress bar and text should become visible on EventProgress")
	}
	if g.progressBar.Value < 0.42 || g.progressBar.Value > 0.43 {
		t.Errorf("progressBar.Value = %v, want ~0.425", g.progressBar.Value)
	}
	if !strings.Contains(g.progressText.Text, "video.mkv") || !strings.Contains(g.progressText.Text, "4 连接") {
		t.Errorf("unexpected progressText: %q", g.progressText.Text)
	}

	g.handleEvent(service.Event{
		Kind:    service.EventError,
		Message: "E-3002 握手验证被拒绝",
	})
	if !strings.Contains(g.statusLabel.Text, "E-3002") {
		t.Errorf("statusLabel did not reflect error event: %q", g.statusLabel.Text)
	}
}

func waitForTopOverlay(t *testing.T, win fyne.Window) fyne.CanvasObject {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if top := win.Canvas().Overlays().Top(); top != nil {
			return top
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out waiting for modal overlay to appear")
	return nil
}

func TestGUIVerifyModalNoBackdoorAndDecisionFlow(t *testing.T) {
	for _, wantAccept := range []bool{true, false} {
		name := "accept"
		if !wantAccept {
			name = "reject"
		}
		t.Run(name, func(t *testing.T) {
			g := newTestGUI(t, i18n.LangZH)
			req := handshake.VerifyRequest{
				PeerName:         "Office-PC",
				PeerFingerprint:  "a1b2c3d4",
				RemoteAddr:       "2409:8a14::1:49152",
				VerificationCode: "123 456 789 012",
				KeyChanged:       true,
			}

			shown := make(chan struct{}, 1)
			g.onModalShown = func() {
				select {
				case shown <- struct{}{}:
				default:
				}
			}

			type result struct {
				ok  bool
				err error
			}
			done := make(chan result, 1)
			go func() {
				ok, err := g.showVerifyModal(context.Background(), req)
				done <- result{ok: ok, err: err}
			}()

			select {
			case <-shown:
			case <-time.After(2 * time.Second):
				t.Fatal("timed out waiting for verify modal to finish Show()")
			}
			top := waitForTopOverlay(t, g.win)

			var foundCode, foundKeyWarn bool
			var targetBtn *widget.Button
			wantBtnText := g.t("verify.reject")
			if wantAccept {
				wantBtnText = g.t("verify.accept")
			}

			walkOverlayObjects(top, func(obj fyne.CanvasObject) {
				// Hard Constraint #4 & Section 10: NEVER render any "skip" or "don't ask again" checkbox.
				if chk, ok := obj.(*widget.Check); ok {
					t.Errorf("verify modal must NOT contain any checkbox (found %q)", chk.Text)
				}
				if lbl, ok := obj.(*widget.Label); ok {
					if strings.Contains(lbl.Text, "123 456 789 012") {
						foundCode = true
					}
					if strings.Contains(lbl.Text, "公钥已变更") {
						foundKeyWarn = true
					}
				}
				if btn, ok := obj.(*widget.Button); ok && btn.Text == wantBtnText {
					targetBtn = btn
				}
			})

			if !foundCode {
				t.Error("verify modal did not display the 12-digit verification code")
			}
			if !foundKeyWarn {
				t.Error("verify modal did not display key-changed warning when KeyChanged=true")
			}
			if targetBtn == nil {
				t.Fatalf("could not find button %q on verify modal", wantBtnText)
			}

			test.Tap(targetBtn)

			select {
			case res := <-done:
				if res.err != nil {
					t.Fatalf("showVerifyModal returned error: %v", res.err)
				}
				if res.ok != wantAccept {
					t.Fatalf("showVerifyModal ok = %v, want %v", res.ok, wantAccept)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("timed out waiting for showVerifyModal result")
			}
		})
	}
}

func TestGUIOfferModalShowsDetailsAndResponds(t *testing.T) {
	g := newTestGUI(t, i18n.LangZH)
	m := manifest.Manifest{
		TransferID: "tx-offer-1",
		Files: []manifest.FileEntry{
			{FileID: 1, RelPath: "docs/report.pdf", Size: 2 * 1024 * 1024},
		},
	}

	shown := make(chan struct{}, 1)
	g.onModalShown = func() {
		select {
		case shown <- struct{}{}:
		default:
		}
	}

	done := make(chan bool, 1)
	go func() {
		ok, _ := g.showOfferModal(context.Background(), "Alice-Laptop", m)
		done <- ok
	}()

	select {
	case <-shown:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for offer modal to finish Show()")
	}
	top := waitForTopOverlay(t, g.win)
	var sawSender, sawFile bool
	var acceptBtn *widget.Button
	walkOverlayObjects(top, func(obj fyne.CanvasObject) {
		if lbl, ok := obj.(*widget.Label); ok {
			if strings.Contains(lbl.Text, "Alice-Laptop") {
				sawSender = true
			}
			if strings.Contains(lbl.Text, "docs/report.pdf") {
				sawFile = true
			}
		}
		if btn, ok := obj.(*widget.Button); ok && btn.Text == g.t("offer.accept") {
			acceptBtn = btn
		}
	})
	if !sawSender || !sawFile {
		t.Fatalf("offer modal missing details: sawSender=%v sawFile=%v", sawSender, sawFile)
	}
	if acceptBtn == nil {
		t.Fatal("offer modal missing accept button")
	}
	test.Tap(acceptBtn)

	select {
	case ok := <-done:
		if !ok {
			t.Fatal("expected offer accept to return true")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for offer modal")
	}
}

func TestFormatSize(t *testing.T) {
	cases := []struct {
		in   int64
		want string
	}{
		{0, "0 B"},
		{512, "512 B"},
		{1536, "1.5 KB"},
		{2 * 1024 * 1024, "2.00 MB"},
		{3 * 1024 * 1024 * 1024, "3.00 GB"},
	}
	for _, tc := range cases {
		if got := formatSize(tc.in); got != tc.want {
			t.Errorf("formatSize(%d) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestIsDirectHostPort(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"192.168.1.20:49152", true},
		{"[2409:8114::1]:49152", true},
		{"  127.0.0.1:8080  ", true},
		{"ABCD-EFGH-IJKL-MNOP", false},
		{"123 456 789 012", false},
		{"连接码: ABCD-EFGH", false},
		{"192.168.1.20:99999", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := isDirectHostPort(tc.in); got != tc.want {
			t.Errorf("isDirectHostPort(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestGUIShowErrorDisplaysSuggestion(t *testing.T) {
	g := newTestGUI(t, i18n.LangZH)
	appErr := logx.NewError(
		logx.ErrTLSHandshakeFailed,
		"TLS 1.3 加密握手失败（疑似被本地 TUN/VPN 代理劫持）",
		"请暂时关闭电脑 Clash TUN 模式后重试",
		io.EOF,
	)
	g.showError(appErr)

	top := waitForTopOverlay(t, g.win)
	var sawMsg, sawSuggestion bool
	walkOverlayObjects(top, func(obj fyne.CanvasObject) {
		if lbl, ok := obj.(*widget.Label); ok {
			if strings.Contains(lbl.Text, "TUN/VPN") {
				sawMsg = true
			}
			if strings.Contains(lbl.Text, "Clash TUN") {
				sawSuggestion = true
			}
		}
	})
	if !sawMsg || !sawSuggestion {
		t.Fatalf("showError dialog missing details: sawMsg=%v sawSuggestion=%v", sawMsg, sawSuggestion)
	}
}
