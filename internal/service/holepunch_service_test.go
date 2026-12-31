package service

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"synack/internal/connectcode"
	"synack/internal/handshake"
	"synack/internal/manifest"
)

// startLocalMockMQTT spins up an offline loopback MQTT 3.1.1 broker so the
// full service-layer E2EE rendezvous + UDP/QUIC hole-punching + 12-digit
// verification + bidirectional 4-stream transfer test runs with zero external traffic.
func startLocalMockMQTT(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("mock mqtt listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	var (
		mu   sync.Mutex
		subs = make(map[string][]net.Conn)
	)

	readPkt := func(br *bufio.Reader) (byte, []byte, error) {
		pt, err := br.ReadByte()
		if err != nil {
			return 0, nil, err
		}
		mult, rem := 1, 0
		for i := 0; i < 4; i++ {
			b, err := br.ReadByte()
			if err != nil {
				return 0, nil, err
			}
			rem += int(b&0x7F) * mult
			if b&0x80 == 0 {
				break
			}
			mult *= 128
		}
		buf := make([]byte, rem)
		if rem > 0 {
			if _, err := io.ReadFull(br, buf); err != nil {
				return 0, nil, err
			}
		}
		return pt, buf, nil
	}

	encodeLen := func(b *bytes.Buffer, n int) {
		for {
			enc := byte(n % 128)
			n /= 128
			if n > 0 {
				enc |= 0x80
			}
			b.WriteByte(enc)
			if n == 0 {
				break
			}
		}
	}

	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				br := bufio.NewReader(conn)
				for {
					pt, payload, err := readPkt(br)
					if err != nil {
						return
					}
					switch pt & 0xF0 {
					case 0x10: // CONNECT
						_, _ = conn.Write([]byte{0x20, 2, 0, 0})
					case 0x80: // SUBSCRIBE
						if len(payload) < 5 {
							return
						}
						tlen := int(binary.BigEndian.Uint16(payload[2:4]))
						topic := string(payload[4 : 4+tlen])
						mu.Lock()
						subs[topic] = append(subs[topic], conn)
						mu.Unlock()
						_, _ = conn.Write([]byte{0x90, 3, payload[0], payload[1], 0})
					case 0x30: // PUBLISH
						if len(payload) < 2 {
							continue
						}
						tlen := int(binary.BigEndian.Uint16(payload[0:2]))
						topic := string(payload[2 : 2+tlen])
						mu.Lock()
						targets := append([]net.Conn(nil), subs[topic]...)
						mu.Unlock()
						var pkt bytes.Buffer
						pkt.WriteByte(0x30)
						encodeLen(&pkt, len(payload))
						pkt.Write(payload)
						for _, dst := range targets {
							_, _ = dst.Write(pkt.Bytes())
						}
					case 0xC0: // PINGREQ
						_, _ = conn.Write([]byte{0xD0, 0})
					case 0xE0: // DISCONNECT
						return
					}
				}
			}(c)
		}
	}()
	return "tcp://" + ln.Addr().String()
}

func TestPersistentSessionOverHolePunchBidirectionalTransfer(t *testing.T) {
	broker := startLocalMockMQTT(t)
	tmp := t.TempDir()

	pcDir := filepath.Join(tmp, "pc_data")
	phoneDir := filepath.Join(tmp, "phone_data")
	pcSave := filepath.Join(tmp, "pc_downloads")
	phoneSave := filepath.Join(tmp, "phone_downloads")

	pcApp, err := NewApp(pcDir)
	if err != nil {
		t.Fatalf("pc NewApp: %v", err)
	}
	defer pcApp.Close()
	pcApp.Config.DeviceName = "Home-PC-Behind-ONT"
	pcApp.Config.SaveDir = pcSave
	pcApp.Config.EnableRendezvous = true
	pcApp.Config.RendezvousServers = []string{broker}

	phoneApp, err := NewApp(phoneDir)
	if err != nil {
		t.Fatalf("phone NewApp: %v", err)
	}
	defer phoneApp.Close()
	phoneApp.Config.DeviceName = "5G-Phone"
	phoneApp.Config.SaveDir = phoneSave
	phoneApp.Config.EnableRendezvous = true
	phoneApp.Config.RendezvousServers = []string{broker}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	var (
		pcVerifyCode    string
		phoneVerifyCode string
		codeMu          sync.Mutex
	)

	listeningCh := make(chan int, 1)
	rxDone := make(chan error, 1)
	go func() {
		_, rerr := pcApp.ListenAndReceive(ctx, ReceiveConfig{
			Discoverable:      false,
			ForceRemoteVerify: true,
			SaveDir:           pcSave,
			Concurrency:       4,
			OnListening: func(_ string, tcpPort int) {
				listeningCh <- tcpPort
			},
			Verify: func(_ context.Context, req handshake.VerifyRequest) (bool, error) {
				codeMu.Lock()
				pcVerifyCode = req.VerificationCode
				codeMu.Unlock()
				return true, nil
			},
			AcceptManifest: func(_ context.Context, _ string, _ manifest.Manifest) (bool, error) {
				return true, nil
			},
		})
		rxDone <- rerr
	}()

	select {
	case <-listeningCh:
	case <-ctx.Done():
		t.Fatalf("listener did not start")
	}

	// Build a Connect Code pointing at an UNREACHABLE TCP port (127.0.0.1:1) to
	// simulate a home ONT firewall blocking inbound TCP, forcing automatic
	// fallback to E2EE rendezvous + UDP/QUIC simultaneous hole punching!
	blockedCode, err := connectcode.Generate(pcApp.Identity, []connectcode.Endpoint{
		{IP: net.IPv4(127, 0, 0, 1), Port: 1},
	}, sessionCapabilities, 5*time.Minute)
	if err != nil {
		t.Fatalf("connectcode.Generate: %v", err)
	}
	if err := pcApp.StartRendezvousForCode(blockedCode, RemoteCodeOptions{
		EnableRendezvous:   true,
		RendezvousServers:  []string{broker},
		AllowLoopbackPunch: true,
	}); err != nil {
		t.Fatalf("StartRendezvousForCode: %v", err)
	}
	codeText, err := blockedCode.EncodeBase32()
	if err != nil {
		t.Fatalf("EncodeBase32: %v", err)
	}

	// Phone dials PC using ConnectPersistentWithCode -> TCP 127.0.0.1:1 fails ->
	// auto E2EE rendezvous -> UDP/QUIC hole punch -> 12-digit verify -> paired session!
	sessInfo, err := phoneApp.ConnectPersistentWithCode(ctx, codeText, SessionConnectConfig{
		BypassSTUN:         true,
		RendezvousServers:  []string{broker},
		AllowLoopbackPunch: true,
		SaveDir:            phoneSave,
		Concurrency:        4,
		AcceptManifest: func(_ context.Context, _ string, _ manifest.Manifest) (bool, error) {
			return true, nil
		},
	}, func(_ context.Context, req handshake.VerifyRequest) (bool, error) {
		codeMu.Lock()
		phoneVerifyCode = req.VerificationCode
		codeMu.Unlock()
		return true, nil
	})
	if err != nil {
		t.Fatalf("ConnectPersistentWithCode via hole punch failed: %v", err)
	}

	codeMu.Lock()
	if pcVerifyCode == "" || pcVerifyCode != phoneVerifyCode {
		t.Fatalf("12-digit verification code mismatch: pc=%q phone=%q", pcVerifyCode, phoneVerifyCode)
	}
	codeMu.Unlock()

	if sessInfo.ConnectionTier != "UDP打洞穿透(QUIC)" && sessInfo.ConnectionTier != "IPv6打洞穿透(QUIC)" {
		t.Fatalf("expected QUIC hole-punch tier, got %q", sessInfo.ConnectionTier)
	}

	// Wait briefly until PC side registers paired session.
	deadline := time.Now().Add(3 * time.Second)
	for pcApp.ActiveSessionInfo() == nil && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if pcApp.ActiveSessionInfo() == nil {
		t.Fatal("PC did not register active paired session")
	}

	// Transfer 1: Phone -> PC over the punched QUIC tunnel (4 concurrent streams!).
	src1 := filepath.Join(tmp, "from_phone.bin")
	data1 := bytes.Repeat([]byte("PhoneToPC-QUIC-Punch-"), 6000) // ~126 KB
	if err := os.WriteFile(src1, data1, 0o600); err != nil {
		t.Fatalf("write src1: %v", err)
	}
	if _, err := phoneApp.SendPathsInSession(ctx, []string{src1}, SendConfig{Concurrency: 4}); err != nil {
		t.Fatalf("Phone -> PC SendPathsInSession failed: %v", err)
	}
	got1, err := os.ReadFile(filepath.Join(pcSave, "from_phone.bin"))
	if err != nil || !bytes.Equal(got1, data1) {
		t.Fatalf("PC received file mismatch: err=%v len=%d/%d", err, len(got1), len(data1))
	}

	// Transfer 2: PC -> Phone (REVERSE direction over the SAME punched QUIC tunnel!).
	src2 := filepath.Join(tmp, "from_pc.bin")
	data2 := bytes.Repeat([]byte("PCToPhone-Reverse-QUIC-"), 6000) // ~138 KB
	if err := os.WriteFile(src2, data2, 0o600); err != nil {
		t.Fatalf("write src2: %v", err)
	}
	if _, err := pcApp.SendPathsInSession(ctx, []string{src2}, SendConfig{Concurrency: 4}); err != nil {
		t.Fatalf("PC -> Phone SendPathsInSession failed: %v", err)
	}
	got2, err := os.ReadFile(filepath.Join(phoneSave, "from_pc.bin"))
	if err != nil || !bytes.Equal(got2, data2) {
		t.Fatalf("Phone received file mismatch: err=%v len=%d/%d", err, len(got2), len(data2))
	}

	// Clean manual disconnect tears down tunnel cleanly.
	if !phoneApp.DisconnectSession("测试结束手动断开") {
		t.Fatal("DisconnectSession returned false")
	}
	cancel()
	<-rxDone
}
