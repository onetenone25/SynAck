//go:build !android

package ui

import "fmt"

func androidExportReceivedFile(localPath, _ string) (string, string, error) {
	return localPath, "", nil
}

func androidOpenContentURI(_, _ string) error {
	return fmt.Errorf("android opener not available on this platform")
}

func androidOpenDownloadsFolder() error {
	return fmt.Errorf("android downloads folder opener not available on this platform")
}

func attachPlatformHooks(_ interface {
	SetOnFileReceived(fn func(localPath, relPath string) (string, string, error))
}) {
}
