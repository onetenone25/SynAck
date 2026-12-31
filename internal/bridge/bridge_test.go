package bridge

import (
	"context"
	"encoding/json"
	"net"
	"testing"
	"time"

	"synack/internal/discovery"
	"synack/internal/handshake"
	"synack/internal/manifest"
	"synack/internal/store"
)

func TestBridgeInfoAndConfig(t *testing.T) {
	b, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("bridge.New failed: %v", err)
	}
	defer b.Close()

	resp := b.Handle(`{"cmd":"get_info"}`)
	var env Envelope
	if err := json.Unmarshal([]byte(resp), &env); err != nil {
		t.Fatalf("unmarshal get_info: %v", err)
	}
	if !env.OK {
		t.Fatalf("get_info not ok: %s", resp)
	}
	data, ok := env.Data.(map[string]any)
	if !ok {
		t.Fatalf("unexpected data type: %T", env.Data)
	}
	if data["fingerprint"] == "" || data["device_id"] == "" {
		t.Fatalf("missing identity fields: %+v", data)
	}

	// Update device name and concurrency via save_config.
	saveResp := b.Handle(`{"cmd":"save_config","args":{"device_name":"FlutterTestBox","concurrency":6}}`)
	var saveEnv Envelope
	if err := json.Unmarshal([]byte(saveResp), &saveEnv); err != nil || !saveEnv.OK {
		t.Fatalf("save_config failed: %s", saveResp)
	}
	if b.App.Config.DeviceName != "FlutterTestBox" || b.App.Config.Concurrency != 6 {
		t.Fatalf("config not persisted: %+v", b.App.Config)
	}
}

func TestBridgeVerifyAndOfferPrompts(t *testing.T) {
	b, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("bridge.New failed: %v", err)
	}
	defer b.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	verifyResCh := make(chan bool, 1)
	go func() {
		ok, err := b.requestVerify(ctx, handshake.VerifyRequest{
			Role:             handshake.RoleListener,
			PeerName:         "NX721J",
			PeerFingerprint:  "A1B2-C3D4",
			VerificationCode: "482 917 305 614",
			RemoteAddr:       "[240e:40c::1]:49152",
		})
		if err != nil {
			t.Errorf("requestVerify err: %v", err)
		}
		verifyResCh <- ok
	}()

	evJSON := b.PollEvent(1000)
	if evJSON == "" {
		t.Fatalf("expected verify_request event, got empty")
	}
	var pkt EventPacket
	if err := json.Unmarshal([]byte(evJSON), &pkt); err != nil {
		t.Fatalf("unmarshal event: %v", err)
	}
	if pkt.Type != "verify_request" {
		t.Fatalf("expected verify_request, got %s", pkt.Type)
	}
	evData := pkt.Data.(map[string]any)
	reqID := evData["request_id"].(string)

	resp := b.Handle(`{"cmd":"respond_verify","args":{"request_id":"` + reqID + `","accepted":true}}`)
	var env Envelope
	if err := json.Unmarshal([]byte(resp), &env); err != nil || !env.OK {
		t.Fatalf("respond_verify failed: %s", resp)
	}
	if got := <-verifyResCh; !got {
		t.Fatalf("expected verify accepted=true, got false")
	}

	// Offer prompt test (reject).
	offerResCh := make(chan bool, 1)
	go func() {
		ok, err := b.requestOffer(ctx, "NX721J", manifest.Manifest{
			Files: []manifest.FileEntry{{RelPath: "demo.bin", Size: 1024}},
		})
		if err != nil {
			t.Errorf("requestOffer err: %v", err)
		}
		offerResCh <- ok
	}()

	evJSON2 := b.PollEvent(1000)
	var pkt2 EventPacket
	if err := json.Unmarshal([]byte(evJSON2), &pkt2); err != nil || pkt2.Type != "offer_request" {
		t.Fatalf("expected offer_request, got %s", evJSON2)
	}
	reqID2 := pkt2.Data.(map[string]any)["request_id"].(string)
	b.Handle(`{"cmd":"respond_offer","args":{"request_id":"` + reqID2 + `","accepted":false}}`)
	if got := <-offerResCh; got {
		t.Fatalf("expected offer accepted=false, got true")
	}
}

func TestSerializePeersIncludesValidTCPPortAndAddr(t *testing.T) {
	peers := []discovery.Peer{
		{
			DeviceID:   "dev-1",
			DeviceName: "NX721J",
			PubKeyFP:   "8be07b1a",
			IP:         net.ParseIP("192.168.1.4"),
			TCPPort:    49152,
		},
	}
	dtos := serializePeers(peers)
	if len(dtos) != 1 {
		t.Fatalf("expected 1 peer dto, got %d", len(dtos))
	}
	if dtos[0].TCPPort != 49152 || dtos[0].Addr != "192.168.1.4:49152" {
		t.Fatalf("unexpected peer dto: %+v", dtos[0])
	}
	if !isDirectHostPort(dtos[0].Addr) {
		t.Fatalf("expected %q to be recognized as direct host:port", dtos[0].Addr)
	}
}

func TestUpdateHistoryLocation(t *testing.T) {
	b, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("bridge.New failed: %v", err)
	}
	defer b.Close()

	rec := store.HistoryRecord{
		ID:        "20261231231500.000001",
		Direction: "receive",
		PeerName:  "PC-Home",
		FileName:  "photo.jpg",
		LocalPath: "/private/Downloads/photo.jpg",
		Status:    "completed",
	}
	if err := b.App.HistoryStore.Add(rec); err != nil {
		t.Fatalf("add history: %v", err)
	}

	resp := b.Handle(`{"cmd":"update_history_location","args":{"id":"20261231231500.000001","local_path":"/storage/emulated/0/Download/SynAck/photo.jpg","content_uri":"content://media/external/downloads/42"}}`)
	var env Envelope
	if err := json.Unmarshal([]byte(resp), &env); err != nil || !env.OK {
		t.Fatalf("update_history_location failed: %s", resp)
	}

	list := b.App.HistoryStore.List()
	if len(list) != 1 {
		t.Fatalf("expected 1 history record, got %d", len(list))
	}
	if list[0].LocalPath != "/storage/emulated/0/Download/SynAck/photo.jpg" || list[0].ContentURI != "content://media/external/downloads/42" {
		t.Fatalf("history location not updated: %+v", list[0])
	}
}
