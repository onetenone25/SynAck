package platform

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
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

	if runtime.GOOS == "android" {
		return resolveAndroidDataPaths(os.Getenv("FILESDIR"), os.Getenv("TMPDIR"))
	}

	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		portableData := filepath.Join(exeDir, "data")
		portableFlag := filepath.Join(exeDir, "portable.flag")
		isFlutterBundle := statExists(filepath.Join(portableData, "flutter_assets"))
		if statExists(portableFlag) || (statExists(portableData) && !isFlutterBundle) {
			dataRoot := portableData
			if isFlutterBundle {
				// Keep portable user data separate from Flutter's read-only data/flutter_assets bundle.
				dataRoot = filepath.Join(exeDir, "synack_data")
			}
			logs := filepath.Join(dataRoot, "logs")
			if err := os.MkdirAll(dataRoot, 0o700); err != nil {
				return DataPaths{}, err
			}
			if err := os.MkdirAll(logs, 0o700); err != nil {
				return DataPaths{}, err
			}
			return DataPaths{ConfigDir: dataRoot, LogDir: logs, Portable: true}, nil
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

func resolveAndroidDataPaths(filesDir, tmpDir string) (DataPaths, error) {
	base := strings.TrimSpace(filesDir)
	if base == "" {
		base = strings.TrimSpace(tmpDir)
	}
	if base == "" {
		base = os.TempDir()
	}
	cfgDir := filepath.Join(base, "synack")
	logDir := filepath.Join(cfgDir, "logs")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		return DataPaths{}, err
	}
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		return DataPaths{}, err
	}
	return DataPaths{ConfigDir: cfgDir, LogDir: logDir, Portable: false}, nil
}

// DefaultDownloadDir returns the user's Downloads/SynAck directory (or app private
// Downloads folder on Android where HOME is unset and rootfs is read-only).
func DefaultDownloadDir() string {
	if runtime.GOOS == "android" {
		if base := strings.TrimSpace(os.Getenv("FILESDIR")); base != "" {
			return filepath.Join(base, "Downloads")
		}
		if base := strings.TrimSpace(os.Getenv("TMPDIR")); base != "" {
			return filepath.Join(base, "Downloads")
		}
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "SynAckDownloads"
	}
	return filepath.Join(home, "Downloads", "SynAck")
}

// DefaultDeviceName returns the system hostname (or device model on Android) with a safe fallback (Section 18).
func DefaultDeviceName() string {
	return defaultDeviceNamePlatform()
}

// LocalAddress represents a non-loopback address enumerated locally (no network traffic).
type LocalAddress struct {
	Interface string
	IP        net.IP
	Mask      net.IPMask // IPv4/IPv6 subnet mask when available (used for directed LAN broadcast)
	IsIPv6    bool
	IsGlobal  bool
	// IsVirtual marks non-routable special-use IPv4 addresses (RFC 2544
	// benchmarking/TUN 198.18.0.0/15, CGNAT 100.64.0.0/10, 0.0.0.0/8 and
	// 240.0.0.0/4) as well as addresses belonging to known virtual/TUN/accelerator
	// interfaces (e.g. Meta, UU P2P LAN Play, vEthernet, VMware, Docker).
	// These are never reported as public (IsGlobal is false) or direct candidates.
	IsVirtual bool
}

// DirectedBroadcastIP computes the IPv4 directed subnet broadcast address (e.g. 192.168.1.255)
// for a LocalAddress if it is IPv4 with a valid 4-byte subnet mask.
func (a LocalAddress) DirectedBroadcastIP() net.IP {
	v4 := a.IP.To4()
	if v4 == nil || len(a.Mask) == 0 {
		return nil
	}
	m := a.Mask
	if len(m) == 16 {
		m = m[12:16]
	}
	if len(m) != 4 {
		return nil
	}
	// Skip /32 point-to-point masks where directed broadcast equals the host IP.
	if m[0] == 255 && m[1] == 255 && m[2] == 255 && m[3] == 255 {
		return nil
	}
	b := make(net.IP, 4)
	for i := 0; i < 4; i++ {
		b[i] = v4[i] | ^m[i]
	}
	return b
}

type rawInterfaceAddr struct {
	Interface string
	IP        net.IP
	Mask      net.IPMask
}

func enumerateViaStdNet() ([]rawInterfaceAddr, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var out []rawInterfaceAddr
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
			var mask net.IPMask
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
				mask = v.Mask
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil {
				continue
			}
			out = append(out, rawInterfaceAddr{
				Interface: iface.Name,
				IP:        ip,
				Mask:      mask,
			})
		}
	}
	return out, nil
}

// IsVirtualInterface reports whether a network interface name heuristically
// matches a known virtual, TUN/TAP, proxy/accelerator, hypervisor, or container
// adapter (for example "UU P2P LAN Play", "Meta", "natpierce", "vEthernet (Default Switch)",
// "tun0", "docker0"). Real physical interfaces such as "以太网", "WLAN", "Wi-Fi",
// "eth0", "enp3s0", "wlan0", and "en0" return false.
func IsVirtualInterface(name string) bool {
	trimmed := strings.TrimSpace(strings.ToLower(name))
	if trimmed == "" {
		return false
	}

	// Substring matches for unmistakable multi-character virtual adapter signatures.
	virtualSubstrings := []string{
		"uu p2p",
		"vethernet",
		"hyper-v",
		"vmware",
		"vmnet",
		"virtualbox",
		"vbox",
		"docker",
		"podman",
		"wintun",
		"wireguard",
		"tailscale",
		"zerotier",
		"natpierce",
		"clash",
		"mihomo",
		"sing-box",
		"singbox",
		"v2ray",
		"xray",
		"hamachi",
		"radmin",
		"openvpn",
		"nordlynx",
		"npcap",
		"loopback",
		"teredo",
		"isatap",
		"6to4",
		"bluetooth",
		"virbr",
		"flannel",
		"calico",
		"veth",
	}
	for _, sub := range virtualSubstrings {
		if strings.Contains(trimmed, sub) {
			return true
		}
	}

	// Prefix matches for Linux/macOS/BSD kernel virtual devices.
	for _, pfx := range []string{"br-", "cni", "utun", "feth", "docker"} {
		if strings.HasPrefix(trimmed, pfx) {
			return true
		}
	}

	// Exact token matches (splitting on whitespace and common punctuation) so short
	// names like "Meta", "WSL", "tun0", "tap0", "wg0", or "UU" do not false-positive
	// on unrelated physical adapter names.
	tokens := strings.FieldsFunc(trimmed, func(r rune) bool {
		switch r {
		case ' ', '\t', '-', '_', '(', ')', '.', '/', ':':
			return true
		default:
			return false
		}
	})
	for _, tok := range tokens {
		switch tok {
		case "meta", "wsl", "tun", "tap", "wg", "uu":
			return true
		}
		if isIndexedPrefix(tok, "tun") || isIndexedPrefix(tok, "tap") ||
			isIndexedPrefix(tok, "utun") || isIndexedPrefix(tok, "wg") {
			return true
		}
	}
	return false
}

func isIndexedPrefix(tok, pfx string) bool {
	if len(tok) <= len(pfx) || !strings.HasPrefix(tok, pfx) {
		return false
	}
	for i := len(pfx); i < len(tok); i++ {
		if tok[i] < '0' || tok[i] > '9' {
			return false
		}
	}
	return true
}

// EnumerateLocalAddresses inspects local network interfaces without generating any network traffic.
// On Android 11+ (API 30+), this uses Bionic's getifaddrs() to avoid Go net.Interfaces()'s
// SELinux-restricted RTM_GETLINK netlinkrib permission denied error.
func EnumerateLocalAddresses() ([]LocalAddress, error) {
	raw, err := enumerateRawInterfaceAddrs()
	if err != nil {
		return nil, err
	}
	var out []LocalAddress
	for _, r := range raw {
		ip := r.IP
		if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsMulticast() || isUnspecifiedIP(ip) {
			continue
		}
		isVirtualIface := IsVirtualInterface(r.Interface)
		isV6 := ip.To4() == nil
		isVirtual := isVirtualIface || (!isV6 && IsVirtualIPv4(ip))
		isGlobal := false
		if !isVirtual {
			if isV6 {
				isGlobal = IsGlobalIPv6(ip)
			} else {
				isGlobal = IsPublicIPv4(ip)
			}
		}
		out = append(out, LocalAddress{
			Interface: r.Interface,
			IP:        ip,
			Mask:      r.Mask,
			IsIPv6:    isV6,
			IsGlobal:  isGlobal,
			IsVirtual: isVirtual,
		})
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

// IsLocalLANReachable reports whether a LAN/private target IP shares a subnet
// with any non-virtual local interface on this device (loopback is always true).
// Used by the dial ladder to avoid wasting 10 seconds dialing a home router's
// 192.168.x.x address from a cellular 5G device on 10.x.x.x.
func IsLocalLANReachable(targetIP net.IP) bool {
	if targetIP == nil {
		return false
	}
	if targetIP.IsLoopback() {
		return true
	}
	addrs, err := EnumerateLocalAddresses()
	if err != nil || len(addrs) == 0 {
		return true // Conservative fallback when enumeration fails.
	}
	t4 := targetIP.To4()
	for _, a := range addrs {
		if a.IsVirtual || a.IP == nil {
			continue
		}
		if t4 != nil {
			l4 := a.IP.To4()
			if l4 == nil {
				continue
			}
			mask := a.Mask
			if len(mask) == 16 {
				mask = mask[12:16]
			}
			if len(mask) == 4 {
				subnet := &net.IPNet{IP: l4.Mask(mask), Mask: mask}
				if subnet.Contains(t4) {
					return true
				}
			} else if l4[0] == t4[0] && l4[1] == t4[1] && l4[2] == t4[2] {
				return true
			}
		} else {
			if a.IsIPv6 && len(a.Mask) == 16 {
				subnet := &net.IPNet{IP: a.IP.Mask(a.Mask), Mask: a.Mask}
				if subnet.Contains(targetIP) {
					return true
				}
			}
		}
	}
	return false
}

// Candidate priority tiers. Lower values are preferred. PriorityNone means the
// address is not eligible as a direct-connection candidate.
const (
	PriorityNone       = 0
	PriorityGlobalIPv6 = 1
	PriorityLAN        = 2
	PriorityPublicIPv4 = 3
)

var (
	netsRFC1918   = []*net.IPNet{mustCIDR("10.0.0.0/8"), mustCIDR("172.16.0.0/12"), mustCIDR("192.168.0.0/16")}
	netCGNAT      = mustCIDR("100.64.0.0/10")
	netRFC2544    = mustCIDR("198.18.0.0/15")
	netV4Unspec   = mustCIDR("0.0.0.0/8")
	netV4Reserved = mustCIDR("240.0.0.0/4")
	netIPv6ULA    = mustCIDR("fc00::/7")
)

func mustCIDR(s string) *net.IPNet {
	_, n, err := net.ParseCIDR(s)
	if err != nil {
		panic("platform: invalid CIDR " + s)
	}
	return n
}

func ipInAny(ip net.IP, nets ...*net.IPNet) bool {
	for _, n := range nets {
		if n != nil && n.Contains(ip) {
			return true
		}
	}
	return false
}

// IsRFC1918 reports whether ip is an IPv4 private-use (RFC 1918) address.
func IsRFC1918(ip net.IP) bool {
	v4 := ip.To4()
	return v4 != nil && ipInAny(v4, netsRFC1918...)
}

// IsCGNAT reports whether ip is in the IPv4 carrier-grade NAT range 100.64.0.0/10.
func IsCGNAT(ip net.IP) bool {
	v4 := ip.To4()
	return v4 != nil && netCGNAT.Contains(v4)
}

// IsRFC2544 reports whether ip is in the RFC 2544 benchmarking/TUN range 198.18.0.0/15.
func IsRFC2544(ip net.IP) bool {
	v4 := ip.To4()
	return v4 != nil && netRFC2544.Contains(v4)
}

// IsIPv6ULA reports whether ip is an IPv6 unique local address (fc00::/7).
func IsIPv6ULA(ip net.IP) bool {
	if ip == nil || ip.To4() != nil {
		return false
	}
	v6 := ip.To16()
	return v6 != nil && netIPv6ULA.Contains(v6)
}

// IsVirtualIPv4 reports whether ip is a special-use, non-routable IPv4 address
// that must never be advertised as public: RFC 2544 benchmarking/TUN
// (198.18.0.0/15), CGNAT (100.64.0.0/10), 0.0.0.0/8 and 240.0.0.0/4.
func IsVirtualIPv4(ip net.IP) bool {
	v4 := ip.To4()
	if v4 == nil {
		return false
	}
	return ipInAny(v4, netRFC2544, netCGNAT, netV4Unspec, netV4Reserved)
}

// IsPublicIPv4 reports whether ip is a directly assigned, globally routable
// IPv4 unicast address. Private, loopback, link-local, unspecified, multicast,
// broadcast, reserved, CGNAT and RFC 2544 addresses all return false.
func IsPublicIPv4(ip net.IP) bool {
	v4 := ip.To4()
	if v4 == nil {
		return false
	}
	if v4.IsLoopback() || v4.IsUnspecified() || v4.IsMulticast() || v4.IsLinkLocalUnicast() {
		return false
	}
	if IsRFC1918(v4) || IsVirtualIPv4(v4) {
		return false
	}
	return true
}

// IsGlobalIPv6 reports whether ip is a globally routable IPv6 unicast address.
// ULA (fc00::/7), link-local (fe80::/10), loopback, unspecified and multicast
// addresses all return false.
func IsGlobalIPv6(ip net.IP) bool {
	if ip == nil || ip.To4() != nil {
		return false
	}
	v6 := ip.To16()
	if v6 == nil {
		return false
	}
	if !v6.IsGlobalUnicast() || v6.IsPrivate() || v6.IsLinkLocalUnicast() ||
		v6.IsLoopback() || v6.IsUnspecified() || v6.IsMulticast() || IsIPv6ULA(v6) {
		return false
	}
	return true
}

func isUnspecifiedIP(ip net.IP) bool {
	if ip.IsUnspecified() {
		return true
	}
	v4 := ip.To4()
	return v4 != nil && netV4Unspec.Contains(v4)
}

// IPClass describes how an IP address maps onto candidate priority tiers.
type IPClass struct {
	Priority int
	IsIPv6   bool
	IsGlobal bool
	IsLAN    bool
}

// ClassifyIP classifies ip into a candidate priority tier:
//   - PriorityGlobalIPv6 (1): global unicast IPv6
//   - PriorityLAN (2): RFC 1918 IPv4 or IPv6 ULA (fc00::/7)
//   - PriorityPublicIPv4 (3): directly assigned public IPv4
//
// Everything else returns PriorityNone (0).
func ClassifyIP(ip net.IP) IPClass {
	if ip == nil {
		return IPClass{}
	}
	if v4 := ip.To4(); v4 != nil {
		switch {
		case IsRFC1918(v4):
			return IPClass{Priority: PriorityLAN, IsLAN: true}
		case IsPublicIPv4(v4):
			return IPClass{Priority: PriorityPublicIPv4, IsGlobal: true}
		default:
			return IPClass{}
		}
	}
	v6 := ip.To16()
	if v6 == nil {
		return IPClass{}
	}
	switch {
	case IsGlobalIPv6(v6):
		return IPClass{Priority: PriorityGlobalIPv6, IsIPv6: true, IsGlobal: true}
	case IsIPv6ULA(v6):
		return IPClass{Priority: PriorityLAN, IsIPv6: true, IsLAN: true}
	default:
		// Keep the address family visible even when ineligible.
		return IPClass{IsIPv6: true}
	}
}

// CandidateAddr is a local address usable for direct connections, tagged with
// a strict priority tier (1 = global IPv6, 2 = LAN, 3 = public IPv4).
type CandidateAddr struct {
	IP        net.IP
	Port      int
	IsIPv6    bool
	IsGlobal  bool
	IsLAN     bool
	Interface string
	Priority  int
}

// SortCandidates orders candidates strictly by ascending priority, with
// deterministic tie-breaking on IP bytes and interface name.
func SortCandidates(cands []CandidateAddr) {
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].Priority != cands[j].Priority {
			return cands[i].Priority < cands[j].Priority
		}
		if c := bytes.Compare(cands[i].IP.To16(), cands[j].IP.To16()); c != 0 {
			return c < 0
		}
		return cands[i].Interface < cands[j].Interface
	})
}

// BuildLocalCandidates enumerates local interface addresses (100% local, zero
// network traffic) and returns direct-connection candidates sorted strictly by
// priority. Virtual, loopback, link-local, unspecified, multicast and reserved
// addresses are excluded.
func BuildLocalCandidates(tcpPort int) ([]CandidateAddr, error) {
	addrs, err := EnumerateLocalAddresses()
	if err != nil {
		return nil, err
	}
	return candidatesFromLocal(addrs, tcpPort), nil
}

// candidatesFromLocal converts already-enumerated local addresses into sorted
// candidates. Kept separate so classification/sorting can be unit tested with
// synthetic addresses without relying on host NICs.
func candidatesFromLocal(addrs []LocalAddress, tcpPort int) []CandidateAddr {
	out := make([]CandidateAddr, 0, len(addrs))
	for _, a := range addrs {
		if a.IP == nil || a.IsVirtual {
			continue
		}
		c := ClassifyIP(a.IP)
		if c.Priority == PriorityNone {
			continue
		}
		out = append(out, CandidateAddr{
			IP:        append(net.IP(nil), a.IP...),
			Port:      tcpPort,
			IsIPv6:    c.IsIPv6,
			IsGlobal:  c.IsGlobal,
			IsLAN:     c.IsLAN,
			Interface: a.Interface,
			Priority:  c.Priority,
		})
	}
	SortCandidates(out)
	return out
}

// IPv6Status summarizes local IPv6/IPv4 readiness. It is computed purely from
// local interface enumeration (zero network packets).
type IPv6Status struct {
	HasGlobalIPv6   bool
	GlobalIPv6Addrs []string
	HasLANIPv4      bool
	LANIPv4Addrs    []string
	Summary         string
}

// InspectIPv6Status reports whether this host has global IPv6 and/or LAN IPv4
// addresses by inspecting local interfaces only. No network traffic is sent.
func InspectIPv6Status() IPv6Status {
	var st IPv6Status
	addrs, err := EnumerateLocalAddresses()
	if err != nil {
		st.Summary = "本地网络接口枚举失败: " + err.Error()
		return st
	}
	for _, a := range addrs {
		if a.IsVirtual {
			continue
		}
		if a.IsIPv6 {
			if IsGlobalIPv6(a.IP) {
				st.GlobalIPv6Addrs = append(st.GlobalIPv6Addrs, a.IP.String())
			}
			continue
		}
		if IsRFC1918(a.IP) {
			st.LANIPv4Addrs = append(st.LANIPv4Addrs, a.IP.String())
		}
	}
	sort.Strings(st.GlobalIPv6Addrs)
	sort.Strings(st.LANIPv4Addrs)
	st.HasGlobalIPv6 = len(st.GlobalIPv6Addrs) > 0
	st.HasLANIPv4 = len(st.LANIPv4Addrs) > 0
	switch {
	case st.HasGlobalIPv6 && st.HasLANIPv4:
		st.Summary = fmt.Sprintf("可用: 公网 IPv6 %d 个, 局域网 IPv4 %d 个 (仅本地枚举)", len(st.GlobalIPv6Addrs), len(st.LANIPv4Addrs))
	case st.HasGlobalIPv6:
		st.Summary = fmt.Sprintf("可用: 公网 IPv6 %d 个, 无局域网 IPv4 (仅本地枚举)", len(st.GlobalIPv6Addrs))
	case st.HasLANIPv4:
		st.Summary = fmt.Sprintf("可用: 仅局域网 IPv4 %d 个, 无公网 IPv6 (仅本地枚举)", len(st.LANIPv4Addrs))
	default:
		st.Summary = "未检测到公网 IPv6 或局域网 IPv4 地址 (仅本地枚举)"
	}
	return st
}

func statExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
