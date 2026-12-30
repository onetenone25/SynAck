//go:build !windows

package platform

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// FileKeyStore stores the Ed25519 private key in a 0600-permission file on Unix-like systems.
type FileKeyStore struct {
	path string
}

// NewDefaultKeyStore returns the 0600-permission file KeyStore on Unix-like systems.
func NewDefaultKeyStore(configDir string) KeyStore {
	return &FileKeyStore{
		path: filepath.Join(configDir, "identity.key"),
	}
}

func (s *FileKeyStore) LoadPrivateKey() ([]byte, error) {
	data, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, os.ErrNotExist
		}
		return nil, fmt.Errorf("read private key file: %w", err)
	}
	if len(data) == 0 {
		return nil, os.ErrNotExist
	}
	return data, nil
}

func (s *FileKeyStore) SavePrivateKey(key []byte) error {
	if len(key) == 0 {
		return errors.New("empty private key")
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, key, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// DiskInfo reports available bytes and filesystem name for preflight checks (Section 4).
type DiskInfo struct {
	FreeBytes   uint64
	Filesystem  string
	MaxFileSize uint64
}

// InspectDisk returns available disk space for dir on Unix-like systems.
func InspectDisk(dir string) (DiskInfo, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return DiskInfo{}, err
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return DiskInfo{}, err
	}
	return DiskInfo{
		FreeBytes:  st.Bavail * uint64(st.Bsize),
		Filesystem: "unix",
	}, nil
}
