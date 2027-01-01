package bridge

import (
	"encoding/json"
	"testing"
)

func TestBridgeGroupLifecycleCommands(t *testing.T) {
	b, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("new bridge: %v", err)
	}
	defer func() { _ = b.Close() }()

	// Create a persistent group
	raw := b.Handle(`{"cmd":"create_group","args":{"name":"Office Mesh","mode":"persistent"}}`)
	var createEnv struct {
		OK   bool `json:"ok"`
		Data struct {
			ID           string `json:"id"`
			Name         string `json:"name"`
			Mode         string `json:"mode"`
			Active       bool   `json:"active"`
			OnlineCount  int    `json:"online_count"`
			TotalMembers int    `json:"total_members"`
		} `json:"data"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(raw), &createEnv); err != nil || !createEnv.OK {
		t.Fatalf("create_group failed: raw=%s err=%v", raw, err)
	}
	if createEnv.Data.ID == "" || createEnv.Data.Mode != "persistent" || !createEnv.Data.Active || createEnv.Data.OnlineCount != 1 {
		t.Fatalf("unexpected group snapshot: %+v", createEnv.Data)
	}

	// Build an invite code
	invRaw := b.Handle(`{"cmd":"build_group_invite","args":{"group_id":"` + createEnv.Data.ID + `"}}`)
	var invEnv struct {
		OK   bool `json:"ok"`
		Data struct {
			InviteCode string `json:"invite_code"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(invRaw), &invEnv); err != nil || !invEnv.OK || len(invEnv.Data.InviteCode) < 20 {
		t.Fatalf("build_group_invite failed: %s", invRaw)
	}

	// Stop -> remains persisted as inactive
	stopRaw := b.Handle(`{"cmd":"stop_group","args":{"group_id":"` + createEnv.Data.ID + `"}}`)
	if !json.Valid([]byte(stopRaw)) {
		t.Fatalf("invalid stop_group response: %s", stopRaw)
	}
	listRaw := b.Handle(`{"cmd":"list_groups"}`)
	var listEnv struct {
		OK   bool `json:"ok"`
		Data []struct {
			ID     string `json:"id"`
			Active bool   `json:"active"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(listRaw), &listEnv); err != nil || !listEnv.OK || len(listEnv.Data) != 1 || listEnv.Data[0].Active {
		t.Fatalf("expected 1 inactive persisted group after stop, got: %s", listRaw)
	}

	// Start again -> becomes active
	startRaw := b.Handle(`{"cmd":"start_group","args":{"group_id":"` + createEnv.Data.ID + `"}}`)
	var startEnv Envelope
	if err := json.Unmarshal([]byte(startRaw), &startEnv); err != nil || !startEnv.OK {
		t.Fatalf("start_group failed: %s", startRaw)
	}

	// Leave -> removed from list
	leaveRaw := b.Handle(`{"cmd":"leave_group","args":{"group_id":"` + createEnv.Data.ID + `"}}`)
	var leaveEnv Envelope
	if err := json.Unmarshal([]byte(leaveRaw), &leaveEnv); err != nil || !leaveEnv.OK {
		t.Fatalf("leave_group failed: %s", leaveRaw)
	}
	listAfter := b.Handle(`{"cmd":"list_groups"}`)
	if err := json.Unmarshal([]byte(listAfter), &listEnv); err != nil || !listEnv.OK || len(listEnv.Data) != 0 {
		t.Fatalf("expected 0 groups after leave, got: %s", listAfter)
	}
}
