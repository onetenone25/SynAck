package netconnect

import (
	"context"
	"fmt"
	"net"
	"sort"
	"strings"
	"sync"
	"time"

	"synack/internal/logx"
	"synack/internal/platform"
)

// Tier identifies one rung of the Section 5 connection priority ladder.
// The numeric order is the ONLY permissible dial order and must never be inverted.
type Tier int

const (
	// TierIPv6Direct is a global IPv6 TCP dial (highest priority, no external deps).
	TierIPv6Direct Tier = 1
	// TierLANDirect is a private/ULA/loopback TCP dial.
	TierLANDirect Tier = 2
	// TierSTUN is a public IPv4 endpoint dial assisted by STUN.
	TierSTUN Tier = 3
	// TierManual is a user-supplied fallback host:port.
	TierManual Tier = 4
)

func (t Tier) String() string {
	switch t {
	case TierIPv6Direct:
		return "IPv6直连"
	case TierLANDirect:
		return "局域网直连"
	case TierSTUN:
		return "STUN公网"
	case TierManual:
		return "手动地址"
	default:
		return fmt.Sprintf("未知(%d)", int(t))
	}
}

// defaultDialTimeout matches Section 5's 10-second connection timeout.
const defaultDialTimeout = 10 * time.Second

// Candidate is one endpoint to attempt, tagged with its ladder tier.
type Candidate struct {
	Tier  Tier
	Addr  string // host:port, ready for net.Dial
	Label string // optional human-readable label
}

// AttemptRecord records a single dial attempt for the DialReport.
type AttemptRecord struct {
	Tier     Tier
	Addr     string
	Err      error
	Duration time.Duration
}

// DialReport aggregates everything attempted during a DialWithLadder call.
type DialReport struct {
	Attempts []AttemptRecord
	// PublicAddr/NAT/NATExplain are populated when Tier 3 runs a STUN self-probe.
	PublicAddr string
	NAT        NATClassification
	NATExplain string
}

// DialResult is the outcome of DialWithLadder. On failure Conn is nil but Report
// is always populated, and a non-nil *logx.AppError (E-2004) is returned.
type DialResult struct {
	Conn         net.Conn
	Tier         Tier
	Addr         string
	DialDuration time.Duration
	Report       DialReport
}

// DialRequest describes an outbound connection attempt across all four tiers.
type DialRequest struct {
	// Candidates is a flat list in any order; DialWithLadder groups it strictly
	// by Tier (1 -> 2 -> 3 -> 4). Tier 4 entries are the manual fallback.
	Candidates []Candidate

	// STUN (Tier 3) configuration.
	// STUNServers, when non-empty, are queried (RFC 5389 Binding) before dialing
	// Tier 3 candidates to learn our public endpoint for the report. This is the
	// ONLY code path that emits STUN packets.
	STUNServers   []string
	STUNLocalPort int
	// BypassSTUN skips Tier 3 entirely and guarantees zero STUN packets.
	BypassSTUN bool

	// Timeout is the per-attempt dial timeout (defaults to 10s).
	Timeout time.Duration

	// TierTimeouts optionally overrides Timeout for specific tiers (e.g. shorter
	// IPv6/STUN timeout when hole-punching fallback is ready).
	TierTimeouts map[Tier]time.Duration

	// OffSubnetLANTimeout, when > 0, bounds TierLANDirect dials whose target IP
	// is not in any of the local device's LAN subnets (prevents 10s wasted waits
	// when a 5G phone dials a home router's 192.168.x.x candidate).
	OffSubnetLANTimeout time.Duration

	// OnTierAttempt is optionally invoked right before each non-empty tier is attempted.
	OnTierAttempt func(tier Tier, candidateCount int)

	Logger *logx.Logger
}

// DialWithLadder walks the strictly ordered 4-tier ladder, racing candidates
// concurrently within the same tier while never inverting cross-tier order,
// recording every attempt, and returning the first successful connection.
//
// Order is non-invertible: TierIPv6Direct -> TierLANDirect -> TierSTUN ->
// TierManual. On total failure it returns a structured *logx.AppError with code
// E-2004 and an actionable Chinese message tailored to the tiers that failed.
func DialWithLadder(ctx context.Context, req DialRequest) (*DialResult, error) {
	if req.Timeout <= 0 {
		req.Timeout = defaultDialTimeout
	}
	if req.Logger == nil {
		req.Logger = logx.NewNop()
	}

	res := &DialResult{}
	ordered := orderCandidates(req)

	tierOrder := []Tier{TierIPv6Direct, TierLANDirect, TierSTUN, TierManual}
	byTier := make(map[Tier][]Candidate, 4)
	for _, c := range ordered {
		byTier[c.Tier] = append(byTier[c.Tier], c)
	}

	// Lazily probe STUN ONLY if/when Tier 1 (IPv6) and Tier 2 (LAN) have failed
	// and we actually reach Tier 3 (Hard Constraint #3 & #7: IPv6 direct makes
	// zero external STUN requests).
	stunProbed := false

	for _, tier := range tierOrder {
		cands := byTier[tier]
		if len(cands) == 0 {
			continue
		}
		if tier == TierSTUN && req.BypassSTUN {
			continue // Tier 3 is skipped completely: zero STUN packets, zero dials.
		}
		if ctx.Err() != nil {
			break
		}
		if req.OnTierAttempt != nil {
			req.OnTierAttempt(tier, len(cands))
		}
		if tier == TierSTUN && !stunProbed && len(req.STUNServers) > 0 {
			stunProbed = true
			if nat, err := ProbeNAT(ctx, req.STUNServers, req.STUNLocalPort); err == nil {
				res.Report.PublicAddr = nat.PublicAddr
				res.Report.NAT = nat.Classification
				res.Report.NATExplain = nat.Explanation
			} else {
				req.Logger.Warn("netconnect", logx.ErrConnectFailed, "STUN 自探测失败，继续连接阶梯", map[string]any{"error": err.Error()})
			}
		}

		tierTimeout := req.Timeout
		if req.TierTimeouts != nil {
			if override, ok := req.TierTimeouts[tier]; ok && override > 0 {
				tierTimeout = override
			}
		}

		winConn, winRec, attempts := dialTier(ctx, cands, tierTimeout, req.OffSubnetLANTimeout)
		for _, rec := range attempts {
			res.Report.Attempts = append(res.Report.Attempts, rec)
			req.Logger.Info("netconnect", "dial attempt", map[string]any{
				"tier":        rec.Tier.String(),
				"addr":        rec.Addr,
				"ok":          rec.Err == nil,
				"duration_ms": rec.Duration.Milliseconds(),
			})
		}
		if winConn != nil {
			res.Conn = winConn
			res.Tier = winRec.Tier
			res.Addr = winRec.Addr
			res.DialDuration = winRec.Duration
			return res, nil
		}
	}

	return res, buildAllFailedError(&res.Report)
}

// dialTier dials all candidates belonging to the same priority tier.
// Single-candidate tiers dial directly; multi-candidate tiers race in parallel
// and cancel remaining dials immediately upon the first success (turning a
// dead primary IPv6 + live secondary IPv6 from ~10.3s into ~0.3s).
func dialTier(ctx context.Context, cands []Candidate, timeout, offSubnetLANTimeout time.Duration) (net.Conn, AttemptRecord, []AttemptRecord) {
	effectiveTimeout := func(c Candidate) time.Duration {
		t := timeout
		if c.Tier == TierLANDirect && offSubnetLANTimeout > 0 && offSubnetLANTimeout < t {
			if host, _, err := net.SplitHostPort(c.Addr); err == nil {
				if ip := net.ParseIP(host); ip != nil && !platform.IsLocalLANReachable(ip) {
					return offSubnetLANTimeout
				}
			}
		}
		return t
	}

	if len(cands) == 1 {
		conn, rec := dialCandidate(ctx, cands[0], effectiveTimeout(cands[0]))
		if rec.Err != nil && conn != nil {
			_ = conn.Close()
			conn = nil
		}
		return conn, rec, []AttemptRecord{rec}
	}

	tierCtx, tierCancel := context.WithCancel(ctx)
	defer tierCancel()

	attempts := make([]AttemptRecord, len(cands))
	var (
		mu      sync.Mutex
		winConn net.Conn
		winRec  AttemptRecord
		wg      sync.WaitGroup
	)

	for i, cand := range cands {
		wg.Add(1)
		go func(idx int, c Candidate) {
			defer wg.Done()
			conn, rec := dialCandidate(tierCtx, c, effectiveTimeout(c))
			attempts[idx] = rec
			if rec.Err != nil {
				if conn != nil {
					_ = conn.Close()
				}
				return
			}
			mu.Lock()
			if winConn == nil {
				winConn = conn
				winRec = rec
				mu.Unlock()
				tierCancel()
				return
			}
			mu.Unlock()
			_ = conn.Close()
		}(i, cand)
	}
	wg.Wait()
	return winConn, winRec, attempts
}

// dialCandidate performs one TCP dial bounded by timeout.
func dialCandidate(ctx context.Context, c Candidate, timeout time.Duration) (net.Conn, AttemptRecord) {
	start := time.Now()
	dctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var d net.Dialer
	conn, err := d.DialContext(dctx, "tcp", c.Addr)
	return conn, AttemptRecord{Tier: c.Tier, Addr: c.Addr, Err: err, Duration: time.Since(start)}
}

// orderCandidates filters invalid entries and groups them strictly by tier.
func orderCandidates(req DialRequest) []Candidate {
	out := make([]Candidate, 0, len(req.Candidates))
	for _, c := range req.Candidates {
		if strings.TrimSpace(c.Addr) == "" {
			continue
		}
		switch c.Tier {
		case TierIPv6Direct, TierLANDirect, TierSTUN, TierManual:
			out = append(out, c)
		default:
			continue
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Tier < out[j].Tier })
	return out
}

// buildAllFailedError produces the E-2004 AppError with actionable Chinese hints.
func buildAllFailedError(report *DialReport) error {
	if len(report.Attempts) == 0 {
		return logx.NewError(logx.ErrConnectFailed,
			"未提供任何可用的连接候选地址",
			"请至少提供一个 IPv6、局域网、STUN 或手动地址后再发起连接",
			nil)
	}

	attempted := map[Tier]bool{}
	for _, a := range report.Attempts {
		attempted[a.Tier] = true
	}

	var hints []string
	if attempted[TierIPv6Direct] {
		hints = append(hints, "IPv6 直连失败：请确认两端设备都已开启 IPv6，并检查路由器/系统 IPv6 防火墙是否放行目标端口")
	}
	if attempted[TierLANDirect] {
		hints = append(hints, "局域网直连失败：请确认两台设备连接的是同一个 Wi-Fi / 局域网")
	}
	if attempted[TierSTUN] {
		if report.NAT == NATSymmetric {
			hints = append(hints, "STUN 公网直连失败：检测到对称 NAT（移动数据/蜂窝网络常见），无法直接打洞穿透，请改用 IPv6 直连或手动端口映射")
		} else {
			hints = append(hints, "STUN 公网直连失败：对方公网地址不可达，可能被运营商 NAT 隔离，请改用 IPv6 直连或手动端口映射")
		}
	}
	if attempted[TierManual] {
		hints = append(hints, "手动地址连接失败：请确认对方拥有公网 IP 或已在路由器上做端口映射，并检查防火墙是否放行该端口")
	}

	msg := "所有连接方式均失败：" + strings.Join(hints, "；")
	suggestion := "建议改用同一 Wi-Fi，或开启路由器 IPv6 防火墙放行，或手动配置端口映射后重试"
	cause := report.Attempts[len(report.Attempts)-1].Err
	return logx.NewError(logx.ErrConnectFailed, msg, suggestion, cause)
}
