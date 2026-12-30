package service

import (
	"context"
	"fmt"
	"net"
	"runtime"
	"sync"
	"time"

	"synack/internal/crypto"
	"synack/internal/discovery"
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
	EventStateChanged EventKind = "state_changed"
	EventProgress     EventKind = "progress"
	EventPeerList     EventKind = "peer_list"
	EventNotice       EventKind = "notice"
	EventError        EventKind = "error"
)

// Event is emitted to all UI/CLI subscribers whenever state or progress changes.
type Event struct {
	Time     time.Time
	Kind     EventKind
	State    State
	Message  string
	Progress *transfer.Progress
	Peers    []discovery.Peer
	Err      error
}

// App is the Service Layer coordinator (Section 9).
// UI / CLI layers interact exclusively with App and never touch network/crypto internals directly.
type App struct {
	Paths       platform.DataPaths
	ConfigStore *store.ConfigStore
	Config      store.Config
	Identity    *crypto.Identity
	TrustStore  *store.TrustStore
	RateLimiter *handshake.RateLimiter
	Logger      *logx.Logger

	mu          sync.RWMutex
	state       State
	subscribers map[int]chan Event
	nextSubID   int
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
	})

	return &App{
		Paths:       paths,
		ConfigStore: cfgStore,
		Config:      cfg,
		Identity:    identity,
		TrustStore:  trustStore,
		RateLimiter: handshake.NewRateLimiter(),
		Logger:      logger,
		state:       StateIdle,
		subscribers: make(map[int]chan Event),
	}, nil
}

// Close flushes logs and releases resources cleanly.
func (a *App) Close() error {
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
	Verify           handshake.VerifyFunc
	AcceptManifest   func(ctx context.Context, peerName string, m manifest.Manifest) (bool, error)
	OnListening      func(addr string, tcpPort int)
	StopAfterOneFile bool
}

// ListenAndReceive starts a TCP listener (and optional LAN UDP broadcaster when Discoverable=true),
// accepts incoming handshakes, verifies identity, and receives files into SaveDir.
func (a *App) ListenAndReceive(ctx context.Context, rcfg ReceiveConfig) (*transfer.ReceiveResult, error) {
	saveDir := rcfg.SaveDir
	if saveDir == "" {
		saveDir = a.Config.SaveDir
	}

	ln, tcpPort, err := listenDynamicPort(rcfg.ListenPort)
	if err != nil {
		return nil, err
	}
	defer ln.Close()

	// Ensure listener unblocks immediately when ctx is cancelled.
	go func() {
		<-ctx.Done()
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
		if err := bc.Start(ctx); err != nil {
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

	var lastResult *transfer.ReceiveResult
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				a.setState(StateIdle, "监听已停止")
				return lastResult, nil
			}
			return lastResult, logx.NewError(logx.ErrListenFailed, "接收连接失败", "请检查网络状态", err)
		}

		res, err := a.handleIncomingConn(ctx, conn, saveDir, rcfg.Verify, rcfg.AcceptManifest)
		if err != nil {
			a.emit(Event{Time: time.Now(), Kind: EventError, State: StateFailed, Err: err, Message: err.Error()})
			a.setState(StateDiscoverable, "等待下一次连接")
			if rcfg.StopAfterOneFile {
				a.setState(StateIdle, "单次接收结束")
				return nil, err
			}
			continue
		}
		lastResult = res
		if rcfg.StopAfterOneFile {
			a.setState(StateIdle, "接收完成")
			return res, nil
		}
		a.setState(StateDiscoverable, "等待下一次连接")
	}
}

func (a *App) handleIncomingConn(
	ctx context.Context,
	conn net.Conn,
	saveDir string,
	verifyFn handshake.VerifyFunc,
	acceptManifestFn func(ctx context.Context, peerName string, m manifest.Manifest) (bool, error),
) (*transfer.ReceiveResult, error) {
	defer conn.Close()

	remoteIP := extractIP(conn.RemoteAddr())
	isLAN := platform.IsLANIP(remoteIP)

	a.setState(StateConnected, fmt.Sprintf("收到来自 %s 的连接", conn.RemoteAddr()))
	a.setState(StateHandshaking, "正在进行 TLS 1.3 与身份握手")

	wrappedVerify := func(vctx context.Context, req handshake.VerifyRequest) (bool, error) {
		a.setState(StateAwaitingVerify, fmt.Sprintf("等待核对验证码: %s", req.VerificationCode))
		return verifyFn(vctx, req)
	}

	hs, err := handshake.AsListener(ctx, conn, handshake.Options{
		Identity:     a.Identity,
		DeviceName:   a.Config.DeviceName,
		Capabilities: protocol.CapSingleFile,
		IsLAN:        isLAN,
		TrustStore:   a.TrustStore,
		RateLimiter:  a.RateLimiter,
		Verify:       wrappedVerify,
		Logger:       a.Logger,
	})
	if err != nil {
		a.setState(StateFailed, err.Error())
		return nil, err
	}
	defer hs.Channel.Close()

	a.setState(StateTransferring, fmt.Sprintf("握手通过，准备接收来自 %s 的文件", hs.PeerName))

	res, err := transfer.Receive(ctx, hs.Channel, transfer.ReceiveOptions{
		SaveDir:        saveDir,
		ConflictPolicy: a.Config.ConflictPolicy,
		Logger:         a.Logger,
		AcceptManifest: func(mctx context.Context, m manifest.Manifest) (bool, error) {
			if acceptManifestFn == nil {
				return false, nil
			}
			return acceptManifestFn(mctx, hs.PeerName, m)
		},
		OnProgress: func(p transfer.Progress) {
			cp := p
			a.emit(Event{Time: time.Now(), Kind: EventProgress, State: StateTransferring, Progress: &cp})
		},
	})
	if err != nil {
		a.setState(StateFailed, err.Error())
		return nil, err
	}

	a.setState(StateCompleted, fmt.Sprintf("文件接收完成: %s", res.SavedPath))
	return res, nil
}

// SendFile connects to targetAddr, completes the 5-step verified handshake, and sends filePath.
func (a *App) SendFile(ctx context.Context, targetAddr, filePath string, verifyFn handshake.VerifyFunc) (manifest.Manifest, error) {
	src, err := transfer.OpenFileSource(filePath)
	if err != nil {
		return manifest.Manifest{}, err
	}
	defer src.Close()
	return a.SendSource(ctx, targetAddr, src, verifyFn)
}

// SendSource connects to targetAddr, completes the 5-step verified handshake, and sends any transfer.Source.
func (a *App) SendSource(ctx context.Context, targetAddr string, src transfer.Source, verifyFn handshake.VerifyFunc) (manifest.Manifest, error) {
	a.setState(StateConnected, fmt.Sprintf("正在连接 %s", targetAddr))

	dialer := &net.Dialer{Timeout: handshake.DefaultConnectTimeout}
	conn, err := dialer.DialContext(ctx, "tcp", targetAddr)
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
		return manifest.Manifest{}, appErr
	}
	defer conn.Close()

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
		Capabilities: protocol.CapSingleFile,
		IsLAN:        isLAN,
		TrustStore:   a.TrustStore,
		Verify:       wrappedVerify,
		Logger:       a.Logger,
	})
	if err != nil {
		a.setState(StateFailed, err.Error())
		a.setState(StateIdle, "返回空闲")
		return manifest.Manifest{}, err
	}
	defer hs.Channel.Close()

	a.setState(StateTransferring, fmt.Sprintf("开始向 %s 发送 %s", hs.PeerName, src.Name()))
	m, err := transfer.Send(ctx, hs.Channel, src, transfer.SendOptions{
		Logger: a.Logger,
		OnProgress: func(p transfer.Progress) {
			cp := p
			a.emit(Event{Time: time.Now(), Kind: EventProgress, State: StateTransferring, Progress: &cp})
		},
	})
	if err != nil {
		a.setState(StateFailed, err.Error())
		a.setState(StateIdle, "返回空闲")
		return m, err
	}

	a.setState(StateCompleted, fmt.Sprintf("发送完成: %s", src.Name()))
	a.setState(StateIdle, "返回空闲")
	return m, nil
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

	// Pick from dynamic/ephemeral range 49152..65535 per Section 18.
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
