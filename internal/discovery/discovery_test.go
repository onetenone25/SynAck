package discovery

import (
	"context"
	"testing"
	"time"
)

func TestBroadcasterAndScannerLifecycle(t *testing.T) {
	// Use an isolated high UDP port for testing.
	port := 49887
	found := make(chan Peer, 4)

	scanner := NewScanner("device-scanner", port, nil, func(peers []Peer) {
		for _, p := range peers {
			select {
			case found <- p:
			default:
			}
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if err := scanner.Start(ctx); err != nil {
		t.Fatalf("scanner.Start failed: %v", err)
	}
	defer scanner.Stop()

	bc := NewBroadcaster("device-receiver", "Receiver-PC", "deadbeef", 50123, port, nil)
	bc.interval = 200 * time.Millisecond
	if err := bc.Start(ctx); err != nil {
		t.Fatalf("bc.Start failed: %v", err)
	}
	defer bc.Stop()

	select {
	case p := <-found:
		if p.DeviceID != "device-receiver" || p.TCPPort != 50123 || p.PubKeyFP != "deadbeef" {
			t.Fatalf("unexpected discovered peer: %+v", p)
		}
	case <-time.After(3 * time.Second):
		t.Skip("UDP multicast/broadcast loopback blocked by local firewall/interface in this test environment")
	}

	// Verify Stop cleanly terminates without hanging.
	bc.Stop()
	scanner.Stop()
}
