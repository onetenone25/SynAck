package service

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"synack/internal/connectcode"
	"synack/internal/crypto"
	"synack/internal/handshake"
	"synack/internal/logx"
	"synack/internal/manifest"
	"synack/internal/netconnect"
	"synack/internal/platform"
	"synack/internal/protocol"
)

func stage3AppErrCode(t *testing.T, err error) string {
	t.Helper()
	var ae *logx.AppError
	if !errors.As(err, &ae) {
		t.Fatalf("expected *logx.AppError, got %T: %v", err, err)
	}
	return ae.Code
}

func stage3WaitFor(t *testing.T, timeout time.Duration, cond func() bool) {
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

// TestGenerateConnectCodeProducesValidCode verifies the code path without any
// network traffic: local candidate enumeration, signing, Base32, short code, and
// strict ladder-tier ordering.
func TestGenerateConnectCodeProducesValidCode(t *testing.T) {
	app, err := NewApp(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	localCands, err := platform.BuildLocalCandidates(49452)
	if err != nil || len(localCands) == 0 {
		t.Skip("no non-loopback interface candidates available on this host")
	}

	code, cands, nat, err := app.GenerateConnectCode(49452, RemoteCodeOptions{EnableSTUN: false, BypassSTUN: true})
	if err != nil {
		t.Fatalf("GenerateConnectCode failed: %v", err)
	}
	if nat != nil {
		t.Fatalf("bypass STUN must not probe, got %+v", nat)
	}

	b32, err := code.EncodeBase32()
	if err != nil {
		t.Fatalf("EncodeBase32 failed: %v", err)
	}
	parsed, err := connectcode.ParseBase32(b32, time.Now())
	if err != nil {
		t.Fatalf("ParseBase32 failed: %v", err)
	}
	if !bytes.Equal(parsed.PublicKey, app.Identity.PublicKey()) {
		t.Fatalf("parsed public key does not match identity")
	}
	sc := code.ShortCode12()
	if len(strings.ReplaceAll(sc, " ", "")) != 12 {
		t.Fatalf("ShortCode12 = %q, want 12 digits", sc)
	}
	if len(code.Endpoints) == 0 {
		t.Fatalf("expected non-empty endpoints")
	}

	// Ladder candidates must be non-decreasing in tier (IPv6 -> LAN -> STUN).
	var prev netconnect.Tier
	for i, c := range cands {
		if c.Tier < prev {
			t.Fatalf("candidate tiers out of order at %d: %v before %v", i, prev, c.Tier)
		}
		prev = c.Tier
	}
	if len(cands) == 0 {
		t.Fatalf("expected non-empty ladder candidates")
	}
}

// TestStage3ConnectCodeEndToEnd drives the full Connect Code -> parse ->
// SendWithConnectCode -> handshake -> transfer pipeline and proves that manual
// 12-digit verification is ALWAYS prompted even though both peers are already in
// each other's TrustStore (Section 6: "异地每次都必须认证").
func TestStage3ConnectCodeEndToEnd(t *testing.T) {
	appA, err := NewApp(t.TempDir()) // sender
	if err != nil {
		t.Fatal(err)
	}
	defer appA.Close()

	appB, err := NewApp(t.TempDir()) // listener
	if err != nil {
		t.Fatal(err)
	}
	defer appB.Close()

	// Pre-trust BOTH ways: remote sessions must still require manual verification.
	if err := appA.TrustStore.Trust(appB.Identity.DeviceID(), "B", appB.Identity.PublicKey()); err != nil {
		t.Fatal(err)
	}
	if err := appB.TrustStore.Trust(appA.Identity.DeviceID(), "A", appA.Identity.PublicKey()); err != nil {
		t.Fatal(err)
	}

	saveDir := t.TempDir()
	ready := make(chan int, 1)
	rxDone := make(chan error, 1)
	var verifyCalls int32

	go func() {
		_, err := appB.ListenAndReceive(context.Background(), ReceiveConfig{
			SaveDir:           saveDir,
			Discoverable:      false,
			StopAfterOneFile:  true,
			ForceRemoteVerify: true,
			OnListening:       func(_ string, tcpPort int) { ready <- tcpPort },
			Verify: func(_ context.Context, _ handshake.VerifyRequest) (bool, error) {
				atomic.AddInt32(&verifyCalls, 1)
				return true, nil
			},
			AcceptManifest: func(_ context.Context, _ string, _ manifest.Manifest) (bool, error) {
				return true, nil
			},
		})
		rxDone <- err
	}()

	tcpPort := <-ready

	code, err := connectcode.Generate(appB.Identity, []connectcode.Endpoint{
		{IP: net.ParseIP("127.0.0.1"), Port: uint16(tcpPort)},
	}, protocol.CapSingleFile|protocol.CapResume|protocol.CapDirectory, time.Minute)
	if err != nil {
		t.Fatalf("connectcode.Generate failed: %v", err)
	}
	codeText, err := code.EncodeBase32()
	if err != nil {
		t.Fatalf("EncodeBase32 failed: %v", err)
	}

	srcPath := filepath.Join(t.TempDir(), "stage3-e2e.bin")
	payload := make([]byte, 1*1024*1024+321)
	for i := range payload {
		payload[i] = byte(i * 31)
	}
	if err := os.WriteFile(srcPath, payload, 0o600); err != nil {
		t.Fatal(err)
	}

	sentM, report, err := appA.SendWithConnectCode(context.Background(), codeText, []string{srcPath}, RemoteSendConfig{BypassSTUN: true}, func(_ context.Context, _ handshake.VerifyRequest) (bool, error) {
		atomic.AddInt32(&verifyCalls, 1)
		return true, nil
	})
	if err != nil {
		t.Fatalf("SendWithConnectCode failed: %v", err)
	}
	if report == nil {
		t.Fatal("expected a non-nil DialReport")
	}

	var successTier netconnect.Tier
	successCount := 0
	for _, a := range report.Attempts {
		if a.Err == nil {
			successCount++
			successTier = a.Tier
		}
	}
	if successCount != 1 {
		t.Fatalf("expected exactly 1 successful attempt, got %d", successCount)
	}
	if successTier != netconnect.TierLANDirect {
		t.Fatalf("loopback should dial via LAN tier, got %v", successTier)
	}

	if err := <-rxDone; err != nil {
		t.Fatalf("ListenAndReceive failed: %v", err)
	}

	if len(sentM.Files) != 1 {
		t.Fatalf("expected 1 file in manifest, got %d", len(sentM.Files))
	}
	sum := crypto.SumBLAKE3(payload)
	wantHash := hex.EncodeToString(sum[:])
	if sentM.Files[0].FileHash != wantHash {
		t.Fatalf("manifest BLAKE3 mismatch: got %s want %s", sentM.Files[0].FileHash, wantHash)
	}
	got, err := os.ReadFile(filepath.Join(saveDir, "stage3-e2e.bin"))
	if err != nil {
		t.Fatalf("received file missing: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("received content mismatch")
	}

	// Manual verification MUST have been prompted on both sides even though both
	// peers were already trusted.
	if n := atomic.LoadInt32(&verifyCalls); n < 2 {
		t.Fatalf("expected manual verification on both sides, got %d calls", n)
	}
}

// TestSendWithConnectCodePubkeyPinMismatch proves a Connect Code signed by a
// different identity is rejected with E-3005 after a successful handshake.
func TestSendWithConnectCodePubkeyPinMismatch(t *testing.T) {
	appA, err := NewApp(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer appA.Close()

	appB, err := NewApp(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer appB.Close()

	impostor, err := crypto.NewEphemeralIdentity()
	if err != nil {
		t.Fatal(err)
	}

	saveDir := t.TempDir()
	ready := make(chan int, 1)
	rxDone := make(chan error, 1)

	go func() {
		_, err := appB.ListenAndReceive(context.Background(), ReceiveConfig{
			SaveDir:           saveDir,
			Discoverable:      false,
			StopAfterOneFile:  true,
			ForceRemoteVerify: true,
			OnListening:       func(_ string, tcpPort int) { ready <- tcpPort },
			Verify:            func(_ context.Context, _ handshake.VerifyRequest) (bool, error) { return true, nil },
			AcceptManifest:    func(_ context.Context, _ string, _ manifest.Manifest) (bool, error) { return true, nil },
		})
		rxDone <- err
	}()

	tcpPort := <-ready

	// Code signed by an impostor identity, but pointing at the real listener.
	code, err := connectcode.Generate(impostor, []connectcode.Endpoint{
		{IP: net.ParseIP("127.0.0.1"), Port: uint16(tcpPort)},
	}, protocol.CapSingleFile, time.Minute)
	if err != nil {
		t.Fatalf("connectcode.Generate failed: %v", err)
	}
	codeText, _ := code.EncodeBase32()

	srcPath := filepath.Join(t.TempDir(), "pin.bin")
	if err := os.WriteFile(srcPath, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, _, err = appA.SendWithConnectCode(context.Background(), codeText, []string{srcPath}, RemoteSendConfig{BypassSTUN: true}, func(_ context.Context, _ handshake.VerifyRequest) (bool, error) {
		return true, nil
	})
	if code := stage3AppErrCode(t, err); code != logx.ErrSignatureInvalid {
		t.Fatalf("pin mismatch code = %q, want %q (err=%v)", code, logx.ErrSignatureInvalid, err)
	}

	// Drain the receiver; it should also finish (connection closed before transfer).
	select {
	case <-rxDone:
	case <-time.After(5 * time.Second):
		t.Fatal("receiver did not finish")
	}
}

// TestSendWithConnectCodeExpiryRejected verifies an expired Connect Code is
// rejected with E-3008 before any connection is attempted.
func TestSendWithConnectCodeExpiryRejected(t *testing.T) {
	app, err := NewApp(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	id, err := crypto.NewEphemeralIdentity()
	if err != nil {
		t.Fatal(err)
	}
	// time.Nanosecond TTL truncates ExpiresAt to the current second, so the code is
	// already expired by the time it is parsed.
	code, err := connectcode.Generate(id, []connectcode.Endpoint{
		{IP: net.ParseIP("127.0.0.1"), Port: 12345},
	}, protocol.CapSingleFile, time.Nanosecond)
	if err != nil {
		t.Fatalf("connectcode.Generate failed: %v", err)
	}
	codeText, _ := code.EncodeBase32()
	time.Sleep(10 * time.Millisecond)

	_, _, err = app.SendWithConnectCode(context.Background(), codeText, []string{"nope"}, RemoteSendConfig{BypassSTUN: true}, nil)
	if code := stage3AppErrCode(t, err); code != logx.ErrHandshakeProtocol {
		t.Fatalf("expiry code = %q, want %q (err=%v)", code, logx.ErrHandshakeProtocol, err)
	}
}

// TestStage3NoUnsolicitedNetworkOnStartup proves NewApp produces zero network
// packets (Discoverable=false, no STUN) and GenerateConnectCode stays silent when
// STUN is disabled/bypassed (Hard Constraint #7).
func TestStage3NoUnsolicitedNetworkOnStartup(t *testing.T) {
	udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()

	var packets int32
	go func() {
		buf := make([]byte, 1500)
		for {
			_, _, err := udp.ReadFromUDP(buf)
			if err != nil {
				return
			}
			atomic.AddInt32(&packets, 1)
		}
	}()
	stunAddr := udp.LocalAddr().String()

	app, err := NewApp(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	// Startup must be silent.
	time.Sleep(50 * time.Millisecond)
	if n := atomic.LoadInt32(&packets); n != 0 {
		t.Fatalf("NewApp sent %d unsolicited packets on startup", n)
	}
	if app.Config.Discoverable {
		t.Fatal("Discoverable must default to false")
	}

	// GenerateConnectCode with STUN disabled/bypassed must stay silent even with a
	// configured STUN server.
	app.Config.STUNServers = []string{stunAddr}
	_, _, _, _ = app.GenerateConnectCode(49452, RemoteCodeOptions{EnableSTUN: false, BypassSTUN: true})
	time.Sleep(50 * time.Millisecond)
	if n := atomic.LoadInt32(&packets); n != 0 {
		t.Fatalf("GenerateConnectCode(BypassSTUN) sent %d STUN packets", n)
	}

	// Positive control: prove the counter actually counts a loopback UDP packet.
	ctl, err := net.Dial("udp4", stunAddr)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = ctl.Write([]byte{0x01})
	_ = ctl.Close()
	stage3WaitFor(t, time.Second, func() bool { return atomic.LoadInt32(&packets) == 1 })
}

func TestEnhanceTUNHijackError(t *testing.T) {
	tlsEOF := logx.NewError(logx.ErrTLSHandshakeFailed, "TLS 1.3 加密握手失败", "orig", io.EOF)
	tlsUnexpectedEOF := logx.NewError(logx.ErrTLSHandshakeFailed, "TLS 1.3 加密握手失败", "orig", io.ErrUnexpectedEOF)

	// 1. Global IPv6 + <5ms dial + TLS EOF -> MUST flag suspected TUN/VPN hijack.
	enhanced, hijacked := enhanceTUNHijackError(tlsEOF, "[2409:8114:3c00::1]:49152", 1*time.Millisecond)
	if !hijacked {
		t.Fatal("expected TUN hijack detection for global IPv6 with <5ms dial and TLS EOF")
	}
	var ae *logx.AppError
	if !errors.As(enhanced, &ae) {
		t.Fatalf("expected *logx.AppError, got %T", enhanced)
	}
	if ae.Code != logx.ErrTLSHandshakeFailed {
		t.Errorf("code = %q, want %q", ae.Code, logx.ErrTLSHandshakeFailed)
	}
	if !strings.Contains(ae.Message, "TUN") || !strings.Contains(ae.Suggestion, "Clash TUN") {
		t.Errorf("expected actionable Clash TUN suggestion, got msg=%q sug=%q", ae.Message, ae.Suggestion)
	}
	if !errors.Is(enhanced, io.EOF) {
		t.Errorf("expected enhanced error to preserve io.EOF unwrap chain")
	}

	// 2. Global IPv4 + 0ms dial + UnexpectedEOF -> MUST also trigger.
	if _, ok := enhanceTUNHijackError(tlsUnexpectedEOF, "1.2.3.4:49152", 0); !ok {
		t.Fatal("expected TUN hijack detection for global IPv4 with 0ms dial and ErrUnexpectedEOF")
	}

	// 3. Loopback & LAN IPs MUST NOT trigger (sub-millisecond dial is normal locally).
	for _, addr := range []string{"127.0.0.1:49152", "[::1]:49152", "192.168.1.20:49152", "[fd00::1]:49152"} {
		if _, ok := enhanceTUNHijackError(tlsEOF, addr, 1*time.Millisecond); ok {
			t.Errorf("addr %q should NOT trigger TUN hijack detection", addr)
		}
	}

	// 4. Normal remote dial latency (>= 5ms) MUST NOT trigger.
	if _, ok := enhanceTUNHijackError(tlsEOF, "[2409:8114:3c00::1]:49152", 25*time.Millisecond); ok {
		t.Error("dial >= 5ms should NOT trigger TUN hijack detection")
	}

	// 5. Non-EOF TLS error or non-TLS error MUST NOT trigger.
	nonEOF := logx.NewError(logx.ErrTLSHandshakeFailed, "TLS 1.3 加密握手失败", "orig", errors.New("bad certificate"))
	if _, ok := enhanceTUNHijackError(nonEOF, "[2409:8114:3c00::1]:49152", 1*time.Millisecond); ok {
		t.Error("non-EOF TLS error should NOT trigger TUN hijack detection")
	}
	otherCode := logx.NewError(logx.ErrHandshakeProtocol, "protocol error", "orig", io.EOF)
	if _, ok := enhanceTUNHijackError(otherCode, "[2409:8114:3c00::1]:49152", 1*time.Millisecond); ok {
		t.Error("non-E-3001 error should NOT trigger TUN hijack detection")
	}
}
