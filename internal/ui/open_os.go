package ui

import (
	"os/exec"
	"path/filepath"
	"runtime"
)

// openLocalPath opens a file or directory using the OS default handler (Files tab action).
func openLocalPath(p string) error {
	switch runtime.GOOS {
	case "windows":
		return exec.Command("cmd", "/c", "start", "", p).Start()
	case "darwin":
		return exec.Command("open", p).Start()
	default:
		return exec.Command("xdg-open", p).Start()
	}
}

// revealInFolder opens the containing folder (and selects the file on Windows).
func revealInFolder(p string) error {
	switch runtime.GOOS {
	case "windows":
		return exec.Command("explorer", "/select,", p).Start()
	case "darwin":
		return exec.Command("open", "-R", p).Start()
	default:
		return exec.Command("xdg-open", filepath.Dir(p)).Start()
	}
}
