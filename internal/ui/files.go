package ui

import (
	"fmt"
	"os"
	"runtime"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
)

// buildFilesTab implements the Files page (Section 10):
// NOT a general file manager; manages only transfers handled by SynAck.
func (g *GUI) buildFilesTab() fyne.CanvasObject {
	listBox := container.NewVBox()

	g.refreshFiles = func() {
		listBox.RemoveAll()
		recs := g.svc.HistoryStore.List()
		if len(recs) == 0 {
			listBox.Add(widget.NewLabel(g.t("files.empty")))
			return
		}
		isMobile := fyne.CurrentDevice().IsMobile() || runtime.GOOS == "android"
		for _, r := range recs {
			rec := r
			dirLabel := "↓ 接收"
			if rec.Direction == "send" {
				dirLabel = "↑ 发送"
			}
			titleLbl := widget.NewLabelWithStyle(
				fmt.Sprintf("[%s · %s] %s (%s)", dirLabel, rec.Status, rec.FileName, formatSize(rec.Size)),
				fyne.TextAlignLeading,
				fyne.TextStyle{Bold: true},
			)
			titleLbl.Wrapping = fyne.TextWrapBreak

			subLbl := widget.NewLabel(fmt.Sprintf("对方: %s  |  时间: %s\n路径: %s",
				rec.PeerName, rec.Timestamp.Local().Format("2006-01-02 15:04:05"), rec.LocalPath))
			subLbl.Wrapping = fyne.TextWrapBreak

			openBtn := widget.NewButton(g.t("files.open"), func() {
				if rec.LocalPath == "" && rec.ContentURI == "" {
					return
				}
				uri := rec.ContentURI
				localPath := rec.LocalPath
				// Migrate any legacy Android app-private file into public Download/SynAck on demand.
				if runtime.GOOS == "android" && uri == "" && localPath != "" {
					if _, statErr := os.Stat(localPath); statErr == nil {
						if disp, exportedURI, expErr := androidExportReceivedFile(localPath, rec.FileName); expErr == nil && exportedURI != "" {
							localPath = disp
							uri = exportedURI
							_ = g.svc.HistoryStore.UpdateLocation(rec.ID, localPath, uri)
							g.refreshFiles()
						}
					}
				}
				if err := openLocalPath(localPath, uri, rec.FileName); err != nil {
					dialog.ShowError(err, g.win)
				}
			})
			locateBtn := widget.NewButton(g.t("files.locate"), func() {
				if rec.LocalPath != "" || runtime.GOOS == "android" {
					if err := revealInFolder(rec.LocalPath); err != nil {
						dialog.ShowError(err, g.win)
					}
				}
			})
			copyBtn := widget.NewButton(g.t("files.copy_path"), func() {
				g.win.Clipboard().SetContent(rec.LocalPath)
				g.statusLabel.SetText("已复制路径: " + rec.LocalPath)
			})
			delBtn := widget.NewButton(g.t("files.delete_record"), func() {
				_ = g.svc.HistoryStore.Remove(rec.ID)
				g.refreshFiles()
			})

			var actions fyne.CanvasObject
			if isMobile {
				actions = container.NewGridWithColumns(2, openBtn, locateBtn, copyBtn, delBtn)
			} else {
				actions = container.NewHBox(openBtn, locateBtn, copyBtn, delBtn)
			}

			card := widget.NewCard("", "", container.NewVBox(
				titleLbl,
				subLbl,
				actions,
			))
			listBox.Add(card)
		}
	}

	g.refreshFiles()
	refreshBtn := widget.NewButton("刷新记录", func() { g.refreshFiles() })
	return container.NewBorder(container.NewHBox(refreshBtn), nil, nil, nil, container.NewVScroll(listBox))
}
