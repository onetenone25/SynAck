package transfer

import (
	"context"
	"encoding/hex"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"lukechampine.com/blake3"

	"synack/internal/manifest"
	"synack/internal/store"
)

// countingSource wraps a Source to count ReadAt calls and optionally corrupt one chunk once.
type countingSource struct {
	inner        Source
	reads        atomic.Int32
	corruptChunk int64 // byte offset to corrupt once (-1 = none)
	corrupted    atomic.Bool
}

func (c *countingSource) ReadAt(p []byte, off int64) (int, error) {
	c.reads.Add(1)
	n, err := c.inner.ReadAt(p, off)
	if c.corruptChunk >= 0 && off == c.corruptChunk && c.corrupted.CompareAndSwap(false, true) && n > 0 {
		p[0] ^= 0xFF // Inject 1-byte bit flip on first pull!
	}
	return n, err
}
func (c *countingSource) Size() int64  { return c.inner.Size() }
func (c *countingSource) Name() string { return c.inner.Name() }

func TestParallel4ConnectionsAndCorruptChunkRetry(t *testing.T) {
	saveDir := t.TempDir()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	// 16 chunks of 1MB = 16MB; inject corruption on chunk #3 on first attempt.
	const chunkSize int32 = 1024 * 1024
	const totalSize int64 = 16 * 1024 * 1024
	rawSrc := &virtualSource{name: "parallel-16mb.bin", size: totalSize}
	// Pre-build manifest from clean source so manifest has true hashes!
	cleanManifest, err := manifest.BuildManifestFromReaderAt(rawSrc.Name(), rawSrc.Size(), chunkSize, rawSrc)
	if err != nil {
		t.Fatal(err)
	}
	corruptingSrc := &countingSource{
		inner:        rawSrc,
		corruptChunk: 3 * int64(chunkSize),
	}

	extraCh := make(chan net.Conn, 8)
	primaryCh := make(chan net.Conn, 1)

	go func() {
		// First accepted connection is primary; subsequent 3 are extra parallel connections.
		for i := 0; i < 4; i++ {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			if i == 0 {
				primaryCh <- c
			} else {
				extraCh <- c
			}
		}
	}()

	type rxRes struct {
		res *ReceiveResult
		err error
	}
	rxDone := make(chan rxRes, 1)
	go func() {
		pConn := <-primaryCh
		defer pConn.Close()
		res, err := Receive(context.Background(), pConn, ReceiveOptions{
			SaveDir:           saveDir,
			SourceFingerprint: "peer-fp-1",
			Concurrency:       4,
			ExtraConns:        extraCh,
			AcceptManifest:    func(_ context.Context, _ manifest.Manifest) (bool, error) { return true, nil },
		})
		rxDone <- rxRes{res, err}
	}()

	pCli, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer pCli.Close()

	_, err = SendManifest(context.Background(), pCli, cleanManifest, map[uint32]Source{1: corruptingSrc}, SendOptions{
		Concurrency: 4,
		DialExtraConn: func(ctx context.Context, _ string, _ int) (net.Conn, error) {
			return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp", ln.Addr().String())
		},
	})
	if err != nil {
		t.Fatalf("SendManifest failed: %v", err)
	}

	rx := <-rxDone
	if rx.err != nil {
		t.Fatalf("Receive failed: %v", rx.err)
	}
	if !corruptingSrc.corrupted.Load() {
		t.Fatalf("expected corrupt chunk injection to trigger")
	}
	if corruptingSrc.reads.Load() != 17 {
		t.Fatalf("expected 17 chunk reads (16 chunks + 1 retry of corrupted chunk), got %d", corruptingSrc.reads.Load())
	}
	if rx.res.PeakConcurrency < 2 {
		t.Fatalf("expected multi-connection concurrency >= 2, got %d", rx.res.PeakConcurrency)
	}
	if rx.res.FileHash != cleanManifest.Files[0].FileHash {
		t.Fatalf("whole-file hash mismatch after corrupt-chunk retry")
	}
	t.Logf("Parallel 4-conn + corrupt chunk retry PASSED: peakConcurrency=%d, totalReads=%d",
		rx.res.PeakConcurrency, corruptingSrc.reads.Load())
}

func TestInterruptedTransferResumesFromBitmapWithoutRedownload(t *testing.T) {
	saveDir := t.TempDir()
	const chunkSize int32 = 512 * 1024 // 512KB chunks
	const totalSize int64 = 10 * 512 * 1024 // 10 chunks = 5MB
	rawSrc := &virtualSource{name: "resume-test.bin", size: totalSize}
	m, err := manifest.BuildManifestFromReaderAt(rawSrc.Name(), rawSrc.Size(), chunkSize, rawSrc)
	if err != nil {
		t.Fatal(err)
	}

	// --- Run 1: Cancel transfer after 4 chunks are written to disk ---
	run1Ctx, cancelRun1 := context.WithCancel(context.Background())
	c1, c2 := net.Pipe()

	rxErr1 := make(chan error, 1)
	go func() {
		defer c1.Close()
		_, err := Receive(run1Ctx, c1, ReceiveOptions{
			SaveDir:           saveDir,
			SourceFingerprint: "peer-resume-fp",
			Concurrency:       1,
			AcceptManifest:    func(_ context.Context, _ manifest.Manifest) (bool, error) { return true, nil },
			OnProgress: func(p Progress) {
				if p.BytesDone >= 4*int64(chunkSize) {
					cancelRun1()
				}
			},
		})
		rxErr1 <- err
	}()

	src1 := &countingSource{inner: rawSrc, corruptChunk: -1}
	_, _ = SendManifest(run1Ctx, c2, m, map[uint32]Source{1: src1}, SendOptions{Concurrency: 1})
	_ = c2.Close()
	if err := <-rxErr1; err == nil {
		t.Fatalf("expected run 1 to be cancelled mid-transfer")
	}

	// Verify .part and .part.state remain on disk!
	rkey := ComputeResumeKey("peer-resume-fp", m.Files[0].RelPath, totalSize, chunkSize, m.Files[0].FileHash)
	partPath, statePath := PartPaths(saveDir, rkey)
	if _, err := os.Stat(partPath); err != nil {
		t.Fatalf("expected .part file preserved for resume: %v", err)
	}
	if _, err := os.Stat(statePath); err != nil {
		t.Fatalf("expected .part.state file preserved for resume: %v", err)
	}

	// --- Run 2: Reconnect with fresh transfer ID and resume ONLY missing chunks ---
	m2, err := manifest.BuildManifestFromReaderAt(rawSrc.Name(), rawSrc.Size(), chunkSize, rawSrc)
	if err != nil {
		t.Fatal(err)
	}
	src2 := &countingSource{inner: rawSrc, corruptChunk: -1}
	p1, p2 := net.Pipe()

	type rxOut struct {
		res *ReceiveResult
		err error
	}
	rxCh2 := make(chan rxOut, 1)
	go func() {
		defer p1.Close()
		res, err := Receive(context.Background(), p1, ReceiveOptions{
			SaveDir:           saveDir,
			SourceFingerprint: "peer-resume-fp",
			Concurrency:       1,
			AcceptManifest:    func(_ context.Context, _ manifest.Manifest) (bool, error) { return true, nil },
		})
		rxCh2 <- rxOut{res, err}
	}()

	if _, err := SendManifest(context.Background(), p2, m2, map[uint32]Source{1: src2}, SendOptions{Concurrency: 1}); err != nil {
		t.Fatalf("Run 2 SendManifest failed: %v", err)
	}
	_ = p2.Close()

	rx2 := <-rxCh2
	if rx2.err != nil {
		t.Fatalf("Run 2 Receive failed: %v", rx2.err)
	}
	if rx2.res.ResumedBytes < 4*int64(chunkSize) {
		t.Fatalf("expected at least 4 chunks resumed, got ResumedBytes=%d", rx2.res.ResumedBytes)
	}
	if src2.reads.Load() > 6 {
		t.Fatalf("resume re-downloaded already-finished chunks! run2 reads=%d (expected <= 6)", src2.reads.Load())
	}

	// Verify final file on disk is 100% identical and .part/.part.state were cleaned up!
	diskBytes, err := os.ReadFile(rx2.res.SavedPath)
	if err != nil {
		t.Fatal(err)
	}
	sum := blake3.Sum256(diskBytes)
	if hex.EncodeToString(sum[:]) != m2.Files[0].FileHash {
		t.Fatalf("resumed file whole-file BLAKE3 mismatch on disk")
	}
	if _, err := os.Stat(statePath); !os.IsNotExist(err) {
		t.Fatalf("expected .part.state cleaned up after completion")
	}
	t.Logf("Interrupted resume PASSED: run1Reads=%d, run2Reads=%d, resumedBytes=%d",
		src1.reads.Load(), src2.reads.Load(), rx2.res.ResumedBytes)
}

func TestDirectoryTreeTransferPreservesStructure(t *testing.T) {
	srcRoot := filepath.Join(t.TempDir(), "我的资料库")
	subA := filepath.Join(srcRoot, "文档", "2026")
	subB := filepath.Join(srcRoot, "图片")
	if err := os.MkdirAll(subA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(subB, 0o755); err != nil {
		t.Fatal(err)
	}

	filesToCreate := map[string][]byte{
		filepath.Join(srcRoot, "README.txt"):      []byte("Hello SynAck directory tree!"),
		filepath.Join(subA, "空笔记.md"):             []byte{}, // 0-byte file inside nested dir
		filepath.Join(subA, "大报告.bin"):            makePattern(2*1024*1024 + 333),
		filepath.Join(subB, "photo (1).dat"):      makePattern(600 * 1024),
	}
	for p, content := range filesToCreate {
		if err := os.WriteFile(p, content, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	saveDir := t.TempDir()
	c1, c2 := net.Pipe()

	type rxOut struct {
		res *ReceiveResult
		err error
	}
	rxCh := make(chan rxOut, 1)
	go func() {
		defer c1.Close()
		res, err := Receive(context.Background(), c1, ReceiveOptions{
			SaveDir:           saveDir,
			SourceFingerprint: "dir-peer",
			ConflictPolicy:    store.ConflictRename,
			Concurrency:       1,
			AcceptManifest:    func(_ context.Context, _ manifest.Manifest) (bool, error) { return true, nil },
		})
		rxCh <- rxOut{res, err}
	}()

	sentM, err := SendPaths(context.Background(), c2, []string{srcRoot}, SendOptions{
		ChunkSize:   512 * 1024,
		Concurrency: 1,
	})
	_ = c2.Close()
	if err != nil {
		t.Fatalf("SendPaths failed: %v", err)
	}

	rx := <-rxCh
	if rx.err != nil {
		t.Fatalf("Receive directory failed: %v", rx.err)
	}
	if len(rx.res.Files) != 4 {
		t.Fatalf("expected 4 files received, got %d", len(rx.res.Files))
	}

	// Verify every file exists at its exact relative path under saveDir with matching BLAKE3!
	for idx, f := range rx.res.Files {
		wantPath := filepath.Join(saveDir, filepath.FromSlash(sentM.Files[idx].RelPath))
		if f.SavedPath != wantPath {
			t.Fatalf("saved path mismatch: got %q want %q", f.SavedPath, wantPath)
		}
		gotData, err := os.ReadFile(f.SavedPath)
		if err != nil {
			t.Fatalf("read received file %s failed: %v", f.SavedPath, err)
		}
		sum := blake3.Sum256(gotData)
		if hex.EncodeToString(sum[:]) != sentM.Files[idx].FileHash {
			t.Fatalf("file %s BLAKE3 mismatch", f.RelPath)
		}
	}
}

func makePattern(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte((i * 29) ^ (i >> 7))
	}
	return b
}
