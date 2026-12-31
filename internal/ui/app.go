package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"runtime/debug"
	"runtime/pprof"
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/lang"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"synack/internal/handshake"
	"synack/internal/i18n"
	"synack/internal/logx"
	"synack/internal/manifest"
	"synack/internal/service"
	"synack/internal/transfer"
	"synack/internal/updater"
	"synack/internal/webdrop"
)

// GUI is the Fyne presentation layer subscribing solely to service.App (Section 9 & 10).
type GUI struct {
	svc  *service.App
	fapp fyne.App
	win  fyne.Window
	lang i18n.Lang

	// Status bar & transfer progress widgets (updated via fyne.Do)
	statusLabel  *widget.Label
	progressBar  *widget.ProgressBar
	progressText *widget.Label

	// Active receive & transfer cancellation handles
	mu           sync.Mutex
	rxCancel     context.CancelFunc
	activeCtrl   *transfer.Controller
	webdropSrv   *webdrop.Server

	// Page refresh callbacks
	refreshFiles   func()
	refreshTrusted func()
	tabs           *container.AppTabs

	// Optional hook invoked immediately after a modal dialog finishes Show() (used in unit tests).
	onModalShown func()
}

var fyneLangOnce sync.Once

// registerFyneTranslations fills missing built-in Fyne translation keys
// (such as widget.Select's "(Select one)" placeholder in zh-Hans) so Fyne
// never emits "Translation failure" warnings on Chinese locales.
func registerFyneTranslations() {
	fyneLangOnce.Do(func() {
		zh := []byte(`{"(Select one)": "（请选择）"}`)
		en := []byte(`{"(Select one)": "(Select one)"}`)
		_ = lang.AddTranslationsForLocale(zh, fyne.Locale("zh_Hans"))
		_ = lang.AddTranslationsForLocale(zh, fyne.Locale("zh"))
		_ = lang.AddTranslationsForLocale(en, fyne.Locale("en"))
	})
}

// RunOptions configures optional runtime diagnostics for the GUI.
type RunOptions struct {
	// MemProbeAfter, if > 0, prints Go runtime.MemStats after the window has
	// idled for the given duration and closes the window cleanly.
	MemProbeAfter time.Duration
}

// Run starts the cross-platform Fyne application window.
// Per Section 14, startup opens zero listening sockets and emits zero network traffic.
func Run(svc *service.App) error {
	return RunWithOptions(svc, RunOptions{})
}

// RunWithOptions starts the Fyne window with optional runtime diagnostics.
func RunWithOptions(svc *service.App, opts RunOptions) error {
	registerFyneTranslations()
	attachPlatformHooks(svc)
	fapp := app.NewWithID("org.synack.transfer")
	if th := newSynackTheme(); th != nil {
		fapp.Settings().SetTheme(th)
	}

	lang := i18n.LangZH
	if strings.EqualFold(svc.Config.Language, "en") {
		lang = i18n.LangEN
	}

	g := &GUI{
		svc:  svc,
		fapp: fapp,
		lang: lang,
	}

	win := fapp.NewWindow(g.t("app.title"))
	win.Resize(fyne.NewSize(900, 660))
	g.win = win

	g.statusLabel = widget.NewLabel(g.t("status.idle"))
	g.progressBar = widget.NewProgressBar()
	g.progressBar.Hide()
	g.progressText = widget.NewLabel("")
	g.progressText.Hide()

	g.rebuildUI()

	// Desktop drag-and-drop onto window (Section 4).
	win.SetOnDropped(func(_ fyne.Position, uris []fyne.URI) {
		if len(uris) == 0 {
			return
		}
		paths := make([]string, 0, len(uris))
		for _, u := range uris {
			if p := u.Path(); p != "" {
				paths = append(paths, p)
			}
		}
		if len(paths) > 0 {
			g.promptSendDroppedPaths(paths)
		}
	})

	// Subscribe to unified service event stream (Design Principle #3).
	evCh, unsub := svc.Subscribe()
	go func() {
		for ev := range evCh {
			e := ev
			fyne.Do(func() {
				g.handleEvent(e)
			})
		}
	}()

	win.SetOnClosed(func() {
		unsub()
		g.stopReceiving()
		g.stopBrowserShare()
	})

	// Return startup font/layout scratch allocations back to the OS once the
	// initial frame has settled (helps keep idle resident memory low).
	go func() {
		time.Sleep(1500 * time.Millisecond)
		runtime.GC()
		debug.FreeOSMemory()
	}()

	// Clean auto-check for updates from GitHub Releases on startup when enabled.
	if svc.Config.AutoCheckUpdate && opts.MemProbeAfter == 0 && os.Getenv("SYNACK_DISABLE_AUTO_UPDATE") == "" {
		go func() {
			time.Sleep(3 * time.Second)
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			info, err := g.svc.CheckForUpdate(ctx, "")
			if err != nil || !info.HasUpdate {
				return
			}
			fyne.Do(func() {
				g.promptUpdateDialog(info)
			})
		}()
	}

	if opts.MemProbeAfter > 0 {
		go func() {
			time.Sleep(opts.MemProbeAfter)
			runtime.GC()
			debug.FreeOSMemory()
			var ms runtime.MemStats
			runtime.ReadMemStats(&ms)
			fmt.Printf("GO_MEMSTATS HeapAlloc=%.2fMB HeapInuse=%.2fMB HeapIdle=%.2fMB HeapReleased=%.2fMB HeapSys=%.2fMB TotalSys=%.2fMB NumGC=%d Goroutines=%d\n",
				float64(ms.HeapAlloc)/(1024*1024),
				float64(ms.HeapInuse)/(1024*1024),
				float64(ms.HeapIdle)/(1024*1024),
				float64(ms.HeapReleased)/(1024*1024),
				float64(ms.HeapSys)/(1024*1024),
				float64(ms.Sys)/(1024*1024),
				ms.NumGC,
				runtime.NumGoroutine(),
			)
			if pprofPath := os.Getenv("SYNACK_HEAP_PPROF"); pprofPath != "" {
				if f, err := os.Create(pprofPath); err == nil {
					_ = pprof.WriteHeapProfile(f)
					_ = f.Close()
				}
			}
			fyne.Do(func() {
				win.Close()
			})
		}()
	}

	win.ShowAndRun()
	return nil
}

func (g *GUI) t(key string) string {
	return i18n.T(g.lang, key)
}

func (g *GUI) rebuildUI() {
	devTab := container.NewTabItemWithIcon(g.t("tab.devices"), theme.ComputerIcon(), g.buildDevicesTab())
	filesTab := container.NewTabItemWithIcon(g.t("tab.files"), theme.DocumentIcon(), g.buildFilesTab())
	settingsTab := container.NewTabItemWithIcon(g.t("tab.settings"), theme.SettingsIcon(), g.buildSettingsTab())

	tabs := container.NewAppTabs(devTab, filesTab, settingsTab)
	// Desktop: sidebar leading navigation; Android/Mobile: bottom tabs (Section 10).
	if fyne.CurrentDevice().IsMobile() {
		tabs.SetTabLocation(container.TabLocationBottom)
	} else {
		tabs.SetTabLocation(container.TabLocationLeading)
	}
	tabs.OnSelected = func(item *container.TabItem) {
		if item == filesTab && g.refreshFiles != nil {
			g.refreshFiles()
		}
		if item == devTab && g.refreshTrusted != nil {
			g.refreshTrusted()
		}
	}
	g.tabs = tabs

	footer := container.NewVBox(
		widget.NewSeparator(),
		g.progressBar,
		g.progressText,
		g.statusLabel,
	)

	g.win.SetTitle(g.t("app.title"))
	g.win.SetContent(container.NewBorder(nil, footer, nil, nil, tabs))
}

func (g *GUI) handleEvent(ev service.Event) {
	switch ev.Kind {
	case service.EventStateChanged:
		g.statusLabel.SetText(fmt.Sprintf("[%s] %s", ev.State, ev.Message))
		if ev.State == service.StateCompleted || ev.State == service.StateFailed || ev.State == service.StateIdle {
			if g.refreshFiles != nil {
				g.refreshFiles()
			}
			if g.refreshTrusted != nil {
				g.refreshTrusted()
			}
		}
	case service.EventProgress:
		if ev.Progress == nil {
			return
		}
		p := ev.Progress
		g.progressBar.Show()
		g.progressText.Show()
		g.progressBar.SetValue(p.Percent / 100.0)
		g.progressText.SetText(fmt.Sprintf("[%s] %s  %.1f%%  (%.1f MB/s · %d 连接)",
			p.State, p.FileName, p.Percent, p.SpeedBPS/(1024*1024), p.ActiveConns))
		if p.State == "completed" {
			g.progressBar.SetValue(1.0)
		}
	case service.EventError:
		g.statusLabel.SetText("错误: " + ev.Message)
	}
}

// showVerifyModal displays the mandatory 12-digit verification dialog (Section 10 & Hard Constraint #4).
// Contains ONLY Confirm/Accept and Reject buttons — NO skip or "don't ask again" checkbox.
func (g *GUI) showVerifyModal(ctx context.Context, req handshake.VerifyRequest) (bool, error) {
	resCh := make(chan bool, 1)
	fyne.Do(func() {
		var body strings.Builder
		if req.KeyChanged {
			body.WriteString(g.t("verify.key_changed") + "\n\n")
		}
		body.WriteString(fmt.Sprintf("对方设备 / Peer: %s (%s)\n", req.PeerName, req.PeerFingerprint))
		body.WriteString(fmt.Sprintf("连接地址 / Addr: %s\n\n", req.RemoteAddr))
		body.WriteString(g.t("verify.prompt") + "\n")
		body.WriteString("    " + req.VerificationCode)

		d := dialog.NewConfirm(g.t("verify.title"), body.String(), func(ok bool) {
			select {
			case resCh <- ok:
			default:
			}
		}, g.win)
		d.SetConfirmText(g.t("verify.accept"))
		d.SetDismissText(g.t("verify.reject"))
		d.Show()
		if g.onModalShown != nil {
			g.onModalShown()
		}
	})

	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case ok := <-resCh:
		return ok, nil
	}
}

// showOfferModal displays incoming sender name, file name/count, and size before accepting (Section 10).
func (g *GUI) showOfferModal(ctx context.Context, peerName string, m manifest.Manifest) (bool, error) {
	resCh := make(chan bool, 1)
	fyne.Do(func() {
		var body strings.Builder
		body.WriteString(fmt.Sprintf("发送方 / Sender: %s\n", peerName))
		if len(m.Files) == 1 {
			body.WriteString(fmt.Sprintf("文件名 / File: %s\n", m.Files[0].RelPath))
		} else {
			body.WriteString(fmt.Sprintf("文件数 / Files: %d (%s ...)\n", len(m.Files), m.Files[0].RelPath))
		}
		body.WriteString(fmt.Sprintf("总大小 / Size: %s (%d B)", formatSize(m.TotalSize()), m.TotalSize()))

		d := dialog.NewConfirm(g.t("offer.title"), body.String(), func(ok bool) {
			select {
			case resCh <- ok:
			default:
			}
		}, g.win)
		d.SetConfirmText(g.t("offer.accept"))
		d.SetDismissText(g.t("offer.reject"))
		d.Show()
		if g.onModalShown != nil {
			g.onModalShown()
		}
	})

	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case ok := <-resCh:
		return ok, nil
	}
}

func (g *GUI) showError(err error) {
	if err == nil {
		return
	}
	var ae *logx.AppError
	if errors.As(err, &ae) && strings.TrimSpace(ae.Suggestion) != "" {
		var body strings.Builder
		body.WriteString(ae.Message)
		body.WriteString("\n\n建议：\n")
		body.WriteString(ae.Suggestion)
		if ae.Cause != nil {
			body.WriteString("\n\n底层详情：")
			body.WriteString(ae.Cause.Error())
		}
		lbl := widget.NewLabel(body.String())
		lbl.Wrapping = fyne.TextWrapWord
		scroll := container.NewVScroll(lbl)
		scroll.SetMinSize(fyne.NewSize(320, 140))
		title := "操作失败"
		if ae.Code != "" {
			title = fmt.Sprintf("操作失败 (%s)", ae.Code)
		}
		dialog.NewCustom(title, "确定", scroll, g.win).Show()
		return
	}
	dialog.ShowError(err, g.win)
}

func (g *GUI) promptUpdateDialog(info updater.ReleaseInfo) {
	var body strings.Builder
	body.WriteString(fmt.Sprintf("当前版本：%s\n最新版本：%s\n", info.CurrentVersion, info.LatestVersion))
	if info.MatchedAsset != nil {
		body.WriteString(fmt.Sprintf("升级包：%s (%s)\n", info.MatchedAsset.Name, formatSize(info.MatchedAsset.Size)))
	}
	if notes := strings.TrimSpace(info.ReleaseNotes); notes != "" {
		if len(notes) > 400 {
			notes = notes[:400] + "..."
		}
		body.WriteString("\n更新说明：\n" + notes + "\n")
	}
	body.WriteString("\n更新前会自动校验 SHA-256，完成后自动清理临时文件。")

	if info.MatchedAsset != nil && info.ChecksumsURL != "" {
		d := dialog.NewConfirm("发现新版本 "+info.LatestVersion, body.String(), func(ok bool) {
			if ok {
				g.performCleanUpdate(info)
			}
		}, g.win)
		d.SetConfirmText("立即下载并更新")
		d.SetDismissText("稍后再说")
		d.Show()
		return
	}

	body.WriteString("\n下载页：" + info.DownloadURL)
	lbl := widget.NewLabel(body.String())
	lbl.Wrapping = fyne.TextWrapWord
	dialog.NewCustom("发现新版本 "+info.LatestVersion, "关闭", container.NewVScroll(lbl), g.win).Show()
}

func (g *GUI) performCleanUpdate(info updater.ReleaseInfo) {
	g.statusLabel.SetText("正在从 GitHub 下载更新 " + info.LatestVersion + " ...")
	g.progressBar.Show()
	g.progressText.Show()
	g.progressBar.SetValue(0)
	g.progressText.SetText("准备下载并校验 SHA-256 ...")

	go func() {
		res, err := g.svc.DownloadAndApplyUpdate(context.Background(), info, false, func(dl, total int64) {
			fyne.Do(func() {
				if total > 0 {
					ratio := float64(dl) / float64(total)
					if ratio > 1 {
						ratio = 1
					}
					g.progressBar.SetValue(ratio)
					g.progressText.SetText(fmt.Sprintf("正在下载更新 %s  %.1f%% (%s / %s)",
						info.LatestVersion, ratio*100, formatSize(dl), formatSize(total)))
				} else {
					g.progressText.SetText(fmt.Sprintf("正在下载更新 %s (%s)", info.LatestVersion, formatSize(dl)))
				}
			})
		})
		if err != nil {
			fyne.Do(func() {
				g.progressBar.Hide()
				g.progressText.Hide()
				g.statusLabel.SetText("更新失败")
				g.showError(err)
			})
			return
		}

		// Android: export verified APK into public Download/SynAck (cleaning private temp)
		// and launch Android's native Package Installer.
		if runtime.GOOS == "android" && res.FilePath != "" {
			disp, uri, expErr := androidExportReceivedFile(res.FilePath, info.MatchedAsset.Name)
			fyne.Do(func() {
				g.progressBar.Hide()
				g.progressText.Hide()
				if expErr != nil {
					g.showError(expErr)
					return
				}
				if uri != "" {
					if openErr := androidOpenContentURI(uri, info.MatchedAsset.Name); openErr != nil {
						dialog.ShowInformation("更新包已下载并校验通过",
							fmt.Sprintf("已保存到：%s\n请点开文件管理器安装更新（%v）。", disp, openErr), g.win)
						return
					}
					g.statusLabel.SetText("已拉起系统安装器，请确认安装 " + info.LatestVersion)
					return
				}
				dialog.ShowInformation("更新包已下载并校验通过", "请打开安装：\n"+disp, g.win)
			})
			return
		}

		fyne.Do(func() {
			g.progressBar.SetValue(1)
			g.statusLabel.SetText(res.ActionHint)
			if res.NeedRestart && res.Launched {
				g.fapp.Quit()
				return
			}
			dialog.ShowInformation("更新已就绪", res.ActionHint, g.win)
			if res.NeedRestart {
				g.fapp.Quit()
			}
		})
	}()
}

func (g *GUI) stopReceiving() {
	g.mu.Lock()
	cancel := g.rxCancel
	g.rxCancel = nil
	g.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (g *GUI) stopBrowserShare() {
	g.mu.Lock()
	srv := g.webdropSrv
	g.webdropSrv = nil
	g.mu.Unlock()
	if srv != nil {
		_ = srv.Stop(context.Background())
	}
}

func formatSize(b int64) string {
	const (
		kb = 1024
		mb = 1024 * kb
		gb = 1024 * mb
	)
	switch {
	case b >= gb:
		return fmt.Sprintf("%.2f GB", float64(b)/gb)
	case b >= mb:
		return fmt.Sprintf("%.2f MB", float64(b)/mb)
	case b >= kb:
		return fmt.Sprintf("%.1f KB", float64(b)/kb)
	default:
		return fmt.Sprintf("%d B", b)
	}
}
