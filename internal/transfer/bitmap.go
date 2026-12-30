package transfer

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"lukechampine.com/blake3"
)

// ResumeState persists completed chunk progress on disk (".part.state") per Section 7.7.
// On crash, power loss, or network drop, reopening the same ResumeState lets the
// receiver pull ONLY missing chunks.
type ResumeState struct {
	TransferID        string    `json:"transfer_id"`
	ResumeKey         string    `json:"resume_key"`
	RelPath           string    `json:"rel_path"`
	TotalSize         int64     `json:"total_size"`
	ChunkSize         int32     `json:"chunk_size"`
	TotalChunks       int       `json:"total_chunks"`
	FileHash          string    `json:"file_hash"`
	SourceFingerprint string    `json:"source_fingerprint"`
	BitmapB64         string    `json:"bitmap_b64"`
	UpdatedAt         time.Time `json:"updated_at"`

	mu     sync.Mutex `json:"-"`
	path   string     `json:"-"`
	bitmap []byte     `json:"-"`
	done   int        `json:"-"`
}

// ComputeResumeKey derives a deterministic 16-byte hex key identifying a resumable
// file transfer from a specific verified peer.
func ComputeResumeKey(sourceFP, relPath string, totalSize int64, chunkSize int32, fileHash string) string {
	h := blake3.New(32, nil)
	_, _ = h.Write([]byte("synack-resume-v1|"))
	_, _ = h.Write([]byte(sourceFP))
	_, _ = h.Write([]byte("|"))
	_, _ = h.Write([]byte(relPath))
	_, _ = h.Write([]byte(fmt.Sprintf("|%d|%d|", totalSize, chunkSize)))
	_, _ = h.Write([]byte(fileHash))
	sum := h.Sum(nil)
	return hex.EncodeToString(sum[:16])
}

// PartPaths returns the ".part" data file and ".part.state" metadata file paths inside saveDir.
func PartPaths(saveDir, resumeKey string) (partPath, statePath string) {
	base := filepath.Join(saveDir, fmt.Sprintf(".synack-%s.part", resumeKey))
	return base, base + ".state"
}

// OpenOrCreateResumeState loads an existing matching ResumeState from statePath if valid,
// or initializes a fresh state with all chunks unmarked.
func OpenOrCreateResumeState(
	statePath, transferID, resumeKey, relPath, fileHash, sourceFP string,
	totalSize int64, chunkSize int32, totalChunks int,
) (*ResumeState, bool, error) {
	byteLen := (totalChunks + 7) / 8

	raw, err := os.ReadFile(statePath)
	if err == nil && len(raw) > 0 {
		var st ResumeState
		if jsonErr := json.Unmarshal(raw, &st); jsonErr == nil {
			if st.ResumeKey == resumeKey &&
				st.TotalSize == totalSize &&
				st.ChunkSize == chunkSize &&
				st.TotalChunks == totalChunks &&
				st.FileHash == fileHash &&
				st.SourceFingerprint == sourceFP {
				bm, decErr := base64.StdEncoding.DecodeString(st.BitmapB64)
				if decErr == nil && len(bm) == byteLen {
					st.path = statePath
					st.bitmap = bm
					st.TransferID = transferID
					st.done = countBits(bm, totalChunks)
					return &st, true, nil
				}
			}
		}
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, false, err
	}

	st := &ResumeState{
		TransferID:        transferID,
		ResumeKey:         resumeKey,
		RelPath:           relPath,
		TotalSize:         totalSize,
		ChunkSize:         chunkSize,
		TotalChunks:       totalChunks,
		FileHash:          fileHash,
		SourceFingerprint: sourceFP,
		UpdatedAt:         time.Now().UTC(),
		path:              statePath,
		bitmap:            make([]byte, byteLen),
	}
	if err := st.Save(); err != nil {
		return nil, false, err
	}
	return st, false, nil
}

// IsDone reports whether chunk idx has already been received and verified.
func (s *ResumeState) IsDone(idx int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if idx < 0 || idx >= s.TotalChunks {
		return false
	}
	return (s.bitmap[idx/8] & (1 << uint(idx%8))) != 0
}

// MarkDone marks chunk idx complete and atomically persists the updated bitmap to disk.
func (s *ResumeState) MarkDone(idx int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if idx < 0 || idx >= s.TotalChunks {
		return fmt.Errorf("chunk index %d out of range [0,%d)", idx, s.TotalChunks)
	}
	mask := byte(1 << uint(idx%8))
	if (s.bitmap[idx/8] & mask) == 0 {
		s.bitmap[idx/8] |= mask
		s.done++
	}
	return s.saveLocked()
}

// MissingChunks returns all chunk indices not yet marked complete, in ascending order.
func (s *ResumeState) MissingChunks() []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]int, 0, s.TotalChunks-s.done)
	for i := 0; i < s.TotalChunks; i++ {
		if (s.bitmap[i/8] & (1 << uint(i%8))) == 0 {
			out = append(out, i)
		}
	}
	return out
}

// CompletedBytes returns the total number of verified bytes recorded in the bitmap.
func (s *ResumeState) CompletedBytes() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	var total int64
	cs := int64(s.ChunkSize)
	for i := 0; i < s.TotalChunks; i++ {
		if (s.bitmap[i/8] & (1 << uint(i%8))) != 0 {
			off := int64(i) * cs
			length := cs
			if remain := s.TotalSize - off; remain < length {
				length = remain
			}
			total += length
		}
	}
	return total
}

// CompletedChunks returns the count of finished chunks.
func (s *ResumeState) CompletedChunks() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.done
}

// Save atomically persists the state file to disk.
func (s *ResumeState) Save() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveLocked()
}

func (s *ResumeState) saveLocked() error {
	if s.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	s.BitmapB64 = base64.StdEncoding.EncodeToString(s.bitmap)
	s.UpdatedAt = time.Now().UTC()
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// CleanStalePartFiles removes abandoned ".synack-*.part" and ".part.state" files older than maxAge (Section 18).
func CleanStalePartFiles(saveDir string, maxAge time.Duration) int {
	if maxAge <= 0 {
		maxAge = 7 * 24 * time.Hour
	}
	entries, err := os.ReadDir(saveDir)
	if err != nil {
		return 0
	}
	cutoff := time.Now().Add(-maxAge)
	removed := 0
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasPrefix(name, ".synack-") || (!strings.HasSuffix(name, ".part") && !strings.HasSuffix(name, ".part.state")) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if info.ModTime().Before(cutoff) {
			if os.Remove(filepath.Join(saveDir, name)) == nil {
				removed++
			}
		}
	}
	return removed
}

func countBits(bm []byte, limit int) int {
	n := 0
	for i := 0; i < limit; i++ {
		if (bm[i/8] & (1 << uint(i%8))) != 0 {
			n++
		}
	}
	return n
}
