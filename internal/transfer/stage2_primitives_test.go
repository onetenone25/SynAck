package transfer

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"synack/internal/platform"
)

func TestResumeStatePersistenceAndRecovery(t *testing.T) {
	dir := t.TempDir()
	key := ComputeResumeKey("deadbeef", "movie.mkv", 25*1024*1024, 4*1024*1024, "abcd")
	_, statePath := PartPaths(dir, key)

	st, resumed, err := OpenOrCreateResumeState(
		statePath, "tid-1", key, "movie.mkv", "abcd", "deadbeef",
		25*1024*1024, 4*1024*1024, 7,
	)
	if err != nil {
		t.Fatalf("OpenOrCreateResumeState create failed: %v", err)
	}
	if resumed {
		t.Fatalf("expected resumed=false initially")
	}

	for _, idx := range []int{0, 2, 6} {
		if err := st.MarkDone(idx); err != nil {
			t.Fatalf("MarkDone(%d) failed: %v", idx, err)
		}
	}

	// Simulate crash and reopen from disk.
	st2, resumed2, err := OpenOrCreateResumeState(
		statePath, "tid-2", key, "movie.mkv", "abcd", "deadbeef",
		25*1024*1024, 4*1024*1024, 7,
	)
	if err != nil {
		t.Fatalf("reopen failed: %v", err)
	}
	if !resumed2 {
		t.Fatalf("expected resumed=true on reopen")
	}
	if st2.CompletedChunks() != 3 {
		t.Fatalf("expected 3 completed chunks, got %d", st2.CompletedChunks())
	}
	// Chunks 0 (4MB), 2 (4MB), 6 (1MB remainder) = 9MB
	wantBytes := int64(9 * 1024 * 1024)
	if st2.CompletedBytes() != wantBytes {
		t.Fatalf("CompletedBytes=%d, want %d", st2.CompletedBytes(), wantBytes)
	}
	missing := st2.MissingChunks()
	wantMissing := []int{1, 3, 4, 5}
	if len(missing) != len(wantMissing) {
		t.Fatalf("missing=%v, want %v", missing, wantMissing)
	}
	for i := range wantMissing {
		if missing[i] != wantMissing[i] {
			t.Fatalf("missing=%v, want %v", missing, wantMissing)
		}
	}
}

func TestControllerPauseResumeCancel(t *testing.T) {
	ctrl := NewController()
	ctrl.Pause()
	if !ctrl.IsPaused() {
		t.Fatal("expected paused=true")
	}

	done := make(chan error, 1)
	go func() {
		done <- ctrl.WaitIfPaused(context.Background())
	}()

	select {
	case err := <-done:
		t.Fatalf("WaitIfPaused returned early while paused: %v", err)
	case <-time.After(50 * time.Millisecond):
	}

	ctrl.Resume()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("WaitIfPaused after Resume returned error: %v", err)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("WaitIfPaused did not unblock on Resume")
	}

	ctrl.Pause()
	ctrl.Cancel()
	if err := ctrl.WaitIfPaused(context.Background()); err != context.Canceled {
		t.Fatalf("expected context.Canceled after Cancel, got %v", err)
	}
}

func TestTokenBucketAndPreallocate(t *testing.T) {
	tb := NewTokenBucket(1024 * 1024) // 1 MB/s
	start := time.Now()
	// First 1MB burst is immediate; requesting another 256KB should wait ~250ms.
	if err := tb.Wait(context.Background(), 1024*1024); err != nil {
		t.Fatal(err)
	}
	if err := tb.Wait(context.Background(), 256*1024); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed < 150*time.Millisecond {
		t.Fatalf("TokenBucket did not throttle as expected: elapsed=%v", elapsed)
	}

	p := filepath.Join(t.TempDir(), "prealloc.part")
	f, err := os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := platform.PreallocateFile(f, 8*1024*1024); err != nil {
		t.Fatalf("PreallocateFile failed: %v", err)
	}
	info, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != 8*1024*1024 {
		t.Fatalf("expected size 8MB, got %d", info.Size())
	}
}
