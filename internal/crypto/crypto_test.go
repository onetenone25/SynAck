package crypto

import (
	"bytes"
	"net"
	"testing"
	"time"

	"synack/internal/platform"
)

func TestIdentityPersistenceAndSigning(t *testing.T) {
	dir := t.TempDir()
	ks := platform.NewDefaultKeyStore(dir)

	id1, created, err := LoadOrCreateIdentity(ks)
	if err != nil {
		t.Fatalf("LoadOrCreateIdentity (first) failed: %v", err)
	}
	if !created {
		t.Fatalf("expected created=true on first run")
	}

	id2, created2, err := LoadOrCreateIdentity(ks)
	if err != nil {
		t.Fatalf("LoadOrCreateIdentity (second) failed: %v", err)
	}
	if created2 {
		t.Fatalf("expected created=false on second run")
	}
	if !bytes.Equal(id1.PublicKey(), id2.PublicKey()) {
		t.Fatalf("reloaded identity public key mismatch")
	}

	msg := []byte("synack-handshake-transcript")
	sig := id1.Sign(msg)
	if !Verify(id2.PublicKey(), msg, sig) {
		t.Fatalf("signature verification failed")
	}
	if Verify(id2.PublicKey(), []byte("tampered"), sig) {
		t.Fatalf("tampered message should not verify")
	}
}

func TestTLS13ChannelAndVerificationCodeMatch(t *testing.T) {
	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()

	type res struct {
		ch  *Channel
		err error
	}
	srvCh := make(chan res, 1)
	go func() {
		ch, err := WrapTLSServer(c1, 5*time.Second)
		srvCh <- res{ch, err}
	}()

	cli, err := WrapTLSClient(c2, 5*time.Second)
	if err != nil {
		t.Fatalf("WrapTLSClient failed: %v", err)
	}
	srvRes := <-srvCh
	if srvRes.err != nil {
		t.Fatalf("WrapTLSServer failed: %v", srvRes.err)
	}

	ekm1, err := cli.ExportBindingMaterial()
	if err != nil {
		t.Fatalf("client EKM failed: %v", err)
	}
	ekm2, err := srvRes.ch.ExportBindingMaterial()
	if err != nil {
		t.Fatalf("server EKM failed: %v", err)
	}
	if !bytes.Equal(ekm1, ekm2) {
		t.Fatalf("client and server EKM mismatch")
	}

	transcript := SumBLAKE3([]byte("test-transcript"))
	code1 := DeriveVerificationCode(ekm1, transcript)
	code2 := DeriveVerificationCode(ekm2, transcript)
	if code1 != code2 {
		t.Fatalf("verification codes mismatch: %s vs %s", code1, code2)
	}
	if len(code1) != 15 { // "XXX XXX XXX XXX"
		t.Fatalf("unexpected verification code format: %q", code1)
	}
}
