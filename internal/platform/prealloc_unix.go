//go:build !windows

package platform

import (
	"os"
)

// PreallocateFile reserves disk space for size bytes on Unix-like systems.
func PreallocateFile(f *os.File, size int64) error {
	if size <= 0 {
		return nil
	}
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Size() >= size {
		return nil
	}
	return f.Truncate(size)
}
