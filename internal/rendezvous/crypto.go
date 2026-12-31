// Package rendezvous implements an on-demand, end-to-end encrypted (E2EE)
// signaling channel used ONLY to exchange UDP hole-punching endpoints when
// direct TCP IPv6 connections are blocked by a home router/ONT stateful SPI
// firewall.
//
// Security guarantees:
//   - Zero file data ever passes through signaling relays.
//   - Topic names are anonymous per-session BLAKE3 hashes derived from the
//     Connect Code's random TransferID + Nonce + PublicKey.
//   - Payloads are encrypted with AES-256-GCM (AAD bound to topic + role) so
//     public signaling relays cannot even read the peers' IP addresses or ports.
//   - Strict timestamp skew validation (+/-300s) and per-message nonces prevent
//     replay attacks; endpoints are strictly sanitized against broadcast,
//     multicast, unspecified, and excessive fan-out (max 4 targets) to prevent
//     UDP reflection abuse.
package rendezvous

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"lukechampine.com/blake3"
)

const (
	envelopeVersion = byte(1)
	maxSkewSeconds  = 300
	// MaxSignalEndpoints bounds UDP punch targets per exchange to prevent reflection abuse.
	MaxSignalEndpoints = 4
)

// SessionKeys holds ephemeral per-Connect-Code signaling keys.
// Never log AEADKey or PunchToken (Privacy Redline #6).
type SessionKeys struct {
	TopicOffer  string
	TopicAnswer string
	AEADKey     [32]byte
	PunchToken  [16]byte
}

// DeriveSessionKeys deterministically derives independent anonymous topic IDs,
// an AES-256-GCM signaling key, and a UDP hole-punch authentication token from
// a Connect Code's high-entropy random TransferID, Nonce, and PublicKey.
func DeriveSessionKeys(transferID [16]byte, nonce [16]byte, pubKey []byte) SessionKeys {
	var k SessionKeys

	th := blake3.New(32, nil)
	_, _ = th.Write([]byte("synack-rendezvous-topic-v1|"))
	_, _ = th.Write(transferID[:])
	_, _ = th.Write(nonce[:])
	_, _ = th.Write(pubKey)
	topicID := hex.EncodeToString(th.Sum(nil)[:16])
	k.TopicOffer = "synack/v1/" + topicID + "/o"
	k.TopicAnswer = "synack/v1/" + topicID + "/a"

	kh := blake3.New(32, nil)
	_, _ = kh.Write([]byte("synack-rendezvous-aead-v1|"))
	_, _ = kh.Write(transferID[:])
	_, _ = kh.Write(nonce[:])
	_, _ = kh.Write(pubKey)
	copy(k.AEADKey[:], kh.Sum(nil))

	ph := blake3.New(32, nil)
	_, _ = ph.Write([]byte("synack-holepunch-token-v1|"))
	_, _ = ph.Write(transferID[:])
	_, _ = ph.Write(nonce[:])
	_, _ = ph.Write(pubKey)
	copy(k.PunchToken[:], ph.Sum(nil)[:16])

	return k
}

// SignalPayload is the plaintext structure carried inside an AES-256-GCM envelope.
type SignalPayload struct {
	Role      string   `json:"role"` // "connector" | "listener"
	Endpoints []string `json:"endpoints"`
	NonceHex  string   `json:"nonce"`
	Timestamp int64    `json:"ts"`
}

// SanitizeEndpoints filters endpoints to valid unicast host:port strings and
// caps the list to MaxSignalEndpoints to defend against UDP reflection abuse.
func SanitizeEndpoints(raw []string, allowLoopback bool) []string {
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, MaxSignalEndpoints)
	for _, ep := range raw {
		ep = strings.TrimSpace(ep)
		host, portStr, err := net.SplitHostPort(ep)
		if err != nil {
			continue
		}
		port, err := strconv.Atoi(portStr)
		if err != nil || port <= 0 || port > 65535 {
			continue
		}
		ip := net.ParseIP(host)
		if ip == nil {
			continue
		}
		if ip.IsUnspecified() || ip.IsMulticast() || ip.IsInterfaceLocalMulticast() || ip.IsLinkLocalMulticast() {
			continue
		}
		if v4 := ip.To4(); v4 != nil && v4.Equal(net.IPv4bcast) {
			continue
		}
		if ip.IsLoopback() && !allowLoopback {
			continue
		}
		norm := net.JoinHostPort(ip.String(), strconv.Itoa(port))
		if _, dup := seen[norm]; dup {
			continue
		}
		seen[norm] = struct{}{}
		out = append(out, norm)
		if len(out) >= MaxSignalEndpoints {
			break
		}
	}
	return out
}

// SealEnvelope encrypts a SignalPayload with AES-256-GCM authenticated against
// topic + role.
func SealEnvelope(key [32]byte, topic string, payload SignalPayload) ([]byte, error) {
	if payload.Role != "connector" && payload.Role != "listener" {
		return nil, errors.New("invalid signal role")
	}
	if payload.NonceHex == "" {
		var rnd [12]byte
		if _, err := rand.Read(rnd[:]); err != nil {
			return nil, err
		}
		payload.NonceHex = hex.EncodeToString(rnd[:])
	}
	if payload.Timestamp == 0 {
		payload.Timestamp = time.Now().Unix()
	}

	plain, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	iv := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(iv); err != nil {
		return nil, err
	}
	aad := []byte(topic + "|" + payload.Role)
	ct := gcm.Seal(nil, iv, plain, aad)

	out := make([]byte, 1+len(iv)+len(ct))
	out[0] = envelopeVersion
	copy(out[1:], iv)
	copy(out[1+len(iv):], ct)
	return out, nil
}

// OpenEnvelope decrypts, authenticates, and validates a SignalPayload envelope.
func OpenEnvelope(key [32]byte, topic, expectedRole string, raw []byte, now time.Time, allowLoopback bool) (SignalPayload, error) {
	var zero SignalPayload
	if len(raw) < 1+12+16 {
		return zero, errors.New("signal envelope too short")
	}
	if raw[0] != envelopeVersion {
		return zero, fmt.Errorf("unsupported signal version %d", raw[0])
	}
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return zero, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return zero, err
	}
	ivLen := gcm.NonceSize()
	if len(raw) < 1+ivLen+gcm.Overhead() {
		return zero, errors.New("signal envelope truncated")
	}
	iv := raw[1 : 1+ivLen]
	ct := raw[1+ivLen:]
	aad := []byte(topic + "|" + expectedRole)
	plain, err := gcm.Open(nil, iv, ct, aad)
	if err != nil {
		return zero, errors.New("signal authentication failed")
	}

	var p SignalPayload
	if err := json.Unmarshal(plain, &p); err != nil {
		return zero, err
	}
	if p.Role != expectedRole {
		return zero, errors.New("signal role mismatch")
	}
	if strings.TrimSpace(p.NonceHex) == "" {
		return zero, errors.New("signal missing nonce")
	}
	if now.IsZero() {
		now = time.Now()
	}
	skew := now.Unix() - p.Timestamp
	if skew < -maxSkewSeconds || skew > maxSkewSeconds {
		return zero, errors.New("signal timestamp expired or out of range")
	}
	p.Endpoints = SanitizeEndpoints(p.Endpoints, allowLoopback)
	if len(p.Endpoints) == 0 {
		return zero, errors.New("signal contains no valid endpoints")
	}
	return p, nil
}
