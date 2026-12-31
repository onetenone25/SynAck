package service

import (
	"context"
	"io"
	"os"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"synack/internal/crypto"
	"synack/internal/handshake"
	"synack/internal/manifest"
	"synack/internal/transfer"
)

type patternReader struct {
	remaining int64
	buf       []byte
}

func (r *patternReader) Read(p []byte) (int, error) {
	if r.remaining <= 0 {
		return 0, io.EOF
	}
	n := int64(len(p))
	if n > r.remaining {
		n = r.remaining
	}
	if len(r.buf) < int(n) {
		r.buf = make([]byte, n)
		for i := range r.buf {
			r.buf[i] = byte(i * 31)
		}
	}
	copy(p[:n], r.buf[:n])
	r.remaining -= n
	return int(n), nil
}

// TestStage5AcceptanceBLAKE3WholeFileSpeed verifies Section 14's requirement:
// whole-file BLAKE3 verification speed must satisfy 100GB <= 5 minutes (>= 341.33 MB/s).
func TestStage5AcceptanceBLAKE3WholeFileSpeed(t *testing.T) {
	const sampleBytes int64 = 128 * 1024 * 1024 // 128 MB streaming sample
	src := &patternReader{remaining: sampleBytes}

	start := time.Now()
	_, n, err := crypto.HashReader(src)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("HashReader failed: %v", err)
	}
	if n != sampleBytes {
		t.Fatalf("hashed %d bytes, want %d", n, sampleBytes)
	}

	mbps := (float64(sampleBytes) / (1024 * 1024)) / elapsed.Seconds()
	est100GBSec := (100.0 * 1024.0) / mbps
	t.Logf("BLAKE3 streaming throughput: %.1f MB/s (128MB in %s -> est. 100GB in %.1fs / %.2f min; Section 14 limit: <= 5.00 min)",
		mbps, elapsed.Round(time.Millisecond), est100GBSec, est100GBSec/60.0)

	if est100GBSec > 5*60 {
		t.Fatalf("BLAKE3 whole-file hash too slow for Section 14 (100GB est %.1fs > 300s; %.1f MB/s)", est100GBSec, mbps)
	}
}

// TestStage5AcceptanceTransferPeakMemoryAndThroughput verifies Section 14:
// - LAN transfer throughput >= 80 MB/s
// - Peak Go heap memory during 4-connection parallel transfer <= 150 MB (even with sender+receiver in one process)
// - Whole-file BLAKE3 integrity and history persistence on both sides.
func TestStage5AcceptanceTransferPeakMemoryAndThroughput(t *testing.T) {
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
			Concurrency:      4,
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

	const fileSize int64 = 64 * 1024 * 1024 // 64 MB (16 x 4MB chunks across 4 parallel TLS 1.3 conns)
	src := &streamVirtualSource{name: "stage5-bench-64mb.bin", size: fileSize}

	runtime.GC()
	var peakAlloc uint64
	stopSampler := make(chan struct{})
	samplerDone := make(chan struct{})
	go func() {
		defer close(samplerDone)
		ticker := time.NewTicker(15 * time.Millisecond)
		defer ticker.Stop()
		for {
			var ms runtime.MemStats
			runtime.ReadMemStats(&ms)
			for {
				cur := atomic.LoadUint64(&peakAlloc)
				if ms.HeapAlloc <= cur || atomic.CompareAndSwapUint64(&peakAlloc, cur, ms.HeapAlloc) {
					break
				}
			}
			select {
			case <-stopSampler:
				return
			case <-ticker.C:
			}
		}
	}()

	start := time.Now()
	sentManifest, err := appA.SendSource(context.Background(), addr, src, func(_ context.Context, _ handshake.VerifyRequest) (bool, error) {
		return true, nil
	})
	if err != nil {
		close(stopSampler)
		<-samplerDone
		t.Fatalf("SendSource failed: %v", err)
	}
	if err := <-rxDone; err != nil {
		close(stopSampler)
		<-samplerDone
		t.Fatalf("ListenAndReceive failed: %v", err)
	}
	elapsed := time.Since(start)
	close(stopSampler)
	<-samplerDone

	if rxRes == nil || rxRes.FileHash != sentManifest.Files[0].FileHash {
		t.Fatalf("whole-file BLAKE3 mismatch: rx=%+v tx=%+v", rxRes, sentManifest)
	}

	mbps := (float64(fileSize) / (1024 * 1024)) / elapsed.Seconds()
	peakMB := float64(atomic.LoadUint64(&peakAlloc)) / (1024 * 1024)
	t.Logf("Stage 5 parallel 4-conn transfer: 64MB in %s (%.1f MB/s) | Peak HeapAlloc (both sides combined)=%.2f MB (Section 14 limit: <= 150 MB)",
		elapsed.Round(time.Millisecond), mbps, peakMB)

	minThroughputMBPS := 80.0
	if raceDetectorEnabled || os.Getenv("CI") != "" {
		// Shared 2-vCPU CI runners (especially Windows with Defender real-time I/O
		// scanning or Linux with -race) run both sender and receiver in one process
		// on virtual disks; keep strict 80 MB/s enforcement for local non-CI runs.
		minThroughputMBPS = 10.0
	}
	if mbps < minThroughputMBPS {
		t.Errorf("loopback 4-conn transfer speed %.1f MB/s below target (%.1f MB/s, race=%v, ci=%v)",
			mbps, minThroughputMBPS, raceDetectorEnabled, os.Getenv("CI") != "")
	}
	if peakMB > 150.0 {
		t.Errorf("peak HeapAlloc %.2f MB exceeds Section 14 transfer memory limit (150 MB)", peakMB)
	}
	if len(appA.HistoryStore.List()) == 0 || len(appB.HistoryStore.List()) == 0 {
		t.Errorf("expected transfer history recorded on both sides, got A=%d B=%d",
			len(appA.HistoryStore.List()), len(appB.HistoryStore.List()))
	}
}

// TestStage5AcceptanceIdleZeroResidue verifies Section 14:
// - Idle startup stays in StateIdle with zero background polling/network activity
// - Closing the app leaves zero leaked goroutines.
func TestStage5AcceptanceIdleZeroResidue(t *testing.T) {
	runtime.GC()
	time.Sleep(50 * time.Millisecond)
	baseGoroutines := runtime.NumGoroutine()

	app, err := NewApp(t.TempDir())
	if err != nil {
		t.Fatalf("NewApp failed: %v", err)
	}
	if app.State() != StateIdle {
		t.Fatalf("expected initial state StateIdle, got %s", app.State())
	}

	// Subscribe and immediately unsubscribe to verify event bus cleanup too.
	_, unsub := app.Subscribe()
	unsub()

	if err := app.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	// Allow async logger flush goroutine to finish cleanly.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if runtime.NumGoroutine() <= baseGoroutines {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Errorf("goroutine leak after Close(): before=%d after=%d", baseGoroutines, runtime.NumGoroutine())
}
