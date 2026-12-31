//go:build windows

package updater

import (
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	hkeyCurrentUser = 0x80000001
	keyQueryValue   = 0x0001
	regSZ           = 1
	regDWORD        = 4
)

var (
	modAdvapi32       = syscall.NewLazyDLL("advapi32.dll")
	procRegOpenKeyExW = modAdvapi32.NewProc("RegOpenKeyExW")
	procRegQueryValW  = modAdvapi32.NewProc("RegQueryValueExW")
	procRegCloseKey   = modAdvapi32.NewProc("RegCloseKey")
)

func newHTTPClient(timeout time.Duration) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = proxyFromEnvOrWindows
	return &http.Client{
		Timeout:   timeout,
		Transport: tr,
	}
}

func proxyFromEnvOrWindows(req *http.Request) (*url.URL, error) {
	if u, err := http.ProxyFromEnvironment(req); err != nil || u != nil {
		return u, err
	}
	raw := readWindowsSystemProxy(req.URL.Scheme)
	if raw == "" {
		return nil, nil
	}
	return url.Parse(raw)
}

func readWindowsSystemProxy(scheme string) string {
	subkey, err := syscall.UTF16PtrFromString(`Software\Microsoft\Windows\CurrentVersion\Internet Settings`)
	if err != nil {
		return ""
	}
	var hKey uintptr
	r0, _, _ := procRegOpenKeyExW.Call(
		uintptr(hkeyCurrentUser),
		uintptr(unsafe.Pointer(subkey)),
		0,
		uintptr(keyQueryValue),
		uintptr(unsafe.Pointer(&hKey)),
	)
	if r0 != 0 {
		return ""
	}
	defer procRegCloseKey.Call(hKey)

	enabled, ok := queryRegDWORD(hKey, "ProxyEnable")
	if !ok || enabled == 0 {
		return ""
	}
	server := strings.TrimSpace(queryRegString(hKey, "ProxyServer"))
	if server == "" {
		return ""
	}
	return parseWindowsProxyServer(server, scheme)
}

func parseWindowsProxyServer(server, scheme string) string {
	server = strings.TrimSpace(server)
	if server == "" {
		return ""
	}
	// Format 1: per-scheme "http=127.0.0.1:7890;https=127.0.0.1:7890;socks=127.0.0.1:7891"
	if strings.Contains(server, "=") {
		want := strings.ToLower(scheme)
		var fallback string
		for _, part := range strings.Split(server, ";") {
			kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
			if len(kv) != 2 {
				continue
			}
			k := strings.ToLower(strings.TrimSpace(kv[0]))
			v := strings.TrimSpace(kv[1])
			if v == "" {
				continue
			}
			if k == want {
				return ensureProxyScheme(v, "http")
			}
			if k == "http" && fallback == "" {
				fallback = ensureProxyScheme(v, "http")
			} else if k == "socks" && fallback == "" {
				fallback = ensureProxyScheme(v, "socks5")
			}
		}
		return fallback
	}
	// Format 2: single host:port for all protocols (e.g. "127.0.0.1:7890")
	return ensureProxyScheme(server, "http")
}

func ensureProxyScheme(addr, defaultScheme string) string {
	if strings.Contains(addr, "://") {
		return addr
	}
	return defaultScheme + "://" + addr
}

func queryRegDWORD(hKey uintptr, name string) (uint32, bool) {
	valName, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return 0, false
	}
	var typ uint32
	var data uint32
	dataLen := uint32(unsafe.Sizeof(data))
	r0, _, _ := procRegQueryValW.Call(
		hKey,
		uintptr(unsafe.Pointer(valName)),
		0,
		uintptr(unsafe.Pointer(&typ)),
		uintptr(unsafe.Pointer(&data)),
		uintptr(unsafe.Pointer(&dataLen)),
	)
	if r0 != 0 || typ != regDWORD {
		return 0, false
	}
	return data, true
}

func queryRegString(hKey uintptr, name string) string {
	valName, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return ""
	}
	var typ uint32
	var byteLen uint32
	r0, _, _ := procRegQueryValW.Call(
		hKey,
		uintptr(unsafe.Pointer(valName)),
		0,
		uintptr(unsafe.Pointer(&typ)),
		0,
		uintptr(unsafe.Pointer(&byteLen)),
	)
	if r0 != 0 || typ != regSZ || byteLen == 0 || byteLen > 4096 {
		return ""
	}
	buf := make([]uint16, byteLen/2+1)
	r0, _, _ = procRegQueryValW.Call(
		hKey,
		uintptr(unsafe.Pointer(valName)),
		0,
		uintptr(unsafe.Pointer(&typ)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&byteLen)),
	)
	if r0 != 0 {
		return ""
	}
	return syscall.UTF16ToString(buf)
}
