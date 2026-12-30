package ui

import (
	"os/exec"
	"path/filepath"
	"runtime"
)

// openLocalPath opens a file using the OS default handler (Files tab action).
// On Android, it delegates to the native ACTION_VIEW intent using the MediaStore content:// URI.
func openLocalPath(p, contentURI, fileName string) error {
	switch runtime.GOOS {
	case "android":
		return androidOpenContentURI(contentURI, fileName)
	case "windows":
		return exec.Command("cmd", "/c", "start", "", p).Start()
	case "darwin":
		return exec.Command("open", p).Start()
	default:
		return exec.Command("xdg-open", p).Start()
	}
}

// revealInFolder opens the containing folder (and selects the file on Windows).
// On Android, it launches the system Downloads folder / DocumentsUI.
func revealInFolder(p string) error {
	switch runtime.GOOS {
	case "android":
		return androidOpenDownloadsFolder()
	case "windows":
		return exec.Command("explorer", "/select,", p).Start()
	case "darwin":
		return exec.Command("open", "-R", p).Start()
	default:
		return exec.Command("xdg-open", filepath.Dir(p)).Start()
	}
}
