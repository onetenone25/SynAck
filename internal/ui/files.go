package ui

import (
	"fmt"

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
		for _, r := range recs {
			rec := r
			dirLabel := "↓ 接收"
			if rec.Direction == "send" {
				dirLabel = "↑ 发送"
			}
			title := fmt.Sprintf("[%s · %s] %s (%s)", dirLabel, rec.Status, rec.FileName, formatSize(rec.Size))
			sub := fmt.Sprintf("对方: %s  |  时间: %s\n路径: %s",
				rec.PeerName, rec.Timestamp.Local().Format("2006-01-02 15:04:05"), rec.LocalPath)

			openBtn := widget.NewButton(g.t("files.open"), func() {
				if rec.LocalPath != "" {
					if err := openLocalPath(rec.LocalPath); err != nil {
						dialog.ShowError(err, g.win)
					}
				}
			})
			locateBtn := widget.NewButton(g.t("files.locate"), func() {
				if rec.LocalPath != "" {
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

			card := widget.NewCard(title, "", container.NewVBox(
				widget.NewLabel(sub),
				container.NewHBox(openBtn, locateBtn, copyBtn, delBtn),
			))
			listBox.Add(card)
		}
	}

	g.refreshFiles()
	refreshBtn := widget.NewButton("刷新记录", func() { g.refreshFiles() })
	return container.NewBorder(container.NewHBox(refreshBtn), nil, nil, nil, container.NewVScroll(listBox))
}
