package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

type valCM struct {
	snap     map[string]any
	setCalls int
}

func (c *valCM) Snapshot(context.Context) (map[string]any, error)              { return cloneMap(c.snap), nil }
func (c *valCM) Set(context.Context, string, map[string]json.RawMessage) error { c.setCalls++; return nil }
func (c *valCM) Close() error                                                  { return nil }
func (c *valCM) SyncClock(context.Context, time.Time) error                    { return nil }
func (c *valCM) ClearPeople(context.Context) error                             { return nil }
func (c *valCM) TestAlarm(context.Context, time.Duration) error                { return nil }

type valGate struct{ snap map[string]any }

func (g *valGate) Snapshot(context.Context) (map[string]any, error)              { return cloneMap(g.snap), nil }
func (g *valGate) Set(context.Context, string, map[string]json.RawMessage) error { return nil }
func (g *valGate) Close() error                                                  { return nil }

func newValAntennas() []map[string]any {
	out := make([]map[string]any, 8)
	for i := range out {
		out[i] = map[string]any{"port": i + 1, "enabled": i == 0, "power_tenths": 300, "dwell_ms": 1000}
	}
	return out
}

func TestUpdateAntennasValidatesRangesTypesAndUnknownFields(t *testing.T) {
	cmClient := &valCM{snap: map[string]any{"antennas": newValAntennas()}}
	s := NewWithBackupDir(cmClient, &valGate{snap: map[string]any{}}, nil, t.TempDir())
	if _, err := s.Connect(context.Background(), "192.0.2.1"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"negative power_tenths", `[{"port":1,"enabled":true,"power_tenths":-10,"dwell_ms":1000}]`},
		{"power_tenths > 330", `[{"port":1,"enabled":true,"power_tenths":400,"dwell_ms":1000}]`},
		{"fractional power_tenths", `[{"port":1,"enabled":true,"power_tenths":100.5,"dwell_ms":1000}]`},
		{"string power_tenths", `[{"port":1,"enabled":true,"power_tenths":"abc","dwell_ms":1000}]`},
		{"dwell_ms 0", `[{"port":1,"enabled":true,"power_tenths":200,"dwell_ms":0}]`},
		{"dwell_ms negative", `[{"port":1,"enabled":true,"power_tenths":200,"dwell_ms":-100}]`},
		{"dwell_ms > 65535", `[{"port":1,"enabled":true,"power_tenths":200,"dwell_ms":70000}]`},
		{"fractional dwell_ms", `[{"port":1,"enabled":true,"power_tenths":200,"dwell_ms":100.5}]`},
		{"unknown field", `[{"port":1,"enabled":true,"power_tenths":200,"dwell_ms":1000,"campo_extra":1}]`},
	} {
		before := cmClient.setCalls
		if _, err := s.Update(context.Background(), "antennas", json.RawMessage(tc.raw)); err == nil {
			t.Fatalf("%s: expected error, got nil", tc.name)
		}
		if cmClient.setCalls != before {
			t.Fatalf("%s: Set was called despite validation error", tc.name)
		}
	}
}

func TestUpdateRejectsUnknownGroupAndUnknownField(t *testing.T) {
	cmClient := &valCM{snap: map[string]any{"sound": map[string]any{"volume": 1}}}
	s := NewWithBackupDir(cmClient, &valGate{snap: map[string]any{}}, nil, t.TempDir())
	if _, err := s.Connect(context.Background(), "192.0.2.1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(context.Background(), "noexiste", json.RawMessage(`{"foo":1}`)); !errors.Is(err, ErrUnknownGroup) {
		t.Fatalf("expected ErrUnknownGroup, got %v", err)
	}
	if _, err := s.Update(context.Background(), "sound", json.RawMessage(`{"campo_falso":123}`)); err == nil {
		t.Fatal("expected error for unknown field")
	}
	if cmClient.setCalls != 0 {
		t.Fatalf("expected 0 Set calls, got %d", cmClient.setCalls)
	}
}

func TestImportRejectsNullAndDiscardsUnknownOrNonObjectGroups(t *testing.T) {
	cmClient := &valCM{snap: map[string]any{"device": map[string]any{"name": "A"}}}
	s := NewWithBackupDir(cmClient, &valGate{snap: map[string]any{}}, nil, t.TempDir())
	if _, err := s.Connect(context.Background(), "192.0.2.1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Import(context.Background(), json.RawMessage(`null`), false); err == nil {
		t.Fatal("expected error for null import")
	}
	res, err := s.Import(context.Background(), json.RawMessage(`{"grupo_raro":{"x":1},"device":"not-a-map"}`), false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res.Diff) != 0 {
		t.Fatalf("expected empty diff, got %#v", res.Diff)
	}
}
