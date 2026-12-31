package netconnect

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"synack/internal/logx"
)

// ---- localhost mock helpers (no real internet traffic) ----

// mockSTUN is an in-process RFC 5389 STUN server on 127.0.0.1 that answers every
// Binding Request with a Binding Success Response carrying a configurable mapped
// address (XOR-MAPPED-ADDRESS or plain MAPPED-ADDRESS), counting received packets.
type mockSTUN struct {
	conn       *net.UDPConn
	addr       string
	mappedIP   net.IP
	mappedPort int
	useXOR     bool
	packets    int32
}

func newMockSTUN(t *testing.T, mappedIP net.IP, mappedPort int, useXOR bool) *mockSTUN {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("listen mock STUN: %v", err)
	}
	s := &mockSTUN{conn: conn, addr: conn.LocalAddr().String(), mappedIP: mappedIP, mappedPort: mappedPort, useXOR: useXOR}
	go s.serve()
	t.Cleanup(func() { _ = conn.Close() })
	return s
}

func (s *mockSTUN) serve() {
	buf := make([]byte, 1500)
	for {
		n, src, err := s.conn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		atomic.AddInt32(&s.packets, 1)
		if resp := buildSTUNBindingResponse(buf[:n], s.mappedIP, s.mappedPort, s.useXOR); resp != nil {
			_, _ = s.conn.WriteToUDP(resp, src)
		}
	}
}

func (s *mockSTUN) packetCount() int32 { return atomic.LoadInt32(&s.packets) }

// buildSTUNBindingResponse crafts a valid Success Response (header echoed from the
// request, plus one address attribute). Used by both the mock server and mutation tests.
func buildSTUNBindingResponse(req []byte, mappedIP net.IP, mappedPort int, useXOR bool) []byte {
	if len(req) < stunHeaderSize {
		return nil
	}
	txID := req[8:20]
	attrType := uint16(attrMappedAddress)
	if useXOR {
		attrType = attrXorMappedAddress
	}

	var val []byte
	if ip4 := mappedIP.To4(); ip4 != nil {
		val = make([]byte, 8)
		val[1] = 0x01 // IPv4
		binary.BigEndian.PutUint16(val[2:4], uint16(mappedPort))
		copy(val[4:8], ip4)
		if useXOR {
			binary.BigEndian.PutUint16(val[2:4], uint16(mappedPort)^xorPortMask)
			for i := 0; i < 4; i++ {
				val[4+i] ^= magicCookieBytes[i]
			}
		}
	} else {
		val = make([]byte, 20)
		val[1] = 0x02 // IPv6
		binary.BigEndian.PutUint16(val[2:4], uint16(mappedPort))
		copy(val[4:20], mappedIP.To16())
		if useXOR {
			binary.BigEndian.PutUint16(val[2:4], uint16(mappedPort)^xorPortMask)
			for i := 0; i < 4; i++ {
				val[4+i] ^= magicCookieBytes[i]
			}
		}
	}

	out := make([]byte, stunHeaderSize+4+len(val))
	binary.BigEndian.PutUint16(out[0:2], stunBindingSuccess)
	binary.BigEndian.PutUint16(out[2:4], uint16(4+len(val)))
	binary.BigEndian.PutUint32(out[4:8], stunMagicCookie)
	copy(out[8:20], txID)
	binary.BigEndian.PutUint16(out[20:22], attrType)
	binary.BigEndian.PutUint16(out[22:24], uint16(len(val)))
	copy(out[24:], val)
	return out
}

// respondOnce starts a one-shot UDP responder that answers a single Binding Request
// with a (possibly mutated) Binding Success Response.
func respondOnce(t *testing.T, mutate func(resp []byte)) string {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("listen responder: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	go func() {
		buf := make([]byte, 1500)
		n, src, err := conn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		resp := buildSTUNBindingResponse(buf[:n], net.ParseIP("203.0.113.7"), 40000, true)
		if mutate != nil {
			mutate(resp)
		}
		_, _ = conn.WriteToUDP(resp, src)
	}()
	return conn.LocalAddr().String()
}

// startMockTCP starts a 127.0.0.1 TCP listener that accepts and closes connections,
// returning its address and a counter of accepted connections.
func startMockTCP(t *testing.T) (addr string, accepted *int32) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen mock TCP: %v", err)
	}
	var n int32
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			atomic.AddInt32(&n, 1)
			_ = c.Close()
		}
	}()
	t.Cleanup(func() { _ = ln.Close() })
	return ln.Addr().String(), &n
}

// closedAddr returns a 127.0.0.1 host:port that is (almost certainly) not listening,
// so dialing it fails fast with "connection refused".
func closedAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen for closed addr: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func dialUDPClient(t *testing.T) *net.UDPConn {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("listen UDP client: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func stunTestContext(t *testing.T) (context.Context, context.CancelFunc) {
	t.Helper()
	return context.WithTimeout(context.Background(), 5*time.Second)
}

// waitFor polls cond until it returns true or the timeout elapses. It avoids
// races with a mock listener's async Accept goroutine.
func waitFor(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not met within timeout")
}

// ---- QuerySTUN tests ----

func TestQuerySTUNXORMappedIPv4(t *testing.T) {
	srv := newMockSTUN(t, net.ParseIP("203.0.113.7"), 45678, true)
	ctx, cancel := stunTestContext(t)
	defer cancel()

	got, err := QuerySTUN(ctx, dialUDPClient(t), srv.addr)
	if err != nil {
		t.Fatalf("QuerySTUN: %v", err)
	}
	if !got.IP.Equal(net.ParseIP("203.0.113.7")) {
		t.Fatalf("mapped IP = %v, want 203.0.113.7", got.IP)
	}
	if got.Port != 45678 {
		t.Fatalf("mapped port = %d, want 45678", got.Port)
	}
}

func TestQuerySTUNXORMappedIPv6(t *testing.T) {
	want := net.ParseIP("2001:db8::1234:5678")
	srv := newMockSTUN(t, want, 33445, true)
	ctx, cancel := stunTestContext(t)
	defer cancel()

	got, err := QuerySTUN(ctx, dialUDPClient(t), srv.addr)
	if err != nil {
		t.Fatalf("QuerySTUN: %v", err)
	}
	if !got.IP.Equal(want) {
		t.Fatalf("mapped IP = %v, want %v", got.IP, want)
	}
	if got.Port != 33445 {
		t.Fatalf("mapped port = %d, want 33445", got.Port)
	}
}

func TestQuerySTUNMappedAddressFallback(t *testing.T) {
	srv := newMockSTUN(t, net.ParseIP("198.51.100.9"), 53000, false)
	ctx, cancel := stunTestContext(t)
	defer cancel()

	got, err := QuerySTUN(ctx, dialUDPClient(t), srv.addr)
	if err != nil {
		t.Fatalf("QuerySTUN: %v", err)
	}
	if !got.IP.Equal(net.ParseIP("198.51.100.9")) || got.Port != 53000 {
		t.Fatalf("got %v:%d, want 198.51.100.9:53000", got.IP, got.Port)
	}
}

func TestQuerySTUNRejectsBadTransactionID(t *testing.T) {
	addr := respondOnce(t, func(resp []byte) {
		for i := 8; i < 20; i++ {
			resp[i] = 0x00
		}
	})
	ctx, cancel := stunTestContext(t)
	defer cancel()
	if _, err := QuerySTUN(ctx, dialUDPClient(t), addr); err == nil {
		t.Fatal("expected error for mismatched transaction ID")
	}
}

func TestQuerySTUNRejectsBadMagicCookie(t *testing.T) {
	addr := respondOnce(t, func(resp []byte) {
		binary.BigEndian.PutUint32(resp[4:8], 0)
	})
	ctx, cancel := stunTestContext(t)
	defer cancel()
	if _, err := QuerySTUN(ctx, dialUDPClient(t), addr); err == nil {
		t.Fatal("expected error for mismatched magic cookie")
	}
}

// ---- ProbeNAT tests ----

func TestProbeNATSymmetric(t *testing.T) {
	s1 := newMockSTUN(t, net.ParseIP("203.0.113.7"), 40000, true)
	s2 := newMockSTUN(t, net.ParseIP("203.0.113.7"), 41000, true)
	ctx, cancel := stunTestContext(t)
	defer cancel()

	res, err := ProbeNAT(ctx, []string{s1.addr, s2.addr}, 0)
	if err != nil {
		t.Fatalf("ProbeNAT: %v", err)
	}
	if res.Classification != NATSymmetric {
		t.Fatalf("classification = %v, want NATSymmetric", res.Classification)
	}
	if !strings.Contains(res.Explanation, "对称") {
		t.Fatalf("explanation missing symmetric NAT wording: %q", res.Explanation)
	}
}

func TestProbeNATOpenOrCone(t *testing.T) {
	s1 := newMockSTUN(t, net.ParseIP("203.0.113.7"), 40000, true)
	s2 := newMockSTUN(t, net.ParseIP("203.0.113.7"), 40000, true)
	ctx, cancel := stunTestContext(t)
	defer cancel()

	res, err := ProbeNAT(ctx, []string{s1.addr, s2.addr}, 0)
	if err != nil {
		t.Fatalf("ProbeNAT: %v", err)
	}
	if res.Classification != NATOpenOrCone {
		t.Fatalf("classification = %v, want NATOpenOrCone", res.Classification)
	}
	if res.MappedPort != 40000 {
		t.Fatalf("mapped port = %d, want 40000", res.MappedPort)
	}
}

func TestProbeNATUnavailable(t *testing.T) {
	ctx, cancel := stunTestContext(t)
	defer cancel()
	res, err := ProbeNAT(ctx, []string{closedAddr(t)}, 0)
	if err != nil {
		t.Fatalf("ProbeNAT: %v", err)
	}
	if res.Classification != NATUnavailable {
		t.Fatalf("classification = %v, want NATUnavailable", res.Classification)
	}
}

// ---- Dial ladder tests ----

func TestDialLadderStrictOrder(t *testing.T) {
	// The tier FIELD (not the input slice order) drives dial order.
	// We feed candidates in reverse and expect Tier 1 to win on the first attempt.
	tier1Addr, tier1Accepted := startMockTCP(t)
	tier2Addr, tier2Accepted := startMockTCP(t)
	tier4Addr, tier4Accepted := startMockTCP(t)

	req := DialRequest{
		Candidates: []Candidate{
			{Tier: TierManual, Addr: tier4Addr},
			{Tier: TierLANDirect, Addr: tier2Addr},
			{Tier: TierIPv6Direct, Addr: tier1Addr},
		},
		BypassSTUN: true,
	}
	res, err := DialWithLadder(context.Background(), req)
	if err != nil {
		t.Fatalf("DialWithLadder: %v", err)
	}
	if res.Tier != TierIPv6Direct {
		t.Fatalf("chosen tier = %v, want TierIPv6Direct", res.Tier)
	}
	if len(res.Report.Attempts) != 1 {
		t.Fatalf("attempts = %d, want 1", len(res.Report.Attempts))
	}
	if res.Report.Attempts[0].Tier != TierIPv6Direct {
		t.Fatalf("first attempt tier = %v, want TierIPv6Direct", res.Report.Attempts[0].Tier)
	}
	waitFor(t, time.Second, func() bool { return atomic.LoadInt32(tier1Accepted) == 1 })
	if atomic.LoadInt32(tier2Accepted) != 0 || atomic.LoadInt32(tier4Accepted) != 0 {
		t.Fatalf("lower tiers must not be dialed, t2=%d t4=%d", atomic.LoadInt32(tier2Accepted), atomic.LoadInt32(tier4Accepted))
	}
}

func TestDialLadderOrderAfterIPv6Fails(t *testing.T) {
	lanAddr, _ := startMockTCP(t)
	ipv6Dead := closedAddr(t)

	req := DialRequest{
		Candidates: []Candidate{
			{Tier: TierLANDirect, Addr: lanAddr},
			{Tier: TierIPv6Direct, Addr: ipv6Dead},
		},
		BypassSTUN: true,
	}
	res, err := DialWithLadder(context.Background(), req)
	if err != nil {
		t.Fatalf("expected success via LAN: %v", err)
	}
	if res.Tier != TierLANDirect {
		t.Fatalf("chosen tier = %v, want TierLANDirect", res.Tier)
	}
	if len(res.Report.Attempts) != 2 {
		t.Fatalf("attempts = %d, want 2", len(res.Report.Attempts))
	}
	if res.Report.Attempts[0].Tier != TierIPv6Direct || res.Report.Attempts[0].Err == nil {
		t.Fatalf("first attempt must be a failed Tier 1, got %+v", res.Report.Attempts[0])
	}
	if res.Report.Attempts[1].Tier != TierLANDirect || res.Report.Attempts[1].Err != nil {
		t.Fatalf("second attempt must be a successful Tier 2, got %+v", res.Report.Attempts[1])
	}
}

func TestDialLadderBypassSTUNSkipsTier3(t *testing.T) {
	stunSrv := newMockSTUN(t, net.ParseIP("203.0.113.7"), 40000, true)
	stunTierAddr, stunAccepted := startMockTCP(t)
	manualAddr, _ := startMockTCP(t)

	req := DialRequest{
		Candidates: []Candidate{
			{Tier: TierIPv6Direct, Addr: closedAddr(t)},
			{Tier: TierLANDirect, Addr: closedAddr(t)},
			{Tier: TierSTUN, Addr: stunTierAddr},
			{Tier: TierManual, Addr: manualAddr},
		},
		STUNServers: []string{stunSrv.addr},
		BypassSTUN:  true,
	}
	res, err := DialWithLadder(context.Background(), req)
	if err != nil {
		t.Fatalf("expected success via manual tier: %v", err)
	}
	if res.Tier != TierManual {
		t.Fatalf("chosen tier = %v, want TierManual", res.Tier)
	}
	for _, a := range res.Report.Attempts {
		if a.Tier == TierSTUN {
			t.Fatalf("Tier 3 must be skipped when BypassSTUN=true, got attempt %+v", a)
		}
	}
	if got := atomic.LoadInt32(stunAccepted); got != 0 {
		t.Fatalf("Tier 3 TCP endpoint must not be dialed, got %d accepts", got)
	}
	if got := stunSrv.packetCount(); got != 0 {
		t.Fatalf("BypassSTUN must send zero STUN packets, got %d", got)
	}
}

func TestDialLadderSTUNTierProbesAndDials(t *testing.T) {
	stunSrv := newMockSTUN(t, net.ParseIP("203.0.113.7"), 40000, true)
	stunTierAddr, stunAccepted := startMockTCP(t)
	manualAddr, _ := startMockTCP(t)

	req := DialRequest{
		Candidates: []Candidate{
			{Tier: TierIPv6Direct, Addr: closedAddr(t)},
			{Tier: TierLANDirect, Addr: closedAddr(t)},
			{Tier: TierSTUN, Addr: stunTierAddr},
			{Tier: TierManual, Addr: manualAddr},
		},
		STUNServers: []string{stunSrv.addr},
		BypassSTUN:  false,
	}
	res, err := DialWithLadder(context.Background(), req)
	if err != nil {
		t.Fatalf("expected success via STUN tier: %v", err)
	}
	if res.Tier != TierSTUN {
		t.Fatalf("chosen tier = %v, want TierSTUN", res.Tier)
	}
	waitFor(t, time.Second, func() bool { return atomic.LoadInt32(stunAccepted) == 1 })
	if stunSrv.packetCount() == 0 {
		t.Fatal("STUN self-probe should have sent at least one packet")
	}
	if res.Report.PublicAddr == "" || res.Report.NAT == "" {
		t.Fatalf("report missing STUN probe result: %+v", res.Report)
	}
}

func TestDialLadderAllFailReturnsAppError(t *testing.T) {
	req := DialRequest{
		Candidates: []Candidate{
			{Tier: TierIPv6Direct, Addr: closedAddr(t)},
			{Tier: TierLANDirect, Addr: closedAddr(t)},
			{Tier: TierManual, Addr: closedAddr(t)},
		},
		BypassSTUN: true,
	}
	res, err := DialWithLadder(context.Background(), req)
	if err == nil {
		t.Fatal("expected error on all-tiers failure")
	}
	var appErr *logx.AppError
	if !errors.As(err, &appErr) {
		t.Fatalf("expected *logx.AppError, got %T", err)
	}
	if appErr.Code != logx.ErrConnectFailed {
		t.Fatalf("code = %s, want %s", appErr.Code, logx.ErrConnectFailed)
	}
	for _, want := range []string{"IPv6", "局域网", "手动"} {
		if !strings.Contains(appErr.Message, want) {
			t.Fatalf("message missing actionable hint %q: %q", want, appErr.Message)
		}
	}
	if res == nil || len(res.Report.Attempts) != 3 {
		t.Fatalf("expected 3 recorded attempts, got %+v", res)
	}
}

func TestDialLadderAllFailSymmetricNATHint(t *testing.T) {
	s1 := newMockSTUN(t, net.ParseIP("203.0.113.7"), 40000, true)
	s2 := newMockSTUN(t, net.ParseIP("203.0.113.7"), 41000, true)
	req := DialRequest{
		Candidates: []Candidate{
			{Tier: TierIPv6Direct, Addr: closedAddr(t)},
			{Tier: TierLANDirect, Addr: closedAddr(t)},
			{Tier: TierSTUN, Addr: closedAddr(t)},
			{Tier: TierManual, Addr: closedAddr(t)},
		},
		STUNServers: []string{s1.addr, s2.addr},
		BypassSTUN:  false,
	}
	res, err := DialWithLadder(context.Background(), req)
	if err == nil {
		t.Fatal("expected error on all-tiers failure")
	}
	var appErr *logx.AppError
	if !errors.As(err, &appErr) {
		t.Fatalf("expected *logx.AppError, got %T", err)
	}
	if !strings.Contains(appErr.Message, "对称 NAT") {
		t.Fatalf("expected symmetric NAT hint in message: %q", appErr.Message)
	}
	if res == nil || res.Report.NAT != NATSymmetric {
		t.Fatalf("report should classify NAT as symmetric, got %+v", res)
	}
}

func TestDialLadderIPv6Loopback(t *testing.T) {
	ln, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skipf("IPv6 loopback unavailable: %v", err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()

	req := DialRequest{
		Candidates: []Candidate{{Tier: TierIPv6Direct, Addr: ln.Addr().String()}},
		BypassSTUN: true,
	}
	res, err := DialWithLadder(context.Background(), req)
	if err != nil {
		t.Fatalf("IPv6 loopback dial failed: %v", err)
	}
	if res.Tier != TierIPv6Direct {
		t.Fatalf("chosen tier = %v, want TierIPv6Direct", res.Tier)
	}
}

func TestDialLadderSameTierParallelRace(t *testing.T) {
	// Put a dead/blackhole-style address (or non-routable TEST-NET) first and a live
	// listener second inside TierIPv6Direct, plus a live TierLANDirect listener.
	// Parallel racing within Tier 1 must connect to the live Tier 1 candidate quickly
	// without waiting for the slow first candidate's full timeout, and NEVER touch Tier 2.
	liveT1, t1Accepted := startMockTCP(t)
	liveT2, t2Accepted := startMockTCP(t)

	// 192.0.2.1 (RFC 5737 TEST-NET-1) drops SYNs on most stacks (or refuses fast);
	// either way a 2s timeout ensures serial dialing on blackhole would take ~2s
	// whereas parallel racing wins in milliseconds.
	start := time.Now()
	res, err := DialWithLadder(context.Background(), DialRequest{
		Candidates: []Candidate{
			{Tier: TierIPv6Direct, Addr: "192.0.2.1:65432"},
			{Tier: TierIPv6Direct, Addr: liveT1},
			{Tier: TierLANDirect, Addr: liveT2},
		},
		BypassSTUN: true,
		Timeout:    2 * time.Second,
	})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("DialWithLadder failed: %v", err)
	}
	defer res.Conn.Close()
	if res.Tier != TierIPv6Direct || res.Addr != liveT1 {
		t.Fatalf("got tier=%v addr=%s, want TierIPv6Direct / %s", res.Tier, res.Addr, liveT1)
	}
	if elapsed > 1200*time.Millisecond {
		t.Fatalf("same-tier parallel race took too long: %v (expected < 1.2s)", elapsed)
	}
	waitFor(t, time.Second, func() bool { return atomic.LoadInt32(t1Accepted) == 1 })
	if atomic.LoadInt32(t2Accepted) != 0 {
		t.Fatalf("lower tier must not be dialed when Tier 1 succeeded, got %d", atomic.LoadInt32(t2Accepted))
	}
}
