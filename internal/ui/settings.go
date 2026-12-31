package ui

import (
	"context"
	"fmt"
	"runtime"
	"strconv"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"synack/internal/i18n"
	"synack/internal/platform"
	"synack/internal/store"
)

func (g *GUI) buildSettingsTab() fyne.CanvasObject {
	cfg := g.svc.Config

	nameEntry := widget.NewEntry()
	nameEntry.SetText(cfg.DeviceName)

	saveDirEntry := widget.NewEntry()
	if runtime.GOOS == "android" {
		saveDirEntry.SetText("/storage/emulated/0/Download/SynAck（系统公共下载目录）")
		saveDirEntry.Disable()
	} else {
		saveDirEntry.SetText(cfg.SaveDir)
	}
	pickDirBtn := widget.NewButton("浏览...", func() {
		dialog.ShowFolderOpen(func(uri fyne.ListableURI, err error) {
			if err == nil && uri != nil {
				saveDirEntry.SetText(uri.Path())
			}
		}, g.win)
	})
	if runtime.GOOS == "android" {
		pickDirBtn.Hide()
	}

	concSelect := widget.NewSelect([]string{"2", "3", "4", "5", "6", "7", "8"}, nil)
	concSelect.SetSelected(strconv.Itoa(cfg.Concurrency))

	conflictOpts := []string{g.t("settings.conflict_ren"), g.t("settings.conflict_ovr")}
	conflictSelect := widget.NewSelect(conflictOpts, nil)
	if cfg.ConflictPolicy == store.ConflictOverwrite {
		conflictSelect.SetSelected(conflictOpts[1])
	} else {
		conflictSelect.SetSelected(conflictOpts[0])
	}

	encryptNameCheck := widget.NewCheck(g.t("settings.encrypt_name"), nil)
	encryptNameCheck.SetChecked(cfg.EncryptFilename)

	browserRecvCheck := widget.NewCheck(g.t("settings.browser_recv"), nil)
	browserRecvCheck.SetChecked(cfg.BrowserReceive)

	sanitizeLogCheck := widget.NewCheck(g.t("settings.sanitize_logs"), nil)
	sanitizeLogCheck.SetChecked(cfg.SanitizeLogs)

	autoUpdateCheck := widget.NewCheck(g.t("settings.auto_update"), nil)
	autoUpdateCheck.SetChecked(cfg.AutoCheckUpdate)

	langSelect := widget.NewSelect([]string{"中文 (zh)", "English (en)"}, nil)
	if g.lang == i18n.LangEN {
		langSelect.SetSelected("English (en)")
	} else {
		langSelect.SetSelected("中文 (zh)")
	}

	saveBtn := widget.NewButton(g.t("settings.save"), func() {
		updated := g.svc.Config
		if strings.TrimSpace(nameEntry.Text) != "" {
			updated.DeviceName = strings.TrimSpace(nameEntry.Text)
		}
		if runtime.GOOS != "android" && strings.TrimSpace(saveDirEntry.Text) != "" {
			updated.SaveDir = strings.TrimSpace(saveDirEntry.Text)
		}
		if n, err := strconv.Atoi(concSelect.Selected); err == nil && n >= 2 && n <= 8 {
			updated.Concurrency = n
		}
		if conflictSelect.Selected == conflictOpts[1] {
			updated.ConflictPolicy = store.ConflictOverwrite
		} else {
			updated.ConflictPolicy = store.ConflictRename
		}
		updated.EncryptFilename = encryptNameCheck.Checked
		updated.BrowserReceive = browserRecvCheck.Checked
		updated.SanitizeLogs = sanitizeLogCheck.Checked
		updated.AutoCheckUpdate = autoUpdateCheck.Checked
		if strings.Contains(langSelect.Selected, "(en)") {
			updated.Language = "en"
			g.lang = i18n.LangEN
		} else {
			updated.Language = "zh"
			g.lang = i18n.LangZH
		}
		if err := g.svc.SaveConfig(updated); err != nil {
			g.showError(err)
			return
		}
		g.rebuildUI()
		g.statusLabel.SetText("设置已保存")
	})

	// Browser Receive Fallback Entry (Section 4)
	webURLDisplay := widget.NewLabel("")
	webURLDisplay.Wrapping = fyne.TextWrapWord
	shareBtn := widget.NewButton(g.t("devices.browser_share"), func() {
		if !g.svc.Config.BrowserReceive {
			dialog.ShowInformation("提示", "请先在上方勾选「启用浏览器接收入口」并保存设置。", g.win)
			return
		}
		dialog.ShowFileOpen(func(r fyne.URIReadCloser, err error) {
			if err != nil || r == nil {
				return
			}
			p := r.URI().Path()
			_ = r.Close()
			g.stopBrowserShare()
			srv, serr := g.svc.StartBrowserShare(p, 0)
			if serr != nil {
				g.showError(serr)
				return
			}
			g.mu.Lock()
			g.webdropSrv = srv
			g.mu.Unlock()

			var urls []string
			urls = append(urls, srv.ShareURL("127.0.0.1"))
			if addrs, err := platform.EnumerateLocalAddresses(); err == nil {
				for _, a := range addrs {
					if !a.IsVirtual && !a.IsIPv6 {
						urls = append(urls, srv.ShareURL(a.IP.String()))
					}
				}
			}
			webURLDisplay.SetText("浏览器打开以下链接即可下载:\n" + strings.Join(urls, "\n"))
		}, g.win)
	})
	stopShareBtn := widget.NewButton("停止浏览器分享", func() {
		g.stopBrowserShare()
		webURLDisplay.SetText("已停止浏览器分享")
	})

	// Diagnostics, Repro Marker, Manual Update Check, Clear History (Sections 10, 11, 12, 13)
	exportDiagBtn := widget.NewButton(g.t("settings.export_diag"), func() {
		out, err := g.svc.ExportDiagnostics("")
		if err != nil {
			g.showError(err)
			return
		}
		g.win.Clipboard().SetContent(out)
		dialog.ShowInformation("诊断包已导出（不含私钥与文件内容）", "路径已复制到剪贴板:\n"+out, g.win)
	})

	markReproBtn := widget.NewButton(g.t("settings.mark_repro"), func() {
		g.svc.MarkRepro("GUI user repro marker")
		g.statusLabel.SetText("已在日志中写入「开始复现」时间戳标记")
	})

	checkUpdateBtn := widget.NewButton(g.t("settings.check_update"), func() {
		g.statusLabel.SetText("正在联网检查最新版本...")
		go func() {
			info, err := g.svc.CheckForUpdate(context.Background(), "")
			fyne.Do(func() {
				if err != nil {
					g.showError(err)
					return
				}
				if info.HasUpdate {
					g.promptUpdateDialog(info)
				} else {
					dialog.ShowInformation("检查更新", fmt.Sprintf("当前已是最新版本 (%s)。", info.CurrentVersion), g.win)
				}
			})
		}()
	})

	clearHistoryBtn := widget.NewButton(g.t("settings.clear_history"), func() {
		dialog.ShowConfirm("确认清空", "确定清空所有传输记录？（不会删除已保存的实际文件）", func(ok bool) {
			if ok {
				_ = g.svc.HistoryStore.Clear()
				if g.refreshFiles != nil {
					g.refreshFiles()
				}
				g.statusLabel.SetText("已清空传输记录")
			}
		}, g.win)
	})

	form := widget.NewForm(
		widget.NewFormItem(g.t("settings.device_name"), nameEntry),
		widget.NewFormItem(g.t("settings.save_dir"), container.NewBorder(nil, nil, nil, pickDirBtn, saveDirEntry)),
		widget.NewFormItem(g.t("settings.concurrency"), concSelect),
		widget.NewFormItem(g.t("settings.conflict"), conflictSelect),
		widget.NewFormItem(g.t("settings.language"), langSelect),
	)

	return container.NewVScroll(container.NewVBox(
		widget.NewCard("基本与传输设置", "", container.NewVBox(
			form,
			encryptNameCheck,
			browserRecvCheck,
			sanitizeLogCheck,
			autoUpdateCheck,
			saveBtn,
		)),
		widget.NewCard("浏览器接收备选入口", "免安装直接用浏览器下载单个文件", container.NewVBox(
			container.NewHBox(shareBtn, stopShareBtn),
			webURLDisplay,
		)),
		widget.NewCard("诊断、更新与记录", "隐私红线：绝不自动联网，绝不导出私钥与文件内容", container.NewVBox(
			container.NewHBox(exportDiagBtn, markReproBtn),
			container.NewHBox(checkUpdateBtn, clearHistoryBtn),
		)),
	))
}
