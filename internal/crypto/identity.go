package crypto

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"

	"lukechampine.com/blake3"

	"synack/internal/logx"
	"synack/internal/platform"
)

// Identity represents this device's long-term Ed25519 identity.
// The private key is kept unexported and never leaves this package (Section 6).
type Identity struct {
	priv ed25519.PrivateKey
	pub  ed25519.PublicKey
}

// LoadOrCreateIdentity loads the Ed25519 identity from ks, or generates and persists
// a new one on first run.
func LoadOrCreateIdentity(ks platform.KeyStore) (*Identity, bool, error) {
	if ks == nil {
		return nil, false, logx.NewError(logx.ErrKeyStoreFailed, "密钥存储未初始化", "请检查程序启动配置", nil)
	}
	raw, err := ks.LoadPrivateKey()
	if err == nil && len(raw) == ed25519.SeedSize {
		priv := ed25519.NewKeyFromSeed(raw)
		// Scrub temporary copy of seed bytes
		for i := range raw {
			raw[i] = 0
		}
		pub := priv.Public().(ed25519.PublicKey)
		return &Identity{priv: priv, pub: pub}, false, nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, false, logx.NewError(logx.ErrKeyStoreFailed, "无法读取本机身份密钥", "请检查用户目录权限或密钥库状态", err)
	}

	// First run: generate fresh Ed25519 keypair.
	seed := make([]byte, ed25519.SeedSize)
	if _, err := io.ReadFull(rand.Reader, seed); err != nil {
		return nil, false, logx.NewError(logx.ErrKeyStoreFailed, "无法生成随机身份密钥", "请检查系统随机数源", err)
	}
	defer func() {
		for i := range seed {
			seed[i] = 0
		}
	}()

	if err := ks.SavePrivateKey(seed); err != nil {
		return nil, false, logx.NewError(logx.ErrKeyStoreFailed, "无法保存本机身份密钥", "请检查数据目录写入权限", err)
	}

	priv := ed25519.NewKeyFromSeed(seed)
	pub := priv.Public().(ed25519.PublicKey)
	return &Identity{priv: priv, pub: pub}, true, nil
}

// NewEphemeralIdentity generates an in-memory Ed25519 identity for unit tests.
func NewEphemeralIdentity() (*Identity, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	return &Identity{priv: priv, pub: pub}, nil
}

// PublicKey returns a defensive copy of the 32-byte Ed25519 public key.
func (id *Identity) PublicKey() ed25519.PublicKey {
	cp := make(ed25519.PublicKey, len(id.pub))
	copy(cp, id.pub)
	return cp
}

// PublicKeyBase64 returns the standard base64 representation of the public key.
func (id *Identity) PublicKeyBase64() string {
	return base64.StdEncoding.EncodeToString(id.pub)
}

// DeviceID returns a stable 16-hex-char device ID derived from BLAKE3(pubkey).
func (id *Identity) DeviceID() string {
	return DeviceIDFromPublicKey(id.pub)
}

// Fingerprint returns a short 8-hex-char fingerprint suitable for logs and UI disambiguation.
func (id *Identity) Fingerprint() string {
	return FingerprintFromPublicKey(id.pub)
}

// Sign signs msg with the device's long-term Ed25519 private key.
func (id *Identity) Sign(msg []byte) []byte {
	return ed25519.Sign(id.priv, msg)
}

// Verify checks an Ed25519 signature against pub.
func Verify(pub ed25519.PublicKey, msg, sig []byte) bool {
	if len(pub) != ed25519.PublicKeySize || len(sig) != ed25519.SignatureSize {
		return false
	}
	return ed25519.Verify(pub, msg, sig)
}

// DeviceIDFromPublicKey derives a stable 16-hex-char ID from a 32-byte Ed25519 public key.
func DeviceIDFromPublicKey(pub ed25519.PublicKey) string {
	sum := blake3.Sum256(pub)
	return hex.EncodeToString(sum[:8])
}

// FingerprintFromPublicKey returns the last 4 hex chars / short 8-hex fingerprint.
func FingerprintFromPublicKey(pub ed25519.PublicKey) string {
	sum := blake3.Sum256(pub)
	return hex.EncodeToString(sum[:4])
}

// SumBLAKE3 returns the 32-byte BLAKE3 hash of data.
func SumBLAKE3(data []byte) [32]byte {
	return blake3.Sum256(data)
}

// HashReader streams r into BLAKE3 and returns the 32-byte hash and byte count.
func HashReader(r io.Reader) ([32]byte, int64, error) {
	h := blake3.New(32, nil)
	n, err := io.Copy(h, r)
	var out [32]byte
	if err != nil {
		return out, n, err
	}
	copy(out[:], h.Sum(nil))
	return out, n, nil
}

// DeriveVerificationCode derives the deterministic 12-digit verification code
// ("XXX XXX XXX XXX") from the shared TLS keying material and handshake transcript.
// Both sides independently compute this; any MITM results in mismatched codes.
func DeriveVerificationCode(ekm []byte, transcriptHash [32]byte) string {
	h := blake3.New(32, nil)
	_, _ = h.Write([]byte("synack-verify-code-v1"))
	_, _ = h.Write(ekm)
	_, _ = h.Write(transcriptHash[:])
	sum := h.Sum(nil)

	// Map 64 bits modulo 10^12 -> uniform 12 decimal digits (1 trillion space).
	v := binary.BigEndian.Uint64(sum[:8]) % 1_000_000_000_000
	raw := fmt.Sprintf("%012d", v)
	return fmt.Sprintf("%s %s %s %s", raw[0:3], raw[3:6], raw[6:9], raw[9:12])
}

// RandomBytes fills a newly allocated slice of n cryptographically random bytes.
func RandomBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		return nil, err
	}
	return b, nil
}
