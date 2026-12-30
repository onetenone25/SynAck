package store

import "testing"

func TestHistoryStoreAddListRemoveClear(t *testing.T) {
	dir := t.TempDir()
	hs, err := OpenHistoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := hs.Add(HistoryRecord{ID: "r1", Direction: "send", FileName: "a.txt", Size: 10, Status: "completed"}); err != nil {
		t.Fatal(err)
	}
	if err := hs.Add(HistoryRecord{ID: "r2", Direction: "receive", FileName: "b.txt", Size: 20, Status: "completed"}); err != nil {
		t.Fatal(err)
	}

	hs2, err := OpenHistoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(hs2.List()) != 2 {
		t.Fatalf("expected 2 records, got %d", len(hs2.List()))
	}
	if err := hs2.Remove("r1"); err != nil {
		t.Fatal(err)
	}
	if len(hs2.List()) != 1 {
		t.Fatalf("expected 1 record after remove, got %d", len(hs2.List()))
	}
	if err := hs2.Clear(); err != nil {
		t.Fatal(err)
	}
	if len(hs2.List()) != 0 {
		t.Fatalf("expected 0 records after clear, got %d", len(hs2.List()))
	}
}
