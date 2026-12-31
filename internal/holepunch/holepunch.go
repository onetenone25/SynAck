// Package holepunch implements simultaneous UDP hole punching across stateful
// IPv6/IPv4 firewalls (such as residential ISP ONT/router SPI firewalls) and
// upgrades the punched UDP socket in-place to a multiplexed QUIC (TLS 1.3)
// transport carrying standard net.Conn streams for SynAck's handshake,
// persistent bidirectional session, and parallel transfer engine.
//
// Security guarantees:
//   - Every punch probe carries a 16-byte BLAKE3-derived session PunchToken
//     verified in constant time; forged or stray UDP packets are silently dropped.
//   - Target fan-out is strictly capped (max 4 targets), rate-limited (~150ms
//     interval), and bounded to 8s to eliminate UDP reflection/amplification risk.
//   - Transport encryption uses QUIC TLS 1.3 with ephemeral X25519 keys, and
//     SynAck's full Ed25519 + 12-digit verification handshake still runs on top
//     without any downgrade or bypass.
package holepunch

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"math/big"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quic-go/quic-go"

	"synack/internal/logx"
	"synack/internal/netconnect"
	"synack/internal/platform"
	"synack/internal/rendezvous"
)

const (
	quicALPN           = "synack-quic-v1"
	punchProbeInterval = 150 * time.Millisecond
	punchMaxDuration   = 8 * time.Second
	quicHandshakeWait  = 8 * time.Second
)

var (
	punchMagic = [4]byte{'S', 'Y', 'N', 'P'}
	probeSYN   = byte(0x01)
	probeACK   = byte(0x02)
)

const probePacketSize = 4 + 1 + 16 // magic + kind + 16B token = 21 bytes

// Tunnel wraps a punched UDP socket upgraded in-place to a multiplexed QUIC
// connection. Multiple concurrent net.Conn streams share the single punched
// firewall pinhole (control stream + parallel data streams).
type Tunnel struct {
	qconn   *quic.Conn
	tr      *quic.Transport
	pconn   net.PacketConn
	ln      *quic.Listener
	closeMu sync.Mutex
	closed  bool
}

// OpenStream opens a new bidirectional QUIC stream wrapped as a net.Conn.
func (t *Tunnel) OpenStream(ctx context.Context) (net.Conn, error) {
	st, err := t.qconn.OpenStreamSync(ctx)
	if err != nil {
		return nil, err
	}
	return &streamConn{
		stream: st,
		local:  t.qconn.LocalAddr(),
		remote: t.qconn.RemoteAddr(),
	}, nil
}

// AcceptStream waits for the peer to open a new bidirectional QUIC stream.
func (t *Tunnel) AcceptStream(ctx context.Context) (net.Conn, error) {
	st, err := t.qconn.AcceptStream(ctx)
	if err != nil {
		return nil, err
	}
	return &streamConn{
		stream: st,
		local:  t.qconn.LocalAddr(),
		remote: t.qconn.RemoteAddr(),
	}, nil
}

// RemoteAddr returns the punched remote UDP endpoint.
func (t *Tunnel) RemoteAddr() net.Addr {
	return t.qconn.RemoteAddr()
}

// LocalAddr returns the local UDP endpoint.
func (t *Tunnel) LocalAddr() net.Addr {
	return t.qconn.LocalAddr()
}

// Context returns the underlying QUIC connection context.
func (t *Tunnel) Context() context.Context {
	return t.qconn.Context()
}

// Close tears down the QUIC connection, listener, transport, and UDP socket.
func (t *Tunnel) Close() error {
	t.closeMu.Lock()
	if t.closed {
		t.closeMu.Unlock()
		return nil
	}
	t.closed = true
	t.closeMu.Unlock()

	if t.qconn != nil {
		_ = t.qconn.CloseWithError(0, "session closed")
	}
	if t.ln != nil {
		_ = t.ln.Close()
	}
	if t.tr != nil {
		_ = t.tr.Close()
	}
	if t.pconn != nil {
		return t.pconn.Close()
	}
	return nil
}

// streamConn adapts *quic.Stream to net.Conn cleanly.
type streamConn struct {
	stream *quic.Stream
	local  net.Addr
	remote net.Addr
}

func (s *streamConn) Read(p []byte) (int, error)         { return s.stream.Read(p) }
func (s *streamConn) Write(p []byte) (int, error)        { return s.stream.Write(p) }
func (s *streamConn) LocalAddr() net.Addr                { return s.local }
func (s *streamConn) RemoteAddr() net.Addr               { return s.remote }
func (s *streamConn) SetDeadline(t time.Time) error      { return s.stream.SetDeadline(t) }
func (s *streamConn) SetReadDeadline(t time.Time) error  { return s.stream.SetReadDeadline(t) }
func (s *streamConn) SetWriteDeadline(t time.Time) error { return s.stream.SetWriteDeadline(t) }

func (s *streamConn) Close() error {
	// Gracefully finish the write side (FIN, preserving flushed TLS records)
	// and cancel reads so any blocked reader unblocks immediately.
	s.stream.CancelRead(0)
	return s.stream.Close()
}

// OpenPunchSocket binds an ephemeral UDP socket matching the preferred address
// family: "udp6" when global IPv6 is preferred/available, or "udp4" otherwise.
func OpenPunchSocket(preferIPv6 bool) (*net.UDPConn, string, error) {
	if preferIPv6 {
		if c, err := net.ListenUDP("udp6", &net.UDPAddr{IP: net.IPv6zero, Port: 0}); err == nil {
			return c, "udp6", nil
		}
	}
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: 0})
	if err != nil {
		return nil, "", err
	}
	return c, "udp4", nil
}

// CollectLocalUDPEndpoints builds up to rendezvous.MaxSignalEndpoints sanitized
// UDP host:port candidates bound to conn's actual local port. For udp4 sockets,
// an optional STUN binding query on the SAME socket discovers the NAT-mapped
// public IPv4:Port for cone-NAT hole punching.
func CollectLocalUDPEndpoints(ctx context.Context, conn *net.UDPConn, network string, stunServers []string, bypassSTUN bool) []string {
	if conn == nil {
		return nil
	}
	laddr, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok || laddr.Port <= 0 {
		return nil
	}
	port := laddr.Port
	var raw []string

	addrs, err := platform.EnumerateLocalAddresses()
	if err == nil {
		// Global IPv6 first for udp6 sockets.
		if network == "udp6" {
			for _, a := range addrs {
				if a.IsVirtual || !a.IsIPv6 || !a.IsGlobal {
					continue
				}
				raw = append(raw, net.JoinHostPort(a.IP.String(), strconv.Itoa(port)))
			}
		} else {
			// For udp4, query STUN on THIS exact UDP socket so the NAT mapping
			// matches the socket we will immediately punch with.
			if !bypassSTUN {
				servers := stunServers
				if len(servers) == 0 {
					servers = netconnect.DefaultSTUNServers
				}
				for _, srv := range servers {
					qctx, qcancel := context.WithTimeout(ctx, 2*time.Second)
					mapped, qerr := netconnect.QuerySTUN(qctx, conn, srv)
					qcancel()
					if qerr == nil && mapped != nil && mapped.IP != nil && mapped.Port > 0 {
						raw = append(raw, net.JoinHostPort(mapped.IP.String(), strconv.Itoa(mapped.Port)))
						break
					}
				}
			}
			for _, a := range addrs {
				if a.IsVirtual || a.IsIPv6 {
					continue
				}
				if a.IsGlobal {
					raw = append(raw, net.JoinHostPort(a.IP.String(), strconv.Itoa(port)))
				}
			}
			for _, a := range addrs {
				if a.IsVirtual || a.IsIPv6 || a.IsGlobal {
					continue
				}
				if platform.IsRFC1918(a.IP) {
					raw = append(raw, net.JoinHostPort(a.IP.String(), strconv.Itoa(port)))
				}
			}
		}
	}
	return rendezvous.SanitizeEndpoints(raw, false)
}

// PunchAndEstablishConnector performs simultaneous UDP hole punching against
// peerEndpoints using udpConn, then dials QUIC over that exact punched socket.
func PunchAndEstablishConnector(
	ctx context.Context,
	udpConn net.PacketConn,
	peerEndpoints []string,
	token [16]byte,
	logger *logx.Logger,
) (*Tunnel, error) {
	if logger == nil {
		logger = logx.NewNop()
	}
	peerAddr, queued, err := runPunch(ctx, udpConn, peerEndpoints, token, "connector", logger)
	if err != nil {
		return nil, err
	}

	// Brief pause so the listener finishes transitioning from punch loop to QUIC Listen.
	select {
	case <-time.After(80 * time.Millisecond):
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	pconn := newFilterPacketConn(udpConn, queued)
	tr := &quic.Transport{Conn: pconn}
	tlsCfg := &tls.Config{
		InsecureSkipVerify: true, // Outer transport confidentiality only; peer Ed25519 + 12-digit auth runs inside SynAck handshake.
		MinVersion:         tls.VersionTLS13,
		NextProtos:         []string{quicALPN},
	}

	dctx, cancel := context.WithTimeout(ctx, quicHandshakeWait)
	defer cancel()
	qconn, err := tr.Dial(dctx, peerAddr, tlsCfg, newQUICConfig())
	if err != nil {
		_ = tr.Close()
		return nil, fmt.Errorf("QUIC 穿透握手失败: %w", err)
	}

	return &Tunnel{
		qconn: qconn,
		tr:    tr,
		pconn: pconn,
	}, nil
}

// PunchAndEstablishListener performs simultaneous UDP hole punching against
// peerEndpoints using udpConn, then accepts the peer's QUIC connection on that
// exact punched socket.
func PunchAndEstablishListener(
	ctx context.Context,
	udpConn net.PacketConn,
	peerEndpoints []string,
	token [16]byte,
	logger *logx.Logger,
) (*Tunnel, error) {
	if logger == nil {
		logger = logx.NewNop()
	}
	_, queued, err := runPunch(ctx, udpConn, peerEndpoints, token, "listener", logger)
	if err != nil {
		return nil, err
	}

	tlsCfg, err := generateServerQUICTLSConfig()
	if err != nil {
		return nil, err
	}

	pconn := newFilterPacketConn(udpConn, queued)
	tr := &quic.Transport{Conn: pconn}
	ln, err := tr.Listen(tlsCfg, newQUICConfig())
	if err != nil {
		_ = tr.Close()
		return nil, fmt.Errorf("启动 QUIC 穿透监听失败: %w", err)
	}

	actx, cancel := context.WithTimeout(ctx, quicHandshakeWait)
	defer cancel()
	qconn, err := ln.Accept(actx)
	if err != nil {
		_ = ln.Close()
		_ = tr.Close()
		return nil, fmt.Errorf("等待对方 QUIC 穿透建连超时: %w", err)
	}

	return &Tunnel{
		qconn: qconn,
		tr:    tr,
		pconn: pconn,
		ln:    ln,
	}, nil
}

type bufferedPacket struct {
	data []byte
	addr net.Addr
}

func encodeProbe(kind byte, token [16]byte) []byte {
	pkt := make([]byte, probePacketSize)
	copy(pkt[0:4], punchMagic[:])
	pkt[4] = kind
	copy(pkt[5:21], token[:])
	return pkt
}

func parseProbe(pkt []byte, expectedToken [16]byte) (kind byte, ok bool) {
	if len(pkt) != probePacketSize {
		return 0, false
	}
	if !bytes.Equal(pkt[0:4], punchMagic[:]) {
		return 0, false
	}
	if subtle.ConstantTimeCompare(pkt[5:21], expectedToken[:]) != 1 {
		return 0, false
	}
	k := pkt[4]
	if k != probeSYN && k != probeACK {
		return 0, false
	}
	return k, true
}

func isPunchPacket(pkt []byte) bool {
	return len(pkt) == probePacketSize && bytes.Equal(pkt[0:4], punchMagic[:])
}

func resolveTargets(udpConn net.PacketConn, endpoints []string) []*net.UDPAddr {
	localV6 := false
	if la, ok := udpConn.LocalAddr().(*net.UDPAddr); ok && la.IP != nil {
		localV6 = la.IP.To4() == nil
	}
	var out []*net.UDPAddr
	for _, ep := range endpoints {
		if len(out) >= rendezvous.MaxSignalEndpoints {
			break
		}
		host, portStr, err := net.SplitHostPort(strings.TrimSpace(ep))
		if err != nil {
			continue
		}
		ip := net.ParseIP(host)
		port, err := strconv.Atoi(portStr)
		if ip == nil || err != nil || port <= 0 || port > 65535 {
			continue
		}
		isV6 := ip.To4() == nil
		if isV6 != localV6 {
			continue
		}
		out = append(out, &net.UDPAddr{IP: ip, Port: port})
	}
	return out
}

func runPunch(
	ctx context.Context,
	udpConn net.PacketConn,
	peerEndpoints []string,
	token [16]byte,
	role string,
	logger *logx.Logger,
) (net.Addr, []bufferedPacket, error) {
	targets := resolveTargets(udpConn, peerEndpoints)
	if len(targets) == 0 {
		return nil, nil, errors.New("没有与本机 UDP 协议族匹配的对端打洞候选地址")
	}

	punchCtx, cancel := context.WithTimeout(ctx, punchMaxDuration)
	defer cancel()

	synPkt := encodeProbe(probeSYN, token)
	ackPkt := encodeProbe(probeACK, token)

	var (
		mu       sync.Mutex
		peerAddr net.Addr
		gotSYN   bool
		queued   []bufferedPacket
	)

	sendAllSYN := func() {
		for _, t := range targets {
			_, _ = udpConn.WriteTo(synPkt, t)
		}
	}
	sendACK := func(dst net.Addr) {
		for i := 0; i < 3; i++ {
			_, _ = udpConn.WriteTo(ackPkt, dst)
		}
	}

	// Send the first wave of outbound packets immediately to open our local
	// stateful SPI firewall pinhole right away.
	sendAllSYN()

	stopSender := make(chan struct{})
	var senderWg sync.WaitGroup
	senderWg.Add(1)
	go func() {
		defer senderWg.Done()
		ticker := time.NewTicker(punchProbeInterval)
		defer ticker.Stop()
		for {
			select {
			case <-stopSender:
				return
			case <-punchCtx.Done():
				return
			case <-ticker.C:
				mu.Lock()
				dst := peerAddr
				syn := gotSYN
				mu.Unlock()
				if syn && dst != nil {
					_, _ = udpConn.WriteTo(ackPkt, dst)
				}
				sendAllSYN()
			}
		}
	}()
	defer func() {
		close(stopSender)
		senderWg.Wait()
		_ = udpConn.SetReadDeadline(time.Time{})
	}()

	buf := make([]byte, 2048)
	start := time.Now()
	for {
		if punchCtx.Err() != nil {
			return nil, nil, fmt.Errorf("UDP 同时打洞超时（%s 未收到对端回包）", role)
		}
		_ = udpConn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		n, raddr, err := udpConn.ReadFrom(buf)
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			return nil, nil, err
		}
		pkt := buf[:n]

		if kind, valid := parseProbe(pkt, token); valid {
			mu.Lock()
			if peerAddr == nil {
				peerAddr = raddr
			}
			if kind == probeSYN {
				gotSYN = true
				dst := peerAddr
				mu.Unlock()
				sendACK(dst)
				continue
			}
			// kind == probeACK: bidirectional pinhole confirmed!
			dst := peerAddr
			mu.Unlock()
			sendACK(dst)
			logger.Info("holepunch", "UDP pinhole established", map[string]any{
				"role":        role,
				"peer_addr":   dst.String(),
				"duration_ms": time.Since(start).Milliseconds(),
			})
			return dst, queued, nil
		}

		// If the peer already transitioned to QUIC and sent a QUIC Initial packet
		// from a known punched source, buffer it for quic.Transport and finish!
		if !isPunchPacket(pkt) {
			mu.Lock()
			matched := peerAddr != nil && sameUDPAddr(peerAddr, raddr)
			if !matched {
				for _, t := range targets {
					if sameUDPAddr(t, raddr) {
						matched = true
						peerAddr = raddr
						break
					}
				}
			}
			if matched {
				cp := make([]byte, len(pkt))
				copy(cp, pkt)
				queued = append(queued, bufferedPacket{data: cp, addr: raddr})
				dst := peerAddr
				mu.Unlock()
				logger.Info("holepunch", "UDP pinhole established via early QUIC packet", map[string]any{
					"role":        role,
					"peer_addr":   dst.String(),
					"duration_ms": time.Since(start).Milliseconds(),
				})
				return dst, queued, nil
			}
			mu.Unlock()
		}
	}
}

func sameUDPAddr(a, b net.Addr) bool {
	ua, oka := a.(*net.UDPAddr)
	ub, okb := b.(*net.UDPAddr)
	if !oka || !okb {
		return a.String() == b.String()
	}
	return ua.Port == ub.Port && ua.IP.Equal(ub.IP)
}

// filterPacketConn wraps a net.PacketConn for quic.Transport: replays any
// buffered early QUIC packets and silently drops late stray SYNP punch probes.
type filterPacketConn struct {
	net.PacketConn
	mu     sync.Mutex
	queued []bufferedPacket
}

func newFilterPacketConn(base net.PacketConn, queued []bufferedPacket) *filterPacketConn {
	return &filterPacketConn{
		PacketConn: base,
		queued:     queued,
	}
}

func (f *filterPacketConn) ReadFrom(p []byte) (int, net.Addr, error) {
	f.mu.Lock()
	if len(f.queued) > 0 {
		pkt := f.queued[0]
		f.queued = f.queued[1:]
		f.mu.Unlock()
		n := copy(p, pkt.data)
		return n, pkt.addr, nil
	}
	f.mu.Unlock()

	for {
		n, addr, err := f.PacketConn.ReadFrom(p)
		if err != nil {
			return n, addr, err
		}
		if isPunchPacket(p[:n]) {
			continue
		}
		return n, addr, nil
	}
}

func (f *filterPacketConn) SetReadBuffer(bytes int) error {
	if sb, ok := f.PacketConn.(interface{ SetReadBuffer(int) error }); ok {
		return sb.SetReadBuffer(bytes)
	}
	return nil
}

func (f *filterPacketConn) SetWriteBuffer(bytes int) error {
	if sb, ok := f.PacketConn.(interface{ SetWriteBuffer(int) error }); ok {
		return sb.SetWriteBuffer(bytes)
	}
	return nil
}

func newQUICConfig() *quic.Config {
	return &quic.Config{
		KeepAlivePeriod:    15 * time.Second,
		MaxIdleTimeout:     90 * time.Second,
		MaxIncomingStreams: 64,
	}
}

func generateServerQUICTLSConfig() (*tls.Config, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 62))
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		NotBefore:    time.Now().Add(-time.Minute),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	cert := tls.Certificate{
		Certificate: [][]byte{der},
		PrivateKey:  key,
	}
	return &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS13,
		NextProtos:   []string{quicALPN},
	}, nil
}
