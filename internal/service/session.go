package service

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"synack/internal/connectcode"
	"synack/internal/crypto"
	"synack/internal/handshake"
	"synack/internal/holepunch"
	"synack/internal/logx"
	"synack/internal/manifest"
	"synack/internal/netconnect"
	"synack/internal/platform"
	"synack/internal/protocol"
	"synack/internal/transfer"
)

const (
	sessionCapabilities = protocol.CapSingleFile | protocol.CapResume | protocol.CapDirectory | protocol.CapBidirectionalSession
	sessionPingInterval = 20 * time.Second
	sessionWriteTimeout = 15 * time.Second
	sessionSubTimeout   = 20 * time.Second
)

// PairedSessionInfo is the read-only snapshot emitted to UI/CLI subscribers.
type PairedSessionInfo struct {
	SessionID       string    `json:"session_id"`
	Role            string    `json:"role"` // "connector" | "listener"
	PeerDeviceID    string    `json:"peer_device_id"`
	PeerName        string    `json:"peer_name"`
	PeerFingerprint string    `json:"peer_fingerprint"`
	RemoteAddr      string    `json:"remote_addr"`
	IsLAN           bool      `json:"is_lan"`
	ConnectionTier  string    `json:"connection_tier"`
	ConnectedAt     time.Time `json:"connected_at"`
}

// SessionConnectConfig configures establishing a persistent bidirectional session.
type SessionConnectConfig struct {
	ManualAddr         string
	BypassSTUN         bool
	STUNServers        []string
	BypassRendezvous   bool
	RendezvousServers  []string
	AllowLoopbackPunch bool // Only for automated tests
	SaveDir            string
	Concurrency        int
	RateLimitBPS       int64
	NewController      func() *transfer.Controller
	AcceptManifest     func(ctx context.Context, peerName string, m manifest.Manifest) (bool, error)
}

// PairedSession represents an active, TLS 1.3 + Ed25519 verified persistent
// bidirectional session. All TCP connections (the control channel plus on-demand
// parallel data channels) are dialed from Connector -> Listener so both sides can
// freely send files even when Connector sits behind a home router IPv6 firewall.
type PairedSession struct {
	Info          PairedSessionInfo
	app           *App
	role          handshake.Role
	ch            *crypto.Channel
	sessionSecret []byte
	dialTarget    string // Used by Connector to dial MsgAttachData sub-connections
	tunnel        *holepunch.Tunnel
	dialExtraFn   transfer.DialExtraConnFunc
	saveDir       string
	concurrency   int
	rateLimitBPS  int64
	newController func() *transfer.Controller
	acceptMan     func(ctx context.Context, peerName string, m manifest.Manifest) (bool, error)

	writeMu sync.Mutex

	waitMu       sync.Mutex
	readyWaiters map[string]chan protocol.SessionTransferReadyPayload

	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}

	closeOnce   sync.Once
	closeReason string
}

// ActiveSessionInfo returns the currently paired session snapshot, or nil when not paired.
func (a *App) ActiveSessionInfo() *PairedSessionInfo {
	a.pairedMu.RLock()
	defer a.pairedMu.RUnlock()
	if a.paired == nil {
		return nil
	}
	cp := a.paired.Info
	return &cp
}

func (a *App) activePairedSession() *PairedSession {
	a.pairedMu.RLock()
	defer a.pairedMu.RUnlock()
	return a.paired
}

// DisconnectSession explicitly closes the active persistent session (sending a
// polite MsgSessionBye to the peer) and immediately returns to idle/listening.
func (a *App) DisconnectSession(reason string) bool {
	a.pairedMu.RLock()
	sess := a.paired
	a.pairedMu.RUnlock()
	if sess == nil {
		return false
	}
	if strings.TrimSpace(reason) == "" {
		reason = "手动断开连接"
	}
	sess.closeWithBye(reason)
	<-sess.done
	return true
}

// ConnectPersistentDirect connects to a direct host:port (LAN or manual address),
// completes the verified handshake requesting CapBidirectionalSession, and keeps
// the encrypted session open for repeated bidirectional transfers until manual disconnect.
func (a *App) ConnectPersistentDirect(ctx context.Context, targetAddr string, scfg SessionConnectConfig, verifyFn handshake.VerifyFunc) (*PairedSessionInfo, error) {
	a.setState(StateConnected, fmt.Sprintf("正在连接 %s...", targetAddr))
	dialer := &net.Dialer{Timeout: handshake.DefaultConnectTimeout, KeepAlive: sessionPingInterval}
	dialStart := time.Now()
	conn, err := dialer.DialContext(ctx, "tcp", targetAddr)
	dialDuration := time.Since(dialStart)
	if err != nil {
		appErr := logx.NewError(
			logx.ErrConnectFailed,
			fmt.Sprintf("无法连接到 %s", targetAddr),
			"请确认双方在同一局域网、对方已开启等待连接且防火墙已放行",
			err,
		)
		a.Logger.Error("service", appErr, "", map[string]any{"remote_addr": targetAddr})
		a.setState(StateFailed, appErr.Message)
		a.setState(StateIdle, "返回空闲")
		return nil, appErr
	}

	remoteIP := extractIP(conn.RemoteAddr())
	isLAN := platform.IsLANIP(remoteIP)
	tierLabel := "手动地址"
	if isLAN {
		tierLabel = "局域网直连"
	} else if remoteIP != nil && platform.IsGlobalIPv6(remoteIP) {
		tierLabel = "IPv6直连"
	}

	hs, err := a.handshakeConnectorWithCaps(ctx, conn, targetAddr, dialDuration, isLAN, sessionCapabilities, verifyFn)
	if err != nil {
		return nil, err
	}
	return a.startConnectorSession(hs, targetAddr, isLAN, tierLabel, scfg)
}

// ConnectPersistentWithCode parses a signed Connect Code, dials via the strict
// 4-tier parallel-within-tier ladder, enforces manual 12-digit verification and
// public-key pinning, and establishes a persistent bidirectional session.
func (a *App) ConnectPersistentWithCode(ctx context.Context, codeText string, scfg SessionConnectConfig, verifyFn handshake.VerifyFunc) (*PairedSessionInfo, error) {
	a.setState(StateConnected, "正在解析连接码...")
	code, err := connectcode.ParseBase32(codeText, time.Now())
	if err != nil {
		a.Logger.Warn("service", logx.ErrHandshakeProtocol, "persistent connect code parse failed", map[string]any{"error": err.Error()})
		a.setState(StateFailed, err.Error())
		a.setState(StateIdle, "返回空闲")
		return nil, err
	}

	candidates := ladderCandidatesFromEndpoints(code.Endpoints)
	if manual := strings.TrimSpace(scfg.ManualAddr); manual != "" {
		candidates = append(candidates, netconnect.Candidate{Tier: netconnect.TierManual, Addr: manual, Label: "manual"})
	}
	a.Logger.Info("service", "dialing persistent session candidates", map[string]any{
		"candidate_count": len(candidates),
		"bypass_stun":     scfg.BypassSTUN,
	})

	canPunch := a.Config.EnableRendezvous && !scfg.BypassRendezvous
	dialReq := netconnect.DialRequest{
		Candidates:          candidates,
		STUNServers:         selectSTUNServers(scfg.STUNServers, a.Config.STUNServers),
		STUNLocalPort:       0,
		BypassSTUN:          scfg.BypassSTUN,
		Timeout:             handshake.DefaultConnectTimeout,
		OffSubnetLANTimeout: 1200 * time.Millisecond,
		OnTierAttempt: func(tier netconnect.Tier, count int) {
			a.setState(StateConnected, fmt.Sprintf("正在尝试 %s（%d 个地址）...", tier.String(), count))
		},
		Logger: a.Logger,
	}
	if canPunch {
		dialReq.TierTimeouts = map[netconnect.Tier]time.Duration{
			netconnect.TierIPv6Direct: 5 * time.Second,
			netconnect.TierSTUN:       2500 * time.Millisecond,
		}
	}

	dialRes, err := netconnect.DialWithLadder(ctx, dialReq)
	var (
		rawConn      net.Conn
		dialAddr     string
		dialDuration time.Duration
		tierLabel    string
		punchTunnel  *holepunch.Tunnel
	)
	if err == nil {
		rawConn = dialRes.Conn
		dialAddr = dialRes.Addr
		dialDuration = dialRes.DialDuration
		tierLabel = dialRes.Tier.String()
	} else if ctx.Err() == nil && canPunch {
		a.Logger.Info("service", "direct persistent dial failed; attempting E2EE UDP/QUIC hole punch", map[string]any{
			"direct_error": err.Error(),
		})
		tun, st, label, perr := a.dialViaHolePunch(ctx, code, scfg.BypassSTUN, scfg.STUNServers, scfg.RendezvousServers, scfg.AllowLoopbackPunch)
		if perr != nil {
			a.setState(StateFailed, perr.Error())
			a.setState(StateIdle, "返回空闲")
			return nil, perr
		}
		punchTunnel = tun
		rawConn = st
		dialAddr = formatTunnelRemoteAddr(tun)
		dialDuration = 50 * time.Millisecond
		tierLabel = label
	} else {
		a.setState(StateFailed, err.Error())
		a.setState(StateIdle, "返回空闲")
		return nil, err
	}

	hs, err := a.handshakeConnectorWithCaps(ctx, rawConn, dialAddr, dialDuration, false, sessionCapabilities, verifyFn)
	if err != nil {
		if punchTunnel != nil {
			_ = punchTunnel.Close()
		}
		return nil, err
	}

	if !bytes.Equal(hs.PeerPublicKey, code.PublicKey) {
		_ = hs.Channel.Close()
		if punchTunnel != nil {
			_ = punchTunnel.Close()
		}
		pinErr := logx.NewError(
			logx.ErrSignatureInvalid,
			"连接码设备公钥与握手对方公钥不一致",
			"连接码可能已被篡改或指向错误设备，已立即断开，请让对方重新生成连接码",
			nil,
		)
		a.Logger.Error("service", pinErr, "", map[string]any{
			"code_pubkey_fp": crypto.FingerprintFromPublicKey(code.PublicKey),
			"peer_pubkey_fp": hs.PeerFingerprint,
		})
		a.setState(StateFailed, pinErr.Message)
		a.setState(StateIdle, "返回空闲")
		return nil, pinErr
	}

	return a.startConnectorSessionWithTunnel(hs, dialAddr, false, tierLabel, scfg, punchTunnel)
}

func (a *App) handshakeConnectorWithCaps(
	ctx context.Context,
	conn net.Conn,
	dialAddr string,
	dialDuration time.Duration,
	isLAN bool,
	caps uint16,
	verifyFn handshake.VerifyFunc,
) (*handshake.Result, error) {
	a.setState(StateConnected, fmt.Sprintf("已连接 %s", conn.RemoteAddr()))
	a.setState(StateHandshaking, "正在进行 TLS 1.3 与身份握手")
	wrappedVerify := func(vctx context.Context, req handshake.VerifyRequest) (bool, error) {
		a.setState(StateAwaitingVerify, fmt.Sprintf("等待确认验证码: %s", req.VerificationCode))
		return verifyFn(vctx, req)
	}
	hs, err := handshake.AsConnector(ctx, conn, handshake.Options{
		Identity:     a.Identity,
		DeviceName:   a.Config.DeviceName,
		Capabilities: caps,
		IsLAN:        isLAN,
		TrustStore:   a.TrustStore,
		Verify:       wrappedVerify,
		Logger:       a.Logger,
	})
	if err != nil {
		_ = conn.Close()
		if enhanced, hijacked := enhanceTUNHijackError(err, dialAddr, dialDuration); hijacked {
			err = enhanced
			a.Logger.Warn("service", logx.ErrTLSHandshakeFailed, "suspected local TUN/VPN proxy hijack on TLS handshake", map[string]any{
				"remote_addr":          dialAddr,
				"dial_duration_ms":     dialDuration.Milliseconds(),
				"suspected_tun_hijack": true,
			})
		}
		a.setState(StateFailed, err.Error())
		a.setState(StateIdle, "返回空闲")
		return nil, err
	}
	return hs, nil
}

func (a *App) startConnectorSession(hs *handshake.Result, targetAddr string, isLAN bool, tierLabel string, scfg SessionConnectConfig) (*PairedSessionInfo, error) {
	return a.startConnectorSessionWithTunnel(hs, targetAddr, isLAN, tierLabel, scfg, nil)
}

func (a *App) startConnectorSessionWithTunnel(hs *handshake.Result, targetAddr string, isLAN bool, tierLabel string, scfg SessionConnectConfig, tun *holepunch.Tunnel) (*PairedSessionInfo, error) {
	if hs.PeerCapabilities&protocol.CapBidirectionalSession == 0 {
		_ = hs.Channel.Close()
		if tun != nil {
			_ = tun.Close()
		}
		err := logx.NewError(
			logx.ErrProtocolIncompatible,
			"对方版本暂不支持持久双向连接模式",
			"请让对方升级至 SynAck v0.3.0 及以上版本，或改用「快传」单次发送文件",
			nil,
		)
		a.setState(StateFailed, err.Message)
		a.setState(StateIdle, "返回空闲")
		return nil, err
	}

	saveDir := scfg.SaveDir
	if saveDir == "" {
		saveDir = a.Config.SaveDir
	}
	conc := scfg.Concurrency
	if conc <= 0 {
		conc = a.Config.Concurrency
	}

	sess := a.installPairedSession(hs, handshake.RoleConnector, targetAddr, isLAN, tierLabel, saveDir, conc, scfg.RateLimitBPS, scfg.NewController, scfg.AcceptManifest)
	if tun != nil {
		sess.tunnel = tun
		sess.dialExtraFn = a.makeDialExtraConnOverTunnel(tun, hs.SessionSecret)
	}
	go sess.run()

	cp := sess.Info
	return &cp, nil
}

func (a *App) runListenerSession(
	parentCtx context.Context,
	hs *handshake.Result,
	isLAN bool,
	saveDir string,
	concurrency int,
	rcfg ReceiveConfig,
) {
	tierLabel := "跨网直连"
	if _, isUDP := hs.Channel.RemoteAddr().(*net.UDPAddr); isUDP {
		if ip := extractIP(hs.Channel.RemoteAddr()); ip != nil && platform.IsGlobalIPv6(ip) {
			tierLabel = "IPv6打洞穿透(QUIC)"
		} else {
			tierLabel = "UDP打洞穿透(QUIC)"
		}
	} else if isLAN {
		tierLabel = "局域网直连"
	} else if ip := extractIP(hs.Channel.RemoteAddr()); ip != nil && platform.IsGlobalIPv6(ip) {
		tierLabel = "IPv6直连"
	}

	newCtrl := rcfg.NewController
	if newCtrl == nil && rcfg.Controller != nil {
		newCtrl = func() *transfer.Controller { return rcfg.Controller }
	}

	sess := a.installPairedSession(hs, handshake.RoleListener, fmt.Sprint(hs.Channel.RemoteAddr()), isLAN, tierLabel, saveDir, concurrency, rcfg.RateLimitBPS, newCtrl, rcfg.AcceptManifest)
	// Close session if the listener itself is cancelled.
	stopParent := context.AfterFunc(parentCtx, func() {
		sess.closeWithBye("接收监听已停止")
	})
	defer stopParent()

	sess.run()
	if parentCtx.Err() == nil {
		a.setState(StateDiscoverable, "等待下一次连接")
	}
}

func (a *App) installPairedSession(
	hs *handshake.Result,
	role handshake.Role,
	remoteAddr string,
	isLAN bool,
	tierLabel string,
	saveDir string,
	concurrency int,
	rateLimitBPS int64,
	newCtrl func() *transfer.Controller,
	acceptMan func(ctx context.Context, peerName string, m manifest.Manifest) (bool, error),
) *PairedSession {
	// Gracefully close any previously active paired session first.
	a.DisconnectSession("切换到新连接")

	idBytes, _ := crypto.RandomBytes(8)
	sessID := hex.EncodeToString(idBytes)
	ctx, cancel := context.WithCancel(context.Background())

	sess := &PairedSession{
		Info: PairedSessionInfo{
			SessionID:       sessID,
			Role:            string(role),
			PeerDeviceID:    hs.PeerDeviceID,
			PeerName:        hs.PeerName,
			PeerFingerprint: hs.PeerFingerprint,
			RemoteAddr:      remoteAddr,
			IsLAN:           isLAN,
			ConnectionTier:  tierLabel,
			ConnectedAt:     time.Now().UTC(),
		},
		app:           a,
		role:          role,
		ch:            hs.Channel,
		sessionSecret: hs.SessionSecret,
		dialTarget:    remoteAddr,
		saveDir:       saveDir,
		concurrency:   concurrency,
		rateLimitBPS:  rateLimitBPS,
		newController: newCtrl,
		acceptMan:     acceptMan,
		readyWaiters:  make(map[string]chan protocol.SessionTransferReadyPayload),
		ctx:           ctx,
		cancel:        cancel,
		done:          make(chan struct{}),
	}

	a.pairedMu.Lock()
	a.paired = sess
	a.pairedMu.Unlock()

	a.Logger.Info("service", "persistent bidirectional session established", map[string]any{
		"session_id":  sessID,
		"role":        string(role),
		"peer_name":   hs.PeerName,
		"peer_fp":     hs.PeerFingerprint,
		"remote_addr": remoteAddr,
		"tier":        tierLabel,
	})

	cp := sess.Info
	a.setState(StateConnected, fmt.Sprintf("已建立持久连接：%s（%s）", hs.PeerName, tierLabel))
	a.emit(Event{
		Time:    time.Now(),
		Kind:    EventSessionChanged,
		State:   StateConnected,
		Message: fmt.Sprintf("已连接到 %s", hs.PeerName),
		Session: &cp,
	})
	return sess
}

func (s *PairedSession) writeJSON(msgType uint8, v any) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_ = s.ch.SetWriteDeadline(time.Now().Add(sessionWriteTimeout))
	err := protocol.WriteJSON(s.ch, msgType, v)
	_ = s.ch.SetWriteDeadline(time.Time{})
	return err
}

func (s *PairedSession) extraConnDialer() transfer.DialExtraConnFunc {
	if s.dialExtraFn != nil {
		return s.dialExtraFn
	}
	return s.app.makeDialExtraConn(s.dialTarget, s.sessionSecret)
}

func (s *PairedSession) closeWithBye(reason string) {
	s.closeOnce.Do(func() {
		s.closeReason = reason
		s.writeMu.Lock()
		_ = s.ch.SetWriteDeadline(time.Now().Add(2 * time.Second))
		_ = protocol.WriteJSON(s.ch, protocol.MsgSessionBye, protocol.SessionByePayload{Reason: reason})
		_ = s.ch.SetWriteDeadline(time.Time{})
		s.writeMu.Unlock()
		s.cancel()
		_ = s.ch.Close()
		if s.tunnel != nil {
			_ = s.tunnel.Close()
		}
	})
}

func (s *PairedSession) closeInternal(reason string) {
	s.closeOnce.Do(func() {
		s.closeReason = reason
		s.cancel()
		_ = s.ch.Close()
		if s.tunnel != nil {
			_ = s.tunnel.Close()
		}
	})
}

func (s *PairedSession) run() {
	defer func() {
		s.closeInternal("连接已断开")
		// Unblock any pending transfer ready waiters.
		s.waitMu.Lock()
		for id, ch := range s.readyWaiters {
			close(ch)
			delete(s.readyWaiters, id)
		}
		s.waitMu.Unlock()

		s.app.pairedMu.Lock()
		if s.app.paired == s {
			s.app.paired = nil
		}
		s.app.pairedMu.Unlock()

		reason := s.closeReason
		if reason == "" {
			reason = "连接已断开"
		}
		s.app.Logger.Info("service", "persistent bidirectional session closed", map[string]any{
			"session_id": s.Info.SessionID,
			"peer_name":  s.Info.PeerName,
			"reason":     reason,
		})
		s.app.emit(Event{
			Time:    time.Now(),
			Kind:    EventSessionChanged,
			State:   StateIdle,
			Message: reason,
			Session: nil,
		})
		s.app.setState(StateIdle, reason)
		close(s.done)
	}()

	// Lightweight keepalive ping so routers/NATs keep the TCP flow open indefinitely
	// until the user explicitly disconnects or closes the app.
	pingDone := make(chan struct{})
	go func() {
		defer close(pingDone)
		ticker := time.NewTicker(sessionPingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-s.ctx.Done():
				return
			case <-ticker.C:
				if err := s.writeJSON(protocol.MsgSessionPing, struct{}{}); err != nil {
					if s.ctx.Err() == nil {
						s.closeInternal("与对方的网络连接已中断")
					}
					return
				}
			}
		}
	}()

	// Main control read loop (no idle read deadline — stays connected until explicit Bye / EOF).
	for {
		_ = s.ch.SetReadDeadline(time.Time{})
		frame, err := protocol.ReadFrame(s.ch)
		if err != nil {
			if s.ctx.Err() == nil {
				if errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) {
					s.closeInternal("对方已断开连接")
				} else {
					s.closeInternal("连接已中断：" + err.Error())
				}
			}
			break
		}

		switch frame.Type {
		case protocol.MsgSessionPing:
			_ = s.writeJSON(protocol.MsgSessionPong, struct{}{})

		case protocol.MsgSessionPong:
			// Keepalive acknowledged.

		case protocol.MsgSessionBye:
			var bye protocol.SessionByePayload
			_ = json.Unmarshal(frame.Payload, &bye)
			reason := "对方已断开连接"
			if strings.TrimSpace(bye.Reason) != "" && bye.Reason != "user_disconnected" {
				reason = "对方已断开连接：" + bye.Reason
			}
			s.closeInternal(reason)
			goto exitLoop

		case protocol.MsgSessionStartTransfer:
			var req protocol.SessionStartTransferPayload
			if err := json.Unmarshal(frame.Payload, &req); err != nil || strings.TrimSpace(req.SessionTransferID) == "" {
				continue
			}
			s.handleIncomingStartTransfer(req)

		case protocol.MsgSessionTransferReady:
			var resp protocol.SessionTransferReadyPayload
			if err := json.Unmarshal(frame.Payload, &resp); err != nil {
				continue
			}
			s.waitMu.Lock()
			if ch, ok := s.readyWaiters[resp.SessionTransferID]; ok {
				select {
				case ch <- resp:
				default:
				}
				delete(s.readyWaiters, resp.SessionTransferID)
			}
			s.waitMu.Unlock()
		}
	}

exitLoop:
	<-pingDone
}

// SendPathsInSession sends one or more local files/folders over the currently
// active persistent bidirectional session (works identically from EITHER side,
// with Connector always dialing all TCP data channels to Listener!).
func (a *App) SendPathsInSession(ctx context.Context, paths []string, scfg SendConfig) (manifest.Manifest, error) {
	sess := a.activePairedSession()
	if sess == nil {
		return manifest.Manifest{}, logx.NewError(
			logx.ErrInvalidState,
			"当前未建立持久连接",
			"请先点击「建立连接」与对方配对，或使用「快传」发送",
			nil,
		)
	}
	return sess.sendPaths(ctx, paths, scfg)
}

func (s *PairedSession) sendPaths(ctx context.Context, paths []string, scfg SendConfig) (manifest.Manifest, error) {
	if s.ctx.Err() != nil {
		return manifest.Manifest{}, logx.NewError(logx.ErrInvalidState, "持久连接已断开", "请重新建立连接后再发送", nil)
	}

	stidBytes, err := crypto.RandomBytes(16)
	if err != nil {
		return manifest.Manifest{}, err
	}
	stid := hex.EncodeToString(stidBytes)

	conc := scfg.Concurrency
	if conc <= 0 {
		conc = s.concurrency
	}
	if conc <= 0 {
		conc = s.app.Config.Concurrency
	}

	txCtx, cancelTx := context.WithCancel(ctx)
	defer cancelTx()
	stopSessWatch := context.AfterFunc(s.ctx, cancelTx)
	defer stopSessWatch()

	if s.role == handshake.RoleConnector {
		// Connector -> Listener: request Listener to expect primary sub-conn `stid`,
		// wait for Ready, then dial primary + N-1 parallel data conns outbound.
		readyCh := make(chan protocol.SessionTransferReadyPayload, 1)
		s.waitMu.Lock()
		s.readyWaiters[stid] = readyCh
		s.waitMu.Unlock()
		defer func() {
			s.waitMu.Lock()
			delete(s.readyWaiters, stid)
			s.waitMu.Unlock()
		}()

		if err := s.writeJSON(protocol.MsgSessionStartTransfer, protocol.SessionStartTransferPayload{
			SessionTransferID: stid,
			SenderRole:        string(handshake.RoleConnector),
		}); err != nil {
			return manifest.Manifest{}, logx.NewError(logx.ErrConnectFailed, "发送传输请求失败", "持久连接可能已中断", err)
		}

		waitTimer := time.NewTimer(sessionSubTimeout)
		defer waitTimer.Stop()
		select {
		case <-txCtx.Done():
			return manifest.Manifest{}, logx.NewError(logx.ErrTransferCancelled, "传输已取消", "", txCtx.Err())
		case <-waitTimer.C:
			return manifest.Manifest{}, logx.NewError(logx.ErrHandshakeTimeout, "等待对方响应传输超时", "请检查网络连接后重试", nil)
		case ready, ok := <-readyCh:
			if !ok {
				return manifest.Manifest{}, logx.NewError(logx.ErrConnectFailed, "持久连接已断开", "请重新建立连接", nil)
			}
			if !ready.Accepted {
				msg := ready.Message
				if msg == "" {
					msg = "对方当前无法接收文件"
				}
				return manifest.Manifest{}, logx.NewError(logx.ErrTransferCancelled, msg, "", nil)
			}
		}

		dialFn := s.extraConnDialer()
		primarySub, err := dialFn(txCtx, stid, 0)
		if err != nil {
			return manifest.Manifest{}, logx.NewError(logx.ErrConnectFailed, "建立数据通道失败", "请检查网络连接后重试", err)
		}
		defer primarySub.Close()

		start := time.Now()
		s.app.setState(StateTransferring, fmt.Sprintf("开始向 %s 发送 %d 个路径", s.Info.PeerName, len(paths)))
		m, err := transfer.SendPaths(txCtx, primarySub, paths, transfer.SendOptions{
			Concurrency:   conc,
			RateLimitBPS:  scfg.RateLimitBPS,
			Controller:    scfg.Controller,
			DialExtraConn: dialFn,
			Logger:        s.app.Logger,
			OnProgress: func(p transfer.Progress) {
				cp := p
				s.app.emit(Event{Time: time.Now(), Kind: EventProgress, State: StateTransferring, Progress: &cp})
			},
		})
		firstPath := ""
		if len(paths) > 0 {
			firstPath = paths[0]
		}
		s.app.recordSendHistory(s.Info.PeerDeviceID, s.Info.PeerName, s.Info.PeerFingerprint, m, firstPath, time.Since(start), err)
		s.restoreConnectedStateAfterTransfer("发送完成", err)
		return m, err
	}

	// Listener -> Connector (REVERSE DIRECTION: bypasses Connector's home router firewall!):
	// Listener registers `stid` to accept primary sub-conn dialed by Connector, then asks
	// Connector to dial in. Extra parallel data connections are ALSO dialed by Connector!
	primaryWaitCh := make(chan net.Conn, 1)
	s.app.registerSession(stid, s.sessionSecret, primaryWaitCh)
	defer s.app.unregisterSession(stid)

	if err := s.writeJSON(protocol.MsgSessionStartTransfer, protocol.SessionStartTransferPayload{
		SessionTransferID: stid,
		SenderRole:        string(handshake.RoleListener),
	}); err != nil {
		return manifest.Manifest{}, logx.NewError(logx.ErrConnectFailed, "通知对方拉取文件失败", "持久连接可能已中断", err)
	}

	var primarySub net.Conn
	waitTimer := time.NewTimer(sessionSubTimeout)
	defer waitTimer.Stop()
	select {
	case <-txCtx.Done():
		return manifest.Manifest{}, logx.NewError(logx.ErrTransferCancelled, "传输已取消", "", txCtx.Err())
	case <-waitTimer.C:
		return manifest.Manifest{}, logx.NewError(logx.ErrConnectFailed, "等待对方建立数据通道超时", "请确认对方网络通畅后重试", nil)
	case c, ok := <-primaryWaitCh:
		if !ok || c == nil {
			return manifest.Manifest{}, logx.NewError(logx.ErrConnectFailed, "数据通道已关闭", "", nil)
		}
		primarySub = c
	}
	defer primarySub.Close()

	extraCh := make(chan net.Conn, 8)
	var registeredManifestTID string
	defer func() {
		if registeredManifestTID != "" {
			s.app.unregisterSession(registeredManifestTID)
		}
	}()

	start := time.Now()
	s.app.setState(StateTransferring, fmt.Sprintf("开始向 %s 发送 %d 个路径", s.Info.PeerName, len(paths)))
	m, err := transfer.SendPaths(txCtx, primarySub, paths, transfer.SendOptions{
		Concurrency:  conc,
		RateLimitBPS: scfg.RateLimitBPS,
		Controller:   scfg.Controller,
		ExtraConns:   extraCh,
		OnManifestBuilt: func(tid string) {
			registeredManifestTID = tid
			s.app.registerSession(tid, s.sessionSecret, extraCh)
		},
		Logger: s.app.Logger,
		OnProgress: func(p transfer.Progress) {
			cp := p
			s.app.emit(Event{Time: time.Now(), Kind: EventProgress, State: StateTransferring, Progress: &cp})
		},
	})
	firstPath := ""
	if len(paths) > 0 {
		firstPath = paths[0]
	}
	s.app.recordSendHistory(s.Info.PeerDeviceID, s.Info.PeerName, s.Info.PeerFingerprint, m, firstPath, time.Since(start), err)
	s.restoreConnectedStateAfterTransfer("发送完成", err)
	return m, err
}

func (s *PairedSession) handleIncomingStartTransfer(req protocol.SessionStartTransferPayload) {
	if s.role == handshake.RoleListener && req.SenderRole == string(handshake.RoleConnector) {
		// Listener receiving from Connector: register stid, send Ready, receive in goroutine.
		primaryWaitCh := make(chan net.Conn, 1)
		s.app.registerSession(req.SessionTransferID, s.sessionSecret, primaryWaitCh)

		if err := s.writeJSON(protocol.MsgSessionTransferReady, protocol.SessionTransferReadyPayload{
			SessionTransferID: req.SessionTransferID,
			Accepted:          true,
		}); err != nil {
			s.app.unregisterSession(req.SessionTransferID)
			return
		}

		go func() {
			defer s.app.unregisterSession(req.SessionTransferID)
			waitTimer := time.NewTimer(sessionSubTimeout)
			defer waitTimer.Stop()
			var primarySub net.Conn
			select {
			case <-s.ctx.Done():
				return
			case <-waitTimer.C:
				s.app.Logger.Warn("service", logx.ErrConnectFailed, "timed out waiting for connector primary data channel", map[string]any{
					"session_transfer_id": req.SessionTransferID,
				})
				return
			case c, ok := <-primaryWaitCh:
				if !ok || c == nil {
					return
				}
				primarySub = c
			}
			defer primarySub.Close()

			extraCh := make(chan net.Conn, 8)
			var registeredTID string
			defer func() {
				if registeredTID != "" {
					s.app.unregisterSession(registeredTID)
				}
			}()

			var ctrl *transfer.Controller
			if s.newController != nil {
				ctrl = s.newController()
			}

			s.app.setState(StateTransferring, fmt.Sprintf("准备接收来自 %s 的文件", s.Info.PeerName))
			res, err := transfer.Receive(s.ctx, primarySub, transfer.ReceiveOptions{
				SaveDir:           s.saveDir,
				SourceFingerprint: s.Info.PeerFingerprint,
				ConflictPolicy:    s.app.Config.ConflictPolicy,
				Concurrency:       s.concurrency,
				Controller:        ctrl,
				RateLimitBPS:      s.rateLimitBPS,
				ExtraConns:        extraCh,
				Logger:            s.app.Logger,
				OnManifestAccepted: func(tid string, _ int) {
					registeredTID = tid
					s.app.registerSession(tid, s.sessionSecret, extraCh)
				},
				AcceptManifest: func(mctx context.Context, m manifest.Manifest) (bool, error) {
					if s.acceptMan == nil {
						return false, nil
					}
					return s.acceptMan(mctx, s.Info.PeerName, m)
				},
				OnProgress: func(p transfer.Progress) {
					cp := p
					s.app.emit(Event{Time: time.Now(), Kind: EventProgress, State: StateTransferring, Progress: &cp})
				},
			})
			s.finalizeSessionReceive(res, err)
		}()
		return
	}

	if s.role == handshake.RoleConnector && req.SenderRole == string(handshake.RoleListener) {
		// Connector receiving from Listener (REVERSE DIRECTION!):
		// Connector dials primary data channel + extra parallel channels outbound to Listener!
		go func() {
			dialFn := s.extraConnDialer()
			dialCtx, cancelPrimary := context.WithTimeout(s.ctx, sessionSubTimeout)
			primarySub, err := dialFn(dialCtx, req.SessionTransferID, 0)
			cancelPrimary()
			if err != nil {
				s.app.Logger.Error("service", err, "connector failed to dial reverse primary data channel", map[string]any{
					"session_transfer_id": req.SessionTransferID,
				})
				s.app.emit(Event{Time: time.Now(), Kind: EventError, State: StateConnected, Err: err, Message: "建立反向接收数据通道失败：" + err.Error()})
				return
			}
			defer primarySub.Close()

			localExtraCh := make(chan net.Conn, 8)
			extraCtx, cancelExtras := context.WithCancel(s.ctx)
			var extraWg sync.WaitGroup

			var ctrl *transfer.Controller
			if s.newController != nil {
				ctrl = s.newController()
			}

			s.app.setState(StateTransferring, fmt.Sprintf("准备接收来自 %s 的文件", s.Info.PeerName))
			res, err := transfer.Receive(s.ctx, primarySub, transfer.ReceiveOptions{
				SaveDir:           s.saveDir,
				SourceFingerprint: s.Info.PeerFingerprint,
				ConflictPolicy:    s.app.Config.ConflictPolicy,
				Concurrency:       s.concurrency,
				Controller:        ctrl,
				RateLimitBPS:      s.rateLimitBPS,
				ExtraConns:        localExtraCh,
				Logger:            s.app.Logger,
				OnManifestAccepted: func(tid string, conc int) {
					for i := 1; i < conc; i++ {
						connIdx := i
						extraWg.Add(1)
						go func() {
							defer extraWg.Done()
							dctx, ccancel := context.WithTimeout(extraCtx, 5*time.Second)
							extra, derr := dialFn(dctx, tid, connIdx)
							ccancel()
							if derr != nil {
								return
							}
							select {
							case localExtraCh <- extra:
							case <-extraCtx.Done():
								_ = extra.Close()
							}
						}()
					}
				},
				AcceptManifest: func(mctx context.Context, m manifest.Manifest) (bool, error) {
					if s.acceptMan == nil {
						return false, nil
					}
					return s.acceptMan(mctx, s.Info.PeerName, m)
				},
				OnProgress: func(p transfer.Progress) {
					cp := p
					s.app.emit(Event{Time: time.Now(), Kind: EventProgress, State: StateTransferring, Progress: &cp})
				},
			})

			cancelExtras()
			extraWg.Wait()
			for {
				select {
				case c := <-localExtraCh:
					if c != nil {
						_ = c.Close()
					}
				default:
					goto drained
				}
			}
		drained:
			s.finalizeSessionReceive(res, err)
		}()
	}
}

func (s *PairedSession) finalizeSessionReceive(res *transfer.ReceiveResult, err error) {
	if err != nil {
		s.app.recordReceiveHistory(s.Info.PeerDeviceID, s.Info.PeerName, s.Info.PeerFingerprint, nil, "", err)
		s.app.emit(Event{Time: time.Now(), Kind: EventError, State: StateConnected, Err: err, Message: err.Error()})
		s.restoreConnectedStateAfterTransfer("接收失败", err)
		return
	}

	var firstContentURI string
	if s.app.OnFileReceived != nil && res != nil {
		for i := range res.Files {
			f := &res.Files[i]
			dispPath, uri, expErr := s.app.OnFileReceived(f.SavedPath, f.RelPath)
			if expErr != nil {
				s.app.Logger.Error("service", expErr, "post-receive platform export failed; keeping local copy", map[string]any{
					"rel_path": f.RelPath,
				})
				continue
			}
			if dispPath != "" {
				f.SavedPath = dispPath
				if i == 0 {
					res.SavedPath = dispPath
				}
			}
			if uri != "" && firstContentURI == "" {
				firstContentURI = uri
			}
		}
	}

	rec := s.app.recordReceiveHistory(s.Info.PeerDeviceID, s.Info.PeerName, s.Info.PeerFingerprint, res, firstContentURI, nil)
	if s.app.OnReceiveCompleted != nil && res != nil {
		s.app.OnReceiveCompleted(rec, res.Files)
	}
	s.restoreConnectedStateAfterTransfer(fmt.Sprintf("接收完成: %s", res.SavedPath), nil)
}

func (s *PairedSession) restoreConnectedStateAfterTransfer(summary string, err error) {
	if s.ctx.Err() != nil {
		return
	}
	if err == nil {
		s.app.setState(StateCompleted, summary)
	}
	s.app.setState(StateConnected, fmt.Sprintf("已建立持久连接：%s（%s）", s.Info.PeerName, s.Info.ConnectionTier))
}
