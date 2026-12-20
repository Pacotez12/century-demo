package service

import (
	"context"
	"encoding/json"
	"testing"
)

func TestSimulatedServiceConnectInventoryAndSafeOps(t *testing.T) {
	s := NewSimulated("10.10.60.13", t.TempDir())
	res, err := s.Connect(context.Background(), "10.10.60.13")
	if err != nil {
		t.Fatalf("Connect err=%v", err)
	}
	if res.Config["device"].(map[string]any)["version"] != "V3.1.19-sim" {
		t.Fatalf("unexpected device=%#v", res.Config["device"])
	}
	ants := res.Config["antennas"].([]any)
	if len(ants) != 8 {
		t.Fatalf("expected 8 antennas, got %d", len(ants))
	}

	if err := s.StartInventory(); err != nil {
		t.Fatal(err)
	}
	running, paused, items, err := s.InventoryState()
	if err != nil || !running || paused || len(items) != 10 {
		t.Fatalf("inventory=(%v,%v,%d,%v)", running, paused, len(items), err)
	}
	if err := s.StopInventory(); err != nil {
		t.Fatal(err)
	}

	if err := s.SetNetwork(context.Background(), map[string]any{"method": "dhcp"}); err != nil {
		t.Fatalf("SetNetwork err=%v", err)
	}
	if err := s.Restart(context.Background()); err != nil {
		t.Fatalf("Restart err=%v", err)
	}
	if _, err := s.Update(context.Background(), "sound", json.RawMessage(`{"volume":1}`)); err != nil {
		t.Fatalf("Update sound err=%v", err)
	}
	_ = s.Disconnect()
}
