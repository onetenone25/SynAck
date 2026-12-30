package store

import (
	"testing"

	"synack/internal/crypto"
)

func TestConfigStoreDefaultsAndPersistence(t *testing.T) {
	dir := t.TempDir()
	cs := NewConfigStore(dir)

	cfg, err := cs.Load()
	if err != nil {
		t.Fatalf("Load default failed: %v", err)
	}
	if cfg.Discoverable {
		t.Fatalf("Discoverable MUST default to false (Hard Constraint / Section 5)")
	}
	if cfg.Concurrency != 4 {
		t.Fatalf("expected default concurrency 4, got %d", cfg.Concurrency)
	}
	if cfg.ConflictPolicy != ConflictRename {
		t.Fatalf("expected default conflict policy rename, got %q", cfg.ConflictPolicy)
	}

	cfg.DeviceName = "My-Test-PC"
	cfg.Concurrency = 6
	if err := cs.Save(cfg); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	cfg2, err := cs.Load()
	if err != nil {
		t.Fatalf("Reload failed: %v", err)
	}
	if cfg2.DeviceName != "My-Test-PC" || cfg2.Concurrency != 6 {
		t.Fatalf("reloaded config mismatch: %+v", cfg2)
	}
}

func TestTrustStoreTOFUAndKeyChangeDetection(t *testing.T) {
	dir := t.TempDir()
	ts, err := OpenTrustStore(dir)
	if err != nil {
		t.Fatalf("OpenTrustStore failed: %v", err)
	}

	id1, err := crypto.NewEphemeralIdentity()
	if err != nil {
		t.Fatal(err)
	}
	id2, err := crypto.NewEphemeralIdentity()
	if err != nil {
		t.Fatal(err)
	}

	res, _ := ts.Check(id1.DeviceID(), id1.PublicKey())
	if res != TrustUnknown {
		t.Fatalf("expected TrustUnknown initially, got %v", res)
	}

	if err := ts.Trust(id1.DeviceID(), "Peer-A", id1.PublicKey()); err != nil {
		t.Fatalf("Trust failed: %v", err)
	}

	// Reopen from disk to confirm persistence.
	ts2, err := OpenTrustStore(dir)
	if err != nil {
		t.Fatalf("reopen TrustStore failed: %v", err)
	}
	res, dev := ts2.Check(id1.DeviceID(), id1.PublicKey())
	if res != TrustVerified || dev.Name != "Peer-A" {
		t.Fatalf("expected TrustVerified/Peer-A, got %v / %+v", res, dev)
	}

	// Key change for same deviceID must return TrustKeyChanged!
	res, _ = ts2.Check(id1.DeviceID(), id2.PublicKey())
	if res != TrustKeyChanged {
		t.Fatalf("expected TrustKeyChanged when key changes, got %v", res)
	}

	// Remove revokes trust.
	if err := ts2.Remove(id1.DeviceID()); err != nil {
		t.Fatalf("Remove failed: %v", err)
	}
	res, _ = ts2.Check(id1.DeviceID(), id1.PublicKey())
	if res != TrustUnknown {
		t.Fatalf("expected TrustUnknown after Remove, got %v", res)
	}
}
