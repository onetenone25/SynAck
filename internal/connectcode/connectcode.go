// Package connectcode implements the binary Connect Code format defined in
// Section 7.2 of 企划.md. A Connect Code carries the listener's candidate
// addresses, long-term Ed25519 public key, a per-session transfer ID, an
// anti-replay nonce, capability flags, and an expiry time — all signed by the
// listener's private key and covered by a truncated BLAKE3 checksum for
// manual-input typo detection.
//
// Binary layout (big-endian, in order):
//
//	Version      1B   protocol version (= 1)
//	TransferID   16B  unique per-session identifier
//	Endpoints    var  1B count, then per entry:
//	                    Type 1B (1 = IPv6 16B, 2 = IPv4 4B)
//	                    raw IP bytes
//	                    Port 2B
//	PublicKey    32B  listener long-term Ed25519 public key
//	Nonce        16B  random anti-replay nonce
//	Capabilities 2B   capability flags
//	ExpiresAt    4B   Unix timestamp in seconds
//	Signature    64B  Ed25519 signature over all preceding bytes
//	Checksum     4B   truncated BLAKE3 over all preceding bytes (incl. signature)
package connectcode

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
	"unicode"

	"lukechampine.com/blake3"

	"synack/internal/crypto"
	"synack/internal/logx"
)

// Wire constants for the Connect Code format (Section 7.2).
const (
	// Version1 is the only supported Connect Code protocol version.
	Version1 uint8 = 1

	// EndpointTypeIPv6 marks a 16-byte IPv6 address.
	EndpointTypeIPv6 uint8 = 1
	// EndpointTypeIPv4 marks a 4-byte IPv4 address.
	EndpointTypeIPv4 uint8 = 2

	// TransferIDSize is the fixed 16-byte transfer identifier size.
	TransferIDSize = 16
	// NonceSize is the fixed 16-byte anti-replay nonce size.
	NonceSize = 16
	// ChecksumSize is the fixed 4-byte truncated BLAKE3 checksum size.
	ChecksumSize = 4

	// DefaultTTL is the default Connect Code lifetime when ttl <= 0 (Section 5: 5 minutes).
	DefaultTTL = 5 * time.Minute

	// maxEndpoints caps the candidate address list to fit the 1-byte count field.
	maxEndpoints = 255
)

// Endpoint is one candidate address for reaching the listener.
type Endpoint struct {
	IP   net.IP
	Port uint16
}

// Code is a decoded/generated Connect Code.
//
// The Checksum field mirrors the on-wire value and is populated by Generate,
// ParseBinary, and ParseBase32. MarshalBinary always recomputes the checksum
// from the preceding bytes rather than trusting this field, so a stale struct
// can never emit a silently-corrupted code.
type Code struct {
	Version      uint8
	TransferID   [16]byte
	Endpoints    []Endpoint
	PublicKey    ed25519.PublicKey // 32 bytes
	Nonce        [16]byte
	Capabilities uint16
	ExpiresAt    time.Time
	Signature    []byte // 64 bytes
	Checksum     [4]byte
}

// Generate builds a fresh Connect Code for the listener identity id, covering
// the given candidate endpoints. If ttl <= 0 the default 5-minute lifetime is
// used. The returned Code is fully populated, including signature and checksum.
func Generate(id *crypto.Identity, endpoints []Endpoint, caps uint16, ttl time.Duration) (*Code, error) {
	if id == nil {
		return nil, logx.NewError(logx.ErrInvalidArgument, "缺少本机身份密钥", "请重启程序", nil)
	}
	if len(endpoints) == 0 {
		return nil, logx.NewError(logx.ErrInvalidArgument, "候选地址列表为空", "请先枚举本机可用地址", nil)
	}
	if len(endpoints) > maxEndpoints {
		return nil, logx.NewError(logx.ErrInvalidArgument, "候选地址数量过多", "请减少候选地址后重试", nil)
	}
	if ttl <= 0 {
		ttl = DefaultTTL
	}

	eps := make([]Endpoint, len(endpoints))
	for i, ep := range endpoints {
		ip := normalizeIP(ep.IP)
		if ip == nil {
			return nil, logx.NewError(logx.ErrInvalidArgument, "候选地址 IP 无效", "请检查本机网络配置", nil)
		}
		if ep.Port == 0 {
			return nil, logx.NewError(logx.ErrInvalidArgument, "候选地址端口无效", "请使用 1–65535 之间的端口", nil)
		}
		eps[i] = Endpoint{IP: ip, Port: ep.Port}
	}

	tid, err := crypto.RandomBytes(TransferIDSize)
	if err != nil {
		return nil, logx.NewError(logx.ErrKeyStoreFailed, "无法生成随机会话标识", "请检查系统随机数源", err)
	}
	nonce, err := crypto.RandomBytes(NonceSize)
	if err != nil {
		return nil, logx.NewError(logx.ErrKeyStoreFailed, "无法生成随机防重放数", "请检查系统随机数源", err)
	}

	c := &Code{
		Version:      Version1,
		Endpoints:    eps,
		PublicKey:    id.PublicKey(),
		Capabilities: caps,
		ExpiresAt:    time.Unix(time.Now().Add(ttl).Unix(), 0),
	}
	copy(c.TransferID[:], tid)
	copy(c.Nonce[:], nonce)

	signed, err := c.signedPayload()
	if err != nil {
		return nil, err
	}
	c.Signature = id.Sign(signed)

	full := make([]byte, 0, len(signed)+ed25519.SignatureSize+ChecksumSize)
	full = append(full, signed...)
	full = append(full, c.Signature...)
	c.Checksum = truncatedChecksum(full)
	return c, nil
}

// MarshalBinary serializes the Code into its complete on-wire binary form,
// including the 64-byte signature and the recomputed 4-byte truncated BLAKE3
// checksum.
func (c *Code) MarshalBinary() ([]byte, error) {
	if c == nil {
		return nil, logx.NewError(logx.ErrHandshakeProtocol, "连接码为空", "请重新生成连接码", nil)
	}
	if len(c.Signature) != ed25519.SignatureSize {
		return nil, logx.NewError(logx.ErrHandshakeProtocol, "连接码签名长度无效", "连接码数据已损坏", nil)
	}
	signed, err := c.signedPayload()
	if err != nil {
		return nil, err
	}
	full := make([]byte, 0, len(signed)+ed25519.SignatureSize+ChecksumSize)
	full = append(full, signed...)
	full = append(full, c.Signature...)
	ck := truncatedChecksum(full)
	full = append(full, ck[:]...)
	return full, nil
}

// EncodeBase32 returns the RFC 4648 Base32 (no padding) encoding of the Code,
// grouped by 4 characters with '-' (e.g. "XXXX-XXXX-...").
func (c *Code) EncodeBase32() (string, error) {
	raw, err := c.MarshalBinary()
	if err != nil {
		return "", err
	}
	enc := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw)
	return groupBy4(enc), nil
}

// ShortCode12 returns the 12-digit short code "XXX XXX XXX XXX" for manual
// entry / dictation. It is derived deterministically from the signed payload
// via BLAKE3: the first 6 digits are a session tag and the last 6 digits a
// verify string, each mapped from an independently domain-separated BLAKE3
// digest into [0, 1_000_000).
func (c *Code) ShortCode12() string {
	if c == nil {
		return ""
	}
	signed, err := c.signedPayload()
	if err != nil {
		return ""
	}
	tag := deriveSixDigits("synack-connect-session-tag-v1", signed)
	verify := deriveSixDigits("synack-connect-verify-str-v1", signed)
	raw := fmt.Sprintf("%06d%06d", tag, verify)
	return fmt.Sprintf("%s %s %s %s", raw[0:3], raw[3:6], raw[6:9], raw[9:12])
}

// EndpointAddrs returns the candidate addresses as net.JoinHostPort strings,
// preserving candidate order (IPv6 addresses are bracketed).
func (c *Code) EndpointAddrs() []string {
	if c == nil {
		return nil
	}
	out := make([]string, 0, len(c.Endpoints))
	for _, ep := range c.Endpoints {
		if ep.IP == nil {
			continue
		}
		out = append(out, net.JoinHostPort(ep.IP.String(), strconv.Itoa(int(ep.Port))))
	}
	return out
}

// ParseBase32 parses a Base32 Connect Code, tolerating whitespace, hyphens, and
// lowercase. It verifies the checksum, signature, and expiry as in ParseBinary.
func ParseBase32(text string, now time.Time) (*Code, error) {
	cleaned, err := normalizeBase32(text)
	if err != nil {
		return nil, err
	}
	raw, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(cleaned)
	if err != nil {
		return nil, logx.NewError(logx.ErrHandshakeProtocol, "连接码格式无效", "请确认连接码完整无误", err)
	}
	return ParseBinary(raw, now)
}

// ParseBinary parses a binary Connect Code and verifies, in order:
//  1. the 4-byte truncated BLAKE3 checksum (typo -> E-3008),
//  2. the 64-byte Ed25519 signature against the embedded public key (tampering -> E-3005),
//  3. the expiry (now.After(ExpiresAt) -> E-3008).
func ParseBinary(raw []byte, now time.Time) (*Code, error) {
	if len(raw) < ChecksumSize {
		return nil, malformedErr()
	}
	body := raw[:len(raw)-ChecksumSize]
	gotChecksum := raw[len(raw)-ChecksumSize:]

	sum := blake3.Sum256(body)
	if !bytes.Equal(sum[:ChecksumSize], gotChecksum) {
		return nil, checksumErr()
	}

	if len(body) < ed25519.SignatureSize {
		return nil, malformedErr()
	}
	signed := body[:len(body)-ed25519.SignatureSize]
	sig := body[len(body)-ed25519.SignatureSize:]

	c, err := parseSignedPayload(signed)
	if err != nil {
		return nil, err
	}

	if !crypto.Verify(c.PublicKey, signed, sig) {
		return nil, logx.NewError(logx.ErrSignatureInvalid, "连接码签名验证失败", "连接码可能已被篡改，请让对方重新生成", nil)
	}
	c.Signature = append([]byte(nil), sig...)
	copy(c.Checksum[:], gotChecksum)

	if now.After(c.ExpiresAt) {
		return nil, logx.NewError(logx.ErrHandshakeProtocol, "连接码已过期", "请让对方重新生成连接码", nil)
	}
	return c, nil
}

// signedPayload serializes every field the signature covers: Version through
// ExpiresAt (i.e. everything before Signature).
func (c *Code) signedPayload() ([]byte, error) {
	if err := c.validateCore(); err != nil {
		return nil, err
	}
	size := 1 + TransferIDSize + 1 + ed25519.PublicKeySize + NonceSize + 2 + 4
	for _, ep := range c.Endpoints {
		if ip4 := ep.IP.To4(); ip4 != nil {
			size += 1 + 4 + 2
		} else {
			size += 1 + 16 + 2
		}
	}

	buf := make([]byte, 0, size)
	buf = append(buf, c.Version)
	buf = append(buf, c.TransferID[:]...)
	buf = append(buf, byte(len(c.Endpoints)))
	for _, ep := range c.Endpoints {
		if ip4 := ep.IP.To4(); ip4 != nil {
			buf = append(buf, EndpointTypeIPv4)
			buf = append(buf, ip4...)
		} else {
			buf = append(buf, EndpointTypeIPv6)
			buf = append(buf, ep.IP.To16()...)
		}
		var port [2]byte
		binary.BigEndian.PutUint16(port[:], ep.Port)
		buf = append(buf, port[:]...)
	}
	buf = append(buf, c.PublicKey...)
	buf = append(buf, c.Nonce[:]...)

	var caps [2]byte
	binary.BigEndian.PutUint16(caps[:], c.Capabilities)
	buf = append(buf, caps[:]...)

	var exp [4]byte
	binary.BigEndian.PutUint32(exp[:], uint32(c.ExpiresAt.Unix()))
	buf = append(buf, exp[:]...)
	return buf, nil
}

// validateCore validates the fields covered by the signature.
func (c *Code) validateCore() error {
	if c == nil {
		return logx.NewError(logx.ErrHandshakeProtocol, "连接码为空", "请重新生成连接码", nil)
	}
	if c.Version != Version1 {
		return logx.NewError(logx.ErrProtocolIncompatible, "不支持的连接码版本", "请将软件升级到最新版本", nil)
	}
	if len(c.Endpoints) == 0 {
		return logx.NewError(logx.ErrHandshakeProtocol, "候选地址列表为空", "连接码数据已损坏", nil)
	}
	if len(c.Endpoints) > maxEndpoints {
		return logx.NewError(logx.ErrHandshakeProtocol, "候选地址数量过多", "连接码数据已损坏", nil)
	}
	for _, ep := range c.Endpoints {
		if normalizeIP(ep.IP) == nil {
			return logx.NewError(logx.ErrHandshakeProtocol, "候选地址 IP 无效", "连接码数据已损坏", nil)
		}
		if ep.Port == 0 {
			return logx.NewError(logx.ErrHandshakeProtocol, "候选地址端口无效", "连接码数据已损坏", nil)
		}
	}
	if len(c.PublicKey) != ed25519.PublicKeySize {
		return logx.NewError(logx.ErrHandshakeProtocol, "设备公钥长度无效", "连接码数据已损坏", nil)
	}
	return nil
}

// parseSignedPayload parses the signature-covered portion (Version..ExpiresAt)
// into a Code. It performs no cryptographic verification.
func parseSignedPayload(signed []byte) (*Code, error) {
	malformed := func() *logx.AppError { return malformedErr() }

	if len(signed) < 1+TransferIDSize+1 {
		return nil, malformed()
	}
	c := &Code{}
	p := 0

	c.Version = signed[p]
	p++
	if c.Version != Version1 {
		return nil, logx.NewError(logx.ErrProtocolIncompatible, "不支持的连接码版本", "请将软件升级到最新版本", nil)
	}

	copy(c.TransferID[:], signed[p:p+TransferIDSize])
	p += TransferIDSize

	count := int(signed[p])
	p++
	if count == 0 {
		return nil, logx.NewError(logx.ErrHandshakeProtocol, "候选地址列表为空", "连接码数据已损坏", nil)
	}

	c.Endpoints = make([]Endpoint, 0, count)
	for i := 0; i < count; i++ {
		if p >= len(signed) {
			return nil, malformed()
		}
		typ := signed[p]
		p++

		var ipLen int
		switch typ {
		case EndpointTypeIPv6:
			ipLen = 16
		case EndpointTypeIPv4:
			ipLen = 4
		default:
			return nil, malformed()
		}
		if p+ipLen+2 > len(signed) {
			return nil, malformed()
		}
		ip := net.IP(append([]byte(nil), signed[p:p+ipLen]...))
		p += ipLen
		port := binary.BigEndian.Uint16(signed[p : p+2])
		p += 2
		c.Endpoints = append(c.Endpoints, Endpoint{IP: ip, Port: port})
	}

	if p+ed25519.PublicKeySize > len(signed) {
		return nil, malformed()
	}
	c.PublicKey = ed25519.PublicKey(append([]byte(nil), signed[p:p+ed25519.PublicKeySize]...))
	p += ed25519.PublicKeySize

	if p+NonceSize > len(signed) {
		return nil, malformed()
	}
	copy(c.Nonce[:], signed[p:p+NonceSize])
	p += NonceSize

	if p+2 > len(signed) {
		return nil, malformed()
	}
	c.Capabilities = binary.BigEndian.Uint16(signed[p : p+2])
	p += 2

	if p+4 > len(signed) {
		return nil, malformed()
	}
	c.ExpiresAt = time.Unix(int64(binary.BigEndian.Uint32(signed[p:p+4])), 0)
	p += 4

	if p != len(signed) {
		return nil, malformed()
	}
	return c, nil
}

// normalizeIP returns a canonical 4-byte (IPv4) or 16-byte (IPv6) copy of ip,
// or nil if ip is not a valid IP.
func normalizeIP(ip net.IP) net.IP {
	if ip4 := ip.To4(); ip4 != nil {
		return append(net.IP(nil), ip4...)
	}
	if ip16 := ip.To16(); ip16 != nil {
		return append(net.IP(nil), ip16...)
	}
	return nil
}

// truncatedChecksum returns the first 4 bytes of BLAKE3(data).
func truncatedChecksum(data []byte) [4]byte {
	sum := blake3.Sum256(data)
	var ck [4]byte
	copy(ck[:], sum[:ChecksumSize])
	return ck
}

// deriveSixDigits maps a domain-separated BLAKE3 digest of data into a
// 6-digit integer in [0, 1_000_000).
func deriveSixDigits(domain string, data []byte) uint64 {
	h := blake3.New(32, nil)
	_, _ = h.Write([]byte(domain))
	_, _ = h.Write(data)
	sum := h.Sum(nil)
	return binary.BigEndian.Uint64(sum[:8]) % 1_000_000
}

// groupBy4 inserts '-' every 4 characters (e.g. "XXXX-XXXX-...").
func groupBy4(s string) string {
	if len(s) == 0 {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s) + len(s)/4)
	for i := 0; i < len(s); i++ {
		if i > 0 && i%4 == 0 {
			b.WriteByte('-')
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// normalizeBase32 strips whitespace (including Unicode spaces and zero-width
// markers), surrounding quotes/brackets, hyphens (ASCII & Unicode dashes), and
// padding '=', folds ASCII letters to uppercase, detects mistaken 12-digit
// short code entry with actionable guidance, and rejects any character outside
// the RFC 4648 Base32 alphabet.
func normalizeBase32(text string) (string, error) {
	trimmed := trimOuterDecorations(text)
	if trimmed == "" {
		return "", logx.NewError(
			logx.ErrHandshakeProtocol,
			"连接码为空",
			"请点击对方屏幕上的「复制连接码」，粘贴完整的 Base32 连接码后重试",
			nil,
		)
	}

	if looksLikeShortCode12(trimmed) {
		return "", logx.NewError(
			logx.ErrHandshakeProtocol,
			"你输入的是 12 位短码，无法直接用于建立跨网连接",
			"12 位数字短码仅用于握手核对；跨网连接请让对方点击「复制连接码」，粘贴完整的长 Base32 连接码（形如 XXXX-XXXX-...）",
			nil,
		)
	}

	var b strings.Builder
	b.Grow(len(trimmed))
	for _, r := range trimmed {
		switch {
		case unicode.IsSpace(r) || isInvisibleRune(r) || isDashRune(r) || r == '=':
			continue
		case r >= 'a' && r <= 'z':
			b.WriteByte(byte(r - 'a' + 'A'))
		case (r >= 'A' && r <= 'Z') || (r >= '2' && r <= '7'):
			b.WriteByte(byte(r))
		default:
			return "", logx.NewError(
				logx.ErrHandshakeProtocol,
				"连接码包含无效字符",
				"请确认粘贴的是完整的 Base32 连接码（仅含字母 A-Z、数字 2-7 与连字符 -），不要混入多余文字或输入 12 位短码",
				nil,
			)
		}
	}
	if b.Len() == 0 {
		return "", logx.NewError(
			logx.ErrHandshakeProtocol,
			"连接码为空",
			"请点击对方屏幕上的「复制连接码」，粘贴完整的 Base32 连接码后重试",
			nil,
		)
	}
	return b.String(), nil
}

func trimOuterDecorations(s string) string {
	return strings.TrimFunc(s, func(r rune) bool {
		if unicode.IsSpace(r) || isInvisibleRune(r) {
			return true
		}
		switch r {
		case '"', '\'', '`', '“', '”', '‘', '’', '「', '」':
			return true
		}
		return false
	})
}

func isInvisibleRune(r rune) bool {
	switch r {
	case '\uFEFF', '\u200B', '\u200C', '\u200D', '\u2060':
		return true
	default:
		return false
	}
}

func isDashRune(r rune) bool {
	switch r {
	case '-', '‐', '‑', '–', '—', '－':
		return true
	default:
		return false
	}
}

// looksLikeShortCode12 returns true when s (ignoring spaces, invisible chars,
// and dashes) consists of exactly 12 ASCII or full-width digits.
func looksLikeShortCode12(s string) bool {
	digits := 0
	for _, r := range s {
		if unicode.IsSpace(r) || isInvisibleRune(r) || isDashRune(r) {
			continue
		}
		if (r >= '0' && r <= '9') || (r >= '０' && r <= '９') {
			digits++
			continue
		}
		return false
	}
	return digits == 12
}

func malformedErr() *logx.AppError {
	return logx.NewError(logx.ErrHandshakeProtocol, "连接码格式无效", "请确认连接码完整无误", nil)
}

func checksumErr() *logx.AppError {
	return logx.NewError(logx.ErrHandshakeProtocol, "连接码校验和不匹配，可能输入有误", "请重新核对连接码后输入", nil)
}
