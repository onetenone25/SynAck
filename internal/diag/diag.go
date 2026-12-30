package diag

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"synack/internal/platform"
	"synack/internal/store"
	"synack/internal/version"
)

// BundleSummary is embedded as system_info.json inside the diagnostics archive.
// Privacy Redline (Hard Constraint #6): NEVER includes private keys, session keys, or file contents!
type BundleSummary struct {
	ExportedAt      time.Time           `json:"exported_at"`
	AppName         string              `json:"app_name"`
	AppVersion      string              `json:"app_version"`
	ProtocolVersion string              `json:"protocol_version"`
	GoVersion       string              `json:"go_version"`
	OS              string              `json:"os"`
	Arch            string              `json:"arch"`
	NumCPU          int                 `json:"num_cpu"`
	Portable        bool                `json:"portable"`
	DeviceID        string              `json:"device_id"`
	PubKeyFP        string              `json:"pubkey_fp"`
	IPv6Status      platform.IPv6Status `json:"ipv6_status"`
	Config          store.Config        `json:"config"`
}

// ExportOptions configures one-click diagnostics bundle export (Section 11).
type ExportOptions struct {
	OutputPath string
	Paths      platform.DataPaths
	DeviceID   string
	PubKeyFP   string
	Config     store.Config
}

// ExportBundle packs system info, IPv6 status, non-secret config, and rotated log files
// into a single zip file ready for AI/developer troubleshooting.
// Explicitly skips any key files (*.key, *.dpapi, identity.*).
func ExportBundle(opts ExportOptions) (string, error) {
	outPath := opts.OutputPath
	if outPath == "" {
		outPath = filepath.Join(opts.Paths.ConfigDir, fmt.Sprintf("synack-diag-%s.zip", time.Now().Format("20060102-150405")))
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return "", err
	}

	zf, err := os.Create(outPath)
	if err != nil {
		return "", fmt.Errorf("create diagnostics zip: %w", err)
	}
	defer zf.Close()

	zw := zip.NewWriter(zf)
	defer zw.Close()

	summary := BundleSummary{
		ExportedAt:      time.Now().UTC(),
		AppName:         version.AppName,
		AppVersion:      version.AppVersion,
		ProtocolVersion: version.ProtocolVersion,
		GoVersion:       runtime.Version(),
		OS:              runtime.GOOS,
		Arch:            runtime.GOARCH,
		NumCPU:          runtime.NumCPU(),
		Portable:        opts.Paths.Portable,
		DeviceID:        opts.DeviceID,
		PubKeyFP:        opts.PubKeyFP,
		IPv6Status:      platform.InspectIPv6Status(),
		Config:          opts.Config,
	}

	summaryBytes, err := json.MarshalIndent(summary, "", "  ")
	if err != nil {
		return "", err
	}
	if err := addBytesToZip(zw, "system_info.json", summaryBytes); err != nil {
		return "", err
	}

	// Include only *.log files from LogDir (NEVER copy identity keys or user data files!).
	if opts.Paths.LogDir != "" {
		entries, err := os.ReadDir(opts.Paths.LogDir)
		if err == nil {
			for _, e := range entries {
				if e.IsDir() {
					continue
				}
				name := e.Name()
				lower := strings.ToLower(name)
				if !strings.HasSuffix(lower, ".log") {
					continue
				}
				if strings.Contains(lower, "key") || strings.Contains(lower, "dpapi") || strings.Contains(lower, "secret") {
					continue
				}
				full := filepath.Join(opts.Paths.LogDir, name)
				if err := addFileToZip(zw, "logs/"+name, full); err != nil {
					return "", err
				}
			}
		}
	}

	if err := zw.Close(); err != nil {
		return "", err
	}
	return outPath, nil
}

func addBytesToZip(zw *zip.Writer, name string, data []byte) error {
	w, err := zw.Create(name)
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

func addFileToZip(zw *zip.Writer, zipName, diskPath string) error {
	f, err := os.Open(diskPath)
	if err != nil {
		return err
	}
	defer f.Close()
	w, err := zw.Create(zipName)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, f)
	return err
}
