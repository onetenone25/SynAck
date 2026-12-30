package transfer

import (
	"bytes"
	"context"
	"encoding/hex"
	"net"
	"os"
	"testing"
	"time"

	"lukechampine.com/blake3"

	"synack/internal/crypto"
	"synack/internal/handshake"
	"synack/internal/manifest"
	"synack/internal/store"
)

type memSource struct {
	name string
	data []byte
}

func (m *memSource) ReadAt(p []byte, off int64) (int, error) {
	if off >= int64(len(m.data)) {
		return 0, bytes.ErrTooLarge
	}
	n := copy(p, m.data[off:])
	return n, nil
}
func (m *memSource) Size() int64  { return int64(len(m.data)) }
func (m *memSource) Name() string { return m.name }

// virtualSource generates deterministic pseudo-random data on the fly with O(1) RAM,
// letting automated tests verify large transfers (e.g. 64MB+) without eating memory.
type virtualSource struct {
	name string
	size int64
}

func (v *virtualSource) ReadAt(p []byte, off int64) (int, error) {
	if off >= v.size {
		return 0, nil
	}
	n := int64(len(p))
	if off+n > v.size {
		n = v.size - off
	}
	for i := int64(0); i < n; i++ {
		p[i] = byte(((off + i) * 31) ^ ((off + i) >> 8))
	}
	return int(n), nil
}
func (v *virtualSource) Size() int64  { return v.size }
func (v *virtualSource) Name() string { return v.name }

func TestEndToEndHandshakeAndFileTransfer(t *testing.T) {
	// Test cases: 0-byte file, Chinese filename, and multi-chunk 10MB file.
	cases := []struct {
		name      string
		fileName  string
		size      int64
		chunkSize int32
	}{
		{"zero_byte", "空文件.txt", 0, 1024 * 1024},
		{"multi_chunk_10mb", "测试 文件 (中文).bin", 10*1024*1024 + 12345, 4 * 1024 * 1024},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			idA, _ := crypto.NewEphemeralIdentity()
			idB, _ := crypto.NewEphemeralIdentity()
			tsA, _ := store.OpenTrustStore(t.TempDir())
			tsB, _ := store.OpenTrustStore(t.TempDir())
			saveDir := t.TempDir()

			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()

			type rxOut struct {
				res *ReceiveResult
				err error
			}
			rxCh := make(chan rxOut, 1)
			go func() {
				conn, err := ln.Accept()
				if err != nil {
					rxCh <- rxOut{nil, err}
					return
				}
				hs, err := handshake.AsListener(context.Background(), conn, handshake.Options{
					Identity:   idB,
					DeviceName: "Receiver-B",
					IsLAN:      true,
					TrustStore: tsB,
					Verify:     func(_ context.Context, _ handshake.VerifyRequest) (bool, error) { return true, nil },
				})
				if err != nil {
					rxCh <- rxOut{nil, err}
					return
				}
				defer hs.Channel.Close()

				res, err := Receive(context.Background(), hs.Channel, ReceiveOptions{
					SaveDir:        saveDir,
					ConflictPolicy: store.ConflictRename,
					AcceptManifest: func(_ context.Context, _ manifest.Manifest) (bool, error) { return true, nil },
				})
				rxCh <- rxOut{res, err}
			}()

			cliConn, err := net.DialTimeout("tcp", ln.Addr().String(), 5*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			hsA, err := handshake.AsConnector(context.Background(), cliConn, handshake.Options{
				Identity:   idA,
				DeviceName: "Sender-A",
				IsLAN:      true,
				TrustStore: tsA,
				Verify:     func(_ context.Context, _ handshake.VerifyRequest) (bool, error) { return true, nil },
			})
			if err != nil {
				t.Fatalf("connector handshake failed: %v", err)
			}
			defer hsA.Channel.Close()

			src := &virtualSource{name: tc.fileName, size: tc.size}
			var lastPct float64
			sentManifest, err := Send(context.Background(), hsA.Channel, src, SendOptions{
				ChunkSize: tc.chunkSize,
				OnProgress: func(p Progress) {
					lastPct = p.Percent
				},
			})
			if err != nil {
				t.Fatalf("Send failed: %v", err)
			}

			rx := <-rxCh
			if rx.err != nil {
				t.Fatalf("Receive failed: %v", rx.err)
			}
			if rx.res.Size != tc.size {
				t.Fatalf("size mismatch: got %d want %d", rx.res.Size, tc.size)
			}
			if rx.res.FileHash != sentManifest.Files[0].FileHash {
				t.Fatalf("file hash mismatch: got %s want %s", rx.res.FileHash, sentManifest.Files[0].FileHash)
			}
			if lastPct != 100 {
				t.Fatalf("expected final progress 100%%, got %.1f%%", lastPct)
			}

			// Verify actual file written on disk matches expected BLAKE3.
			diskData, err := os.ReadFile(rx.res.SavedPath)
			if err != nil {
				t.Fatalf("ReadFile saved path failed: %v", err)
			}
			sum := blake3.Sum256(diskData)
			if hex.EncodeToString(sum[:]) != sentManifest.Files[0].FileHash {
				t.Fatalf("on-disk file hash mismatch")
			}
		})
	}
}
