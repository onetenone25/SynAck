package group

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
)

const groupsFileName = "groups.json"

type groupsFileData struct {
	Version int                     `json:"version"`
	Groups  map[string]*GroupRecord `json:"groups"`
}

// Store persists persistent-mode GroupRecords to <configDir>/groups.json with
// 0600 permissions and atomic rename. Ephemeral groups are never written to disk.
type Store struct {
	path   string
	mu     sync.RWMutex
	groups map[string]*GroupRecord
}

// OpenStore loads existing persistent groups from configDir (or creates an empty store).
func OpenStore(configDir string) (*Store, error) {
	s := &Store{
		path:   filepath.Join(configDir, groupsFileName),
		groups: make(map[string]*GroupRecord),
	}
	if configDir == "" {
		return s, nil
	}
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return s, nil
		}
		return nil, fmt.Errorf("read groups.json: %w", err)
	}
	var data groupsFileData
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, fmt.Errorf("parse groups.json: %w", err)
	}
	for id, g := range data.Groups {
		if g == nil || g.Mode != ModePersistent {
			continue
		}
		if g.Members == nil {
			g.Members = make(map[string]*MemberRecord)
		}
		s.groups[id] = g
	}
	return s, nil
}

// List returns deep copies of all stored persistent groups sorted by creation time.
func (s *Store) List() []*GroupRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*GroupRecord, 0, len(s.groups))
	for _, g := range s.groups {
		out = append(out, g.Clone())
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt != out[j].CreatedAt {
			return out[i].CreatedAt < out[j].CreatedAt
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Get returns a deep copy of a stored persistent group.
func (s *Store) Get(groupID string) (*GroupRecord, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	g, ok := s.groups[groupID]
	if !ok {
		return nil, false
	}
	return g.Clone(), true
}

// Upsert saves or updates a persistent group on disk. Ephemeral groups are ignored.
func (s *Store) Upsert(g *GroupRecord) error {
	if g == nil || g.Mode != ModePersistent {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.groups[g.ID] = g.Clone()
	return s.saveLocked()
}

// Delete removes a persistent group from local storage.
func (s *Store) Delete(groupID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.groups[groupID]; !ok {
		return nil
	}
	delete(s.groups, groupID)
	return s.saveLocked()
}

func (s *Store) saveLocked() error {
	if s.path == "" || filepath.Dir(s.path) == "." {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	payload := groupsFileData{
		Version: 1,
		Groups:  s.groups,
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}
