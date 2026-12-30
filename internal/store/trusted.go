package store

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"synack/internal/crypto"
)

const CurrentTrustSchemaVersion = 1

// TrustedDevice stores a verified peer's public key and metadata in trusted.json (Section 12).
// Only public keys are stored here; losing this file causes no security loss.
type TrustedDevice struct {
	DeviceID     string    `json:"device_id"`
	Name         string    `json:"name"`
	PublicKeyB64 string    `json:"public_key"`
	Fingerprint  string    `json:"fingerprint"`
	FirstTrusted time.Time `json:"first_trusted"`
	LastSeen     time.Time `json:"last_seen"`
}

// TrustCheckResult describes the trust evaluation of a peer during handshake.
type TrustCheckResult int

const (
	TrustUnknown TrustCheckResult = iota
	TrustVerified
	TrustKeyChanged // Public key changed for a known device ID -> MUST re-verify (Section 6)!
)

type trustFile struct {
	SchemaVersion int             `json:"schema_version"`
	Devices       []TrustedDevice `json:"devices"`
}

// TrustStore manages TOFU (Trust On First Use) trusted devices (Section 6 & 12).
type TrustStore struct {
	path string

	mu      sync.RWMutex
	devices map[string]TrustedDevice // keyed by DeviceID
}

// OpenTrustStore loads trusted.json from configDir (or initializes an empty store).
func OpenTrustStore(configDir string) (*TrustStore, error) {
	ts := &TrustStore{
		path:    filepath.Join(configDir, "trusted.json"),
		devices: make(map[string]TrustedDevice),
	}
	raw, err := os.ReadFile(ts.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ts, nil
		}
		return nil, err
	}
	var tf trustFile
	if err := json.Unmarshal(raw, &tf); err != nil {
		return nil, fmt.Errorf("parse trusted.json: %w", err)
	}
	for _, d := range tf.Devices {
		if d.DeviceID != "" && d.PublicKeyB64 != "" {
			ts.devices[d.DeviceID] = d
		}
	}
	if tf.SchemaVersion < CurrentTrustSchemaVersion {
		backup := fmt.Sprintf("%s.v%d.%s.bak", ts.path, tf.SchemaVersion, time.Now().Format("20060102-150405"))
		_ = os.WriteFile(backup, raw, 0o600)
		_ = ts.saveLocked()
	}
	return ts, nil
}

// Check evaluates whether peer (deviceID, pubKey) is trusted, unknown, or has a changed key.
func (s *TrustStore) Check(deviceID string, pubKey ed25519.PublicKey) (TrustCheckResult, TrustedDevice) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	pubB64 := base64.StdEncoding.EncodeToString(pubKey)
	if existing, ok := s.devices[deviceID]; ok {
		if existing.PublicKeyB64 == pubB64 {
			return TrustVerified, existing
		}
		return TrustKeyChanged, existing
	}
	// Also scan by exact public key in case deviceID mapping changed.
	for _, d := range s.devices {
		if d.PublicKeyB64 == pubB64 {
			return TrustVerified, d
		}
	}
	return TrustUnknown, TrustedDevice{}
}

// Trust adds or updates a verified peer in trusted.json.
func (s *TrustStore) Trust(deviceID, name string, pubKey ed25519.PublicKey) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now().UTC()
	pubB64 := base64.StdEncoding.EncodeToString(pubKey)
	fp := crypto.FingerprintFromPublicKey(pubKey)

	existing, ok := s.devices[deviceID]
	if ok && existing.PublicKeyB64 == pubB64 {
		existing.LastSeen = now
		if existing.Name == "" {
			existing.Name = name
		}
		s.devices[deviceID] = existing
	} else {
		s.devices[deviceID] = TrustedDevice{
			DeviceID:     deviceID,
			Name:         name,
			PublicKeyB64: pubB64,
			Fingerprint:  fp,
			FirstTrusted: now,
			LastSeen:     now,
		}
	}
	return s.saveLocked()
}

// TouchLastSeen updates LastSeen for an existing trusted peer.
func (s *TrustStore) TouchLastSeen(deviceID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.devices[deviceID]
	if !ok {
		return nil
	}
	d.LastSeen = time.Now().UTC()
	s.devices[deviceID] = d
	return s.saveLocked()
}

// Rename changes the user-assigned display name of a trusted device.
func (s *TrustStore) Rename(deviceID, newName string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.devices[deviceID]
	if !ok {
		return os.ErrNotExist
	}
	d.Name = newName
	s.devices[deviceID] = d
	return s.saveLocked()
}

// Remove deletes a trusted device (equivalent to revoking trust / blocking auto-LAN verify).
func (s *TrustStore) Remove(deviceID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.devices, deviceID)
	return s.saveLocked()
}

// List returns all trusted devices sorted by most recently seen.
func (s *TrustStore) List() []TrustedDevice {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]TrustedDevice, 0, len(s.devices))
	for _, d := range s.devices {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].LastSeen.After(out[j].LastSeen)
	})
	return out
}

func (s *TrustStore) saveLocked() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	list := make([]TrustedDevice, 0, len(s.devices))
	for _, d := range s.devices {
		list = append(list, d)
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].DeviceID < list[j].DeviceID
	})
	data, err := json.MarshalIndent(trustFile{
		SchemaVersion: CurrentTrustSchemaVersion,
		Devices:       list,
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
