package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Pacotez12/century-demo/internal/cm"
)

type covCM struct {
	snap        map[string]any
	closed      bool
	clockSynced bool
	peopleClear bool
	alarmTested bool
	syncErr     error
}

func (c *covCM) Snapshot(context.Context) (map[string]any, error)              { return cloneMap(c.snap), nil }
func (c *covCM) Set(context.Context, string, map[string]json.RawMessage) error { return nil }
func (c *covCM) Close() error                                                  { c.closed = true; return nil }
func (c *covCM) SyncClock(context.Context, time.Time) error {
	c.clockSynced = true
	return c.syncErr
}
func (c *covCM) ClearPeople(context.Context) error {
	c.peopleClear = true
	return nil
}
func (c *covCM) TestAlarm(context.Context, time.Duration) error {
	c.alarmTested = true
	return nil
}

type covGate struct{ closed bool }

func (g *covGate) Snapshot(context.Context) (map[string]any, error)              { return map[string]any{}, nil }
func (g *covGate) Set(context.Context, string, map[string]json.RawMessage) error { return nil }
func (g *covGate) Close() error                                                  { g.closed = true; return nil }

type covADB struct {
	closed    bool
	restarted bool
}

func (a *covADB) Snapshot(context.Context) (map[string]any, error) {
	return map[string]any{"method": "manual", "ip": "192.0.2.10", "prefix": 24, "gateway": "192.0.2.1", "mac": "aa:bb:cc:dd:ee:ff"}, nil
}
func (a *covADB) SetNetwork(context.Context, map[string]any) error { return nil }
func (a *covADB) Restart(context.Context) error                    { a.restarted = true; return nil }
func (a *covADB) Close() error                                     { a.closed = true; return nil }

type covSub struct {
	started int
	stopped int
}

func (s *covSub) StartWithRSSI(cb cm.ReportCallbackWithRSSI) error { s.started++; return nil }
func (s *covSub) Stop() error                                               { s.stopped++; return nil }

func TestBeepOffErrorString(t *testing.T) {
	err := &BeepOffError{Message: "beep apagado"}
	if err.Error() != "beep apagado" {
		t.Fatalf("got %q", err.Error())
	}
}

func TestStopInventoryAndInventoryState(t *testing.T) {
	s := New(nil, nil, nil)
	if err := s.StopInventory(); err != nil {
		t.Fatalf("nil inventory StopInventory err=%v", err)
	}
	if _, _, _, err := s.InventoryState(); err == nil {
		t.Fatal("expected error from InventoryState with nil inventory")
	}

	sub := &covSub{}
	inv := NewInventoryWithSubscriber(sub)
	s.SetInventory(inv)
	if err := s.StartInventory(); err != nil {
		t.Fatal(err)
	}
	inv.RecordWithRSSI("E280", 1, -55, []byte{1})
	running, paused, items, err := s.InventoryState()
	if err != nil || !running || paused || len(items) != 1 {
		t.Fatalf("state=(%v,%v,%d,%v)", running, paused, len(items), err)
	}
	if err := s.StopInventory(); err != nil {
		t.Fatal(err)
	}
	if sub.stopped != 1 {
		t.Fatalf("expected Stop called once, got %d", sub.stopped)
	}
}

func TestDisconnectDiscoveryInfoConnectedIPAndExport(t *testing.T) {
	cmClient := &covCM{snap: map[string]any{"device": map[string]any{"name": "Gate-1", "version": "V3.1.19"}}}
	gateClient := &covGate{}
	adbClient := &covADB{}
	s := NewWithBackupDir(cmClient, gateClient, adbClient, t.TempDir())

	if s.ConnectedIP() != "" {
		t.Fatalf("expected empty IP, got %q", s.ConnectedIP())
	}
	if _, _, ok := s.DiscoveryInfo("192.0.2.10"); ok {
		t.Fatal("expected ok=false when disconnected")
	}
	if _, err := s.Export(); err == nil {
		t.Fatal("expected Export error when disconnected")
	}

	if _, err := s.Connect(context.Background(), "192.0.2.10"); err != nil {
		t.Fatal(err)
	}
	if s.ConnectedIP() != "192.0.2.10" {
		t.Fatalf("got %q", s.ConnectedIP())
	}
	if _, _, ok := s.DiscoveryInfo("192.0.2.99"); ok {
		t.Fatal("expected ok=false for different IP")
	}
	name, ver, ok := s.DiscoveryInfo("192.0.2.10")
	if !ok || name != "Gate-1" || ver != "V3.1.19" {
		t.Fatalf("DiscoveryInfo=(%q,%q,%v)", name, ver, ok)
	}
	raw, err := s.Export()
	if err != nil || !strings.Contains(string(raw), `"Gate-1"`) {
		t.Fatalf("Export err=%v raw=%s", err, raw)
	}

	if err := s.Disconnect(); err != nil {
		t.Fatal(err)
	}
	if !cmClient.closed || !gateClient.closed || !adbClient.closed {
		t.Fatalf("expected all clients closed: cm=%v gate=%v adb=%v", cmClient.closed, gateClient.closed, adbClient.closed)
	}
	if s.ConnectedIP() != "" {
		t.Fatalf("expected empty IP after disconnect, got %q", s.ConnectedIP())
	}
}

func TestRestartSyncClockAndClearPeople(t *testing.T) {
	empty := New(nil, nil, nil)
	if err := empty.Restart(context.Background()); err == nil {
		t.Fatal("expected Restart error with nil adb")
	}
	if err := empty.SyncClock(context.Background()); err == nil {
		t.Fatal("expected SyncClock error with nil cm")
	}
	if err := empty.ClearPeople(context.Background()); err == nil {
		t.Fatal("expected ClearPeople error with nil cm")
	}

	cmClient := &covCM{snap: map[string]any{"device": map[string]any{"name": "G1", "clock": map[string]any{"iso": "2020-01-01T00:00:00Z", "difference_seconds": 9999}}}}
	adbClient := &covADB{}
	s := NewWithBackupDir(cmClient, &covGate{}, adbClient, t.TempDir())
	if _, err := s.Connect(context.Background(), "192.0.2.10"); err != nil {
		t.Fatal(err)
	}

	if err := s.Restart(context.Background()); err != nil || !adbClient.restarted {
		t.Fatalf("Restart err=%v restarted=%v", err, adbClient.restarted)
	}
	if err := s.ClearPeople(context.Background()); err != nil || !cmClient.peopleClear {
		t.Fatalf("ClearPeople err=%v cleared=%v", err, cmClient.peopleClear)
	}
	if err := s.SyncClock(context.Background()); err != nil || !cmClient.clockSynced {
		t.Fatalf("SyncClock err=%v synced=%v", err, cmClient.clockSynced)
	}
	cfg, _ := s.Config()
	dev := cfg["device"].(map[string]any)
	clk := dev["clock"].(map[string]any)
	if clk["difference_seconds"] != 0 {
		t.Fatalf("expected difference_seconds=0 after SyncClock, got %#v", clk)
	}

	cmClient.syncErr = errors.New("boom")
	if err := s.SyncClock(context.Background()); err == nil {
		t.Fatal("expected SyncClock error")
	}
}
