package platform

import (
	"net"
	"os"
	"path/filepath"
	"runtime"
)

// KeyStore abstracts secure storage of the device's long-term Ed25519 private key.
// Upper layers depend only on this interface (Design Principle #4).
type KeyStore interface {
	LoadPrivateKey() ([]byte, error)
	SavePrivateKey(key []byte) error
}

// DataPaths holds resolved OS-appropriate (or portable-mode) storage directories.
type DataPaths struct {
	ConfigDir string
	LogDir    string
	Portable  bool
}

// ResolveDataPaths determines config and log directories per Section 12 of 企划.md.
// Portable mode activates if "<exeDir>/data" exists or "<exeDir>/portable.flag" exists.
func ResolveDataPaths(overrideDir string) (DataPaths, error) {
	if overrideDir != "" {
		cfg := overrideDir
		logs := filepath.Join(overrideDir, "logs")
		if err := os.MkdirAll(cfg, 0o700); err != nil {
			return DataPaths{}, err
		}
		if err := os.MkdirAll(logs, 0o700); err != nil {
			return DataPaths{}, err
		}
		return DataPaths{ConfigDir: cfg, LogDir: logs, Portable: true}, nil
	}

	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		portableData := filepath.Join(exeDir, "data")
		portableFlag := filepath.Join(exeDir, "portable.flag")
		if statExists(portableData) || statExists(portableFlag) {
			logs := filepath.Join(portableData, "logs")
			if err := os.MkdirAll(portableData, 0o700); err != nil {
				return DataPaths{}, err
			}
			if err := os.MkdirAll(logs, 0o700); err != nil {
				return DataPaths{}, err
			}
			return DataPaths{ConfigDir: portableData, LogDir: logs, Portable: true}, nil
		}
	}

	var cfgDir, logDir string
	switch runtime.GOOS {
	case "windows":
		base := os.Getenv("APPDATA")
		if base == "" {
			home, _ := os.UserHomeDir()
			base = filepath.Join(home, "AppData", "Roaming")
		}
		cfgDir = filepath.Join(base, "SynAck")
		logDir = filepath.Join(cfgDir, "logs")
	default:
		home, _ := os.UserHomeDir()
		xdgCfg := os.Getenv("XDG_CONFIG_HOME")
		if xdgCfg == "" {
			xdgCfg = filepath.Join(home, ".config")
		}
		xdgData := os.Getenv("XDG_DATA_HOME")
		if xdgData == "" {
			xdgData = filepath.Join(home, ".local", "share")
		}
		cfgDir = filepath.Join(xdgCfg, "synack")
		logDir = filepath.Join(xdgData, "synack", "logs")
	}

	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		return DataPaths{}, err
	}
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		return DataPaths{}, err
	}
	return DataPaths{ConfigDir: cfgDir, LogDir: logDir, Portable: false}, nil
}

// DefaultDownloadDir returns the user's Downloads/SynAck directory.
func DefaultDownloadDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "SynAckDownloads"
	}
	return filepath.Join(home, "Downloads", "SynAck")
}

// DefaultDeviceName returns the system hostname with a safe fallback (Section 18).
func DefaultDeviceName() string {
	name, err := os.Hostname()
	if err != nil || name == "" {
		return "SynAck-Device"
	}
	return name
}

// LocalAddress represents a non-loopback address enumerated locally (no network traffic).
type LocalAddress struct {
	Interface string
	IP        net.IP
	IsIPv6    bool
	IsGlobal  bool
}

// EnumerateLocalAddresses inspects local network interfaces without generating any network traffic.
func EnumerateLocalAddresses() ([]LocalAddress, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var out []LocalAddress
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
				continue
			}
			isV6 := ip.To4() == nil
			out = append(out, LocalAddress{
				Interface: iface.Name,
				IP:        ip,
				IsIPv6:    isV6,
				IsGlobal:  ip.IsGlobalUnicast() && !ip.IsPrivate(),
			})
		}
	}
	return out, nil
}

// IsLANIP reports whether ip is a loopback, private RFC1918, link-local, or ULA address.
func IsLANIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
}

func statExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
