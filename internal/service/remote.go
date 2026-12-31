package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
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

// tunHijackDialThreshold is the upper bound of TCP connect latency for a global
// (non-LAN) endpoint that strongly indicates a local TUN/VPN proxy accepted the
// TCP SYN locally before later dropping the TLS 1.3 handshake with EOF.
const tunHijackDialThreshold = 5 * time.Millisecond

// remoteCapabilities are the capability bits a remote listener advertises and a
// connect-code connector asserts: single file, resume, and directory transfer.
const remoteCapabilities = protocol.CapSingleFile | protocol.CapResume | protocol.CapDirectory

// RemoteCodeOptions configures GenerateConnectCode (Section 5 / 7.2 of 企划.md).
type RemoteCodeOptions struct {
	// EnableSTUN allows discovering a Tier-3 public endpoint via STUN when set.
	EnableSTUN bool
	// BypassSTUN guarantees zero STUN packets regardless of EnableSTUN.
	BypassSTUN bool
	// STUNServers overrides Config.STUNServers / netconnect.DefaultSTUNServers.
	STUNServers []string
	// TTL is the Connect Code lifetime (<=0 => default 5 minutes).
	TTL time.Duration
	// EnableRendezvous subscribes to the per-code E2EE signaling channel during
	// the code's TTL so peers behind/blocked by a home router IPv6 SPI firewall
	// can trigger simultaneous UDP/QUIC hole punching automatically.
	EnableRendezvous   bool
	BypassRendezvous   bool
	RendezvousServers  []string
	AllowLoopbackPunch bool // Only for automated tests
}

// GenerateConnectCode enumerates local candidates, optionally probes STUN for a
// Tier-3 public endpoint, and returns a signed Connect Code plus the matching
// ladder candidates and optional NAT probe result. STUN packets are sent ONLY
// when opts.EnableSTUN && !opts.BypassSTUN (Hard Constraint #7: zero unsolicited
// network requests).
func (a *App) GenerateConnectCode(tcpPort int, opts RemoteCodeOptions) (*connectcode.Code, []netconnect.Candidate, *netconnect.NATProbeResult, error) {
	cands, enumErr := platform.BuildLocalCandidates(tcpPort)
	if enumErr != nil {
		a.Logger.Warn("service", logx.ErrConnectFailed, "本地网络接口枚举异常，将尝试继续通过 STUN 探测", map[string]any{"error": enumErr.Error()})
	}

	var natResult *netconnect.NATProbeResult
	if opts.EnableSTUN && !opts.BypassSTUN {
		servers := selectSTUNServers(opts.STUNServers, a.Config.STUNServers)
		if len(servers) > 0 {
			probeCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			res, perr := netconnect.ProbeNAT(probeCtx, servers, 0)
			cancel()
			if perr != nil {
				a.Logger.Warn("service", logx.ErrConnectFailed, "STUN 探测失败，仅使用本地候选地址", map[string]any{"error": perr.Error()})
			} else {
				natResult = &res
				// Append the STUN-mapped public IP with the listener's TCP port as a
				// Tier-3 candidate (the mapped UDP port is informational only; the
				// reachable TCP port is the listener port, assuming port-preserving NAT
				// or an explicit port mapping).
				if res.MappedIP != nil {
					cls := platform.ClassifyIP(res.MappedIP)
					cands = append(cands, platform.CandidateAddr{
						IP:        res.MappedIP,
						Port:      tcpPort,
						IsIPv6:    cls.IsIPv6,
						IsGlobal:  cls.IsGlobal,
						Priority:  cls.Priority,
						Interface: "stun",
					})
				}
			}
		}
	}

	endpoints := endpointsFromCandidateAddrs(cands)
	if len(endpoints) == 0 {
		return nil, nil, natResult, logx.NewError(
			logx.ErrInvalidArgument,
			"未枚举到任何可用连接地址",
			"请检查网络接口、开启 IPv6，或稍后重试",
			nil,
		)
	}

	code, err := connectcode.Generate(a.Identity, endpoints, remoteCapabilities, opts.TTL)
	if err != nil {
		return nil, nil, natResult, err
	}

	if opts.EnableRendezvous && !opts.BypassRendezvous && a.Config.EnableRendezvous {
		go func(c *connectcode.Code, ro RemoteCodeOptions) {
			if rerr := a.StartRendezvousForCode(c, ro); rerr != nil {
				a.Logger.Warn("service", logx.ErrConnectFailed, "rendezvous listener subscribe unavailable; direct TCP remains active", map[string]any{
					"error": rerr.Error(),
				})
			}
		}(code, opts)
	}

	return code, ladderCandidatesFromCandidateAddrs(cands), natResult, nil
}

// RemoteSendConfig configures SendWithConnectCode.
type RemoteSendConfig struct {
	Concurrency  int
	RateLimitBPS int64
	Controller   *transfer.Controller
	// ManualAddr is the optional Tier-4 user-supplied host:port fallback.
	ManualAddr string
	// BypassSTUN skips Tier 3 entirely (zero STUN packets).
	BypassSTUN bool
	// STUNServers overrides Config.STUNServers / netconnect.DefaultSTUNServers.
	STUNServers []string
	// BypassRendezvous disables automatic E2EE signaling + UDP/QUIC hole-punching fallback.
	BypassRendezvous   bool
	RendezvousServers  []string
	AllowLoopbackPunch bool // Only for automated tests
}

// SendWithConnectCode parses & validates a Connect Code, dials the listener
// through the strict IPv6 -> LAN -> STUN -> Manual ladder, completes a handshake
// that ALWAYS requires manual 12-digit verification (IsLAN=false), pins the
// handshake peer's public key to the one embedded in the signed Connect Code, and
// then transfers the given files/directories over the verified session.
func (a *App) SendWithConnectCode(ctx context.Context, codeText string, paths []string, scfg RemoteSendConfig, verifyFn handshake.VerifyFunc) (manifest.Manifest, *netconnect.DialReport, error) {
	a.setState(StateConnected, "正在解析连接码...")
	code, err := connectcode.ParseBase32(codeText, time.Now())
	if err != nil {
		a.Logger.Warn("service", logx.ErrHandshakeProtocol, "connect code parse failed", map[string]any{"error": err.Error()})
		a.setState(StateFailed, err.Error())
		a.setState(StateIdle, "返回空闲")
		return manifest.Manifest{}, nil, err
	}

	candidates := ladderCandidatesFromEndpoints(code.Endpoints)
	if scfg.ManualAddr = strings.TrimSpace(scfg.ManualAddr); scfg.ManualAddr != "" {
		candidates = append(candidates, netconnect.Candidate{Tier: netconnect.TierManual, Addr: scfg.ManualAddr, Label: "manual"})
	}
	a.Logger.Info("service", "dialing connect code candidates", map[string]any{
		"candidate_count": len(candidates),
		"bypass_stun":     scfg.BypassSTUN,
		"path_count":      len(paths),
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
		punchTunnel  *holepunch.Tunnel
	)
	if err == nil {
		rawConn = dialRes.Conn
		dialAddr = dialRes.Addr
		dialDuration = dialRes.DialDuration
	} else if ctx.Err() == nil && canPunch {
		a.Logger.Info("service", "direct connect code dial failed; attempting E2EE UDP/QUIC hole punch", map[string]any{
			"direct_error": err.Error(),
		})
		tun, st, _, perr := a.dialViaHolePunch(ctx, code, scfg.BypassSTUN, scfg.STUNServers, scfg.RendezvousServers, scfg.AllowLoopbackPunch)
		if perr != nil {
			a.setState(StateFailed, perr.Error())
			a.setState(StateIdle, "返回空闲")
			return manifest.Manifest{}, &dialRes.Report, perr
		}
		punchTunnel = tun
		rawConn = st
		dialAddr = formatTunnelRemoteAddr(tun)
		dialDuration = 50 * time.Millisecond
	} else {
		a.setState(StateFailed, err.Error())
		a.setState(StateIdle, "返回空闲")
		return manifest.Manifest{}, &dialRes.Report, err
	}

	hs, err := a.handshakeRemote(ctx, rawConn, dialAddr, dialDuration, verifyFn)
	if err != nil {
		if punchTunnel != nil {
			_ = punchTunnel.Close()
		}
		return manifest.Manifest{}, &dialRes.Report, err
	}

	// Pinning check (Hard Constraint #4 + Section 7.2): the peer's long-term
	// Ed25519 public key presented during the handshake MUST equal the 32B public
	// key embedded in the signed Connect Code. Any mismatch means the code was
	// tampered with or points at the wrong device — abort immediately.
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
		return manifest.Manifest{}, &dialRes.Report, pinErr
	}

	var dialExtra transfer.DialExtraConnFunc
	if punchTunnel != nil {
		defer punchTunnel.Close()
		dialExtra = a.makeDialExtraConnOverTunnel(punchTunnel, hs.SessionSecret)
	} else {
		dialExtra = a.makeDialExtraConn(dialAddr, hs.SessionSecret)
	}
	m, err := a.sendPathsOverHandshake(ctx, hs, dialExtra, paths, scfg.Concurrency, scfg.RateLimitBPS, scfg.Controller)
	return m, &dialRes.Report, err
}

// STUNCheck performs an explicit user-triggered STUN/NAT diagnostic (never runs
// automatically; see Hard Constraint #7).
func (a *App) STUNCheck(ctx context.Context, servers []string) (netconnect.NATProbeResult, error) {
	return netconnect.ProbeNAT(ctx, selectSTUNServers(servers, a.Config.STUNServers), 0)
}

// handshakeRemote performs the connector-side handshake with IsLAN forced to
// false so manual 12-digit verification is ALWAYS required for Connect Code
// connections, even for peers already in the TrustStore (Section 6).
func (a *App) handshakeRemote(ctx context.Context, conn net.Conn, dialAddr string, dialDuration time.Duration, verifyFn handshake.VerifyFunc) (*handshake.Result, error) {
	a.setState(StateConnected, fmt.Sprintf("已连接 %s", conn.RemoteAddr()))
	a.setState(StateHandshaking, "正在进行 TLS 1.3 与身份握手")
	wrappedVerify := func(vctx context.Context, req handshake.VerifyRequest) (bool, error) {
		a.setState(StateAwaitingVerify, fmt.Sprintf("等待确认验证码: %s", req.VerificationCode))
		return verifyFn(vctx, req)
	}
	hs, err := handshake.AsConnector(ctx, conn, handshake.Options{
		Identity:     a.Identity,
		DeviceName:   a.Config.DeviceName,
		Capabilities: remoteCapabilities,
		IsLAN:        false, // Connect Code => ALWAYS manual verification.
		TrustStore:   a.TrustStore,
		Verify:       wrappedVerify,
		Logger:       a.Logger,
	})
	if err != nil {
		_ = conn.Close()
		if enhanced, hijacked := enhanceTUNHijackError(err, dialAddr, dialDuration); hijacked {
			err = enhanced
			a.Logger.Warn("service", logx.ErrTLSHandshakeFailed, "suspected local TUN/VPN proxy hijack on remote TLS handshake", map[string]any{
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

// enhanceTUNHijackError detects the signature of a local TUN / transparent VPN
// proxy (such as Clash Meta TUN) hijacking a remote TCP connection: TCP connect
// to a global (non-LAN, non-loopback) IP completes in < 5ms locally, then the
// subsequent TLS 1.3 handshake fails with EOF.
func enhanceTUNHijackError(err error, remoteAddr string, dialDuration time.Duration) (error, bool) {
	if err == nil || dialDuration < 0 || dialDuration >= tunHijackDialThreshold {
		return err, false
	}
	var ae *logx.AppError
	if !errors.As(err, &ae) || ae.Code != logx.ErrTLSHandshakeFailed {
		return err, false
	}
	if !isEOFError(err) {
		return err, false
	}
	host, _, splitErr := net.SplitHostPort(strings.TrimSpace(remoteAddr))
	if splitErr != nil {
		return err, false
	}
	ip := net.ParseIP(host)
	if ip == nil || platform.IsLANIP(ip) {
		return err, false
	}
	enhanced := logx.NewError(
		logx.ErrTLSHandshakeFailed,
		"TLS 1.3 加密握手失败（疑似被本地 TUN/VPN 代理劫持）",
		"检测到公网目标在极短时间（<5ms）内建连但随后断开（EOF），通常是 Clash TUN / VPN 虚拟网卡劫持了直连流量。请暂时关闭电脑 Clash TUN 模式或手机 VPN，或在代理规则中将对方 IPv6 设为直连（DIRECT）后重试。",
		ae.Cause,
	)
	return enhanced, true
}

func isEOFError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	return strings.Contains(err.Error(), "EOF")
}

// sendPathsOverHandshake shares the established verified connection/session to
// transfer one or more files/directories with the existing parallel engine.
func (a *App) sendPathsOverHandshake(ctx context.Context, hs *handshake.Result, dialExtra transfer.DialExtraConnFunc, paths []string, conc int, rateLimitBPS int64, controller *transfer.Controller) (manifest.Manifest, error) {
	defer hs.Channel.Close()

	if conc <= 0 {
		conc = a.Config.Concurrency
	}

	start := time.Now()
	a.setState(StateTransferring, fmt.Sprintf("开始向 %s 发送 %d 个路径", hs.PeerName, len(paths)))
	m, err := transfer.SendPaths(ctx, hs.Channel, paths, transfer.SendOptions{
		Concurrency:   conc,
		RateLimitBPS:  rateLimitBPS,
		Controller:    controller,
		DialExtraConn: dialExtra,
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

// endpointsFromCandidateAddrs converts local candidates into Connect Code endpoints
// preserving the strict IPv6-global -> LAN -> public-IPv4 ordering.
func endpointsFromCandidateAddrs(cands []platform.CandidateAddr) []connectcode.Endpoint {
	out := make([]connectcode.Endpoint, 0, len(cands))
	for _, c := range cands {
		if c.IP == nil || c.Port <= 0 {
			continue
		}
		out = append(out, connectcode.Endpoint{IP: c.IP, Port: uint16(c.Port)})
	}
	return out
}

// ladderCandidatesFromCandidateAddrs maps local candidates onto ladder tiers.
func ladderCandidatesFromCandidateAddrs(cands []platform.CandidateAddr) []netconnect.Candidate {
	out := make([]netconnect.Candidate, 0, len(cands))
	for _, c := range cands {
		tier := tierFromIP(c.IP, c.Priority)
		if tier == 0 {
			continue
		}
		out = append(out, netconnect.Candidate{
			Tier:  tier,
			Addr:  net.JoinHostPort(c.IP.String(), strconv.Itoa(c.Port)),
			Label: c.Interface,
		})
	}
	return out
}

// ladderCandidatesFromEndpoints builds ladder candidates from parsed Connect Code
// endpoints, classifying each address into its correct tier.
func ladderCandidatesFromEndpoints(eps []connectcode.Endpoint) []netconnect.Candidate {
	out := make([]netconnect.Candidate, 0, len(eps))
	for _, ep := range eps {
		if ep.IP == nil {
			continue
		}
		tier := tierFromIP(ep.IP, platform.ClassifyIP(ep.IP).Priority)
		if tier == 0 {
			continue
		}
		out = append(out, netconnect.Candidate{
			Tier: tier,
			Addr: net.JoinHostPort(ep.IP.String(), strconv.Itoa(int(ep.Port))),
		})
	}
	return out
}

// tierFromIP maps an IP (and its priority class) onto a ladder tier:
//   - loopback / LAN / ULA -> TierLANDirect
//   - global IPv6          -> TierIPv6Direct
//   - public IPv4          -> TierSTUN
//   - anything else        -> 0 (ineligible)
func tierFromIP(ip net.IP, priority int) netconnect.Tier {
	if ip == nil {
		return 0
	}
	if ip.IsLoopback() {
		return netconnect.TierLANDirect
	}
	switch priority {
	case platform.PriorityGlobalIPv6:
		return netconnect.TierIPv6Direct
	case platform.PriorityLAN:
		return netconnect.TierLANDirect
	case platform.PriorityPublicIPv4:
		return netconnect.TierSTUN
	default:
		return 0
	}
}

// selectSTUNServers resolves the effective STUN server list: explicit override
// first, then configured servers, then the built-in defaults.
func selectSTUNServers(override, cfg []string) []string {
	if len(override) > 0 {
		return override
	}
	if len(cfg) > 0 {
		return cfg
	}
	return netconnect.DefaultSTUNServers
}
