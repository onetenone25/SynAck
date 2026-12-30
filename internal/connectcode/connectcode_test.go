package connectcode

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"lukechampine.com/blake3"

	"synack/internal/crypto"
	"synack/internal/logx"
)

func mustIdentity(t *testing.T) *crypto.Identity {
	t.Helper()
	id, err := crypto.NewEphemeralIdentity()
	if err != nil {
		t.Fatalf("NewEphemeralIdentity failed: %v", err)
	}
	return id
}

func testEndpoints() []Endpoint {
	return []Endpoint{
		{IP: net.ParseIP("2001:db8::1"), Port: 443},
		{IP: net.ParseIP("192.168.1.10"), Port: 8080},
	}
}

func appErrCode(t *testing.T, err error) string {
	t.Helper()
	var ae *logx.AppError
	if !errors.As(err, &ae) {
		t.Fatalf("expected *logx.AppError, got %T: %v", err, err)
	}
	return ae.Code
}

func assertCodeFields(t *testing.T, c *Code, caps uint16) {
	t.Helper()
	if c.Version != Version1 {
		t.Fatalf("Version = %d, want %d", c.Version, Version1)
	}
	if len(c.TransferID) != TransferIDSize {
		t.Fatalf("TransferID len = %d, want %d", len(c.TransferID), TransferIDSize)
	}
	if len(c.Endpoints) != 2 {
		t.Fatalf("Endpoints len = %d, want 2", len(c.Endpoints))
	}
	if len(c.PublicKey) != ed25519.PublicKeySize {
		t.Fatalf("PublicKey len = %d, want %d", len(c.PublicKey), ed25519.PublicKeySize)
	}
	if len(c.Nonce) != NonceSize {
		t.Fatalf("Nonce len = %d, want %d", len(c.Nonce), NonceSize)
	}
	if c.Capabilities != caps {
		t.Fatalf("Capabilities = %d, want %d", c.Capabilities, caps)
	}
	if len(c.Signature) != ed25519.SignatureSize {
		t.Fatalf("Signature len = %d, want %d", len(c.Signature), ed25519.SignatureSize)
	}
	if len(c.Checksum) != ChecksumSize {
		t.Fatalf("Checksum len = %d, want %d", len(c.Checksum), ChecksumSize)
	}
}

func TestGenerateAndRoundTrip(t *testing.T) {
	id := mustIdentity(t)
	eps := testEndpoints()
	caps := uint16(0x0005) // CapSingleFile | CapDirectory

	c, err := Generate(id, eps, caps, time.Minute)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	assertCodeFields(t, c, caps)

	// Endpoint order and address formatting (IPv6 bracketed).
	addrs := c.EndpointAddrs()
	wantAddrs := []string{"[2001:db8::1]:443", "192.168.1.10:8080"}
	if len(addrs) != len(wantAddrs) {
		t.Fatalf("EndpointAddrs = %v, want %v", addrs, wantAddrs)
	}
	for i := range wantAddrs {
		if addrs[i] != wantAddrs[i] {
			t.Fatalf("EndpointAddrs[%d] = %q, want %q", i, addrs[i], wantAddrs[i])
		}
	}

	// Expiry is approximately now + 1 minute.
	if !c.ExpiresAt.After(time.Now()) {
		t.Fatalf("ExpiresAt = %v, want in the future", c.ExpiresAt)
	}

	// MarshalBinary: 18 (ver+tid+count) + 19 (IPv6) + 7 (IPv4) + 32 + 16 + 2 + 4 + 64 + 4.
	raw, err := c.MarshalBinary()
	if err != nil {
		t.Fatalf("MarshalBinary failed: %v", err)
	}
	if len(raw) != 166 {
		t.Fatalf("MarshalBinary len = %d, want 166", len(raw))
	}

	// Binary round-trip.
	parsed, err := ParseBinary(raw, time.Now())
	if err != nil {
		t.Fatalf("ParseBinary failed: %v", err)
	}
	if parsed.Version != c.Version {
		t.Fatalf("round-trip Version mismatch")
	}
	if !bytes.Equal(parsed.TransferID[:], c.TransferID[:]) {
		t.Fatalf("round-trip TransferID mismatch")
	}
	if !bytes.Equal(parsed.PublicKey, c.PublicKey) {
		t.Fatalf("round-trip PublicKey mismatch")
	}
	if !bytes.Equal(parsed.Nonce[:], c.Nonce[:]) {
		t.Fatalf("round-trip Nonce mismatch")
	}
	if parsed.Capabilities != c.Capabilities {
		t.Fatalf("round-trip Capabilities mismatch")
	}
	if !parsed.ExpiresAt.Equal(c.ExpiresAt) {
		t.Fatalf("round-trip ExpiresAt mismatch: %v vs %v", parsed.ExpiresAt, c.ExpiresAt)
	}
	if !bytes.Equal(parsed.Signature, c.Signature) {
		t.Fatalf("round-trip Signature mismatch")
	}
	if !bytes.Equal(parsed.Checksum[:], c.Checksum[:]) {
		t.Fatalf("round-trip Checksum mismatch")
	}
	if len(parsed.Endpoints) != len(c.Endpoints) {
		t.Fatalf("round-trip Endpoints count mismatch")
	}
	for i := range c.Endpoints {
		if !parsed.Endpoints[i].IP.Equal(c.Endpoints[i].IP) {
			t.Fatalf("round-trip Endpoints[%d].IP mismatch: %v vs %v", i, parsed.Endpoints[i].IP, c.Endpoints[i].IP)
		}
		if parsed.Endpoints[i].Port != c.Endpoints[i].Port {
			t.Fatalf("round-trip Endpoints[%d].Port mismatch", i)
		}
	}

	// Re-marshalling the parsed code must be byte-identical (canonical round-trip).
	raw2, err := parsed.MarshalBinary()
	if err != nil {
		t.Fatalf("parsed.MarshalBinary failed: %v", err)
	}
	if !bytes.Equal(raw, raw2) {
		t.Fatalf("parsed re-marshal differs from original")
	}

	// Base32 round-trip.
	enc, err := c.EncodeBase32()
	if err != nil {
		t.Fatalf("EncodeBase32 failed: %v", err)
	}
	if !strings.Contains(enc, "-") {
		t.Fatalf("EncodeBase32 produced no groups: %q", enc)
	}
	fromBase32, err := ParseBase32(enc, time.Now())
	if err != nil {
		t.Fatalf("ParseBase32 failed: %v", err)
	}
	if !bytes.Equal(fromBase32.TransferID[:], c.TransferID[:]) {
		t.Fatalf("Base32 round-trip TransferID mismatch")
	}
}

func TestParseBase32Tolerance(t *testing.T) {
	id := mustIdentity(t)
	c, err := Generate(id, testEndpoints(), 0, time.Minute)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	enc, err := c.EncodeBase32()
	if err != nil {
		t.Fatalf("EncodeBase32 failed: %v", err)
	}

	// Lowercase + stray whitespace, newlines, and extra hyphens.
	mangled := strings.ToLower(enc)
	mangled = "  " + strings.ReplaceAll(mangled, "-", " -- ") + "\n"
	parsed, err := ParseBase32(mangled, time.Now())
	if err != nil {
		t.Fatalf("ParseBase32(tolerant) failed: %v", err)
	}
	if !bytes.Equal(parsed.TransferID[:], c.TransferID[:]) {
		t.Fatalf("tolerant parse TransferID mismatch")
	}
}

func TestParseBase32TypoRejected(t *testing.T) {
	id := mustIdentity(t)
	c, err := Generate(id, testEndpoints(), 0, time.Minute)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	enc, err := c.EncodeBase32()
	if err != nil {
		t.Fatalf("EncodeBase32 failed: %v", err)
	}

	// Change the first Base32 character to a different valid character.
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"
	pos := strings.IndexFunc(enc, func(r rune) bool { return r != '-' })
	if pos < 0 {
		t.Fatalf("no Base32 char found in %q", enc)
	}
	orig := enc[pos]
	repl := byte(alphabet[0])
	if repl == orig {
		repl = byte(alphabet[1])
	}
	mut := []byte(enc)
	mut[pos] = repl

	_, err = ParseBase32(string(mut), time.Now())
	if code := appErrCode(t, err); code != logx.ErrHandshakeProtocol {
		t.Fatalf("typo code = %q, want %q (err=%v)", code, logx.ErrHandshakeProtocol, err)
	}
}

func TestParseBinarySignatureTamperRejected(t *testing.T) {
	id := mustIdentity(t)
	c, err := Generate(id, testEndpoints(), 0, time.Minute)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	raw, err := c.MarshalBinary()
	if err != nil {
		t.Fatalf("MarshalBinary failed: %v", err)
	}

	// Corrupt one signature byte, then re-fix the checksum (which covers the
	// signature) so we isolate the Ed25519 signature verification from the
	// checksum verification.
	tampered := append([]byte(nil), raw...)
	sigStart := len(tampered) - ChecksumSize - ed25519.SignatureSize
	tampered[sigStart] ^= 0xFF
	body := tampered[:len(tampered)-ChecksumSize]
	sum := blake3.Sum256(body)
	copy(tampered[len(tampered)-ChecksumSize:], sum[:ChecksumSize])

	_, err = ParseBinary(tampered, time.Now())
	if code := appErrCode(t, err); code != logx.ErrSignatureInvalid {
		t.Fatalf("tamper code = %q, want %q (err=%v)", code, logx.ErrSignatureInvalid, err)
	}
}

func TestParseExpiredRejected(t *testing.T) {
	id := mustIdentity(t)
	c, err := Generate(id, testEndpoints(), 0, time.Minute)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	raw, err := c.MarshalBinary()
	if err != nil {
		t.Fatalf("MarshalBinary failed: %v", err)
	}

	// Valid when now < ExpiresAt.
	if _, err := ParseBinary(raw, c.ExpiresAt.Add(-time.Second)); err != nil {
		t.Fatalf("ParseBinary(valid now) failed: %v", err)
	}

	// Expired when now > ExpiresAt.
	_, err = ParseBinary(raw, c.ExpiresAt.Add(time.Second))
	if code := appErrCode(t, err); code != logx.ErrHandshakeProtocol {
		t.Fatalf("expiry code = %q, want %q (err=%v)", code, logx.ErrHandshakeProtocol, err)
	}
}

func TestShortCode12Deterministic(t *testing.T) {
	id := mustIdentity(t)
	c, err := Generate(id, testEndpoints(), 0, time.Minute)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	sc := c.ShortCode12()
	parts := strings.Split(sc, " ")
	if len(parts) != 4 {
		t.Fatalf("ShortCode12 = %q, want 4 groups", sc)
	}
	digits := strings.ReplaceAll(sc, " ", "")
	if len(digits) != 12 {
		t.Fatalf("ShortCode12 digits len = %d, want 12 (%q)", len(digits), sc)
	}
	for _, r := range digits {
		if r < '0' || r > '9' {
			t.Fatalf("ShortCode12 contains non-digit %q", sc)
		}
	}

	// Deterministic across calls and across a marshal/parse round-trip.
	if c.ShortCode12() != sc {
		t.Fatalf("ShortCode12 not deterministic: %q vs %q", c.ShortCode12(), sc)
	}
	raw, err := c.MarshalBinary()
	if err != nil {
		t.Fatalf("MarshalBinary failed: %v", err)
	}
	parsed, err := ParseBinary(raw, time.Now())
	if err != nil {
		t.Fatalf("ParseBinary failed: %v", err)
	}
	if parsed.ShortCode12() != sc {
		t.Fatalf("ShortCode12 changed after round-trip: %q vs %q", parsed.ShortCode12(), sc)
	}
}

func TestGenerateDefaultsAndValidation(t *testing.T) {
	id := mustIdentity(t)
	eps := []Endpoint{{IP: net.ParseIP("192.168.1.1"), Port: 80}}

	// ttl <= 0 falls back to the default 5-minute lifetime.
	c, err := Generate(id, eps, 0, 0)
	if err != nil {
		t.Fatalf("Generate(ttl=0) failed: %v", err)
	}
	if !c.ExpiresAt.After(time.Now()) {
		t.Fatalf("default ExpiresAt not in the future: %v", c.ExpiresAt)
	}
	if c.ExpiresAt.After(time.Now().Add(6 * time.Minute)) {
		t.Fatalf("default ExpiresAt too far in the future: %v", c.ExpiresAt)
	}

	// Nil identity.
	if _, err := Generate(nil, eps, 0, 0); appErrCode(t, err) != logx.ErrInvalidArgument {
		t.Fatalf("nil identity error = %v", err)
	}
	// Empty endpoints.
	if _, err := Generate(id, nil, 0, 0); appErrCode(t, err) != logx.ErrInvalidArgument {
		t.Fatalf("empty endpoints error = %v", err)
	}
	// Invalid IP.
	bad := []Endpoint{{IP: net.IP{1, 2, 3}, Port: 80}}
	if _, err := Generate(id, bad, 0, 0); appErrCode(t, err) != logx.ErrInvalidArgument {
		t.Fatalf("invalid IP error = %v", err)
	}
	// Zero port.
	zeroPort := []Endpoint{{IP: net.ParseIP("192.168.1.1"), Port: 0}}
	if _, err := Generate(id, zeroPort, 0, 0); appErrCode(t, err) != logx.ErrInvalidArgument {
		t.Fatalf("zero port error = %v", err)
	}
}

func TestParseBinaryMalformedRejected(t *testing.T) {
	// Empty and too-short inputs are malformed (E-3008), never panic.
	for _, raw := range [][]byte{nil, {}, {0x01}, make([]byte, 20)} {
		if _, err := ParseBinary(raw, time.Now()); appErrCode(t, err) != logx.ErrHandshakeProtocol {
			t.Fatalf("malformed input %v: err=%v", raw, err)
		}
	}
}

func TestParseBase32UnicodeAndQuoteTolerance(t *testing.T) {
	id := mustIdentity(t)
	c, err := Generate(id, testEndpoints(), 0, time.Minute)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	enc, err := c.EncodeBase32()
	if err != nil {
		t.Fatalf("EncodeBase32 failed: %v", err)
	}

	// Simulate copy-paste from WeChat / mobile: BOM, zero-width space, full-width spaces,
	// smart quotes, Unicode dashes, and surrounding newlines.
	mangled := "\uFEFF  \u200B“" + strings.ReplaceAll(enc, "-", "—\u00A0") + "”\u3000\r\n"
	parsed, err := ParseBase32(mangled, time.Now())
	if err != nil {
		t.Fatalf("ParseBase32(unicode/quotes) failed: %v", err)
	}
	if !bytes.Equal(parsed.TransferID[:], c.TransferID[:]) {
		t.Fatalf("TransferID mismatch after tolerant parse")
	}
}

func TestParseBase32ShortCode12Guidance(t *testing.T) {
	cases := []string{
		"123 456 789 012",
		"123456789012",
		"  123-456-789-012 \n",
		"234 567 234 567", // all digits happen to be in Base32 2-7, must STILL be detected as 12-digit short code!
		"１２３ ４５６ ７８９ ０１２",
	}
	for _, in := range cases {
		_, err := ParseBase32(in, time.Now())
		var ae *logx.AppError
		if !errors.As(err, &ae) {
			t.Fatalf("input %q: expected *logx.AppError, got %v", in, err)
		}
		if ae.Code != logx.ErrHandshakeProtocol {
			t.Errorf("input %q: code = %q, want %q", in, ae.Code, logx.ErrHandshakeProtocol)
		}
		if !strings.Contains(ae.Message, "12 位短码") || !strings.Contains(ae.Suggestion, "Base32") {
			t.Errorf("input %q: expected actionable 12-digit guidance, got msg=%q sug=%q", in, ae.Message, ae.Suggestion)
		}
	}
}

func TestParseBase32EmptyAndInvalidCharGuidance(t *testing.T) {
	_, err := ParseBase32("  \uFEFF\n\t ", time.Now())
	var ae *logx.AppError
	if !errors.As(err, &ae) || ae.Code != logx.ErrHandshakeProtocol || !strings.Contains(ae.Message, "为空") {
		t.Fatalf("empty input: expected empty connect code error, got %v", err)
	}

	_, err = ParseBase32("ABCD-中文-1234", time.Now())
	if !errors.As(err, &ae) || ae.Code != logx.ErrHandshakeProtocol || !strings.Contains(ae.Suggestion, "Base32") {
		t.Fatalf("invalid char input: expected Base32 suggestion, got %v", err)
	}
}
