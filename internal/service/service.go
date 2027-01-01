package service

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net"
	"runtime"
	"sync"
	"time"

	"synack/internal/crypto"
	"synack/internal/discovery"
	"synack/internal/group"
	"synack/internal/handshake"
	"synack/internal/logx"
	"synack/internal/manifest"
	"synack/internal/platform"
	"synack/internal/protocol"
	"synack/internal/store"
	"synack/internal/transfer"
	"synack/internal/version"
)

// State represents the formal session state machine from Section 7.6 of 企划.md.
type State string

const (
	StateIdle           State = "idle"
	StateDiscoverable   State = "discoverable"
	StateConnected      State = "connected"
	StateHandshaking    State = "handshaking"
	StateAwaitingVerify State = "awaiting_verify"
	StateTransferring   State = "transferring"
	StateCompleted      State = "completed"
	StateFailed         State = "failed"
	StateCancelled      State = "cancelled"
)

// EventKind categorizes events emitted on the unified service event stream (Design Principle #3).
type EventKind string

const (
	EventStateChanged   EventKind = "state_changed"
	EventProgress       EventKind = "progress"
	EventPeerList       EventKind = "peer_list"
	EventNotice         EventKind = "notice"
	EventError          EventKind = "error"
	EventSessionChanged EventKind = "session_changed"
	EventGroupChanged   EventKind = "group_changed"
)

// Event is emitted to all UI/CLI subscribers whenever state or progress changes.
type Event struct {
	Time     time.Time
	Kind     EventKind
	State    State
	Message  string
	Progress *transfer.Progress
	Peers    []discovery.Peer
	Session  *PairedSessionInfo
	Group    *group.GroupSnapshot
	Err      error
}

type attachedSession struct {
	secret  []byte
	extraCh chan net.Conn
	closed  bool
	mu      sync.Mutex
}

// App is the Service Layer coordinator (Section 9).
// UI / CLI layers interact exclusively with App and never touch network/crypto internals directly.
type App struct {
	Paths        platform.DataPaths
	ConfigStore  *store.ConfigStore
	Config       store.Config
	Identity     *crypto.Identity
	TrustStore   *store.TrustStore
	HistoryStore *store.HistoryStore
	GroupStore   *group.Store
	RateLimiter  *handshake.RateLimiter
	Logger       *logx.Logger

	// OnFileReceived is an optional platform/UI hook invoked after a received file
	// passes whole-file BLAKE3 verification (e.g., exporting from Android app-private
	// storage into the public system Download/SynAck folder via MediaStore).
	OnFileReceived func(localPath, relPath string) (displayPath, contentURI string, err error)

	// OnReceiveCompleted is an optional hook invoked right after a completed receive
	// is recorded in HistoryStore (used by the FFI bridge to notify Flutter Android
	// to export received files to MediaStore Download/SynAck and update history).
	OnReceiveCompleted func(rec store.HistoryRecord, files []transfer.ReceivedFile)

	mu          sync.RWMutex
	state       State
	subscribers map[int]chan Event
	nextSubID   int

	sessMu   sync.RWMutex
	sessions map[string]*attachedSession

	pairedMu sync.RWMutex
	paired   *PairedSession

	rxHookMu      sync.Mutex
	rxHookCtx     context.Context
	rxInjectCh    chan net.Conn
	rendezvousMu  sync.Mutex
	rendezvousEnd func()

	groupMu       sync.RWMutex
	groups        map[string]*group.Runtime
	groupAcceptFn func(ctx context.Context, groupID, peerID, peerName string, m manifest.Manifest) (bool, error)
}

// NewApp initializes storage, structured logging, DPAPI/file identity key, config, and trust store.
// Produces ZERO network traffic on startup (Hard Constraint #7 & #9).
func NewApp(dataDirOverride string) (*App, error) {
	paths, err := platform.ResolveDataPaths(dataDirOverride)
	if err != nil {
		return nil, err
	}

	cfgStore := store.NewConfigStore(paths.ConfigDir)
	cfg, err := cfgStore.Load()
	if err != nil {
		return nil, err
	}

	logger, err := logx.New(logx.Config{
		Dir:               paths.LogDir,
		SanitizeSensitive: cfg.SanitizeLogs,
	})
	if err != nil {
		return nil, err
	}

	ks := platform.NewDefaultKeyStore(paths.ConfigDir)
	identity, created, err := crypto.LoadOrCreateIdentity(ks)
	if err != nil {
		_ = logger.Close()
		return nil, err
	}

	trustStore, err := store.OpenTrustStore(paths.ConfigDir)
	if err != nil {
		_ = logger.Close()
		return nil, err
	}

	historyStore, err := store.OpenHistoryStore(paths.ConfigDir)
	if err != nil {
		_ = logger.Close()
		return nil, err
	}

	groupStore, err := group.OpenStore(paths.ConfigDir)
	if err != nil {
		_ = logger.Close()
		return nil, err
	}

	logger.Info("service", "SynAck initialized", map[string]any{
		"app_version":      version.AppVersion,
		"protocol_version": version.ProtocolVersion,
		"os":               runtime.GOOS,
		"arch":             runtime.GOARCH,
		"portable":         paths.Portable,
		"identity_created": created,
		"device_id":        identity.DeviceID(),
		"pubkey_fp":        identity.Fingerprint(),
		"discoverable_def": cfg.Discoverable,
		"concurrency":      cfg.Concurrency,
	})

	return &App{
		Paths:        paths,
		ConfigStore:  cfgStore,
		Config:       cfg,
		Identity:     identity,
		TrustStore:   trustStore,
		HistoryStore: historyStore,
		GroupStore:   groupStore,
		RateLimiter:  handshake.NewRateLimiter(),
		Logger:       logger,
		state:        StateIdle,
		subscribers:  make(map[int]chan Event),
		sessions:     make(map[string]*attachedSession),
		groups:       make(map[string]*group.Runtime),
	}, nil
}

// Close flushes logs and releases resources cleanly.
func (a *App) Close() error {
	a.closeAllGroups()
	a.DisconnectSession("程序已关闭")
	a.mu.Lock()
	for id, ch := range a.subscribers {
		close(ch)
		delete(a.subscribers, id)
	}
	a.mu.Unlock()
	if a.Logger != nil {
		return a.Logger.Close()
	}
	return nil
}

// SetOnFileReceived registers an optional post-receive platform export hook.
func (a *App) SetOnFileReceived(fn func(localPath, relPath string) (string, string, error)) {
	a.OnFileReceived = fn
}

// State returns the current state machine state.
func (a *App) State() State {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.state
}

// Subscribe registers a listener for unified service events and returns a channel + unsubscribe func.
func (a *App) Subscribe() (<-chan Event, func()) {
	ch := make(chan Event, 64)
	a.mu.Lock()
	id := a.nextSubID
	a.nextSubID++
	a.subscribers[id] = ch
	a.mu.Unlock()

	return ch, func() {
		a.mu.Lock()
		if c, ok := a.subscribers[id]; ok {
			close(c)
			delete(a.subscribers, id)
		}
		a.mu.Unlock()
	}
}

func (a *App) setState(next State, reason string) {
	a.mu.Lock()
	prev := a.state
	a.state = next
	a.mu.Unlock()

	a.Logger.StateChange("service", string(prev), string(next), reason, nil)
	a.emit(Event{
		Time:    time.Now(),
		Kind:    EventStateChanged,
		State:   next,
		Message: reason,
	})
}

func (a *App) emit(ev Event) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, ch := range a.subscribers {
		select {
		case ch <- ev:
		default:
		}
	}
}

// ReceiveConfig configures a LAN listening/receiving session.
type ReceiveConfig struct {
	ListenPort       int // 0 => dynamically select in 49152-65535 (Section 18)
	DiscoveryPort    int // 0 => discovery.DefaultPort
	Discoverable     bool
	SaveDir          string
	Concurrency      int // 0 => use Config.Concurrency (default 4)
	RateLimitBPS     int64
	Controller       *transfer.Controller
	NewController    func() *transfer.Controller // Optional per-transfer controller factory (prevents one cancel from poisoning subsequent receives)
	Verify           handshake.VerifyFunc
	AcceptManifest   func(ctx context.Context, peerName string, m manifest.Manifest) (bool, error)
	OnListening      func(addr string, tcpPort int)
	StopAfterOneFile bool
	// ForceRemoteVerify forces IsLAN=false for every incoming connection, so
	// manual 12-digit verification is ALWAYS required even on loopback/LAN and
	// even for peers already in the TrustStore (Section 6: "异地每次都必须认证").
	ForceRemoteVerify bool
}

// ListenAndReceive starts a TCP listener (and optional LAN UDP broadcaster when Discoverable=true),
// multiplexing primary handshakes and authenticated parallel data connections on the same port.
func (a *App) ListenAndReceive(ctx context.Context, rcfg ReceiveConfig) (*transfer.ReceiveResult, error) {
	saveDir := rcfg.SaveDir
	if saveDir == "" {
		saveDir = a.Config.SaveDir
	}
	conc := rcfg.Concurrency
	if conc <= 0 {
		conc = a.Config.Concurrency
	}

	listenPort := rcfg.ListenPort
	if listenPort <= 0 && a.Config.ListenPort > 0 {
		listenPort = a.Config.ListenPort
	}

	ln, tcpPort, err := listenDynamicPort(listenPort)
	if err != nil {
		return nil, err
	}

	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()

	injectedCh := make(chan net.Conn, 16)
	a.setReceiveHook(runCtx, injectedCh)
	defer a.clearReceiveHook()

	go func() {
		<-runCtx.Done()
		_ = ln.Close()
	}()

	var bc *discovery.Broadcaster
	if rcfg.Discoverable {
		bc = discovery.NewBroadcaster(
			a.Identity.DeviceID(),
			a.Config.DeviceName,
			a.Identity.Fingerprint(),
			tcpPort,
			rcfg.DiscoveryPort,
			a.Logger,
		)
		if err := bc.Start(runCtx); err != nil {
			a.Logger.Error("service", err, "LAN broadcaster failed to start; TCP listener remains active", nil)
		} else {
			defer bc.Stop()
		}
		a.setState(StateDiscoverable, fmt.Sprintf("监听端口 %d（可被发现已开启）", tcpPort))
	} else {
		a.setState(StateDiscoverable, fmt.Sprintf("监听端口 %d（仅直连，未开启局域网广播）", tcpPort))
	}

	if rcfg.OnListening != nil {
		rcfg.OnListening(ln.Addr().String(), tcpPort)
	}

	type primaryOutcome struct {
		res *transfer.ReceiveResult
		err error
	}
	primaryDone := make(chan primaryOutcome, 4)
	var wg sync.WaitGroup

	// Accept loop runs in background so extra MsgAttachData connections can arrive
	// while a primary transfer is actively running!
	acceptErrCh := make(chan error, 1)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				if runCtx.Err() != nil {
					acceptErrCh <- nil
					return
				}
				acceptErrCh <- logx.NewError(logx.ErrListenFailed, "接收连接失败", "请检查网络状态", err)
				return
			}
			wg.Add(1)
			go func(raw net.Conn) {
				defer wg.Done()
				res, isPrimary, err := a.dispatchIncomingConn(runCtx, raw, saveDir, conc, rcfg)
				if isPrimary {
					primaryDone <- primaryOutcome{res: res, err: err}
				}
			}(conn)
		}
	}()

	// Also dispatch incoming streams from UDP/QUIC hole-punched tunnels seamlessly.
	go func() {
		for {
			select {
			case <-runCtx.Done():
				return
			case raw := <-injectedCh:
				if raw == nil {
					continue
				}
				wg.Add(1)
				go func(c net.Conn) {
					defer wg.Done()
					res, isPrimary, err := a.dispatchIncomingConn(runCtx, c, saveDir, conc, rcfg)
					if isPrimary {
						primaryDone <- primaryOutcome{res: res, err: err}
					}
				}(raw)
			}
		}
	}()

	var lastResult *transfer.ReceiveResult
	for {
		select {
		case out := <-primaryDone:
			if out.err != nil {
				a.emit(Event{Time: time.Now(), Kind: EventError, State: StateFailed, Err: out.err, Message: out.err.Error()})
				if rcfg.StopAfterOneFile {
					cancelRun()
					wg.Wait()
					a.setState(StateIdle, "单次接收结束")
					return nil, out.err
				}
				a.setState(StateDiscoverable, "等待下一次连接")
				continue
			}
			lastResult = out.res
			if rcfg.StopAfterOneFile {
				cancelRun()
				wg.Wait()
				a.setState(StateIdle, "接收完成")
				return lastResult, nil
			}
			a.setState(StateDiscoverable, "等待下一次连接")

		case err := <-acceptErrCh:
			cancelRun()
			wg.Wait()
			a.setState(StateIdle, "监听已停止")
			return lastResult, err

		case <-ctx.Done():
			cancelRun()
			wg.Wait()
			a.setState(StateIdle, "监听已停止")
			return lastResult, nil
		}
	}
}

func (a *App) dispatchIncomingConn(
	ctx context.Context,
	raw net.Conn,
	saveDir string,
	concurrency int,
	rcfg ReceiveConfig,
) (*transfer.ReceiveResult, bool, error) {
	// Step 1: Establish TLS 1.3 and inspect first frame (MsgHello vs MsgAttachData).
	ch, err := crypto.WrapTLSServer(raw, handshake.DefaultHandshakeTimeout)
	if err != nil {
		a.Logger.Warn("service", logx.ErrTLSHandshakeFailed, "incoming connection failed TLS 1.3 server handshake", map[string]any{
			"remote_addr": fmt.Sprint(raw.RemoteAddr()),
			"error":       err.Error(),
		})
		_ = raw.Close()
		return nil, false, err
	}

	_ = ch.SetDeadline(time.Now().Add(handshake.DefaultHandshakeTimeout))
	firstFrame, err := protocol.ReadFrame(ch)
	_ = ch.SetDeadline(time.Time{})
	if err != nil {
		a.Logger.Warn("service", logx.ErrFrameInvalid, "incoming connection closed before initial frame", map[string]any{
			"remote_addr": fmt.Sprint(ch.RemoteAddr()),
			"error":       err.Error(),
		})
		_ = ch.Close()
		return nil, false, err
	}

	// Branch A: Authenticated parallel data sub-connection!
	if firstFrame.Type == protocol.MsgAttachData {
		a.handleAttachData(ch, firstFrame.Payload)
		return nil, false, nil
	}

	// Branch B: Primary handshake connection.
	if firstFrame.Type != protocol.MsgHello {
		_ = ch.Close()
		return nil, false, nil
	}
	defer ch.Close()

	remoteIP := extractIP(ch.RemoteAddr())
	isLAN := platform.IsLANIP(remoteIP) && !rcfg.ForceRemoteVerify

	a.setState(StateConnected, fmt.Sprintf("收到来自 %s 的连接", ch.RemoteAddr()))
	a.setState(StateHandshaking, "正在进行 TLS 1.3 与身份握手")

	wrappedVerify := func(vctx context.Context, req handshake.VerifyRequest) (bool, error) {
		a.setState(StateAwaitingVerify, fmt.Sprintf("等待核对验证码: %s", req.VerificationCode))
		return rcfg.Verify(vctx, req)
	}

	hs, err := handshake.AsListenerWithEstablishedTLS(ctx, ch, firstFrame.Payload, handshake.Options{
		Identity:     a.Identity,
		DeviceName:   a.Config.DeviceName,
		Capabilities: sessionCapabilities,
		IsLAN:        isLAN,
		TrustStore:   a.TrustStore,
		RateLimiter:  a.RateLimiter,
		Verify:       wrappedVerify,
		Logger:       a.Logger,
	})
	if err != nil {
		a.setState(StateFailed, err.Error())
		return nil, true, err
	}

	// If Connector explicitly requested a persistent bidirectional session (v0.3.0+),
	// keep hs.Channel as the dedicated encrypted control channel until manual disconnect!
	if hs.PeerCapabilities&protocol.CapBidirectionalSession != 0 {
		a.runListenerSession(ctx, hs, isLAN, saveDir, concurrency, rcfg)
		return nil, false, nil
	}

	a.setState(StateTransferring, fmt.Sprintf("握手通过，准备接收来自 %s 的文件", hs.PeerName))

	extraCh := make(chan net.Conn, 8)
	var registeredTID string
	defer func() {
		if registeredTID != "" {
			a.unregisterSession(registeredTID)
		}
	}()

	ctrl := rcfg.Controller
	if rcfg.NewController != nil {
		ctrl = rcfg.NewController()
	}

	res, err := transfer.Receive(ctx, hs.Channel, transfer.ReceiveOptions{
		SaveDir:           saveDir,
		SourceFingerprint: hs.PeerFingerprint,
		ConflictPolicy:    a.Config.ConflictPolicy,
		Concurrency:       concurrency,
		Controller:        ctrl,
		RateLimitBPS:      rcfg.RateLimitBPS,
		ExtraConns:        extraCh,
		Logger:            a.Logger,
		OnManifestAccepted: func(tid string, _ int) {
			registeredTID = tid
			a.registerSession(tid, hs.SessionSecret, extraCh)
		},
		AcceptManifest: func(mctx context.Context, m manifest.Manifest) (bool, error) {
			if rcfg.AcceptManifest == nil {
				return false, nil
			}
			return rcfg.AcceptManifest(mctx, hs.PeerName, m)
		},
		OnProgress: func(p transfer.Progress) {
			cp := p
			a.emit(Event{Time: time.Now(), Kind: EventProgress, State: StateTransferring, Progress: &cp})
		},
	})
	if err != nil {
		a.recordReceiveHistory(hs.PeerDeviceID, hs.PeerName, hs.PeerFingerprint, nil, "", err)
		a.setState(StateFailed, err.Error())
		return nil, true, err
	}

	var firstContentURI string
	if a.OnFileReceived != nil && res != nil {
		for i := range res.Files {
			f := &res.Files[i]
			dispPath, uri, expErr := a.OnFileReceived(f.SavedPath, f.RelPath)
			if expErr != nil {
				a.Logger.Error("service", expErr, "post-receive platform export failed; keeping local copy", map[string]any{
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

	rec := a.recordReceiveHistory(hs.PeerDeviceID, hs.PeerName, hs.PeerFingerprint, res, firstContentURI, nil)
	if a.OnReceiveCompleted != nil && res != nil {
		a.OnReceiveCompleted(rec, res.Files)
	}
	a.setState(StateCompleted, fmt.Sprintf("接收完成: %s", res.SavedPath))
	return res, true, nil
}

func (a *App) handleAttachData(ch *crypto.Channel, payload []byte) {
	var req protocol.AttachDataPayload
	if err := json.Unmarshal(payload, &req); err != nil {
		_ = protocol.WriteJSON(ch, protocol.MsgAttachAck, protocol.AttachAckPayload{Accepted: false, Message: "invalid payload"})
		_ = ch.Close()
		return
	}
	subEKM, err := ch.ExportBindingMaterial()
	if err != nil {
		_ = ch.Close()
		return
	}

	a.sessMu.RLock()
	sess, ok := a.sessions[req.TransferID]
	a.sessMu.RUnlock()
	if !ok {
		_ = protocol.WriteJSON(ch, protocol.MsgAttachAck, protocol.AttachAckPayload{Accepted: false, Message: "unknown transfer"})
		_ = ch.Close()
		return
	}

	expectedMAC := protocol.ComputeAttachMAC(sess.secret, req.TransferID, req.ConnIndex, subEKM)
	if subtle.ConstantTimeCompare([]byte(req.AuthMACHex), []byte(expectedMAC)) != 1 {
		a.Logger.Warn("service", logx.ErrSignatureInvalid, "rejected unauthenticated extra data connection", map[string]any{
			"transfer_id": req.TransferID,
			"conn_index":  req.ConnIndex,
		})
		_ = protocol.WriteJSON(ch, protocol.MsgAttachAck, protocol.AttachAckPayload{Accepted: false, Message: "auth failed"})
		_ = ch.Close()
		return
	}

	if err := protocol.WriteJSON(ch, protocol.MsgAttachAck, protocol.AttachAckPayload{Accepted: true}); err != nil {
		_ = ch.Close()
		return
	}

	sess.mu.Lock()
	if sess.closed {
		sess.mu.Unlock()
		_ = ch.Close()
		return
	}
	select {
	case sess.extraCh <- ch:
		sess.mu.Unlock()
	default:
		sess.mu.Unlock()
		_ = ch.Close()
	}
}

func (a *App) registerSession(tid string, secret []byte, extraCh chan net.Conn) {
	a.sessMu.Lock()
	a.sessions[tid] = &attachedSession{secret: secret, extraCh: extraCh}
	a.sessMu.Unlock()
}

func (a *App) unregisterSession(tid string) {
	a.sessMu.Lock()
	sess, ok := a.sessions[tid]
	delete(a.sessions, tid)
	a.sessMu.Unlock()

	if ok {
		sess.mu.Lock()
		sess.closed = true
		close(sess.extraCh)
		sess.mu.Unlock()
		for c := range sess.extraCh {
			_ = c.Close()
		}
	}
}

// SendConfig customizes sending options (concurrency, rate limit, controller).
type SendConfig struct {
	Concurrency  int // 0 => Config.Concurrency (default 4)
	RateLimitBPS int64
	Controller   *transfer.Controller
}

// SendFile connects to targetAddr, completes the 5-step verified handshake, and sends filePath.
func (a *App) SendFile(ctx context.Context, targetAddr, filePath string, verifyFn handshake.VerifyFunc) (manifest.Manifest, error) {
	return a.SendPaths(ctx, targetAddr, []string{filePath}, SendConfig{}, verifyFn)
}

// SendPaths sends one or more local files and/or directories (full directory trees) with parallel connections.
func (a *App) SendPaths(ctx context.Context, targetAddr string, paths []string, scfg SendConfig, verifyFn handshake.VerifyFunc) (manifest.Manifest, error) {
	hs, err := a.dialAndHandshake(ctx, targetAddr, verifyFn)
	if err != nil {
		return manifest.Manifest{}, err
	}
	defer hs.Channel.Close()

	conc := scfg.Concurrency
	if conc <= 0 {
		conc = a.Config.Concurrency
	}

	start := time.Now()
	a.setState(StateTransferring, fmt.Sprintf("开始向 %s 发送 %d 个路径", hs.PeerName, len(paths)))
	m, err := transfer.SendPaths(ctx, hs.Channel, paths, transfer.SendOptions{
		Concurrency:   conc,
		RateLimitBPS:  scfg.RateLimitBPS,
		Controller:    scfg.Controller,
		DialExtraConn: a.makeDialExtraConn(targetAddr, hs.SessionSecret),
		Logger:        a.Logger,
		OnProgress: func(p transfer.Progress) {
			cp := p
			a.emit(Event{Time: time.Now(), Kind: EventProgress, State: StateTransferring, Progress: &cp})
		},
	})
	firstPath := ""
	if len(paths) > 0 {
		firstPath = paths[0]
	}
	a.recordSendHistory(hs.PeerDeviceID, hs.PeerName, hs.PeerFingerprint, m, firstPath, time.Since(start), err)
	if err != nil {
		a.setState(StateFailed, err.Error())
		a.setState(StateIdle, "返回空闲")
		return m, err
	}

	a.setState(StateCompleted, fmt.Sprintf("发送完成: 共 %d 个文件", len(m.Files)))
	a.setState(StateIdle, "返回空闲")
	return m, nil
}

// SendSource connects to targetAddr, completes the 5-step verified handshake, and sends any transfer.Source.
func (a *App) SendSource(ctx context.Context, targetAddr string, src transfer.Source, verifyFn handshake.VerifyFunc) (manifest.Manifest, error) {
	return a.SendSourceWithConfig(ctx, targetAddr, src, SendConfig{}, verifyFn)
}

// SendSourceWithConfig sends any transfer.Source with configurable concurrency, rate limit, and controller.
func (a *App) SendSourceWithConfig(ctx context.Context, targetAddr string, src transfer.Source, scfg SendConfig, verifyFn handshake.VerifyFunc) (manifest.Manifest, error) {
	hs, err := a.dialAndHandshake(ctx, targetAddr, verifyFn)
	if err != nil {
		return manifest.Manifest{}, err
	}
	defer hs.Channel.Close()

	conc := scfg.Concurrency
	if conc <= 0 {
		conc = a.Config.Concurrency
	}

	start := time.Now()
	a.setState(StateTransferring, fmt.Sprintf("开始向 %s 发送 %s", hs.PeerName, src.Name()))
	m, err := transfer.Send(ctx, hs.Channel, src, transfer.SendOptions{
		Concurrency:   conc,
		RateLimitBPS:  scfg.RateLimitBPS,
		Controller:    scfg.Controller,
		DialExtraConn: a.makeDialExtraConn(targetAddr, hs.SessionSecret),
		Logger:        a.Logger,
		OnProgress: func(p transfer.Progress) {
			cp := p
			a.emit(Event{Time: time.Now(), Kind: EventProgress, State: StateTransferring, Progress: &cp})
		},
	})
	a.recordSendHistory(hs.PeerDeviceID, hs.PeerName, hs.PeerFingerprint, m, src.Name(), time.Since(start), err)
	if err != nil {
		a.setState(StateFailed, err.Error())
		a.setState(StateIdle, "返回空闲")
		return m, err
	}

	a.setState(StateCompleted, fmt.Sprintf("发送完成: %s", src.Name()))
	a.setState(StateIdle, "返回空闲")
	return m, nil
}

func (a *App) dialAndHandshake(ctx context.Context, targetAddr string, verifyFn handshake.VerifyFunc) (*handshake.Result, error) {
	a.setState(StateConnected, fmt.Sprintf("正在连接 %s", targetAddr))

	dialer := &net.Dialer{Timeout: handshake.DefaultConnectTimeout}
	dialStart := time.Now()
	conn, err := dialer.DialContext(ctx, "tcp", targetAddr)
	dialDuration := time.Since(dialStart)
	if err != nil {
		appErr := logx.NewError(
			logx.ErrConnectFailed,
			fmt.Sprintf("无法连接到 %s", targetAddr),
			"请确认双方在同一局域网、接收端已启动且防火墙已放行该端口",
			err,
		)
		a.Logger.Error("service", appErr, "", map[string]any{"remote_addr": targetAddr})
		a.setState(StateFailed, appErr.Message)
		a.setState(StateIdle, "返回空闲")
		return nil, appErr
	}

	remoteIP := extractIP(conn.RemoteAddr())
	isLAN := platform.IsLANIP(remoteIP)

	a.setState(StateHandshaking, "正在进行 TLS 1.3 与身份握手")
	wrappedVerify := func(vctx context.Context, req handshake.VerifyRequest) (bool, error) {
		a.setState(StateAwaitingVerify, fmt.Sprintf("等待确认验证码: %s", req.VerificationCode))
		return verifyFn(vctx, req)
	}

	hs, err := handshake.AsConnector(ctx, conn, handshake.Options{
		Identity:     a.Identity,
		DeviceName:   a.Config.DeviceName,
		Capabilities: protocol.CapSingleFile | protocol.CapResume | protocol.CapDirectory,
		IsLAN:        isLAN,
		TrustStore:   a.TrustStore,
		Verify:       wrappedVerify,
		Logger:       a.Logger,
	})
	if err != nil {
		_ = conn.Close()
		if enhanced, hijacked := enhanceTUNHijackError(err, targetAddr, dialDuration); hijacked {
			err = enhanced
			a.Logger.Warn("service", logx.ErrTLSHandshakeFailed, "suspected local TUN/VPN proxy hijack on direct TLS handshake", map[string]any{
				"remote_addr":          targetAddr,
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

func (a *App) makeDialExtraConn(targetAddr string, sessionSecret []byte) transfer.DialExtraConnFunc {
	return func(ctx context.Context, transferID string, connIndex int) (net.Conn, error) {
		raw, err := (&net.Dialer{Timeout: handshake.DefaultConnectTimeout}).DialContext(ctx, "tcp", targetAddr)
		if err != nil {
			return nil, err
		}
		return a.attachExtraConn(raw, sessionSecret, transferID, connIndex)
	}
}

func (a *App) attachExtraConn(raw net.Conn, sessionSecret []byte, transferID string, connIndex int) (net.Conn, error) {
	subCh, err := crypto.WrapTLSClient(raw, handshake.DefaultHandshakeTimeout)
	if err != nil {
		_ = raw.Close()
		return nil, err
	}
	subEKM, err := subCh.ExportBindingMaterial()
	if err != nil {
		_ = subCh.Close()
		return nil, err
	}
	mac := protocol.ComputeAttachMAC(sessionSecret, transferID, connIndex, subEKM)
	_ = subCh.SetDeadline(time.Now().Add(10 * time.Second))
	if err := protocol.WriteJSON(subCh, protocol.MsgAttachData, protocol.AttachDataPayload{
		TransferID: transferID,
		ConnIndex:  connIndex,
		AuthMACHex: mac,
	}); err != nil {
		_ = subCh.Close()
		return nil, err
	}
	var ack protocol.AttachAckPayload
	if err := protocol.ReadJSON(subCh, protocol.MsgAttachAck, &ack); err != nil {
		_ = subCh.Close()
		return nil, err
	}
	_ = subCh.SetDeadline(time.Time{})
	if !ack.Accepted {
		_ = subCh.Close()
		return nil, fmt.Errorf("extra connection rejected: %s", ack.Message)
	}
	return subCh, nil
}

// ScanLAN listens for nearby discoverable SynAck devices for duration and stops cleanly.
func (a *App) ScanLAN(ctx context.Context, discoveryPort int, duration time.Duration) ([]discovery.Peer, error) {
	if duration <= 0 {
		duration = 4 * time.Second
	}
	scanner := discovery.NewScanner(a.Identity.DeviceID(), discoveryPort, a.Logger, func(peers []discovery.Peer) {
		a.emit(Event{Time: time.Now(), Kind: EventPeerList, State: a.State(), Peers: peers})
	})
	if err := scanner.Start(ctx); err != nil {
		return nil, err
	}
	defer scanner.Stop()

	select {
	case <-time.After(duration):
	case <-ctx.Done():
	}
	return scanner.Peers(), nil
}

// listenDynamicPort binds listenPort if >0, or picks an available port in 49152-65535 (Section 18).
func listenDynamicPort(listenPort int) (net.Listener, int, error) {
	if listenPort > 0 {
		ln, err := net.Listen("tcp", fmt.Sprintf(":%d", listenPort))
		if err != nil {
			return nil, 0, logx.NewError(logx.ErrPortBindFailed, fmt.Sprintf("无法监听端口 %d", listenPort), "该端口可能已被占用，请更换端口或留空自动选择", err)
		}
		return ln, ln.Addr().(*net.TCPAddr).Port, nil
	}

	for port := 49152; port <= 65535; port++ {
		ln, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
		if err == nil {
			return ln, port, nil
		}
	}
	return nil, 0, logx.NewError(logx.ErrPortBindFailed, "无法在 49152-65535 范围内找到可用监听端口", "请检查防火墙或端口占用", nil)
}

func extractIP(addr net.Addr) net.IP {
	if addr == nil {
		return nil
	}
	switch v := addr.(type) {
	case *net.TCPAddr:
		return v.IP
	default:
		host, _, err := net.SplitHostPort(addr.String())
		if err != nil {
			return nil
		}
		return net.ParseIP(host)
	}
}
