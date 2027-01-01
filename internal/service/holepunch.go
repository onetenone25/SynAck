package service

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"sync"
	"time"

	"synack/internal/connectcode"
	"synack/internal/handshake"
	"synack/internal/holepunch"
	"synack/internal/logx"
	"synack/internal/netconnect"
	"synack/internal/platform"
	"synack/internal/rendezvous"
	"synack/internal/transfer"
)

func (a *App) setReceiveHook(ctx context.Context, ch chan net.Conn) {
	a.rxHookMu.Lock()
	a.rxHookCtx = ctx
	a.rxInjectCh = ch
	a.rxHookMu.Unlock()
}

func (a *App) clearReceiveHook() {
	a.stopRendezvous()
	a.rxHookMu.Lock()
	a.rxHookCtx = nil
	a.rxInjectCh = nil
	a.rxHookMu.Unlock()
}

func (a *App) activeReceiveHook() (context.Context, chan net.Conn) {
	a.rxHookMu.Lock()
	defer a.rxHookMu.Unlock()
	return a.rxHookCtx, a.rxInjectCh
}

func (a *App) stopRendezvous() {
	a.rendezvousMu.Lock()
	fn := a.rendezvousEnd
	a.rendezvousEnd = nil
	a.rendezvousMu.Unlock()
	if fn != nil {
		fn()
	}
}

// StartRendezvousForCode subscribes to the per-Connect-Code E2EE rendezvous
// channel for the lifetime of the code (up to 5 minutes) while ListenAndReceive
// is active. When a connector blocked by our home router's IPv6 SPI firewall
// sends an encrypted punch offer, we open a matching UDP socket, reply with
// our encrypted UDP endpoints, punch out through the firewall, upgrade in-place
// to QUIC, and feed incoming QUIC streams into ListenAndReceive's normal
// TLS 1.3 + 12-digit verification handler.
func (a *App) StartRendezvousForCode(code *connectcode.Code, opts RemoteCodeOptions) error {
	if code == nil {
		return nil
	}
	rxCtx, injectCh := a.activeReceiveHook()
	if rxCtx == nil || injectCh == nil || rxCtx.Err() != nil {
		return nil
	}

	a.stopRendezvous()

	keys := rendezvous.DeriveSessionKeys(code.TransferID, code.Nonce, code.PublicKey)
	servers := selectRendezvousServers(opts.RendezvousServers, a.Config.RendezvousServers)

	subCtx, cancelSub := context.WithDeadline(rxCtx, code.ExpiresAt)
	var (
		tunnelsMu sync.Mutex
		tunnels   []*holepunch.Tunnel
		cleanupFn func()
		stopOnce  sync.Once
	)

	stopAll := func() {
		stopOnce.Do(func() {
			cancelSub()
			if cleanupFn != nil {
				cleanupFn()
			}
		})
	}

	a.rendezvousMu.Lock()
	a.rendezvousEnd = stopAll
	a.rendezvousMu.Unlock()

	// Ensure all active punched tunnels are closed if the overall listener stops.
	go func() {
		<-rxCtx.Done()
		tunnelsMu.Lock()
		list := append([]*holepunch.Tunnel(nil), tunnels...)
		tunnels = nil
		tunnelsMu.Unlock()
		for _, t := range list {
			_ = t.Close()
		}
	}()

	onOffer := func(offer rendezvous.SignalPayload, reply func([]string) error) {
		if rxCtx.Err() != nil {
			return
		}
		a.Logger.Info("service", "received encrypted hole-punch offer via rendezvous", map[string]any{
			"endpoint_count": len(offer.Endpoints),
		})

		preferV6 := hasIPv6Endpoint(offer.Endpoints)
		var (
			udpConn *net.UDPConn
			network string
			err     error
		)
		if opts.AllowLoopbackPunch && !preferV6 {
			udpConn, err = net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
			network = "udp4"
		} else {
			udpConn, network, err = holepunch.OpenPunchSocket(preferV6)
		}
		if err != nil {
			a.Logger.Warn("service", logx.ErrListenFailed, "open listener UDP punch socket failed", map[string]any{"error": err.Error()})
			return
		}

		var localEps []string
		if opts.AllowLoopbackPunch && !preferV6 {
			localEps = []string{udpConn.LocalAddr().String()}
		} else {
			localEps = holepunch.CollectLocalUDPEndpoints(
				subCtx,
				udpConn,
				network,
				selectSTUNServers(opts.STUNServers, a.Config.STUNServers),
				opts.BypassSTUN,
			)
		}
		if len(localEps) == 0 {
			_ = udpConn.Close()
			a.Logger.Warn("service", logx.ErrConnectFailed, "no local UDP endpoints available for hole-punch answer", nil)
			return
		}

		if err := reply(localEps); err != nil {
			_ = udpConn.Close()
			a.Logger.Warn("service", logx.ErrConnectFailed, "publish encrypted hole-punch answer failed", map[string]any{"error": err.Error()})
			return
		}

		punchCtx, cancelPunch := context.WithTimeout(rxCtx, 15*time.Second)
		tun, err := holepunch.PunchAndEstablishListener(punchCtx, udpConn, offer.Endpoints, keys.PunchToken, a.Logger)
		cancelPunch()
		if err != nil {
			_ = udpConn.Close()
			a.Logger.Warn("service", logx.ErrConnectFailed, "listener UDP/QUIC hole punch failed", map[string]any{"error": err.Error()})
			return
		}

		a.Logger.Info("service", "listener UDP/QUIC hole-punch tunnel established", map[string]any{
			"remote_addr": tun.RemoteAddr().String(),
		})

		tunnelsMu.Lock()
		tunnels = append(tunnels, tun)
		tunnelsMu.Unlock()

		go func() {
			defer tun.Close()
			for {
				st, serr := tun.AcceptStream(rxCtx)
				if serr != nil {
					return
				}
				select {
				case injectCh <- st:
				case <-rxCtx.Done():
					_ = st.Close()
					return
				}
			}
		}()
	}

	cleanup, err := rendezvous.SubscribeOffers(subCtx, keys, rendezvous.Options{
		Servers:       servers,
		AllowLoopback: opts.AllowLoopbackPunch,
		Logger:        a.Logger,
	}, onOffer)
	if err != nil {
		cancelSub()
		return err
	}
	cleanupFn = cleanup
	return nil
}

// dialViaHolePunch performs E2EE rendezvous exchange + simultaneous UDP hole
// punching + in-place QUIC upgrade when direct TCP dials fail (e.g. blocked by
// the listener's home router/ONT IPv6 stateful SPI firewall).
func (a *App) dialViaHolePunch(
	ctx context.Context,
	code *connectcode.Code,
	bypassSTUN bool,
	stunServers []string,
	rendezvousServers []string,
	allowLoopback bool,
) (*holepunch.Tunnel, net.Conn, string, error) {
	keys := rendezvous.DeriveSessionKeys(code.TransferID, code.Nonce, code.PublicKey)

	preferV6 := codeHasGlobalIPv6(code) && !allowLoopback
	var (
		udpConn *net.UDPConn
		network string
		err     error
	)
	if allowLoopback && !preferV6 {
		udpConn, err = net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
		network = "udp4"
	} else {
		udpConn, network, err = holepunch.OpenPunchSocket(preferV6)
	}
	if err != nil {
		return nil, nil, "", logx.NewError(logx.ErrConnectFailed, "无法初始化本地 UDP 打洞端口", "请检查网络权限后重试", err)
	}

	var localEps []string
	if allowLoopback && !preferV6 {
		localEps = []string{udpConn.LocalAddr().String()}
	} else {
		localEps = holepunch.CollectLocalUDPEndpoints(
			ctx,
			udpConn,
			network,
			selectSTUNServers(stunServers, a.Config.STUNServers),
			bypassSTUN,
		)
	}
	if len(localEps) == 0 {
		_ = udpConn.Close()
		return nil, nil, "", logx.NewError(logx.ErrConnectFailed, "未找到可用的本机 UDP 穿透地址", "请确认手机/电脑已连接互联网（IPv6 或 Wi-Fi）", nil)
	}

	a.setState(StateConnected, "直连受阻，正在通过加密信令交换打洞地址...")
	exCtx, cancelEx := context.WithTimeout(ctx, 10*time.Second)
	ans, err := rendezvous.Exchange(exCtx, keys, localEps, rendezvous.Options{
		Servers:       selectRendezvousServers(rendezvousServers, a.Config.RendezvousServers),
		AllowLoopback: allowLoopback,
		Logger:        a.Logger,
	})
	cancelEx()
	if err != nil {
		_ = udpConn.Close()
		return nil, nil, "", logx.NewError(
			logx.ErrConnectFailed,
			"光猫穿透信令交换失败",
			"请确认对方仍停留在「等待连接」页面且连接码未过期（5 分钟有效），或尝试反过来让电脑连手机建立持久连接",
			err,
		)
	}

	a.setState(StateConnected, "已获取对端打洞地址，正在穿透光猫建立 QUIC 加密直连...")
	pCtx, cancelP := context.WithTimeout(ctx, 14*time.Second)
	tun, err := holepunch.PunchAndEstablishConnector(pCtx, udpConn, ans.Endpoints, keys.PunchToken, a.Logger)
	cancelP()
	if err != nil {
		_ = udpConn.Close()
		return nil, nil, "", logx.NewError(
			logx.ErrConnectFailed,
			"UDP/QUIC 光猫穿透打洞超时",
			"对方光猫或当前运营商网络限制了 UDP 打洞；建议反过来由电脑粘贴手机的连接码建立「持久双向连接」，连上后手机即可随时反向发文件",
			err,
		)
	}

	openCtx, cancelOpen := context.WithTimeout(ctx, 8*time.Second)
	primaryStream, err := tun.OpenStream(openCtx)
	cancelOpen()
	if err != nil {
		_ = tun.Close()
		return nil, nil, "", logx.NewError(logx.ErrConnectFailed, "打开 QUIC 穿透加密流失败", "请重试或改用反向持久连接", err)
	}

	tierLabel := "UDP打洞穿透(QUIC)"
	if network == "udp6" {
		tierLabel = "IPv6打洞穿透(QUIC)"
	}
	return tun, primaryStream, tierLabel, nil
}

func (a *App) makeDialExtraConnOverTunnel(tun *holepunch.Tunnel, sessionSecret []byte) transfer.DialExtraConnFunc {
	return func(ctx context.Context, transferID string, connIndex int) (net.Conn, error) {
		raw, err := tun.OpenStream(ctx)
		if err != nil {
			return nil, err
		}
		return a.attachExtraConn(raw, sessionSecret, transferID, connIndex)
	}
}

func selectRendezvousServers(override, cfg []string) []string {
	if len(override) > 0 {
		return rendezvous.SelectServers(override)
	}
	return rendezvous.SelectServers(cfg)
}

func hasIPv6Endpoint(eps []string) bool {
	for _, ep := range eps {
		host, _, err := net.SplitHostPort(ep)
		if err != nil {
			continue
		}
		ip := net.ParseIP(host)
		if ip != nil && ip.To4() == nil {
			return true
		}
	}
	return false
}

func codeHasGlobalIPv6(code *connectcode.Code) bool {
	if code == nil {
		return false
	}
	for _, ep := range code.Endpoints {
		if ep.IP != nil && platform.IsGlobalIPv6(ep.IP) {
			return true
		}
	}
	return false
}

func formatTunnelRemoteAddr(tun *holepunch.Tunnel) string {
	if tun == nil || tun.RemoteAddr() == nil {
		return "quic-punched"
	}
	return fmt.Sprintf("%s", tun.RemoteAddr().String())
}

// ValidateListenPort checks if a user-configured fixed listen port is valid (0=auto, 1..65535).
func ValidateListenPort(raw string) (int, error) {
	if raw == "" {
		return 0, nil
	}
	p, err := strconv.Atoi(raw)
	if err != nil || p < 0 || p > 65535 {
		return 0, logx.NewError(logx.ErrInvalidArgument, "监听端口必须在 1–65535 之间（留空或 0 为自动分配）", "", err)
	}
	return p, nil
}

type smartDialOutcome struct {
	rawConn      net.Conn
	dialAddr     string
	dialDuration time.Duration
	tierLabel    string
	punchTunnel  *holepunch.Tunnel
	report       netconnect.DialReport
}

// dialCodeWithSmartPunch executes the strict Section 5 connection ladder while
// avoiding ~9s of futile IPv4 STUN/CGNAT waiting when both peers have global
// IPv6 and E2EE hole-punching is enabled:
//  1. Always tries Tier 1 (IPv6 direct) -> Tier 2 (LAN direct) first.
//  2. If both peers have global IPv6 and rendezvous hole-punching is enabled,
//     immediately punches IPv6/UDP QUIC before trying slow IPv4 STUN.
//  3. Falls back to Tier 3 (STUN) -> Tier 4 (Manual) if hole-punching is off,
//     ineligible, or fails.
func (a *App) dialCodeWithSmartPunch(
	ctx context.Context,
	code *connectcode.Code,
	candidates []netconnect.Candidate,
	bypassSTUN bool,
	stunServers []string,
	bypassRendezvous bool,
	rendezvousServers []string,
	allowLoopbackPunch bool,
) (smartDialOutcome, error) {
	canPunch := a.Config.EnableRendezvous && !bypassRendezvous
	preferPunchBeforeSTUN := canPunch && !allowLoopbackPunch && codeHasGlobalIPv6(code) && platform.InspectIPv6Status().HasGlobalIPv6

	var fastCands, tailCands []netconnect.Candidate
	if preferPunchBeforeSTUN {
		for _, c := range candidates {
			if c.Tier == netconnect.TierIPv6Direct || c.Tier == netconnect.TierLANDirect {
				fastCands = append(fastCands, c)
			} else {
				tailCands = append(tailCands, c)
			}
		}
	} else {
		fastCands = candidates
	}

	dialReq := netconnect.DialRequest{
		Candidates:          fastCands,
		STUNServers:         selectSTUNServers(stunServers, a.Config.STUNServers),
		STUNLocalPort:       0,
		BypassSTUN:          bypassSTUN || preferPunchBeforeSTUN,
		Timeout:             handshake.DefaultConnectTimeout,
		OffSubnetLANTimeout: 800 * time.Millisecond,
		OnTierAttempt: func(tier netconnect.Tier, count int) {
			a.setState(StateConnected, fmt.Sprintf("正在尝试 %s（%d 个地址）...", tier.String(), count))
		},
		Logger: a.Logger,
	}
	if canPunch {
		dialReq.TierTimeouts = map[netconnect.Tier]time.Duration{
			netconnect.TierIPv6Direct: 3500 * time.Millisecond,
			netconnect.TierSTUN:       2500 * time.Millisecond,
		}
	}

	dialRes, err := netconnect.DialWithLadder(ctx, dialReq)
	out := smartDialOutcome{report: dialRes.Report}
	if err == nil {
		out.rawConn = dialRes.Conn
		out.dialAddr = dialRes.Addr
		out.dialDuration = dialRes.DialDuration
		out.tierLabel = dialRes.Tier.String()
		return out, nil
	}

	if ctx.Err() == nil && canPunch {
		a.Logger.Info("service", "direct dial blocked/timed out; attempting E2EE UDP/QUIC hole punch", map[string]any{
			"direct_error":             err.Error(),
			"prefer_punch_before_stun": preferPunchBeforeSTUN,
		})
		tun, st, label, perr := a.dialViaHolePunch(ctx, code, bypassSTUN, stunServers, rendezvousServers, allowLoopbackPunch)
		if perr == nil {
			out.punchTunnel = tun
			out.rawConn = st
			out.dialAddr = formatTunnelRemoteAddr(tun)
			out.dialDuration = 50 * time.Millisecond
			out.tierLabel = label
			return out, nil
		}

		// If hole-punch failed and we skipped STUN/Manual earlier, still try tailCands as final fallback!
		if preferPunchBeforeSTUN && len(tailCands) > 0 && ctx.Err() == nil {
			tailRes, terr := netconnect.DialWithLadder(ctx, netconnect.DialRequest{
				Candidates:    tailCands,
				STUNServers:   selectSTUNServers(stunServers, a.Config.STUNServers),
				STUNLocalPort: 0,
				BypassSTUN:    bypassSTUN,
				Timeout:       3 * time.Second,
				OnTierAttempt: func(tier netconnect.Tier, count int) {
					a.setState(StateConnected, fmt.Sprintf("正在尝试 %s（%d 个地址）...", tier.String(), count))
				},
				Logger: a.Logger,
			})
			out.report.Attempts = append(out.report.Attempts, tailRes.Report.Attempts...)
			if terr == nil {
				out.rawConn = tailRes.Conn
				out.dialAddr = tailRes.Addr
				out.dialDuration = tailRes.DialDuration
				out.tierLabel = tailRes.Tier.String()
				return out, nil
			}
		}
		return out, perr
	}

	return out, err
}
