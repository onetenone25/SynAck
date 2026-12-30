package service

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"synack/internal/connectcode"
	"synack/internal/crypto"
	"synack/internal/handshake"
	"synack/internal/logx"
	"synack/internal/manifest"
	"synack/internal/netconnect"
	"synack/internal/platform"
	"synack/internal/protocol"
	"synack/internal/transfer"
)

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
}

// SendWithConnectCode parses & validates a Connect Code, dials the listener
// through the strict IPv6 -> LAN -> STUN -> Manual ladder, completes a handshake
// that ALWAYS requires manual 12-digit verification (IsLAN=false), pins the
// handshake peer's public key to the one embedded in the signed Connect Code, and
// then transfers the given files/directories over the verified session.
func (a *App) SendWithConnectCode(ctx context.Context, codeText string, paths []string, scfg RemoteSendConfig, verifyFn handshake.VerifyFunc) (manifest.Manifest, *netconnect.DialReport, error) {
	code, err := connectcode.ParseBase32(codeText, time.Now())
	if err != nil {
		a.setState(StateFailed, err.Error())
		a.setState(StateIdle, "返回空闲")
		return manifest.Manifest{}, nil, err
	}

	candidates := ladderCandidatesFromEndpoints(code.Endpoints)
	if scfg.ManualAddr = strings.TrimSpace(scfg.ManualAddr); scfg.ManualAddr != "" {
		candidates = append(candidates, netconnect.Candidate{Tier: netconnect.TierManual, Addr: scfg.ManualAddr, Label: "manual"})
	}

	dialRes, err := netconnect.DialWithLadder(ctx, netconnect.DialRequest{
		Candidates:    candidates,
		STUNServers:   selectSTUNServers(scfg.STUNServers, a.Config.STUNServers),
		STUNLocalPort: 0,
		BypassSTUN:    scfg.BypassSTUN,
		Timeout:       handshake.DefaultConnectTimeout,
		Logger:        a.Logger,
	})
	if err != nil {
		a.setState(StateFailed, err.Error())
		a.setState(StateIdle, "返回空闲")
		return manifest.Manifest{}, &dialRes.Report, err
	}

	hs, err := a.handshakeRemote(ctx, dialRes.Conn, verifyFn)
	if err != nil {
		return manifest.Manifest{}, &dialRes.Report, err
	}

	// Pinning check (Hard Constraint #4 + Section 7.2): the peer's long-term
	// Ed25519 public key presented during the handshake MUST equal the 32B public
	// key embedded in the signed Connect Code. Any mismatch means the code was
	// tampered with or points at the wrong device — abort immediately.
	if !bytes.Equal(hs.PeerPublicKey, code.PublicKey) {
		_ = hs.Channel.Close()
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

	m, err := a.sendPathsOverHandshake(ctx, hs, dialRes.Addr, paths, scfg.Concurrency, scfg.RateLimitBPS, scfg.Controller)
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
func (a *App) handshakeRemote(ctx context.Context, conn net.Conn, verifyFn handshake.VerifyFunc) (*handshake.Result, error) {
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
		a.setState(StateFailed, err.Error())
		a.setState(StateIdle, "返回空闲")
		return nil, err
	}
	return hs, nil
}

// sendPathsOverHandshake shares the established verified connection/session to
// transfer one or more files/directories with the existing parallel engine.
func (a *App) sendPathsOverHandshake(ctx context.Context, hs *handshake.Result, targetAddr string, paths []string, conc int, rateLimitBPS int64, controller *transfer.Controller) (manifest.Manifest, error) {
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
