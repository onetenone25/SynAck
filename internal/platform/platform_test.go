package platform

import (
	"net"
	"sort"
	"testing"
)

func TestIPClassification(t *testing.T) {
	tests := []struct {
		ip          string
		wantPublic  bool
		wantVirtual bool
		wantRFC1918 bool
		wantCGNAT   bool
		wantRFC2544 bool
		wantULA     bool
		wantV6Glob  bool
		wantPrio    int
		wantV6      bool
		wantGlobal  bool
		wantLAN     bool
	}{
		// RFC 2544 benchmarking / TUN range must never be public or eligible.
		{"198.18.0.1", false, true, false, false, true, false, false, PriorityNone, false, false, false},
		{"198.19.255.254", false, true, false, false, true, false, false, PriorityNone, false, false, false},
		{"198.17.255.255", true, false, false, false, false, false, false, PriorityPublicIPv4, false, true, false},
		{"198.20.0.1", true, false, false, false, false, false, false, PriorityPublicIPv4, false, true, false},
		// CGNAT 100.64.0.0/10.
		{"100.64.0.1", false, true, false, true, false, false, false, PriorityNone, false, false, false},
		{"100.127.255.255", false, true, false, true, false, false, false, PriorityNone, false, false, false},
		{"100.63.255.255", true, false, false, false, false, false, false, PriorityPublicIPv4, false, true, false},
		{"100.128.0.0", true, false, false, false, false, false, false, PriorityPublicIPv4, false, true, false},
		// Link-local, loopback, unspecified, multicast, broadcast.
		{"169.254.1.1", false, false, false, false, false, false, false, PriorityNone, false, false, false},
		{"127.0.0.1", false, false, false, false, false, false, false, PriorityNone, false, false, false},
		{"0.0.0.0", false, true, false, false, false, false, false, PriorityNone, false, false, false},
		{"0.1.2.3", false, true, false, false, false, false, false, PriorityNone, false, false, false},
		{"224.0.0.1", false, false, false, false, false, false, false, PriorityNone, false, false, false},
		{"239.255.255.250", false, false, false, false, false, false, false, PriorityNone, false, false, false},
		{"240.0.0.1", false, true, false, false, false, false, false, PriorityNone, false, false, false},
		{"255.255.255.255", false, true, false, false, false, false, false, PriorityNone, false, false, false},
		// RFC 1918 LAN IPv4.
		{"192.168.1.26", false, false, true, false, false, false, false, PriorityLAN, false, false, true},
		{"10.0.0.5", false, false, true, false, false, false, false, PriorityLAN, false, false, true},
		{"172.16.0.1", false, false, true, false, false, false, false, PriorityLAN, false, false, true},
		{"172.31.255.254", false, false, true, false, false, false, false, PriorityLAN, false, false, true},
		{"172.15.255.255", true, false, false, false, false, false, false, PriorityPublicIPv4, false, true, false},
		{"172.32.0.0", true, false, false, false, false, false, false, PriorityPublicIPv4, false, true, false},
		// Directly assigned public IPv4.
		{"8.8.8.8", true, false, false, false, false, false, false, PriorityPublicIPv4, false, true, false},
		{"1.1.1.1", true, false, false, false, false, false, false, PriorityPublicIPv4, false, true, false},
		// IPv4-mapped IPv6 forms must classify as IPv4.
		{"::ffff:192.168.1.26", false, false, true, false, false, false, false, PriorityLAN, false, false, true},
		{"::ffff:8.8.8.8", true, false, false, false, false, false, false, PriorityPublicIPv4, false, true, false},
		{"::ffff:198.18.0.1", false, true, false, false, true, false, false, PriorityNone, false, false, false},
		// Global unicast IPv6 (including the example address from the bug report).
		{"2409:8a14::1", false, false, false, false, false, false, true, PriorityGlobalIPv6, true, true, false},
		{"240e:3b0:1::1", false, false, false, false, false, false, true, PriorityGlobalIPv6, true, true, false},
		// IPv6 link-local / ULA / loopback / unspecified / multicast.
		{"fe80::1", false, false, false, false, false, false, false, PriorityNone, true, false, false},
		{"fd00::1", false, false, false, false, false, true, false, PriorityLAN, true, false, true},
		{"fc00::1", false, false, false, false, false, true, false, PriorityLAN, true, false, true},
		{"::1", false, false, false, false, false, false, false, PriorityNone, true, false, false},
		{"::", false, false, false, false, false, false, false, PriorityNone, true, false, false},
		{"ff02::1", false, false, false, false, false, false, false, PriorityNone, true, false, false},
		{"ff00::1", false, false, false, false, false, false, false, PriorityNone, true, false, false},
	}

	for _, tc := range tests {
		t.Run(tc.ip, func(t *testing.T) {
			ip := net.ParseIP(tc.ip)
			if ip == nil {
				t.Fatalf("bad test IP %q", tc.ip)
			}
			if got := IsPublicIPv4(ip); got != tc.wantPublic {
				t.Errorf("IsPublicIPv4(%s) = %v, want %v", tc.ip, got, tc.wantPublic)
			}
			if got := IsVirtualIPv4(ip); got != tc.wantVirtual {
				t.Errorf("IsVirtualIPv4(%s) = %v, want %v", tc.ip, got, tc.wantVirtual)
			}
			if got := IsRFC1918(ip); got != tc.wantRFC1918 {
				t.Errorf("IsRFC1918(%s) = %v, want %v", tc.ip, got, tc.wantRFC1918)
			}
			if got := IsCGNAT(ip); got != tc.wantCGNAT {
				t.Errorf("IsCGNAT(%s) = %v, want %v", tc.ip, got, tc.wantCGNAT)
			}
			if got := IsRFC2544(ip); got != tc.wantRFC2544 {
				t.Errorf("IsRFC2544(%s) = %v, want %v", tc.ip, got, tc.wantRFC2544)
			}
			if got := IsIPv6ULA(ip); got != tc.wantULA {
				t.Errorf("IsIPv6ULA(%s) = %v, want %v", tc.ip, got, tc.wantULA)
			}
			if got := IsGlobalIPv6(ip); got != tc.wantV6Glob {
				t.Errorf("IsGlobalIPv6(%s) = %v, want %v", tc.ip, got, tc.wantV6Glob)
			}

			got := ClassifyIP(ip)
			if got.Priority != tc.wantPrio {
				t.Errorf("ClassifyIP(%s).Priority = %d, want %d", tc.ip, got.Priority, tc.wantPrio)
			}
			if got.IsIPv6 != tc.wantV6 {
				t.Errorf("ClassifyIP(%s).IsIPv6 = %v, want %v", tc.ip, got.IsIPv6, tc.wantV6)
			}
			if got.IsGlobal != tc.wantGlobal {
				t.Errorf("ClassifyIP(%s).IsGlobal = %v, want %v", tc.ip, got.IsGlobal, tc.wantGlobal)
			}
			if got.IsLAN != tc.wantLAN {
				t.Errorf("ClassifyIP(%s).IsLAN = %v, want %v", tc.ip, got.IsLAN, tc.wantLAN)
			}
		})
	}
}

func TestClassifyNilAndInvalidIP(t *testing.T) {
	for _, ip := range []net.IP{nil, net.IP{}, net.IP{1, 2, 3}} {
		if IsPublicIPv4(ip) || IsVirtualIPv4(ip) || IsRFC1918(ip) || IsCGNAT(ip) ||
			IsRFC2544(ip) || IsIPv6ULA(ip) || IsGlobalIPv6(ip) {
			t.Errorf("nil/invalid IP %v must not match any class", ip)
		}
		got := ClassifyIP(ip)
		if got != (IPClass{}) {
			t.Errorf("ClassifyIP(%v) = %+v, want zero IPClass", ip, got)
		}
	}
}

func TestIsLANIPCompatibility(t *testing.T) {
	lan := []string{"127.0.0.1", "10.0.0.1", "172.16.0.1", "192.168.1.26", "169.254.1.1", "fe80::1", "fd00::1"}
	for _, s := range lan {
		if !IsLANIP(net.ParseIP(s)) {
			t.Errorf("IsLANIP(%s) = false, want true", s)
		}
	}
	notLAN := []string{"8.8.8.8", "2409:8a14::1", "198.18.0.1", "100.64.0.1"}
	for _, s := range notLAN {
		if IsLANIP(net.ParseIP(s)) {
			t.Errorf("IsLANIP(%s) = true, want false", s)
		}
	}
	if IsLANIP(nil) {
		t.Error("IsLANIP(nil) = true, want false")
	}
}

func TestSortCandidatesStrictPriority(t *testing.T) {
	mk := func(s, iface string, port int) CandidateAddr {
		ip := net.ParseIP(s)
		c := ClassifyIP(ip)
		return CandidateAddr{
			IP:        ip,
			Port:      port,
			IsIPv6:    c.IsIPv6,
			IsGlobal:  c.IsGlobal,
			IsLAN:     c.IsLAN,
			Interface: iface,
			Priority:  c.Priority,
		}
	}
	// Deliberately shuffled across all three priority tiers.
	cands := []CandidateAddr{
		mk("8.8.8.8", "eth0", 5000),
		mk("fd00::1", "eth0", 5000),
		mk("2409:8a14::2", "wlan0", 5000),
		mk("192.168.1.26", "wlan0", 5000),
		mk("1.1.1.1", "eth1", 5000),
		mk("2409:8a14::1", "eth0", 5000),
		mk("10.0.0.5", "eth0", 5000),
	}
	SortCandidates(cands)

	wantIPs := []string{
		"2409:8a14::1", // priority 1
		"2409:8a14::2", // priority 1
		"10.0.0.5",     // priority 2
		"192.168.1.26", // priority 2
		"fd00::1",      // priority 2
		"1.1.1.1",      // priority 3
		"8.8.8.8",      // priority 3
	}
	wantPrios := []int{1, 1, 2, 2, 2, 3, 3}
	for i, c := range cands {
		if c.IP.String() != wantIPs[i] {
			t.Errorf("candidate[%d] = %s, want %s", i, c.IP, wantIPs[i])
		}
		if c.Priority != wantPrios[i] {
			t.Errorf("candidate[%d] priority = %d, want %d", i, c.Priority, wantPrios[i])
		}
		if i > 0 && cands[i-1].Priority > c.Priority {
			t.Fatalf("priorities not sorted at index %d: %d > %d", i, cands[i-1].Priority, c.Priority)
		}
	}

	// Same IP and priority: interface name breaks ties deterministically.
	tie := []CandidateAddr{
		mk("192.168.1.26", "wlan0", 5000),
		mk("192.168.1.26", "eth0", 5000),
	}
	SortCandidates(tie)
	if tie[0].Interface != "eth0" || tie[1].Interface != "wlan0" {
		t.Errorf("tie-break order = [%s, %s], want [eth0, wlan0]", tie[0].Interface, tie[1].Interface)
	}
}

func TestCandidatesFromLocalSynthetic(t *testing.T) {
	addrs := []LocalAddress{
		{Interface: "tun0", IP: net.ParseIP("198.18.0.1"), IsIPv6: false, IsVirtual: true},
		{Interface: "tun0", IP: net.ParseIP("100.64.0.1"), IsIPv6: false, IsVirtual: true},
		{Interface: "eth0", IP: net.ParseIP("2409:8a14::1"), IsIPv6: true, IsGlobal: true},
		{Interface: "eth0", IP: net.ParseIP("fe80::1"), IsIPv6: true},
		{Interface: "eth0", IP: net.ParseIP("fd00::1"), IsIPv6: true},
		{Interface: "wlan0", IP: net.ParseIP("192.168.1.26"), IsIPv6: false},
		{Interface: "eth0", IP: net.ParseIP("8.8.8.8"), IsIPv6: false, IsGlobal: true},
		{Interface: "lo", IP: net.ParseIP("127.0.0.1"), IsIPv6: false},
		{Interface: "eth0", IP: net.ParseIP("169.254.10.20"), IsIPv6: false},
	}
	const port = 51234
	cands := candidatesFromLocal(addrs, port)

	want := []struct {
		ip       string
		priority int
		isIPv6   bool
		isGlobal bool
		isLAN    bool
		iface    string
	}{
		{"2409:8a14::1", PriorityGlobalIPv6, true, true, false, "eth0"},
		{"192.168.1.26", PriorityLAN, false, false, true, "wlan0"},
		{"fd00::1", PriorityLAN, true, false, true, "eth0"},
		{"8.8.8.8", PriorityPublicIPv4, false, true, false, "eth0"},
	}
	if len(cands) != len(want) {
		t.Fatalf("got %d candidates (%+v), want %d", len(cands), cands, len(want))
	}
	for i, w := range want {
		c := cands[i]
		if c.IP.String() != w.ip || c.Priority != w.priority || c.IsIPv6 != w.isIPv6 ||
			c.IsGlobal != w.isGlobal || c.IsLAN != w.isLAN || c.Interface != w.iface || c.Port != port {
			t.Errorf("candidate[%d] = %+v, want ip=%s priority=%d ipv6=%v global=%v lan=%v iface=%s port=%d",
				i, c, w.ip, w.priority, w.isIPv6, w.isGlobal, w.isLAN, w.iface, port)
		}
		if i > 0 && cands[i-1].Priority > c.Priority {
			t.Errorf("candidates not sorted by priority at index %d", i)
		}
	}
}

func TestEnumerateLocalAddressesConsistency(t *testing.T) {
	addrs, err := EnumerateLocalAddresses()
	if err != nil {
		t.Fatalf("EnumerateLocalAddresses() error: %v", err)
	}
	for _, a := range addrs {
		if a.IP == nil {
			t.Fatalf("enumerated address with nil IP: %+v", a)
		}
		if a.IP.IsLoopback() || a.IP.IsLinkLocalUnicast() || a.IP.IsMulticast() || isUnspecifiedIP(a.IP) {
			t.Errorf("non-routable address leaked into enumeration: %+v", a)
		}
		if a.IsIPv6 != (a.IP.To4() == nil) {
			t.Errorf("IsIPv6 mismatch for %+v", a)
		}
		if a.IsGlobal {
			if a.IsIPv6 && !IsGlobalIPv6(a.IP) {
				t.Errorf("IPv6 %s marked global but IsGlobalIPv6=false", a.IP)
			}
			if !a.IsIPv6 && !IsPublicIPv4(a.IP) {
				t.Errorf("IPv4 %s marked global but IsPublicIPv4=false", a.IP)
			}
		}
		if a.IsVirtual && a.IsGlobal {
			t.Errorf("virtual address %s (%s) must not have IsGlobal=true", a.IP, a.Interface)
		}
		if IsVirtualInterface(a.Interface) && !a.IsVirtual {
			t.Errorf("virtual interface %q address %s not marked IsVirtual", a.Interface, a.IP)
		}
		if !a.IsIPv6 && IsVirtualIPv4(a.IP) {
			if !a.IsVirtual {
				t.Errorf("virtual/non-routable IPv4 %s not marked IsVirtual: %+v", a.IP, a)
			}
			if a.IsGlobal {
				t.Errorf("virtual/non-routable IPv4 %s must not have IsGlobal=true", a.IP)
			}
		}
		if (IsRFC2544(a.IP) || IsCGNAT(a.IP)) && a.IsGlobal {
			t.Errorf("RFC2544/CGNAT address %s must not be classified as global: %+v", a.IP, a)
		}
	}
}

func TestBuildLocalCandidatesHost(t *testing.T) {
	const port = 4242
	cands, err := BuildLocalCandidates(port)
	if err != nil {
		t.Fatalf("BuildLocalCandidates() error: %v", err)
	}
	for i, c := range cands {
		if c.Port != port {
			t.Errorf("candidate[%d] port = %d, want %d", i, c.Port, port)
		}
		if c.IP == nil {
			t.Fatalf("candidate[%d] has nil IP", i)
		}
		if c.Priority < PriorityGlobalIPv6 || c.Priority > PriorityPublicIPv4 {
			t.Errorf("candidate[%d] has invalid priority %d", i, c.Priority)
		}
		if i > 0 && cands[i-1].Priority > c.Priority {
			t.Errorf("candidates not sorted strictly by priority at index %d: %d > %d",
				i, cands[i-1].Priority, c.Priority)
		}
		cls := ClassifyIP(c.IP)
		if cls.Priority != c.Priority || cls.IsIPv6 != c.IsIPv6 || cls.IsGlobal != c.IsGlobal || cls.IsLAN != c.IsLAN {
			t.Errorf("candidate[%d] fields %+v disagree with ClassifyIP(%s) = %+v", i, c, c.IP, cls)
		}
		if IsVirtualIPv4(c.IP) || IsRFC2544(c.IP) || IsCGNAT(c.IP) || IsRFC1918(c.IP) && c.IsGlobal {
			t.Errorf("candidate[%d] %s is non-routable/private but has priority %d/global=%v",
				i, c.IP, c.Priority, c.IsGlobal)
		}
		if c.IP.IsLoopback() || c.IP.IsLinkLocalUnicast() || c.IP.IsMulticast() || isUnspecifiedIP(c.IP) {
			t.Errorf("candidate[%d] %s is not a routable unicast address", i, c.IP)
		}
		if c.IsGlobal != (c.Priority == PriorityGlobalIPv6 || c.Priority == PriorityPublicIPv4) {
			t.Errorf("candidate[%d] IsGlobal=%v inconsistent with priority %d", i, c.IsGlobal, c.Priority)
		}
		if c.IsLAN != (c.Priority == PriorityLAN) {
			t.Errorf("candidate[%d] IsLAN=%v inconsistent with priority %d", i, c.IsLAN, c.Priority)
		}
		if c.Priority == PriorityGlobalIPv6 && !IsGlobalIPv6(c.IP) {
			t.Errorf("priority 1 candidate %s is not global IPv6", c.IP)
		}
		if c.Priority == PriorityLAN && !(IsRFC1918(c.IP) || IsIPv6ULA(c.IP)) {
			t.Errorf("priority 2 candidate %s is neither RFC1918 nor ULA", c.IP)
		}
		if c.Priority == PriorityPublicIPv4 && !IsPublicIPv4(c.IP) {
			t.Errorf("priority 3 candidate %s is not public IPv4", c.IP)
		}
	}
}

func TestInspectIPv6Status(t *testing.T) {
	st := InspectIPv6Status()
	if st.Summary == "" {
		t.Error("InspectIPv6Status().Summary is empty")
	}
	if st.HasGlobalIPv6 != (len(st.GlobalIPv6Addrs) > 0) {
		t.Errorf("HasGlobalIPv6=%v inconsistent with addrs %v", st.HasGlobalIPv6, st.GlobalIPv6Addrs)
	}
	if st.HasLANIPv4 != (len(st.LANIPv4Addrs) > 0) {
		t.Errorf("HasLANIPv4=%v inconsistent with addrs %v", st.HasLANIPv4, st.LANIPv4Addrs)
	}
	for _, s := range st.GlobalIPv6Addrs {
		ip := net.ParseIP(s)
		if ip == nil || !IsGlobalIPv6(ip) {
			t.Errorf("GlobalIPv6Addrs contains non-global address %q", s)
		}
	}
	for _, s := range st.LANIPv4Addrs {
		ip := net.ParseIP(s)
		if ip == nil || !IsRFC1918(ip) || IsVirtualIPv4(ip) {
			t.Errorf("LANIPv4Addrs contains non-LAN address %q", s)
		}
	}
	if !sort.StringsAreSorted(st.GlobalIPv6Addrs) {
		t.Errorf("GlobalIPv6Addrs not sorted: %v", st.GlobalIPv6Addrs)
	}
	if !sort.StringsAreSorted(st.LANIPv4Addrs) {
		t.Errorf("LANIPv4Addrs not sorted: %v", st.LANIPv4Addrs)
	}

	// Cross-check against the host's candidate list.
	cands, err := BuildLocalCandidates(12345)
	if err != nil {
		t.Fatalf("BuildLocalCandidates() error: %v", err)
	}
	var p1 []string
	var lanV4 []string
	for _, c := range cands {
		if c.Priority == PriorityGlobalIPv6 {
			p1 = append(p1, c.IP.String())
		}
		if c.Priority == PriorityLAN && !c.IsIPv6 {
			lanV4 = append(lanV4, c.IP.String())
		}
	}
	sort.Strings(p1)
	sort.Strings(lanV4)
	if !equalStrings(p1, st.GlobalIPv6Addrs) {
		t.Errorf("GlobalIPv6Addrs mismatch: status=%v candidates=%v", st.GlobalIPv6Addrs, p1)
	}
	if !equalStrings(lanV4, st.LANIPv4Addrs) {
		t.Errorf("LANIPv4Addrs mismatch: status=%v candidates=%v", st.LANIPv4Addrs, lanV4)
	}
}

func TestIsVirtualInterface(t *testing.T) {
	virtuals := []string{
		"UU P2P LAN Play",
		"Meta",
		"natpierce",
		"vEthernet (Default Switch)",
		"vEthernet (WSL)",
		"Clash",
		"mihomo-tun",
		"tun0",
		"tap0",
		"utun3",
		"wg0",
		"docker0",
		"br-1234abcd",
		"veth9a8b7c",
		"VMware Network Adapter VMnet8",
		"VirtualBox Host-Only Network",
		"Tailscale",
		"ZeroTier One [abc]",
		"Wintun Userspace Tunnel",
		"Bluetooth Network Connection",
	}
	for _, name := range virtuals {
		if !IsVirtualInterface(name) {
			t.Errorf("IsVirtualInterface(%q) = false, want true", name)
		}
	}

	physicals := []string{
		"以太网",
		"以太网 2",
		"WLAN",
		"Wi-Fi",
		"本地连接",
		"eth0",
		"en0",
		"enp3s0",
		"ens33",
		"wlan0",
		"wlp2s0",
		"rmnet_data0",
		"usb0",
	}
	for _, name := range physicals {
		if IsVirtualInterface(name) {
			t.Errorf("IsVirtualInterface(%q) = true, want false", name)
		}
	}
}

func TestDirectedBroadcastIP(t *testing.T) {
	a := LocalAddress{
		IP:   net.ParseIP("192.168.1.26"),
		Mask: net.CIDRMask(24, 32),
	}
	if got := a.DirectedBroadcastIP(); got == nil || got.String() != "192.168.1.255" {
		t.Fatalf("DirectedBroadcastIP(192.168.1.26/24) = %v, want 192.168.1.255", got)
	}
	p2p := LocalAddress{
		IP:   net.ParseIP("10.0.0.1"),
		Mask: net.CIDRMask(32, 32),
	}
	if got := p2p.DirectedBroadcastIP(); got != nil {
		t.Fatalf("DirectedBroadcastIP(/32) = %v, want nil", got)
	}
	v6 := LocalAddress{
		IP:     net.ParseIP("2409:8a14::1"),
		IsIPv6: true,
	}
	if got := v6.DirectedBroadcastIP(); got != nil {
		t.Fatalf("DirectedBroadcastIP(IPv6) = %v, want nil", got)
	}
}

func TestResolveAndroidDataPaths(t *testing.T) {
	filesDir := t.TempDir()
	dp, err := resolveAndroidDataPaths(filesDir, "")
	if err != nil {
		t.Fatalf("resolveAndroidDataPaths failed: %v", err)
	}
	if dp.Portable {
		t.Error("Android data paths should not be marked portable")
	}
	if !statExists(dp.ConfigDir) || !statExists(dp.LogDir) {
		t.Fatalf("Android config/log dirs were not created: %+v", dp)
	}

	// Fallback to tmpDir when FILESDIR is empty.
	tmpDir := t.TempDir()
	dp2, err := resolveAndroidDataPaths("", tmpDir)
	if err != nil {
		t.Fatalf("resolveAndroidDataPaths fallback failed: %v", err)
	}
	if !statExists(dp2.ConfigDir) || !statExists(dp2.LogDir) {
		t.Fatalf("Android fallback dirs were not created: %+v", dp2)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
