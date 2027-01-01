// Package bridge exposes service.App over a clean, thread-safe JSON command +
// event queue boundary so Flutter (via dart:ffi on Windows, Linux, and Android)
// can drive the existing Go core without modifying any transport/crypto logic
// and without opening extra loopback sockets.
package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"synack/internal/discovery"
	"synack/internal/group"
	"synack/internal/handshake"
	"synack/internal/logx"
	"synack/internal/manifest"
	"synack/internal/netconnect"
	"synack/internal/platform"
	"synack/internal/service"
	"synack/internal/store"
	"synack/internal/transfer"
	"synack/internal/version"
	"synack/internal/webdrop"
)

// Envelope is the unified response shape returned by Bridge.Handle.
type Envelope struct {
	OK         bool   `json:"ok"`
	Data       any    `json:"data,omitempty"`
	Error      string `json:"error,omitempty"`
	ErrorCode  string `json:"error_code,omitempty"`
	Suggestion string `json:"suggestion,omitempty"`
}

// EventPacket is pushed to the Flutter UI through PollEvent.
type EventPacket struct {
	Type string `json:"type"`
	Time string `json:"time"`
	Data any    `json:"data,omitempty"`
}

type requestPacket struct {
	Cmd  string          `json:"cmd"`
	Args json.RawMessage `json:"args,omitempty"`
}

// Bridge coordinates service.App for an FFI consumer.
type Bridge struct {
	App *service.App

	unsub  func()
	events chan EventPacket
	done   chan struct{}

	mu         sync.Mutex
	closed     bool
	rxCancel   context.CancelFunc
	sendCancel context.CancelFunc
	activeCtrl *transfer.Controller
	webdropSrv *webdrop.Server

	promptMu      sync.Mutex
	promptSeq     atomic.Uint64
	pendingPrompt map[string]chan bool
}

// New initializes service.App and starts forwarding its unified event stream.
func New(dataDir string) (*Bridge, error) {
	if runtime.GOOS == "android" && strings.TrimSpace(dataDir) != "" && strings.TrimSpace(os.Getenv("FILESDIR")) == "" {
		// Flutter passes "<appSupportDir>/synack"; populate FILESDIR so DefaultDownloadDir()
		// resolves to a real writable sandbox directory instead of read-only rootfs.
		_ = os.Setenv("FILESDIR", filepath.Dir(dataDir))
	}
	app, err := service.NewApp(dataDir)
	if err != nil {
		return nil, err
	}
	if runtime.GOOS == "android" && (app.Config.SaveDir == "" || app.Config.SaveDir == "SynAckDownloads") {
		updated := app.Config
		updated.SaveDir = platform.DefaultDownloadDir()
		_ = app.SaveConfig(updated)
	}

	b := &Bridge{
		App:           app,
		events:        make(chan EventPacket, 256),
		done:          make(chan struct{}),
		pendingPrompt: make(map[string]chan bool),
	}

	app.OnReceiveCompleted = func(rec store.HistoryRecord, files []transfer.ReceivedFile) {
		fileList := make([]map[string]any, 0, len(files))
		for _, f := range files {
			fileList = append(fileList, map[string]any{
				"saved_path": f.SavedPath,
				"rel_path":   f.RelPath,
				"size":       f.Size,
			})
		}
		b.pushEvent("receive_completed", map[string]any{
			"history_id": rec.ID,
			"peer_name":  rec.PeerName,
			"file_name":  rec.FileName,
			"files":      fileList,
		})
	}

	app.SetGroupAcceptManifest(func(ctx context.Context, groupID, peerID, peerName string, m manifest.Manifest) (bool, error) {
		return b.requestOffer(ctx, fmt.Sprintf("%s（群组）", peerName), m)
	})

	evCh, unsub := app.Subscribe()
	b.unsub = unsub
	go b.forwardEvents(evCh)

	return b, nil
}

// Close shuts down active listeners/shares and releases service resources cleanly.
func (b *Bridge) Close() error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil
	}
	b.closed = true
	rxCancel := b.rxCancel
	b.rxCancel = nil
	sendCancel := b.sendCancel
	b.sendCancel = nil
	ctrl := b.activeCtrl
	b.activeCtrl = nil
	srv := b.webdropSrv
	b.webdropSrv = nil
	b.mu.Unlock()

	if rxCancel != nil {
		rxCancel()
	}
	if sendCancel != nil {
		sendCancel()
	}
	if ctrl != nil {
		ctrl.Cancel()
	}
	if srv != nil {
		_ = srv.Stop(context.Background())
	}

	// Unblock any pending verify/offer modals with reject.
	b.promptMu.Lock()
	for id, ch := range b.pendingPrompt {
		select {
		case ch <- false:
		default:
		}
		delete(b.pendingPrompt, id)
	}
	b.promptMu.Unlock()

	close(b.done)
	if b.unsub != nil {
		b.unsub()
	}
	if b.App != nil {
		return b.App.Close()
	}
	return nil
}

func (b *Bridge) forwardEvents(evCh <-chan service.Event) {
	for ev := range evCh {
		switch ev.Kind {
		case service.EventStateChanged:
			b.pushEvent("state_changed", map[string]any{
				"state":   string(ev.State),
				"message": ev.Message,
			})
		case service.EventProgress:
			if ev.Progress == nil {
				continue
			}
			p := ev.Progress
			b.pushEvent("progress", map[string]any{
				"transfer_id":       p.TransferID,
				"file_name":         p.FileName,
				"state":             p.State,
				"percent":           p.Percent,
				"speed_bps":         p.SpeedBPS,
				"speed_mbps":        p.SpeedBPS / (1024 * 1024),
				"bytes_transferred": p.BytesDone,
				"total_bytes":       p.TotalBytes,
				"active_conns":      p.ActiveConns,
			})
		case service.EventPeerList:
			b.pushEvent("peer_list", map[string]any{
				"peers": serializePeers(ev.Peers),
			})
		case service.EventError:
			b.pushEvent("error", errorDetails(ev.Err, ev.Message))
		case service.EventNotice:
			b.pushEvent("notice", map[string]any{
				"message": ev.Message,
			})
		case service.EventSessionChanged:
			b.pushEvent("session_changed", map[string]any{
				"session": ev.Session,
				"message": ev.Message,
			})
		case service.EventGroupChanged:
			b.pushEvent("group_changed", map[string]any{
				"group":   ev.Group,
				"groups":  b.App.ListGroups(),
				"message": ev.Message,
			})
		}
	}
}

func (b *Bridge) pushEvent(evType string, data any) {
	pkt := EventPacket{
		Type: evType,
		Time: time.Now().UTC().Format(time.RFC3339Nano),
		Data: data,
	}
	select {
	case <-b.done:
		return
	default:
	}
	select {
	case b.events <- pkt:
	default:
		// Drop oldest to avoid blocking the service goroutines on slow UI consumers.
		select {
		case <-b.events:
		default:
		}
		select {
		case b.events <- pkt:
		default:
		}
	}
}

// PollEvent waits up to timeoutMs milliseconds for the next event JSON string.
// Returns "" on timeout or after Close.
func (b *Bridge) PollEvent(timeoutMs int) string {
	if timeoutMs < 0 {
		timeoutMs = 0
	}
	if timeoutMs == 0 {
		select {
		case pkt := <-b.events:
			raw, _ := json.Marshal(pkt)
			return string(raw)
		default:
			return ""
		}
	}
	timer := time.NewTimer(time.Duration(timeoutMs) * time.Millisecond)
	defer timer.Stop()
	select {
	case <-b.done:
		return ""
	case pkt := <-b.events:
		raw, _ := json.Marshal(pkt)
		return string(raw)
	case <-timer.C:
		return ""
	}
}

// Handle executes a JSON command synchronously (long-running transfers run in
// background goroutines and stream updates via PollEvent) and returns JSON.
func (b *Bridge) Handle(reqJSON string) string {
	var req requestPacket
	if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
		return encodeErr(logx.NewError(logx.ErrInvalidArgument, "无效的指令格式", "", err))
	}
	switch req.Cmd {
	case "get_info":
		return encodeOK(b.cmdGetInfo())
	case "get_config":
		return encodeOK(b.App.Config)
	case "save_config":
		return b.cmdSaveConfig(req.Args)
	case "list_trusted":
		return encodeOK(b.App.TrustStore.List())
	case "rename_trusted":
		return b.cmdRenameTrusted(req.Args)
	case "remove_trusted":
		return b.cmdRemoveTrusted(req.Args)
	case "list_history":
		return encodeOK(b.App.HistoryStore.List())
	case "update_history_location":
		return b.cmdUpdateHistoryLocation(req.Args)
	case "remove_history":
		return b.cmdRemoveHistory(req.Args)
	case "clear_history":
		if err := b.App.HistoryStore.Clear(); err != nil {
			return encodeErr(err)
		}
		return encodeOK(map[string]any{"cleared": true})
	case "scan_lan":
		return b.cmdScanLAN(req.Args)
	case "start_receive":
		return b.cmdStartReceive(req.Args)
	case "stop_receive":
		b.stopReceiving()
		return encodeOK(map[string]any{"stopped": true})
	case "send_paths":
		return b.cmdSendPaths(req.Args)
	case "connect_session":
		return b.cmdConnectSession(req.Args)
	case "disconnect_session":
		disconnected := b.App.DisconnectSession("手动断开连接")
		return encodeOK(map[string]any{"disconnected": disconnected})
	case "send_in_session":
		return b.cmdSendInSession(req.Args)
	case "list_groups":
		return encodeOK(b.App.ListGroups())
	case "create_group":
		return b.cmdCreateGroup(req.Args)
	case "start_group":
		return b.cmdStartGroup(req.Args)
	case "stop_group":
		return b.cmdStopGroup(req.Args)
	case "leave_group":
		return b.cmdLeaveGroup(req.Args)
	case "build_group_invite":
		return b.cmdBuildGroupInvite(req.Args)
	case "join_group":
		return b.cmdJoinGroup(req.Args)
	case "resolve_group_join":
		return b.cmdResolveGroupJoin(req.Args)
	case "send_group_paths":
		return b.cmdSendGroupPaths(req.Args)
	case "pause_transfer":
		return b.cmdControlTransfer("pause")
	case "resume_transfer":
		return b.cmdControlTransfer("resume")
	case "cancel_transfer":
		return b.cmdControlTransfer("cancel")
	case "respond_verify", "respond_offer":
		return b.cmdRespondPrompt(req.Args)
	case "start_browser_share":
		return b.cmdStartBrowserShare(req.Args)
	case "stop_browser_share":
		b.stopBrowserShare()
		return encodeOK(map[string]any{"stopped": true})
	case "export_diagnostics":
		var args struct {
			OutputPath string `json:"output_path"`
		}
		_ = json.Unmarshal(req.Args, &args)
		out, err := b.App.ExportDiagnostics(strings.TrimSpace(args.OutputPath))
		if err != nil {
			return encodeErr(err)
		}
		return encodeOK(map[string]any{"path": out})
	case "mark_repro":
		var args struct {
			Note string `json:"note"`
		}
		_ = json.Unmarshal(req.Args, &args)
		if strings.TrimSpace(args.Note) == "" {
			args.Note = "Flutter UI user repro marker"
		}
		b.App.MarkRepro(args.Note)
		return encodeOK(map[string]any{"marked": true})
	case "log_ui":
		var args struct {
			Level   string         `json:"level"`
			Message string         `json:"message"`
			Fields  map[string]any `json:"fields"`
		}
		_ = json.Unmarshal(req.Args, &args)
		msg := strings.TrimSpace(args.Message)
		if msg != "" {
			switch strings.ToUpper(strings.TrimSpace(args.Level)) {
			case "ERROR":
				b.App.Logger.Error("ui", logx.NewError(logx.ErrUIError, msg, "", nil), msg, args.Fields)
			case "WARN":
				b.App.Logger.Warn("ui", logx.ErrUIError, msg, args.Fields)
			default:
				b.App.Logger.Info("ui", msg, args.Fields)
			}
		}
		return encodeOK(map[string]any{"logged": true})
	case "check_update":
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		info, err := b.App.CheckForUpdate(ctx, "")
		if err != nil {
			return encodeErr(err)
		}
		return encodeOK(info)
	default:
		return encodeErr(logx.NewError(logx.ErrInvalidArgument, "未知指令: "+req.Cmd, "", nil))
	}
}

func (b *Bridge) cmdGetInfo() map[string]any {
	ipv6 := platform.InspectIPv6Status()
	return map[string]any{
		"app_version":      version.AppVersion,
		"protocol_version": version.ProtocolVersion,
		"device_id":        b.App.Identity.DeviceID(),
		"device_name":      b.App.Config.DeviceName,
		"fingerprint":      b.App.Identity.Fingerprint(),
		"state":            string(b.App.State()),
		"portable":         b.App.Paths.Portable,
		"save_dir":         b.App.Config.SaveDir,
		"ipv6_ready":       ipv6.HasGlobalIPv6,
		"ipv6_summary":     ipv6.Summary,
		"active_session":   b.App.ActiveSessionInfo(),
		"groups":           b.App.ListGroups(),
		"config":           b.App.Config,
	}
}

func (b *Bridge) cmdCreateGroup(raw json.RawMessage) string {
	var args struct {
		Name string `json:"name"`
		Mode string `json:"mode"` // "persistent" | "ephemeral"
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return encodeErr(logx.NewError(logx.ErrInvalidArgument, "群组参数格式无效", "", err))
	}
	mode := group.ModePersistent
	if strings.EqualFold(strings.TrimSpace(args.Mode), string(group.ModeEphemeral)) {
		mode = group.ModeEphemeral
	}
	snap, err := b.App.CreateGroup(args.Name, mode)
	if err != nil {
		return encodeErr(err)
	}
	return encodeOK(snap)
}

func (b *Bridge) cmdStartGroup(raw json.RawMessage) string {
	var args struct {
		GroupID string `json:"group_id"`
	}
	if err := json.Unmarshal(raw, &args); err != nil || strings.TrimSpace(args.GroupID) == "" {
		return encodeErr(logx.NewError(logx.ErrInvalidArgument, "缺少 group_id", "", err))
	}
	snap, err := b.App.StartSavedGroup(strings.TrimSpace(args.GroupID))
	if err != nil {
		return encodeErr(err)
	}
	return encodeOK(snap)
}

func (b *Bridge) cmdStopGroup(raw json.RawMessage) string {
	var args struct {
		GroupID string `json:"group_id"`
	}
	if err := json.Unmarshal(raw, &args); err != nil || strings.TrimSpace(args.GroupID) == "" {
		return encodeErr(logx.NewError(logx.ErrInvalidArgument, "缺少 group_id", "", err))
	}
	if err := b.App.StopGroup(strings.TrimSpace(args.GroupID)); err != nil {
		return encodeErr(err)
	}
	return encodeOK(map[string]any{"stopped": true, "groups": b.App.ListGroups()})
}

func (b *Bridge) cmdLeaveGroup(raw json.RawMessage) string {
	var args struct {
		GroupID string `json:"group_id"`
	}
	if err := json.Unmarshal(raw, &args); err != nil || strings.TrimSpace(args.GroupID) == "" {
		return encodeErr(logx.NewError(logx.ErrInvalidArgument, "缺少 group_id", "", err))
	}
	if err := b.App.LeaveGroup(strings.TrimSpace(args.GroupID)); err != nil {
		return encodeErr(err)
	}
	return encodeOK(map[string]any{"left": true, "groups": b.App.ListGroups()})
}

func (b *Bridge) cmdBuildGroupInvite(raw json.RawMessage) string {
	var args struct {
		GroupID string `json:"group_id"`
	}
	if err := json.Unmarshal(raw, &args); err != nil || strings.TrimSpace(args.GroupID) == "" {
		return encodeErr(logx.NewError(logx.ErrInvalidArgument, "缺少 group_id", "", err))
	}
	code, err := b.App.BuildGroupInvite(strings.TrimSpace(args.GroupID))
	if err != nil {
		return encodeErr(err)
	}
	return encodeOK(map[string]any{"invite_code": code})
}

func (b *Bridge) cmdJoinGroup(raw json.RawMessage) string {
	var args struct {
		InviteCode string `json:"invite_code"`
	}
	if err := json.Unmarshal(raw, &args); err != nil || strings.TrimSpace(args.InviteCode) == "" {
		return encodeErr(logx.NewError(logx.ErrInvalidArgument, "请粘贴群组邀请码", "", err))
	}
	invite := strings.TrimSpace(args.InviteCode)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		snap, err := b.App.JoinGroupWithInvite(ctx, invite, func(code, groupName, inviterName string) {
			b.pushEvent("group_join_code", map[string]any{
				"verification_code": code,
				"group_name":        groupName,
				"inviter_name":      inviterName,
			})
		})
		if err != nil {
			b.pushEvent("group_join_result", map[string]any{
				"ok":    false,
				"error": err.Error(),
			})
			return
		}
		b.pushEvent("group_join_result", map[string]any{
			"ok":     true,
			"group":  snap,
			"groups": b.App.ListGroups(),
		})
	}()
	return encodeOK(map[string]any{"joining": true})
}

func (b *Bridge) cmdResolveGroupJoin(raw json.RawMessage) string {
	var args struct {
		GroupID   string `json:"group_id"`
		RequestID string `json:"request_id"`
		Approve   bool   `json:"approve"`
		Reason    string `json:"reason"`
	}
	if err := json.Unmarshal(raw, &args); err != nil || strings.TrimSpace(args.GroupID) == "" || strings.TrimSpace(args.RequestID) == "" {
		return encodeErr(logx.NewError(logx.ErrInvalidArgument, "缺少群组或申请 ID", "", err))
	}
	if err := b.App.ResolveGroupJoin(strings.TrimSpace(args.GroupID), strings.TrimSpace(args.RequestID), args.Approve, args.Reason); err != nil {
		return encodeErr(err)
	}
	return encodeOK(map[string]any{"resolved": true, "groups": b.App.ListGroups()})
}

func (b *Bridge) cmdSendGroupPaths(raw json.RawMessage) string {
	var args struct {
		GroupID      string   `json:"group_id"`
		Paths        []string `json:"paths"`
		TargetIDs    []string `json:"target_ids"`
		BroadcastAll bool     `json:"broadcast_all"`
	}
	if err := json.Unmarshal(raw, &args); err != nil || strings.TrimSpace(args.GroupID) == "" || len(args.Paths) == 0 {
		return encodeErr(logx.NewError(logx.ErrInvalidArgument, "缺少群组 ID 或发送路径", "", err))
	}
	gid := strings.TrimSpace(args.GroupID)
	go func() {
		results, err := b.App.SendPathsToGroup(context.Background(), gid, args.Paths, args.TargetIDs, args.BroadcastAll)
		if err != nil {
			b.pushEvent("group_send_result", map[string]any{
				"ok":       false,
				"group_id": gid,
				"error":    err.Error(),
			})
			b.pushEvent("error", errorDetails(err, err.Error()))
			return
		}
		b.pushEvent("group_send_result", map[string]any{
			"ok":       true,
			"group_id": gid,
			"results":  results,
		})
	}()
	return encodeOK(map[string]any{"sending": true})
}

func (b *Bridge) cmdSaveConfig(raw json.RawMessage) string {
	var cfg store.Config
	// Start from existing config so partial updates preserve unset fields.
	cfg = b.App.Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return encodeErr(logx.NewError(logx.ErrInvalidArgument, "配置参数格式无效", "", err))
	}
	if err := b.App.SaveConfig(cfg); err != nil {
		return encodeErr(err)
	}
	return encodeOK(b.App.Config)
}

func (b *Bridge) cmdRenameTrusted(raw json.RawMessage) string {
	var args struct {
		DeviceID string `json:"device_id"`
		Name     string `json:"name"`
	}
	if err := json.Unmarshal(raw, &args); err != nil || strings.TrimSpace(args.DeviceID) == "" || strings.TrimSpace(args.Name) == "" {
		return encodeErr(logx.NewError(logx.ErrInvalidArgument, "设备 ID 或名称不能为空", "", err))
	}
	if err := b.App.TrustStore.Rename(args.DeviceID, strings.TrimSpace(args.Name)); err != nil {
		return encodeErr(err)
	}
	return encodeOK(b.App.TrustStore.List())
}

func (b *Bridge) cmdRemoveTrusted(raw json.RawMessage) string {
	var args struct {
		DeviceID string `json:"device_id"`
	}
	if err := json.Unmarshal(raw, &args); err != nil || strings.TrimSpace(args.DeviceID) == "" {
		return encodeErr(logx.NewError(logx.ErrInvalidArgument, "设备 ID 不能为空", "", err))
	}
	if err := b.App.TrustStore.Remove(args.DeviceID); err != nil {
		return encodeErr(err)
	}
	return encodeOK(b.App.TrustStore.List())
}

func (b *Bridge) cmdUpdateHistoryLocation(raw json.RawMessage) string {
	var args struct {
		ID         string `json:"id"`
		LocalPath  string `json:"local_path"`
		ContentURI string `json:"content_uri"`
	}
	if err := json.Unmarshal(raw, &args); err != nil || strings.TrimSpace(args.ID) == "" {
		return encodeErr(logx.NewError(logx.ErrInvalidArgument, "记录 ID 不能为空", "", err))
	}
	if err := b.App.HistoryStore.UpdateLocation(strings.TrimSpace(args.ID), strings.TrimSpace(args.LocalPath), strings.TrimSpace(args.ContentURI)); err != nil {
		return encodeErr(err)
	}
	return encodeOK(b.App.HistoryStore.List())
}

func (b *Bridge) cmdRemoveHistory(raw json.RawMessage) string {
	var args struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &args); err != nil || strings.TrimSpace(args.ID) == "" {
		return encodeErr(logx.NewError(logx.ErrInvalidArgument, "记录 ID 不能为空", "", err))
	}
	if err := b.App.HistoryStore.Remove(args.ID); err != nil {
		return encodeErr(err)
	}
	return encodeOK(b.App.HistoryStore.List())
}

func (b *Bridge) cmdScanLAN(raw json.RawMessage) string {
	var args struct {
		DurationMs int `json:"duration_ms"`
	}
	_ = json.Unmarshal(raw, &args)
	dur := time.Duration(args.DurationMs) * time.Millisecond
	if dur <= 0 {
		dur = 3 * time.Second
	}
	go func() {
		peers, err := b.App.ScanLAN(context.Background(), 0, dur)
		if err != nil {
			b.pushEvent("error", errorDetails(err, err.Error()))
			return
		}
		b.pushEvent("peer_list", map[string]any{
			"peers": serializePeers(peers),
			"done":  true,
		})
	}()
	return encodeOK(map[string]any{"scanning": true})
}

func (b *Bridge) cmdStartReceive(raw json.RawMessage) string {
	var args struct {
		Discoverable bool `json:"discoverable"`
		Remote       bool `json:"remote"`
	}
	_ = json.Unmarshal(raw, &args)

	b.stopReceiving()
	ctx, cancel := context.WithCancel(context.Background())

	b.mu.Lock()
	b.rxCancel = cancel
	b.mu.Unlock()

	go func() {
		_, err := b.App.ListenAndReceive(ctx, service.ReceiveConfig{
			Discoverable:      args.Discoverable,
			ForceRemoteVerify: args.Remote,
			NewController: func() *transfer.Controller {
				ctrl := transfer.NewController()
				b.mu.Lock()
				b.activeCtrl = ctrl
				b.mu.Unlock()
				return ctrl
			},
			OnListening: func(_ string, tcpPort int) {
				b.pushEvent("receive_listening", map[string]any{
					"tcp_port":     tcpPort,
					"discoverable": args.Discoverable,
					"remote":       args.Remote,
				})
				go func() {
					payload := map[string]any{
						"tcp_port":     tcpPort,
						"discoverable": args.Discoverable,
						"remote":       args.Remote,
					}
					code, cands, nat, cerr := b.App.GenerateConnectCode(tcpPort, service.RemoteCodeOptions{
						EnableSTUN:       args.Remote,
						BypassSTUN:       !args.Remote,
						EnableRendezvous: args.Remote && b.App.Config.EnableRendezvous,
					})
					if ctx.Err() != nil {
						return
					}
					if cerr != nil {
						payload["code_error"] = cerr.Error()
					} else if code != nil {
						base32Code, _ := code.EncodeBase32()
						v6Count := 0
						for _, c := range cands {
							if c.Tier == netconnect.TierIPv6Direct {
								v6Count++
							}
						}
						payload["base32_code"] = base32Code
						payload["short_code_12"] = code.ShortCode12()
						payload["expires_at"] = code.ExpiresAt.UTC().Format(time.RFC3339)
						payload["candidate_count"] = len(cands)
						payload["ipv6_count"] = v6Count
						payload["rendezvous_enabled"] = args.Remote && b.App.Config.EnableRendezvous
						if nat != nil {
							payload["nat"] = string(nat.Classification)
						}
					}
					b.pushEvent("receive_ready", payload)
				}()
			},
			Verify:         b.requestVerify,
			AcceptManifest: b.requestOffer,
		})
		if err != nil && ctx.Err() == nil {
			b.pushEvent("error", errorDetails(err, err.Error()))
		}
	}()

	return encodeOK(map[string]any{"starting": true})
}

func (b *Bridge) cmdSendPaths(raw json.RawMessage) string {
	var args struct {
		Target     string   `json:"target"`
		Paths      []string `json:"paths"`
		BypassSTUN bool     `json:"bypass_stun"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return encodeErr(logx.NewError(logx.ErrInvalidArgument, "发送参数无效", "", err))
	}
	target := strings.TrimSpace(args.Target)
	if target == "" || len(args.Paths) == 0 {
		return encodeErr(logx.NewError(logx.ErrInvalidArgument, "请提供目标地址/连接码以及要发送的文件路径", "", nil))
	}

	sendCtx, sendCancel := context.WithCancel(context.Background())
	ctrl := transfer.NewController()
	b.mu.Lock()
	if b.sendCancel != nil {
		b.sendCancel()
	}
	b.sendCancel = sendCancel
	b.activeCtrl = ctrl
	b.mu.Unlock()

	isDirect := isDirectHostPort(target)
	go func() {
		defer func() {
			sendCancel()
			b.mu.Lock()
			b.sendCancel = nil
			b.mu.Unlock()
		}()
		var err error
		if isDirect {
			_, err = b.App.SendPaths(sendCtx, target, args.Paths, service.SendConfig{
				Controller: ctrl,
			}, b.requestVerify)
		} else {
			_, _, err = b.App.SendWithConnectCode(sendCtx, target, args.Paths, service.RemoteSendConfig{
				Controller: ctrl,
				BypassSTUN: args.BypassSTUN,
			}, b.requestVerify)
		}
		if err != nil {
			b.pushEvent("send_done", map[string]any{
				"ok":    false,
				"error": errorDetails(err, err.Error()),
			})
			return
		}
		b.pushEvent("send_done", map[string]any{
			"ok":      true,
			"message": "文件已通过 BLAKE3 完整校验并送达对方",
		})
	}()

	return encodeOK(map[string]any{"sending": true})
}

func (b *Bridge) cmdConnectSession(raw json.RawMessage) string {
	var args struct {
		Target     string `json:"target"`
		BypassSTUN bool   `json:"bypass_stun"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return encodeErr(logx.NewError(logx.ErrInvalidArgument, "连接参数无效", "", err))
	}
	target := strings.TrimSpace(args.Target)
	if target == "" {
		return encodeErr(logx.NewError(logx.ErrInvalidArgument, "请提供目标连接码或 IP:端口", "", nil))
	}

	connCtx, connCancel := context.WithCancel(context.Background())
	b.mu.Lock()
	if b.sendCancel != nil {
		b.sendCancel()
	}
	b.sendCancel = connCancel
	b.mu.Unlock()

	isDirect := isDirectHostPort(target)
	scfg := service.SessionConnectConfig{
		BypassSTUN:     args.BypassSTUN,
		AcceptManifest: b.requestOffer,
		NewController: func() *transfer.Controller {
			ctrl := transfer.NewController()
			b.mu.Lock()
			b.activeCtrl = ctrl
			b.mu.Unlock()
			return ctrl
		},
	}

	go func() {
		defer func() {
			connCancel()
			b.mu.Lock()
			b.sendCancel = nil
			b.mu.Unlock()
		}()
		var (
			info *service.PairedSessionInfo
			err  error
		)
		if isDirect {
			info, err = b.App.ConnectPersistentDirect(connCtx, target, scfg, b.requestVerify)
		} else {
			info, err = b.App.ConnectPersistentWithCode(connCtx, target, scfg, b.requestVerify)
		}
		if err != nil {
			b.pushEvent("connect_done", map[string]any{
				"ok":    false,
				"error": errorDetails(err, err.Error()),
			})
			return
		}
		b.pushEvent("connect_done", map[string]any{
			"ok":      true,
			"session": info,
			"message": fmt.Sprintf("已与 %s 建立持久加密连接，现在可双向随时互传文件", info.PeerName),
		})
	}()

	return encodeOK(map[string]any{"connecting": true})
}

func (b *Bridge) cmdSendInSession(raw json.RawMessage) string {
	var args struct {
		Paths []string `json:"paths"`
	}
	if err := json.Unmarshal(raw, &args); err != nil || len(args.Paths) == 0 {
		return encodeErr(logx.NewError(logx.ErrInvalidArgument, "请选择要发送的文件或文件夹", "", err))
	}
	if b.App.ActiveSessionInfo() == nil {
		return encodeErr(logx.NewError(logx.ErrInvalidState, "当前未建立持久连接", "请先点击「建立持久连接」与对方配对", nil))
	}

	sendCtx, sendCancel := context.WithCancel(context.Background())
	ctrl := transfer.NewController()
	b.mu.Lock()
	if b.sendCancel != nil {
		b.sendCancel()
	}
	b.sendCancel = sendCancel
	b.activeCtrl = ctrl
	b.mu.Unlock()

	go func() {
		defer func() {
			sendCancel()
			b.mu.Lock()
			b.sendCancel = nil
			b.mu.Unlock()
		}()
		_, err := b.App.SendPathsInSession(sendCtx, args.Paths, service.SendConfig{
			Controller: ctrl,
		})
		if err != nil {
			b.pushEvent("send_done", map[string]any{
				"ok":    false,
				"error": errorDetails(err, err.Error()),
			})
			return
		}
		b.pushEvent("send_done", map[string]any{
			"ok":      true,
			"message": "文件已通过 BLAKE3 完整校验并送达对方（持久连接保持中）",
		})
	}()

	return encodeOK(map[string]any{"sending": true})
}

func (b *Bridge) cmdControlTransfer(action string) string {
	b.mu.Lock()
	ctrl := b.activeCtrl
	sendCancel := b.sendCancel
	b.mu.Unlock()
	if action == "cancel" && sendCancel != nil {
		sendCancel()
	}
	if ctrl == nil {
		return encodeOK(map[string]any{"active": sendCancel != nil && action == "cancel"})
	}
	switch action {
	case "pause":
		ctrl.Pause()
	case "resume":
		ctrl.Resume()
	case "cancel":
		ctrl.Cancel()
	}
	return encodeOK(map[string]any{"active": true, "paused": ctrl.IsPaused()})
}

func (b *Bridge) cmdStartBrowserShare(raw json.RawMessage) string {
	var args struct {
		FilePath string `json:"file_path"`
	}
	if err := json.Unmarshal(raw, &args); err != nil || strings.TrimSpace(args.FilePath) == "" {
		return encodeErr(logx.NewError(logx.ErrInvalidArgument, "请选择要分享的文件", "", err))
	}
	b.stopBrowserShare()
	srv, err := b.App.StartBrowserShare(args.FilePath, 0)
	if err != nil {
		return encodeErr(err)
	}
	b.mu.Lock()
	b.webdropSrv = srv
	b.mu.Unlock()

	urls := []string{srv.ShareURL("127.0.0.1")}
	if addrs, aerr := platform.EnumerateLocalAddresses(); aerr == nil {
		for _, a := range addrs {
			if !a.IsVirtual && !a.IsIPv6 {
				urls = append(urls, srv.ShareURL(a.IP.String()))
			}
		}
	}
	return encodeOK(map[string]any{"urls": urls})
}

func (b *Bridge) stopReceiving() {
	b.mu.Lock()
	cancel := b.rxCancel
	b.rxCancel = nil
	b.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (b *Bridge) stopBrowserShare() {
	b.mu.Lock()
	srv := b.webdropSrv
	b.webdropSrv = nil
	b.mu.Unlock()
	if srv != nil {
		_ = srv.Stop(context.Background())
	}
}

func (b *Bridge) requestVerify(ctx context.Context, req handshake.VerifyRequest) (bool, error) {
	id, ch := b.registerPrompt()
	defer b.unregisterPrompt(id)

	b.pushEvent("verify_request", map[string]any{
		"request_id":        id,
		"role":              string(req.Role),
		"peer_device_id":    req.PeerDeviceID,
		"peer_name":         req.PeerName,
		"peer_fingerprint":  req.PeerFingerprint,
		"verification_code": req.VerificationCode,
		"is_lan":            req.IsLAN,
		"key_changed":       req.KeyChanged,
		"remote_addr":       req.RemoteAddr,
	})

	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case <-b.done:
		return false, context.Canceled
	case ok := <-ch:
		return ok, nil
	}
}

func (b *Bridge) requestOffer(ctx context.Context, peerName string, m manifest.Manifest) (bool, error) {
	id, ch := b.registerPrompt()
	defer b.unregisterPrompt(id)

	firstFile := ""
	if len(m.Files) > 0 {
		firstFile = m.Files[0].RelPath
	}
	b.pushEvent("offer_request", map[string]any{
		"request_id": id,
		"peer_name":  peerName,
		"file_count": len(m.Files),
		"first_file": firstFile,
		"total_size": m.TotalSize(),
	})

	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case <-b.done:
		return false, context.Canceled
	case ok := <-ch:
		return ok, nil
	}
}

func (b *Bridge) cmdRespondPrompt(raw json.RawMessage) string {
	var args struct {
		RequestID string `json:"request_id"`
		Accepted  bool   `json:"accepted"`
	}
	if err := json.Unmarshal(raw, &args); err != nil || strings.TrimSpace(args.RequestID) == "" {
		return encodeErr(logx.NewError(logx.ErrInvalidArgument, "缺少 request_id", "", err))
	}
	b.promptMu.Lock()
	ch, ok := b.pendingPrompt[args.RequestID]
	if ok {
		delete(b.pendingPrompt, args.RequestID)
	}
	b.promptMu.Unlock()
	if !ok {
		return encodeErr(logx.NewError(logx.ErrInvalidState, "该验证请求已过期或已处理", "", nil))
	}
	select {
	case ch <- args.Accepted:
	default:
	}
	return encodeOK(map[string]any{"accepted": args.Accepted})
}

func (b *Bridge) registerPrompt() (string, chan bool) {
	id := fmt.Sprintf("p-%d", b.promptSeq.Add(1))
	ch := make(chan bool, 1)
	b.promptMu.Lock()
	b.pendingPrompt[id] = ch
	b.promptMu.Unlock()
	return id, ch
}

func (b *Bridge) unregisterPrompt(id string) {
	b.promptMu.Lock()
	delete(b.pendingPrompt, id)
	b.promptMu.Unlock()
}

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

func errorDetails(err error, fallback string) map[string]any {
	out := map[string]any{"message": fallback}
	if err == nil {
		return out
	}
	var ae *logx.AppError
	if errors.As(err, &ae) {
		out["code"] = ae.Code
		out["message"] = ae.Message
		out["suggestion"] = ae.Suggestion
		if ae.Cause != nil {
			out["cause"] = ae.Cause.Error()
		}
		return out
	}
	out["message"] = err.Error()
	return out
}

func encodeOK(data any) string {
	raw, _ := json.Marshal(Envelope{OK: true, Data: data})
	return string(raw)
}

func encodeErr(err error) string {
	env := Envelope{OK: false}
	if err != nil {
		var ae *logx.AppError
		if errors.As(err, &ae) {
			env.Error = ae.Message
			env.ErrorCode = ae.Code
			env.Suggestion = ae.Suggestion
		} else {
			env.Error = err.Error()
		}
	}
	raw, _ := json.Marshal(env)
	return string(raw)
}

type peerDTO struct {
	DeviceID        string `json:"device_id"`
	DeviceName      string `json:"device_name"`
	PubKeyFP        string `json:"pub_key_fp"`
	ProtocolVersion string `json:"protocol_version"`
	IP              string `json:"ip"`
	TCPPort         int    `json:"tcp_port"`
	Addr            string `json:"addr"`
}

func serializePeers(peers []discovery.Peer) []peerDTO {
	out := make([]peerDTO, 0, len(peers))
	for _, p := range peers {
		ipStr := ""
		if p.IP != nil {
			ipStr = p.IP.String()
		}
		out = append(out, peerDTO{
			DeviceID:        p.DeviceID,
			DeviceName:      p.DeviceName,
			PubKeyFP:        p.PubKeyFP,
			ProtocolVersion: p.ProtocolVersion,
			IP:              ipStr,
			TCPPort:         p.TCPPort,
			Addr:            p.Addr(),
		})
	}
	return out
}
