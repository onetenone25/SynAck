package service

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"synack/internal/handshake"
	"synack/internal/manifest"
	"synack/internal/transfer"
)

type streamVirtualSource struct {
	name string
	size int64
}

func (v *streamVirtualSource) ReadAt(p []byte, off int64) (int, error) {
	if off >= v.size {
		return 0, nil
	}
	n := int64(len(p))
	if off+n > v.size {
		n = v.size - off
	}
	// Fast deterministic pattern fill (8-byte word stride) so 1GB test runs at wire speed.
	for i := int64(0); i < n; i++ {
		p[i] = byte((off + i) ^ ((off + i) >> 13))
	}
	return int(n), nil
}
func (v *streamVirtualSource) Size() int64  { return v.size }
func (v *streamVirtualSource) Name() string { return v.name }

func TestServiceEndToEndSendAndReceive(t *testing.T) {
	appA, err := NewApp(t.TempDir())
	if err != nil {
		t.Fatalf("NewApp A failed: %v", err)
	}
	defer appA.Close()

	appB, err := NewApp(t.TempDir())
	if err != nil {
		t.Fatalf("NewApp B failed: %v", err)
	}
	defer appB.Close()

	saveDir := t.TempDir()
	ready := make(chan string, 1)
	rxDone := make(chan error, 1)
	var rxRes *transfer.ReceiveResult

	go func() {
		res, err := appB.ListenAndReceive(context.Background(), ReceiveConfig{
			SaveDir:          saveDir,
			Discoverable:     false,
			StopAfterOneFile: true,
			OnListening: func(addr string, tcpPort int) {
				ready <- addr
			},
			Verify: func(_ context.Context, _ handshake.VerifyRequest) (bool, error) {
				return true, nil
			},
			AcceptManifest: func(_ context.Context, _ string, _ manifest.Manifest) (bool, error) {
				return true, nil
			},
		})
		rxRes = res
		rxDone <- err
	}()

	addr := <-ready

	// Create a real 8MB file on disk to test SendFile end-to-end.
	srcPath := filepath.Join(t.TempDir(), "stage1-sample.bin")
	payload := make([]byte, 8*1024*1024+777)
	for i := range payload {
		payload[i] = byte(i * 17)
	}
	if err := os.WriteFile(srcPath, payload, 0o600); err != nil {
		t.Fatal(err)
	}

	sentManifest, err := appA.SendFile(context.Background(), addr, srcPath, func(_ context.Context, _ handshake.VerifyRequest) (bool, error) {
		return true, nil
	})
	if err != nil {
		t.Fatalf("SendFile failed: %v", err)
	}
	if err := <-rxDone; err != nil {
		t.Fatalf("ListenAndReceive failed: %v", err)
	}
	if rxRes == nil || rxRes.FileHash != sentManifest.Files[0].FileHash {
		t.Fatalf("received hash mismatch: %+v vs %+v", rxRes, sentManifest)
	}

	// Verify TOFU saved both sides in TrustStore after LAN handshake.
	if len(appA.TrustStore.List()) != 1 || len(appB.TrustStore.List()) != 1 {
		t.Fatalf("expected 1 trusted device on each side, got A=%d B=%d",
			len(appA.TrustStore.List()), len(appB.TrustStore.List()))
	}
}

// TestStage1Acceptance1GB runs a full 1GB (1,073,741,824 bytes) TLS 1.3 + handshake +
// BLAKE3 chunk & whole-file verified transfer when SYNACK_TEST_1GB=1 is set.
func TestStage1Acceptance1GB(t *testing.T) {
	if os.Getenv("SYNACK_TEST_1GB") != "1" {
		t.Skip("set SYNACK_TEST_1GB=1 to run the 1GB Stage 1 acceptance transfer test")
	}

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

	saveDir := t.TempDir()
	ready := make(chan string, 1)
	rxDone := make(chan error, 1)
	var rxRes *transfer.ReceiveResult

	go func() {
		res, err := appB.ListenAndReceive(context.Background(), ReceiveConfig{
			SaveDir:          saveDir,
			Discoverable:     false,
			StopAfterOneFile: true,
			OnListening: func(addr string, _ int) {
				ready <- addr
			},
			Verify: func(_ context.Context, _ handshake.VerifyRequest) (bool, error) {
				return true, nil
			},
			AcceptManifest: func(_ context.Context, _ string, _ manifest.Manifest) (bool, error) {
				return true, nil
			},
		})
		rxRes = res
		rxDone <- err
	}()

	addr := <-ready
	const oneGB int64 = 1024 * 1024 * 1024
	src := &streamVirtualSource{name: "acceptance-1GB.bin", size: oneGB}

	start := time.Now()
	sentManifest, err := appA.SendSource(context.Background(), addr, src, func(_ context.Context, _ handshake.VerifyRequest) (bool, error) {
		return true, nil
	})
	if err != nil {
		t.Fatalf("1GB SendSource failed: %v", err)
	}
	if err := <-rxDone; err != nil {
		t.Fatalf("1GB ListenAndReceive failed: %v", err)
	}
	elapsed := time.Since(start)
	speedMBps := float64(oneGB) / (1024 * 1024) / elapsed.Seconds()

	if rxRes.Size != oneGB || rxRes.FileHash != sentManifest.Files[0].FileHash {
		t.Fatalf("1GB verification failed: got size=%d hash=%s, want size=%d hash=%s",
			rxRes.Size, rxRes.FileHash, oneGB, sentManifest.Files[0].FileHash)
	}
	t.Logf("1GB Stage 1 acceptance PASSED in %s (overall incl. manifest+TLS1.3+BLAKE3+disk = %.1f MB/s)",
		elapsed.Round(time.Millisecond), speedMBps)
}

func TestStage2ServiceParallelResumeAndDirectory(t *testing.T) {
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

	saveDir := t.TempDir()

	// Start a persistent listener that handles multiple consecutive transfers (interrupted + resumed + directory).
	srvCtx, cancelSrv := context.WithCancel(context.Background())
	srvDone := make(chan struct{})
	defer func() {
		cancelSrv()
		<-srvDone
	}()

	ready := make(chan string, 1)
	go func() {
		defer close(srvDone)
		_, _ = appB.ListenAndReceive(srvCtx, ReceiveConfig{
			SaveDir:      saveDir,
			Discoverable: false,
			Concurrency:  4,
			OnListening: func(addr string, _ int) {
				ready <- addr
			},
			Verify: func(_ context.Context, _ handshake.VerifyRequest) (bool, error) {
				return true, nil
			},
			AcceptManifest: func(_ context.Context, _ string, _ manifest.Manifest) (bool, error) {
				return true, nil
			},
		})
	}()
	addr := <-ready

	// --- Test A: 64MB 4-connection parallel transfer interrupted midway, then resumed seamlessly ---
	const size64MB int64 = 64 * 1024 * 1024
	src := &streamVirtualSource{name: "big-resumable-64mb.bin", size: size64MB}

	// Subscribe to appB progress so we cancel run 1 deterministically after >=4MB is written.
	evB, unsubB := appB.Subscribe()
	defer unsubB()

	run1Ctx, cancelRun1 := context.WithCancel(context.Background())
	ctrl1 := transfer.NewController()
	go func() {
		for ev := range evB {
			if ev.Kind == EventProgress && ev.Progress != nil && ev.Progress.BytesDone >= 4*1024*1024 {
				ctrl1.Cancel()
				cancelRun1()
				return
			}
		}
	}()

	// Cap Run 1 rate to 4 MB/s (~16s for 64MB) so cancellation after 4MB (~1s)
	// always aborts mid-transfer regardless of Linux loopback socket buffering.
	_, err = appA.SendSourceWithConfig(run1Ctx, addr, src, SendConfig{
		Concurrency:  4,
		RateLimitBPS: 4 * 1024 * 1024,
		Controller:   ctrl1,
	}, func(_ context.Context, _ handshake.VerifyRequest) (bool, error) {
		return true, nil
	})
	if err == nil {
		t.Fatalf("expected run 1 to abort mid-transfer")
	}
	// Small pause to ensure listener finishes cleaning up cancelled session before reconnect.
	time.Sleep(150 * time.Millisecond)

	// Run 2: Reconnect (now TOFU trusted!) at full speed and finish remaining chunks across 4 parallel TLS 1.3 connections.
	sentM, err := appA.SendSourceWithConfig(context.Background(), addr, src, SendConfig{Concurrency: 4}, func(_ context.Context, _ handshake.VerifyRequest) (bool, error) {
		return true, nil
	})
	if err != nil {
		t.Fatalf("run 2 resumed SendSourceWithConfig failed: %v", err)
	}

	finalPath := filepath.Join(saveDir, "big-resumable-64mb.bin")
	info, err := os.Stat(finalPath)
	if err != nil || info.Size() != size64MB {
		t.Fatalf("resumed 64MB file missing or wrong size: err=%v info=%v", err, info)
	}
	_ = sentM

	// --- Test B: Full directory tree transfer through Service ---
	dirSrc := filepath.Join(t.TempDir(), "项目备份")
	if err := os.MkdirAll(filepath.Join(dirSrc, "子目录"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirSrc, "说明.txt"), []byte("SynAck Stage 2"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirSrc, "子目录", "data.bin"), make([]byte, 3*1024*1024+123), 0o644); err != nil {
		t.Fatal(err)
	}

	dirM, err := appA.SendPaths(context.Background(), addr, []string{dirSrc}, SendConfig{Concurrency: 4}, func(_ context.Context, _ handshake.VerifyRequest) (bool, error) {
		return true, nil
	})
	if err != nil {
		t.Fatalf("SendPaths directory failed: %v", err)
	}
	if len(dirM.Files) != 2 {
		t.Fatalf("expected 2 files in directory manifest, got %d", len(dirM.Files))
	}
	for _, f := range dirM.Files {
		dst := filepath.Join(saveDir, filepath.FromSlash(f.RelPath))
		if _, err := os.Stat(dst); err != nil {
			t.Fatalf("expected received directory file %s: %v", dst, err)
		}
	}
}
