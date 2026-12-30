package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

const CurrentHistorySchemaVersion = 1

// HistoryRecord represents one file/directory transfer entry managed by SynAck (Section 10 & 12).
type HistoryRecord struct {
	ID              string    `json:"id"`
	TransferID      string    `json:"transfer_id"`
	Direction       string    `json:"direction"` // "send" | "receive"
	PeerDeviceID    string    `json:"peer_device_id,omitempty"`
	PeerName        string    `json:"peer_name"`
	PeerFingerprint string    `json:"peer_fingerprint,omitempty"`
	FileName        string    `json:"file_name"`
	FileCount       int       `json:"file_count"`
	LocalPath       string    `json:"local_path"`
	ContentURI      string    `json:"content_uri,omitempty"` // Android MediaStore content:// URI for native viewer
	Size            int64     `json:"size"`
	FileHash        string    `json:"file_hash,omitempty"`
	Status          string    `json:"status"` // "completed" | "failed" | "cancelled"
	ErrorMessage    string    `json:"error_message,omitempty"`
	DurationMs      int64     `json:"duration_ms"`
	Timestamp       time.Time `json:"timestamp"`
}

type historyFile struct {
	SchemaVersion int             `json:"schema_version"`
	Records       []HistoryRecord `json:"records"`
}

// HistoryStore persists transfer history in history.json (human-readable, 0600 perms, Section 12).
type HistoryStore struct {
	path string

	mu      sync.RWMutex
	records []HistoryRecord
}

// OpenHistoryStore loads transfer history from configDir (or initializes an empty store).
func OpenHistoryStore(configDir string) (*HistoryStore, error) {
	hs := &HistoryStore{
		path: filepath.Join(configDir, "history.json"),
	}
	raw, err := os.ReadFile(hs.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return hs, nil
		}
		return nil, err
	}
	var hf historyFile
	if err := json.Unmarshal(raw, &hf); err != nil {
		return nil, err
	}
	hs.records = hf.Records
	return hs, nil
}

// Add appends a transfer record and atomically saves history.json.
func (s *HistoryStore) Add(rec HistoryRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if rec.Timestamp.IsZero() {
		rec.Timestamp = time.Now().UTC()
	}
	if rec.ID == "" {
		rec.ID = rec.Timestamp.Format("20060102150405.000000")
	}
	s.records = append(s.records, rec)
	// Cap in-file history to most recent 500 entries so file stays light.
	if len(s.records) > 500 {
		s.records = s.records[len(s.records)-500:]
	}
	return s.saveLocked()
}

// List returns transfer records sorted newest-first.
func (s *HistoryStore) List() []HistoryRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]HistoryRecord, len(s.records))
	copy(out, s.records)
	sort.Slice(out, func(i, j int) bool {
		return out[i].Timestamp.After(out[j].Timestamp)
	})
	return out
}

// UpdateLocation updates a record's LocalPath and ContentURI (e.g. after exporting a legacy Android file).
func (s *HistoryStore) UpdateLocation(id, localPath, contentURI string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.records {
		if s.records[i].ID == id {
			if localPath != "" {
				s.records[i].LocalPath = localPath
			}
			if contentURI != "" {
				s.records[i].ContentURI = contentURI
			}
			return s.saveLocked()
		}
	}
	return nil
}

// Remove deletes a single record by ID.
func (s *HistoryStore) Remove(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.records[:0]
	for _, r := range s.records {
		if r.ID != id {
			out = append(out, r)
		}
	}
	s.records = out
	return s.saveLocked()
}

// Clear deletes all transfer history records (Section 10 & 12 "清空传输记录").
func (s *HistoryStore) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.records = nil
	return s.saveLocked()
}

func (s *HistoryStore) saveLocked() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(historyFile{
		SchemaVersion: CurrentHistorySchemaVersion,
		Records:       s.records,
	}, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}
