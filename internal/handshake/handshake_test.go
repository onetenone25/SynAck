package handshake

import (
	"context"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"synack/internal/crypto"
	"synack/internal/logx"
	"synack/internal/store"
)

func TestHandshakeLANFirstTimeAndTOFUSubsequent(t *testing.T) {
	idA, err := crypto.NewEphemeralIdentity()
	if err != nil {
		t.Fatal(err)
	}
	idB, err := crypto.NewEphemeralIdentity()
	if err != nil {
		t.Fatal(err)
	}

	tsA, err := store.OpenTrustStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tsB, err := store.OpenTrustStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	// --- First LAN handshake: BOTH sides MUST prompt and see identical 12-digit codes ---
	var codeA, codeB string
	var promptsA, promptsB atomic.Int32

	resA, resB, err := runPairHandshake(t, idA, idB, tsA, tsB, true,
		func(_ context.Context, req VerifyRequest) (bool, error) {
			promptsA.Add(1)
			codeA = req.VerificationCode
			return true, nil
		},
		func(_ context.Context, req VerifyRequest) (bool, error) {
			promptsB.Add(1)
			codeB = req.VerificationCode
			return true, nil
		},
	)
	if err != nil {
		t.Fatalf("first LAN handshake failed: %v", err)
	}
	defer resA.Channel.Close()
	defer resB.Channel.Close()

	if promptsA.Load() != 1 || promptsB.Load() != 1 {
		t.Fatalf("expected 1 manual prompt on each side, got A=%d B=%d", promptsA.Load(), promptsB.Load())
	}
	if codeA == "" || codeA != codeB {
		t.Fatalf("verification codes did not match: A=%q B=%q", codeA, codeB)
	}
	if resA.UsedTOFU || resB.UsedTOFU {
		t.Fatalf("first handshake must not use TOFU")
	}

	// --- Second LAN handshake: already trusted -> skips manual confirmation ---
	resA2, resB2, err := runPairHandshake(t, idA, idB, tsA, tsB, true,
		func(_ context.Context, req VerifyRequest) (bool, error) {
			promptsA.Add(1)
			return true, nil
		},
		func(_ context.Context, req VerifyRequest) (bool, error) {
			promptsB.Add(1)
			return true, nil
		},
	)
	if err != nil {
		t.Fatalf("second LAN handshake failed: %v", err)
	}
	defer resA2.Channel.Close()
	defer resB2.Channel.Close()

	if promptsA.Load() != 1 || promptsB.Load() != 1 {
		t.Fatalf("second LAN handshake should skip manual prompt via TOFU, got A=%d B=%d", promptsA.Load(), promptsB.Load())
	}
	if !resA2.UsedTOFU || !resB2.UsedTOFU {
		t.Fatalf("expected UsedTOFU=true on second LAN handshake")
	}

	// --- Remote handshake even when ALREADY trusted: MUST STILL prompt every time (Section 6) ---
	resA3, resB3, err := runPairHandshake(t, idA, idB, tsA, tsB, false,
		func(_ context.Context, req VerifyRequest) (bool, error) {
			promptsA.Add(1)
			return true, nil
		},
		func(_ context.Context, req VerifyRequest) (bool, error) {
			promptsB.Add(1)
			return true, nil
		},
	)
	if err != nil {
		t.Fatalf("remote handshake failed: %v", err)
	}
	defer resA3.Channel.Close()
	defer resB3.Channel.Close()

	if promptsA.Load() != 2 || promptsB.Load() != 2 {
		t.Fatalf("remote handshake MUST prompt even when already trusted! got A=%d B=%d", promptsA.Load(), promptsB.Load())
	}
	if resA3.UsedTOFU || resB3.UsedTOFU {
		t.Fatalf("remote handshake must NEVER use TOFU bypass")
	}
}

func TestHandshakeUserRejectionBlocksTransfer(t *testing.T) {
	idA, _ := crypto.NewEphemeralIdentity()
	idB, _ := crypto.NewEphemeralIdentity()
	tsA, _ := store.OpenTrustStore(t.TempDir())
	tsB, _ := store.OpenTrustStore(t.TempDir())

	_, _, err := runPairHandshake(t, idA, idB, tsA, tsB, true,
		func(_ context.Context, _ VerifyRequest) (bool, error) { return true, nil },
		func(_ context.Context, _ VerifyRequest) (bool, error) { return false, nil }, // Listener rejects!
	)
	if err == nil {
		t.Fatalf("expected error when listener rejects verification")
	}
	var appErr *logx.AppError
	if !errors.As(err, &appErr) || appErr.Code != logx.ErrVerificationRejected {
		t.Fatalf("expected ErrVerificationRejected, got: %v", err)
	}
}

func TestRateLimiterExponentialBackoff(t *testing.T) {
	rl := NewRateLimiter()
	now := time.Now()
	rl.nowFn = func() time.Time { return now }

	peer := "192.168.1.99:51234"
	if ok, _ := rl.Allow(peer); !ok {
		t.Fatal("initial request should be allowed")
	}
	rl.RecordFailure(peer)
	rl.RecordFailure(peer)
	if ok, _ := rl.Allow(peer); !ok {
		t.Fatal("should still allow before threshold=3")
	}
	backoff1 := rl.RecordFailure(peer)
	if backoff1 != 1*time.Minute {
		t.Fatalf("expected 1m backoff, got %v", backoff1)
	}
	if ok, _ := rl.Allow(peer); ok {
		t.Fatal("expected peer blocked during cooldown")
	}

	// Advance past 1m cooldown
	now = now.Add(61 * time.Second)
	if ok, _ := rl.Allow(peer); !ok {
		t.Fatal("expected peer allowed after cooldown")
	}
	backoff2 := rl.RecordFailure(peer)
	if backoff2 != 2*time.Minute {
		t.Fatalf("expected 2m exponential backoff, got %v", backoff2)
	}

	rl.RecordSuccess(peer)
	if ok, _ := rl.Allow(peer); !ok {
		t.Fatal("expected peer unblocked after RecordSuccess")
	}
}

func runPairHandshake(
	t *testing.T,
	idA, idB *crypto.Identity,
	tsA, tsB *store.TrustStore,
	isLAN bool,
	verifyA, verifyB VerifyFunc,
) (*Result, *Result, error) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen failed: %v", err)
	}
	defer ln.Close()

	type out struct {
		res *Result
		err error
	}
	srvOut := make(chan out, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			srvOut <- out{nil, err}
			return
		}
		res, err := AsListener(context.Background(), conn, Options{
			Identity:   idB,
			DeviceName: "Device-B",
			IsLAN:      isLAN,
			TrustStore: tsB,
			Verify:     verifyB,
			Timeout:    10 * time.Second,
		})
		srvOut <- out{res, err}
	}()

	cliConn, err := net.DialTimeout("tcp", ln.Addr().String(), 5*time.Second)
	if err != nil {
		t.Fatalf("net.Dial failed: %v", err)
	}
	resA, errA := AsConnector(context.Background(), cliConn, Options{
		Identity:   idA,
		DeviceName: "Device-A",
		IsLAN:      isLAN,
		TrustStore: tsA,
		Verify:     verifyA,
		Timeout:    10 * time.Second,
	})
	srv := <-srvOut
	if errA != nil {
		return nil, nil, errA
	}
	if srv.err != nil {
		return nil, nil, srv.err
	}
	return resA, srv.res, nil
}
