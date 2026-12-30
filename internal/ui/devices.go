package ui

import (
	"bytes"
	"context"
	"fmt"
	"image/png"
	"net"
	"strconv"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
	qrcode "github.com/skip2/go-qrcode"

	"synack/internal/discovery"
	"synack/internal/netconnect"
	"synack/internal/platform"
	"synack/internal/service"
	"synack/internal/transfer"
)

func (g *GUI) buildDevicesTab() fyne.CanvasObject {
	header := widget.NewLabel("")
	header.Wrapping = fyne.TextWrapWord
	refreshHeader := func() {
		ipv6 := platform.InspectIPv6Status()
		header.SetText(fmt.Sprintf("%s  |  指纹: %s  |  IPv6: %s",
			g.svc.Config.DeviceName, g.svc.Identity.Fingerprint(), ipv6.Summary))
	}
	refreshHeader()

	codeInfoLabel := widget.NewLabel("")
	codeInfoLabel.Wrapping = fyne.TextWrapWord
	codeEntry := widget.NewMultiLineEntry()
	codeEntry.SetMinRowsVisible(3)
	codeEntry.Wrapping = fyne.TextWrapBreak
	codeEntry.Disable()
	codeEntry.Hide()

	var qrImage *canvas.Image
	qrHolder := container.NewCenter()

	copyCodeBtn := widget.NewButton(g.t("devices.copy_code"), func() {
		if txt := strings.TrimSpace(codeEntry.Text); txt != "" {
			g.win.Clipboard().SetContent(txt)
			g.statusLabel.SetText("已复制连接码到剪贴板")
		}
	})
	copyCodeBtn.Hide()

	// Discoverable toggle (DEFAULT OFF per Section 5, 10 & 14!).
	var discoverCheck *widget.Check
	discoverCheck = widget.NewCheck(g.t("devices.discoverable"), func(on bool) {
		if !on {
			g.stopReceiving()
			codeInfoLabel.SetText("")
			codeEntry.Hide()
			copyCodeBtn.Hide()
			qrHolder.RemoveAll()
			return
		}
		g.startReceiveSession(true, false, func(tcpPort int, base32Code, short12, detail string, codeErr error) {
			fyne.Do(func() {
				refreshHeader()
				if codeErr != nil {
					codeInfoLabel.SetText(fmt.Sprintf("局域网接收中（端口 %d）| 连接码未生成: %v", tcpPort, codeErr))
					return
				}
				codeInfoLabel.SetText(fmt.Sprintf("局域网接收中（端口 %d）| 12 位短码: %s", tcpPort, short12))
			})
		})
	})

	remoteBtn := widget.NewButton(g.t("devices.remote_code"), func() {
		discoverCheck.SetChecked(false)
		refreshHeader()
		codeInfoLabel.SetText("正在枚举本机 IPv6 并生成异地连接码...")
		g.startReceiveSession(false, true, func(tcpPort int, base32Code, short12, detail string, codeErr error) {
			fyne.Do(func() {
				refreshHeader()
				if codeErr != nil {
					codeInfoLabel.SetText(fmt.Sprintf("异地监听端口 %d 已就绪，但生成连接码失败: %v\n建议：确认设备已联网/开启 IPv6，或关闭手机 VPN 后重试；也可由电脑端生成连接码、手机端粘贴发送。", tcpPort, codeErr))
					codeEntry.Hide()
					copyCodeBtn.Hide()
					qrHolder.RemoveAll()
					return
				}
				infoText := fmt.Sprintf("异地接收中（端口 %d，5 分钟有效）\n12 位短码: %s", tcpPort, short12)
				if detail != "" {
					infoText += "\n" + detail
				}
				codeInfoLabel.SetText(infoText)
				codeEntry.SetText(base32Code)
				codeEntry.Show()
				copyCodeBtn.Show()
				if pngBytes, err := qrcode.Encode(base32Code, qrcode.Medium, 200); err == nil {
					if img, err := png.Decode(bytes.NewReader(pngBytes)); err == nil {
						qrImage = canvas.NewImageFromImage(img)
						qrImage.FillMode = canvas.ImageFillContain
						qrImage.SetMinSize(fyne.NewSize(180, 180))
						qrHolder.RemoveAll()
						qrHolder.Add(qrImage)
						qrHolder.Refresh()
					}
				}
			})
		})
	})

	stopRxBtn := widget.NewButton(g.t("devices.stop_receive"), func() {
		discoverCheck.SetChecked(false)
		g.stopReceiving()
		codeInfoLabel.SetText("已停止接收")
		codeEntry.Hide()
		copyCodeBtn.Hide()
		qrHolder.RemoveAll()
	})

	// Nearby LAN devices section
	nearbyBox := container.NewVBox(widget.NewLabel("点击「扫描附近设备」发现同局域网设备"))
	scanBtn := widget.NewButton(g.t("devices.scan_lan"), func() {
		refreshHeader()
		g.statusLabel.SetText("正在扫描局域网设备（3 秒）...")
		go func() {
			peers, err := g.svc.ScanLAN(context.Background(), 0, 3*time.Second)
			fyne.Do(func() {
				nearbyBox.RemoveAll()
				if err != nil {
					nearbyBox.Add(widget.NewLabel("扫描失败: " + err.Error()))
					return
				}
				if len(peers) == 0 {
					nearbyBox.Add(widget.NewLabel("未发现开启「可被发现」的附近设备"))
					return
				}
				for _, p := range peers {
					peer := p
					row := container.NewBorder(nil, nil, nil,
						widget.NewButton(g.t("devices.send_file"), func() {
							g.pickAndSendFile(peer.Addr(), false)
						}),
						widget.NewLabel(fmt.Sprintf("%s (指纹 %s)  %s", peer.DeviceName, peer.PubKeyFP, peer.Addr())),
					)
					nearbyBox.Add(row)
				}
				g.statusLabel.SetText(fmt.Sprintf("扫描完成，发现 %d 台设备", len(peers)))
			})
		}()
	})

	// Manual / Remote Connect Code send panel
	targetInput := widget.NewEntry()
	targetInput.SetPlaceHolder("粘贴完整 Base32 连接码 或 输入 IP:端口 (如 192.168.1.20:49152)")
	bypassStunCheck := widget.NewCheck("绕过 STUN（纯直连）", nil)

	sendFileBtn := widget.NewButton(g.t("devices.send_file"), func() {
		t := strings.TrimSpace(targetInput.Text)
		if t == "" {
			dialog.ShowInformation("提示", "请先输入目标地址或粘贴 Base32 连接码", g.win)
			return
		}
		g.pickAndSendFileWithBypass(t, bypassStunCheck.Checked)
	})
	sendFolderBtn := widget.NewButton(g.t("devices.send_folder"), func() {
		t := strings.TrimSpace(targetInput.Text)
		if t == "" {
			dialog.ShowInformation("提示", "请先输入目标地址或粘贴 Base32 连接码", g.win)
			return
		}
		g.pickAndSendFolder(t, bypassStunCheck.Checked)
	})

	// Pause / Resume / Cancel controls for active transfer
	pauseBtn := widget.NewButton("暂停/继续", func() {
		g.mu.Lock()
		ctrl := g.activeCtrl
		g.mu.Unlock()
		if ctrl == nil {
			return
		}
		if ctrl.IsPaused() {
			ctrl.Resume()
			g.statusLabel.SetText("已继续传输")
		} else {
			ctrl.Pause()
			g.statusLabel.SetText("已暂停传输")
		}
	})
	cancelBtn := widget.NewButton("取消传输", func() {
		g.mu.Lock()
		ctrl := g.activeCtrl
		g.mu.Unlock()
		if ctrl != nil {
			ctrl.Cancel()
		}
	})

	// Trusted devices section (Section 6 & 10)
	trustedBox := container.NewVBox()
	g.refreshTrusted = func() {
		trustedBox.RemoveAll()
		list := g.svc.TrustStore.List()
		if len(list) == 0 {
			trustedBox.Add(widget.NewLabel("暂无已信任设备（局域网首次验证通过后自动加入）"))
			return
		}
		for _, d := range list {
			dev := d
			renameBtn := widget.NewButton("重命名", func() {
				e := widget.NewEntry()
				e.SetText(dev.Name)
				dialog.ShowForm("重命名已信任设备", "保存", "取消", []*widget.FormItem{
					widget.NewFormItem("新名称", e),
				}, func(ok bool) {
					if ok && strings.TrimSpace(e.Text) != "" {
						_ = g.svc.TrustStore.Rename(dev.DeviceID, strings.TrimSpace(e.Text))
						g.refreshTrusted()
					}
				}, g.win)
			})
			removeBtn := widget.NewButton("移除", func() {
				_ = g.svc.TrustStore.Remove(dev.DeviceID)
				g.refreshTrusted()
			})
			trustedBox.Add(container.NewBorder(nil, nil, nil,
				container.NewHBox(renameBtn, removeBtn),
				widget.NewLabel(fmt.Sprintf("%s (指纹 %s · ID %s)", dev.Name, dev.Fingerprint, dev.DeviceID[:8])),
			))
		}
	}
	g.refreshTrusted()

	receiveCard := widget.NewCard("接收与连接码", "", container.NewVBox(
		container.NewHBox(discoverCheck, remoteBtn, stopRxBtn),
		codeInfoLabel,
		codeEntry,
		copyCodeBtn,
		qrHolder,
	))

	nearbyCard := widget.NewCard(g.t("devices.nearby"), "", container.NewVBox(
		scanBtn,
		nearbyBox,
	))

	sendCard := widget.NewCard(g.t("devices.manual_connect"), "也可直接将文件/文件夹拖入窗口", container.NewVBox(
		targetInput,
		bypassStunCheck,
		container.NewHBox(sendFileBtn, sendFolderBtn, pauseBtn, cancelBtn),
	))

	trustedCard := widget.NewCard(g.t("devices.trusted"), "", trustedBox)

	return container.NewVScroll(container.NewVBox(
		header,
		receiveCard,
		nearbyCard,
		sendCard,
		trustedCard,
	))
}

func (g *GUI) startReceiveSession(discoverable, remote bool, onReady func(tcpPort int, base32Code, short12, detail string, codeErr error)) {
	g.stopReceiving()
	ctx, cancel := context.WithCancel(context.Background())
	ctrl := transfer.NewController()
	g.mu.Lock()
	g.rxCancel = cancel
	g.activeCtrl = ctrl
	g.mu.Unlock()

	go func() {
		_, err := g.svc.ListenAndReceive(ctx, service.ReceiveConfig{
			Discoverable:      discoverable,
			ForceRemoteVerify: remote,
			Controller:        ctrl,
			OnListening: func(_ string, tcpPort int) {
				var base32Code, short12, detail string
				code, cands, nat, cerr := g.svc.GenerateConnectCode(tcpPort, service.RemoteCodeOptions{
					EnableSTUN: remote,
					BypassSTUN: !remote,
				})
				if cerr == nil && code != nil {
					base32Code, _ = code.EncodeBase32()
					short12 = code.ShortCode12()
					var v6Count int
					for _, c := range cands {
						if c.Tier == netconnect.TierIPv6Direct {
							v6Count++
						}
					}
					var parts []string
					parts = append(parts, fmt.Sprintf("候选地址 %d 个（含公网 IPv6: %d 个）", len(cands), v6Count))
					if nat != nil {
						parts = append(parts, fmt.Sprintf("NAT: %s", nat.Classification))
						if nat.Classification == netconnect.NATSymmetric && v6Count == 0 {
							parts = append(parts, "提示：移动流量常见对称 NAT，建议双方开启 IPv6 或改由电脑生成连接码、手机端发送")
						}
					}
					detail = strings.Join(parts, " | ")
				}
				if onReady != nil {
					onReady(tcpPort, base32Code, short12, detail, cerr)
				}
			},
			Verify:         g.showVerifyModal,
			AcceptManifest: g.showOfferModal,
		})
		if err != nil && ctx.Err() == nil {
			fyne.Do(func() {
				g.showError(err)
			})
		}
	}()
}

func (g *GUI) pickAndSendFile(target string, bypassSTUN bool) {
	g.pickAndSendFileWithBypass(target, bypassSTUN)
}

func (g *GUI) pickAndSendFileWithBypass(target string, bypassSTUN bool) {
	dialog.ShowFileOpen(func(r fyne.URIReadCloser, err error) {
		if err != nil || r == nil {
			return
		}
		path := r.URI().Path()
		_ = r.Close()
		g.sendPathsAsync(target, []string{path}, bypassSTUN)
	}, g.win)
}

func (g *GUI) pickAndSendFolder(target string, bypassSTUN bool) {
	dialog.ShowFolderOpen(func(uri fyne.ListableURI, err error) {
		if err != nil || uri == nil {
			return
		}
		g.sendPathsAsync(target, []string{uri.Path()}, bypassSTUN)
	}, g.win)
}

func (g *GUI) promptSendDroppedPaths(paths []string) {
	entry := widget.NewEntry()
	entry.SetPlaceHolder("输入目标 IP:端口 或 粘贴 Base32 连接码")
	dialog.ShowForm(fmt.Sprintf("发送已拖入的 %d 个项目", len(paths)), "开始握手发送", "取消", []*widget.FormItem{
		widget.NewFormItem("目标", entry),
	}, func(ok bool) {
		if ok && strings.TrimSpace(entry.Text) != "" {
			g.sendPathsAsync(strings.TrimSpace(entry.Text), paths, false)
		}
	}, g.win)
}

func (g *GUI) sendPathsAsync(target string, paths []string, bypassSTUN bool) {
	target = strings.TrimSpace(target)
	ctrl := transfer.NewController()
	g.mu.Lock()
	g.activeCtrl = ctrl
	g.mu.Unlock()

	isDirectAddr := isDirectHostPort(target)
	go func() {
		var err error
		if isDirectAddr {
			_, err = g.svc.SendPaths(context.Background(), target, paths, service.SendConfig{
				Controller: ctrl,
			}, g.showVerifyModal)
		} else {
			_, _, err = g.svc.SendWithConnectCode(context.Background(), target, paths, service.RemoteSendConfig{
				Controller: ctrl,
				BypassSTUN: bypassSTUN,
			}, g.showVerifyModal)
		}
		fyne.Do(func() {
			if err != nil {
				g.showError(err)
			} else {
				dialog.ShowInformation("传输完成", "文件已通过 BLAKE3 完整校验并送达对方。", g.win)
			}
			if g.refreshFiles != nil {
				g.refreshFiles()
			}
		})
	}()
}

// isDirectHostPort reports whether target is a valid host:port TCP endpoint
// (IPv4:port, [IPv6]:port, or hostname:port with numeric port 1-65535), rather
// than a Base32 Connect Code or pasted text containing a stray colon.
func isDirectHostPort(target string) bool {
	target = strings.TrimSpace(target)
	if target == "" {
		return false
	}
	host, portStr, err := net.SplitHostPort(target)
	if err != nil || strings.TrimSpace(host) == "" {
		return false
	}
	port, err := strconv.Atoi(portStr)
	return err == nil && port >= 1 && port <= 65535
}

// Keep discovery imported cleanly for future live peer updates.
var _ discovery.Peer
