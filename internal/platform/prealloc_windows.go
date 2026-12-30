//go:build windows

package platform

import (
	"os"
)

// PreallocateFile reserves file size on Windows by setting the end-of-file pointer.
// Note: Windows does not provide Linux fallocate(2); Truncate uses SetFilePointerEx +
// SetEndOfFile which validates disk allocation cleanly without blocking to zero-fill.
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
