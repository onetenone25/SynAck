//go:build windows

package platform

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// DPAPIKeyStore protects the device's long-term Ed25519 private key using
// Windows DPAPI (CryptProtectData / CryptUnprotectData), bound to the current user.
type DPAPIKeyStore struct {
	path string
}

// NewDefaultKeyStore returns the Windows DPAPI-backed KeyStore.
func NewDefaultKeyStore(configDir string) KeyStore {
	return &DPAPIKeyStore{
		path: filepath.Join(configDir, "identity.key.dpapi"),
	}
}

func (s *DPAPIKeyStore) LoadPrivateKey() ([]byte, error) {
	cipherBytes, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, os.ErrNotExist
		}
		return nil, fmt.Errorf("read dpapi key file: %w", err)
	}
	if len(cipherBytes) == 0 {
		return nil, os.ErrNotExist
	}
	inBlob := windows.DataBlob{
		Size: uint32(len(cipherBytes)),
		Data: &cipherBytes[0],
	}
	var outBlob windows.DataBlob
	if err := windows.CryptUnprotectData(&inBlob, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &outBlob); err != nil {
		return nil, fmt.Errorf("dpapi unprotect key: %w", err)
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(outBlob.Data)))

	plain := make([]byte, outBlob.Size)
	copy(plain, unsafe.Slice(outBlob.Data, outBlob.Size))
	return plain, nil
}

func (s *DPAPIKeyStore) SavePrivateKey(key []byte) error {
	if len(key) == 0 {
		return errors.New("empty private key")
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	inBlob := windows.DataBlob{
		Size: uint32(len(key)),
		Data: &key[0],
	}
	var outBlob windows.DataBlob
	if err := windows.CryptProtectData(&inBlob, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &outBlob); err != nil {
		return fmt.Errorf("dpapi protect key: %w", err)
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(outBlob.Data)))

	cipherBytes := make([]byte, outBlob.Size)
	copy(cipherBytes, unsafe.Slice(outBlob.Data, outBlob.Size))

	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, cipherBytes, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// DiskInfo reports available bytes and filesystem name for preflight checks (Section 4).
type DiskInfo struct {
	FreeBytes  uint64
	Filesystem string
	MaxFileSize uint64 // 0 means no low cap (e.g. NTFS/exFAT/ext4); FAT32 is 4GiB-1.
}

// InspectDisk returns available disk space and filesystem limits for dir.
func InspectDisk(dir string) (DiskInfo, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return DiskInfo{}, err
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return DiskInfo{}, err
	}
	ptr, err := syscall.UTF16PtrFromString(abs)
	if err != nil {
		return DiskInfo{}, err
	}
	var freeAvail, totalBytes, totalFree uint64
	if err := windows.GetDiskFreeSpaceEx(ptr, &freeAvail, &totalBytes, &totalFree); err != nil {
		return DiskInfo{}, fmt.Errorf("GetDiskFreeSpaceEx: %w", err)
	}

	fsName := ""
	volRoot := filepath.VolumeName(abs) + `\`
	if rootPtr, err := syscall.UTF16PtrFromString(volRoot); err == nil {
		fsBuf := make([]uint16, 256)
		if err := windows.GetVolumeInformation(rootPtr, nil, 0, nil, nil, nil, &fsBuf[0], uint32(len(fsBuf))); err == nil {
			fsName = syscall.UTF16ToString(fsBuf)
		}
	}

	var maxFile uint64
	if strings.EqualFold(fsName, "FAT32") {
		maxFile = (1 << 32) - 1 // 4GB - 1 byte
	} else if strings.EqualFold(fsName, "FAT") || strings.EqualFold(fsName, "FAT16") {
		maxFile = (1 << 31) - 1
	}

	return DiskInfo{
		FreeBytes:   freeAvail,
		Filesystem:  fsName,
		MaxFileSize: maxFile,
	}, nil
}
