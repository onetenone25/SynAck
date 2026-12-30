package crypto

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"math/big"
	"net"
	"time"
)

const ekmLabel = "EXPORTER-synack-handshake-v1"

// Channel is the encrypted TLS 1.3 transport object returned after handshake.
// Per Design Principle #1 ("加密不做中间层"), the transfer engine reads and writes
// directly on this encrypted channel.
type Channel struct {
	*tls.Conn
}

// WrapTLSServer upgrades a raw TCP connection to TLS 1.3 (ephemeral X25519 for
// forward secrecy) on the listener side.
func WrapTLSServer(raw net.Conn, handshakeTimeout time.Duration) (*Channel, error) {
	cert, err := generateEphemeralCert()
	if err != nil {
		return nil, fmt.Errorf("generate ephemeral tls cert: %w", err)
	}
	cfg := &tls.Config{
		MinVersion:       tls.VersionTLS13,
		MaxVersion:       tls.VersionTLS13,
		CurvePreferences: []tls.CurveID{tls.X25519},
		Certificates:     []tls.Certificate{cert},
		NextProtos:       []string{"synack/1"},
	}
	conn := tls.Server(raw, cfg)
	if handshakeTimeout > 0 {
		_ = conn.SetDeadline(time.Now().Add(handshakeTimeout))
		defer func() { _ = conn.SetDeadline(time.Time{}) }()
	}
	if err := conn.Handshake(); err != nil {
		return nil, err
	}
	return &Channel{Conn: conn}, nil
}

// WrapTLSClient upgrades a raw TCP connection to TLS 1.3 (ephemeral X25519 for
// forward secrecy) on the connector side.
// Note: InsecureSkipVerify is intentional ONLY for the ephemeral self-signed X.509
// wrapper; actual peer authentication is enforced in the SynAck handshake via
// ExportKeyingMaterial + 12-digit verification code + Ed25519 transcript signature.
func WrapTLSClient(raw net.Conn, handshakeTimeout time.Duration) (*Channel, error) {
	cfg := &tls.Config{
		MinVersion:         tls.VersionTLS13,
		MaxVersion:         tls.VersionTLS13,
		CurvePreferences:   []tls.CurveID{tls.X25519},
		InsecureSkipVerify: true, // Peer identity verified via SynAck Ed25519 + EKM binding
		NextProtos:         []string{"synack/1"},
	}
	conn := tls.Client(raw, cfg)
	if handshakeTimeout > 0 {
		_ = conn.SetDeadline(time.Now().Add(handshakeTimeout))
		defer func() { _ = conn.SetDeadline(time.Time{}) }()
	}
	if err := conn.Handshake(); err != nil {
		return nil, err
	}
	return &Channel{Conn: conn}, nil
}

// ExportBindingMaterial exports 32 bytes cryptographically bound to this specific
// TLS 1.3 session so both sides can bind their Ed25519 signatures and 12-digit
// verification code to the encrypted channel (preventing MITM / relay attacks).
func (c *Channel) ExportBindingMaterial() ([]byte, error) {
	state := c.ConnectionState()
	if !state.HandshakeComplete || state.Version != tls.VersionTLS13 {
		return nil, fmt.Errorf("channel is not an established TLS 1.3 session")
	}
	return state.ExportKeyingMaterial(ekmLabel, nil, 32)
}

func generateEphemeralCert() (tls.Certificate, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return tls.Certificate{}, err
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName: "synack-ephemeral",
		},
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              now.Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, priv)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{
		Certificate: [][]byte{der},
		PrivateKey:  priv,
	}, nil
}
