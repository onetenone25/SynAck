package holepunch

import (
	"bytes"
	"context"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

// statefulSPIFirewall simulates a strict residential ISP ONT/router stateful
// firewall wrapping a UDP socket:
//   - Outbound WriteTo(dst) records dst in the state table and forwards the packet.
//   - Inbound ReadFrom() DROPS every packet whose source address was NOT previously
//     written to by the local peer (exactly reproducing China Mobile's IPv6 SPI
//     firewall blocking unsolicited inbound connections!).
type statefulSPIFirewall struct {
	net.PacketConn
	mu      sync.RWMutex
	allowed map[string]struct{}
	dropped int
}

func newStatefulSPIFirewall(t *testing.T) *statefulSPIFirewall {
	t.Helper()
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("listen udp4: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return &statefulSPIFirewall{
		PacketConn: c,
		allowed:    make(map[string]struct{}),
	}
}

func (f *statefulSPIFirewall) WriteTo(p []byte, addr net.Addr) (int, error) {
	f.mu.Lock()
	f.allowed[addr.String()] = struct{}{}
	f.mu.Unlock()
	return f.PacketConn.WriteTo(p, addr)
}

func (f *statefulSPIFirewall) ReadFrom(p []byte) (int, net.Addr, error) {
	for {
		n, addr, err := f.PacketConn.ReadFrom(p)
		if err != nil {
			return n, addr, err
		}
		f.mu.RLock()
		_, ok := f.allowed[addr.String()]
		f.mu.RUnlock()
		if !ok {
			f.mu.Lock()
			f.dropped++
			f.mu.Unlock()
			continue
		}
		return n, addr, nil
	}
}

func TestSimultaneousHolePunchSingleFirewall(t *testing.T) {
	// Simulates: 5G Phone (open UDP) connecting to Home PC behind strict SPI Firewall!
	pcBehindFW := newStatefulSPIFirewall(t)
	phoneOpen, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("phone listen: %v", err)
	}
	defer phoneOpen.Close()

	var token [16]byte
	for i := range token {
		token[i] = byte(0xA0 + i)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var (
		pcTun, phoneTun *Tunnel
		pcErr, phoneErr error
		wg              sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		pcTun, pcErr = PunchAndEstablishListener(ctx, pcBehindFW, []string{phoneOpen.LocalAddr().String()}, token, nil)
	}()
	go func() {
		defer wg.Done()
		phoneTun, phoneErr = PunchAndEstablishConnector(ctx, phoneOpen, []string{pcBehindFW.LocalAddr().String()}, token, nil)
	}()
	wg.Wait()

	if pcErr != nil {
		t.Fatalf("listener punch failed: %v", pcErr)
	}
	defer pcTun.Close()
	if phoneErr != nil {
		t.Fatalf("connector punch failed: %v", phoneErr)
	}
	defer phoneTun.Close()

	// Verify multiplexed bidirectional streams across the punched QUIC tunnel.
	verifyMultiplexedStreams(t, ctx, phoneTun, pcTun)
}

func TestSimultaneousHolePunchDualFirewalls(t *testing.T) {
	// Simulates: Two home PCs BOTH behind strict stateful SPI firewalls!
	pcA := newStatefulSPIFirewall(t)
	pcB := newStatefulSPIFirewall(t)

	var token [16]byte
	for i := range token {
		token[i] = byte(0x55 + i)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var (
		tunA, tunB *Tunnel
		errA, errB error
		wg         sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		tunA, errA = PunchAndEstablishListener(ctx, pcA, []string{pcB.LocalAddr().String()}, token, nil)
	}()
	go func() {
		defer wg.Done()
		tunB, errB = PunchAndEstablishConnector(ctx, pcB, []string{pcA.LocalAddr().String()}, token, nil)
	}()
	wg.Wait()

	if errA != nil {
		t.Fatalf("pcA dual-firewall punch failed: %v", errA)
	}
	defer tunA.Close()
	if errB != nil {
		t.Fatalf("pcB dual-firewall punch failed: %v", errB)
	}
	defer tunB.Close()

	verifyMultiplexedStreams(t, ctx, tunB, tunA)
}

func TestForgedPunchTokenIgnored(t *testing.T) {
	c1, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("c1: %v", err)
	}
	defer c1.Close()
	attacker, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("attacker: %v", err)
	}
	defer attacker.Close()

	var realToken, badToken [16]byte
	realToken[0] = 0x11
	badToken[0] = 0x22

	// Attacker blasts forged ACK packets with wrong token.
	go func() {
		pkt := encodeProbe(probeACK, badToken)
		for i := 0; i < 10; i++ {
			_, _ = attacker.WriteTo(pkt, c1.LocalAddr())
			time.Sleep(30 * time.Millisecond)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
	defer cancel()
	_, _, err = runPunch(ctx, c1, []string{attacker.LocalAddr().String()}, realToken, "listener", nil)
	if err == nil {
		t.Fatal("expected forged punch token to be rejected")
	}
}

func verifyMultiplexedStreams(t *testing.T, ctx context.Context, connector, listener *Tunnel) {
	t.Helper()
	const numStreams = 4
	payload := bytes.Repeat([]byte("SynAck-QUIC-Punched-Stream-"), 1024)

	var wg sync.WaitGroup
	// Listener accepts 4 concurrent streams and echoes back.
	wg.Add(1)
	go func() {
		defer wg.Done()
		var swg sync.WaitGroup
		for i := 0; i < numStreams; i++ {
			st, err := listener.AcceptStream(ctx)
			if err != nil {
				t.Errorf("AcceptStream %d: %v", i, err)
				return
			}
			swg.Add(1)
			go func(c net.Conn) {
				defer swg.Done()
				defer c.Close()
				data, err := io.ReadAll(c)
				if err != nil {
					t.Errorf("listener read: %v", err)
					return
				}
				if _, err := c.Write(data); err != nil {
					t.Errorf("listener write: %v", err)
				}
			}(st)
		}
		swg.Wait()
	}()

	// Connector opens 4 concurrent streams and verifies round-trip echo.
	var cwg sync.WaitGroup
	for i := 0; i < numStreams; i++ {
		cwg.Add(1)
		go func(idx int) {
			defer cwg.Done()
			st, err := connector.OpenStream(ctx)
			if err != nil {
				t.Errorf("OpenStream %d: %v", idx, err)
				return
			}
			defer st.Close()
			if _, err := st.Write(payload); err != nil {
				t.Errorf("connector write %d: %v", idx, err)
				return
			}
			// Half-close write side via underlying stream to signal EOF to ReadAll.
			_ = st.(*streamConn).stream.Close()
			got, err := io.ReadAll(st)
			if err != nil {
				t.Errorf("connector read %d: %v", idx, err)
				return
			}
			if !bytes.Equal(got, payload) {
				t.Errorf("stream %d payload mismatch: got %d bytes", idx, len(got))
			}
		}(i)
	}
	cwg.Wait()
	wg.Wait()
}
