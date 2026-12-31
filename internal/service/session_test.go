package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"
	"time"

	"synack/internal/handshake"
	"synack/internal/manifest"
)

func TestPersistentBidirectionalSessionBothDirectionsAndQuickSend(t *testing.T) {
	dirA := t.TempDir()
	dirB := t.TempDir()
	saveA := filepath.Join(dirA, "recvA")
	saveB := filepath.Join(dirB, "recvB")

	appA, err := NewApp(dirA)
	if err != nil {
		t.Fatalf("NewApp A: %v", err)
	}
	defer appA.Close()

	appB, err := NewApp(dirB)
	if err != nil {
		t.Fatalf("NewApp B: %v", err)
	}
	defer appB.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	acceptVerify := func(_ context.Context, _ handshake.VerifyRequest) (bool, error) { return true, nil }
	acceptOffer := func(_ context.Context, _ string, _ manifest.Manifest) (bool, error) { return true, nil }

	portCh := make(chan int, 1)
	rxDone := make(chan struct{})
	go func() {
		defer close(rxDone)
		_, _ = appB.ListenAndReceive(ctx, ReceiveConfig{
			SaveDir:        saveB,
			Concurrency:    4,
			Verify:         acceptVerify,
			AcceptManifest: acceptOffer,
			OnListening: func(_ string, tcpPort int) {
				portCh <- tcpPort
			},
		})
	}()
	defer func() {
		cancel()
		<-rxDone
	}()

	var portB int
	select {
	case portB = <-portCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for listener B")
	}
	addrB := "127.0.0.1:" + itoa(portB)

	// 1. Legacy Quick Send ("快传") must still work as one-shot without creating a persistent session.
	quickData := []byte("quick-send-payload-v0.3.0")
	quickFile := filepath.Join(dirA, "quick.txt")
	if err := os.WriteFile(quickFile, quickData, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := appA.SendPaths(ctx, addrB, []string{quickFile}, SendConfig{Concurrency: 2}, acceptVerify); err != nil {
		t.Fatalf("quick SendPaths failed: %v", err)
	}
	gotQuick, err := os.ReadFile(filepath.Join(saveB, "quick.txt"))
	if err != nil || !bytes.Equal(gotQuick, quickData) {
		t.Fatalf("quick receive mismatch: err=%v len=%d", err, len(gotQuick))
	}
	if appA.ActiveSessionInfo() != nil || appB.ActiveSessionInfo() != nil {
		t.Fatalf("quick send must NOT leave a persistent session active")
	}

	// 2. Establish Persistent Bidirectional Session (A=Connector without any listening port -> B=Listener).
	infoA, err := appA.ConnectPersistentDirect(ctx, addrB, SessionConnectConfig{
		SaveDir:        saveA,
		Concurrency:    4,
		AcceptManifest: acceptOffer,
	}, acceptVerify)
	if err != nil {
		t.Fatalf("ConnectPersistentDirect failed: %v", err)
	}
	if infoA == nil || infoA.Role != string(handshake.RoleConnector) {
		t.Fatalf("unexpected connector session info: %+v", infoA)
	}

	// Wait briefly for listener B to finish installing its PairedSession.
	waitDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(waitDeadline) {
		if appB.ActiveSessionInfo() != nil {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if appB.ActiveSessionInfo() == nil {
		t.Fatal("listener B did not register active PairedSession")
	}

	// 3. Forward transfer inside session: Connector A -> Listener B (5 MB multi-chunk).
	fwdPayload := make([]byte, 5*1024*1024+123)
	if _, err := rand.Read(fwdPayload); err != nil {
		t.Fatal(err)
	}
	fwdSrc := filepath.Join(dirA, "forward.bin")
	if err := os.WriteFile(fwdSrc, fwdPayload, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := appA.SendPathsInSession(ctx, []string{fwdSrc}, SendConfig{Concurrency: 4}); err != nil {
		t.Fatalf("SendPathsInSession A->B failed: %v", err)
	}
	gotFwd, err := os.ReadFile(filepath.Join(saveB, "forward.bin"))
	if err != nil || !bytes.Equal(gotFwd, fwdPayload) {
		t.Fatalf("forward session file mismatch: err=%v len=%d", err, len(gotFwd))
	}

	// 4. REVERSE transfer inside SAME session: Listener B -> Connector A!
	// Note: appA is NOT listening on any TCP port — simulates Home PC behind strict router firewall!
	revPayload := make([]byte, 5*1024*1024+456)
	if _, err := rand.Read(revPayload); err != nil {
		t.Fatal(err)
	}
	revSrc := filepath.Join(dirB, "reverse_from_phone.bin")
	if err := os.WriteFile(revSrc, revPayload, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := appB.SendPathsInSession(ctx, []string{revSrc}, SendConfig{Concurrency: 4}); err != nil {
		t.Fatalf("SendPathsInSession B->A (reverse) failed: %v", err)
	}
	gotRev, err := os.ReadFile(filepath.Join(saveA, "reverse_from_phone.bin"))
	if err != nil || !bytes.Equal(gotRev, revPayload) {
		t.Fatalf("reverse session file mismatch: err=%v len=%d", err, len(gotRev))
	}

	// 5. Session must still be alive for a 3rd transfer!
	if appA.ActiveSessionInfo() == nil || appB.ActiveSessionInfo() == nil {
		t.Fatal("persistent session unexpectedly dropped after bidirectional transfers")
	}
	thirdData := []byte("third-file-same-session")
	thirdSrc := filepath.Join(dirB, "third.txt")
	if err := os.WriteFile(thirdSrc, thirdData, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := appB.SendPathsInSession(ctx, []string{thirdSrc}, SendConfig{Concurrency: 2}); err != nil {
		t.Fatalf("3rd SendPathsInSession B->A failed: %v", err)
	}
	gotThird, err := os.ReadFile(filepath.Join(saveA, "third.txt"))
	if err != nil || !bytes.Equal(gotThird, thirdData) {
		t.Fatalf("3rd file mismatch: err=%v len=%d", err, len(gotThird))
	}

	// 6. Explicit manual disconnect closes BOTH sides cleanly.
	if !appA.DisconnectSession("user_disconnected") {
		t.Fatal("DisconnectSession returned false")
	}
	waitDisconnect := time.Now().Add(3 * time.Second)
	for time.Now().Before(waitDisconnect) {
		if appA.ActiveSessionInfo() == nil && appB.ActiveSessionInfo() == nil {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if appA.ActiveSessionInfo() != nil || appB.ActiveSessionInfo() != nil {
		t.Fatalf("session did not disconnect cleanly: A=%+v B=%+v", appA.ActiveSessionInfo(), appB.ActiveSessionInfo())
	}
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}
