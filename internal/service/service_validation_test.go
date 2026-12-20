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

func TestUpdateAntennasReturnsAntennasArrayInConfig(t *testing.T) {
	s := NewSimulated("192.0.2.10", t.TempDir())
	if _, err := s.Connect(context.Background(), "192.0.2.10"); err != nil {
		t.Fatal(err)
	}
	res, err := s.Update(context.Background(), "antennas", json.RawMessage(`[{"port":1,"enabled":true,"power_tenths":0,"dwell_ms":1000}]`))
	if err != nil {
		t.Fatalf("update failed: %v", err)
	}
	ants, ok := res.Config["antennas"].([]any)
	if !ok {
		b, _ := json.Marshal(res.Config)
		t.Fatalf("expected res.Config.antennas to be an array of 8, got %T (%s)", res.Config["antennas"], string(b))
	}
	if len(ants) != 8 {
		t.Fatalf("expected 8 antennas, got %d", len(ants))
	}
}

func TestFixedFirmwareFieldsAreNotModifiedOnUpdateOrImport(t *testing.T) {
	s := NewSimulated("192.0.2.10", t.TempDir())
	if _, err := s.Connect(context.Background(), "192.0.2.10"); err != nil {
		t.Fatal(err)
	}
	// Update operation.work_mode -> must not change and must not fail.
	resOp, err := s.Update(context.Background(), "operation", json.RawMessage(`{"work_mode":1,"heartbeat_interval":25}`))
	if err != nil {
		t.Fatalf("operation update failed: %v", err)
	}
	for _, r := range resOp.Results {
		if r.Field == "work_mode" {
			t.Fatalf("fixed field work_mode should not be in results: %+v", r)
		}
	}
	cfg, _ := s.Config()
	if got := cfg["operation"].(map[string]any)["work_mode"]; got != float64(0) {
		t.Fatalf("expected work_mode to remain 0, got %#v", got)
	}
	if got := cfg["operation"].(map[string]any)["heartbeat_interval"]; got != float64(25) {
		t.Fatalf("expected heartbeat_interval=25, got %#v", got)
	}

	// Update rf.rfid.freq_band -> must keep original freq_band=1.
	resRf, err := s.Update(context.Background(), "rf", json.RawMessage(`{"rfid":{"freq_band":2,"session_value":2}}`))
	if err != nil {
		t.Fatalf("rf update failed: %v", err)
	}
	for _, r := range resRf.Results {
		if !r.OK {
			t.Fatalf("expected all results OK, got %+v", r)
		}
	}
	cfg, _ = s.Config()
	rfid := cfg["rf"].(map[string]any)["rfid"].(map[string]any)
	if rfid["freq_band"] != float64(1) {
		t.Fatalf("expected freq_band to remain 1, got %#v", rfid["freq_band"])
	}
	if rfid["session_value"] != float64(2) {
		t.Fatalf("expected session_value=2, got %#v", rfid["session_value"])
	}

	// Update integrations.cluster_config.gate_number -> must keep original gate_number=1.
	resInt, err := s.Update(context.Background(), "integrations", json.RawMessage(`{"cluster_config":{"gate_number":9,"listen_port":9100}}`))
	if err != nil {
		t.Fatalf("integrations update failed: %v", err)
	}
	for _, r := range resInt.Results {
		if !r.OK {
			t.Fatalf("expected all results OK, got %+v", r)
		}
	}
	cfg, _ = s.Config()
	cl := cfg["integrations"].(map[string]any)["cluster_config"].(map[string]any)
	if cl["gate_number"] != float64(1) {
		t.Fatalf("expected gate_number to remain 1, got %#v", cl["gate_number"])
	}
	if cl["listen_port"] != float64(9100) {
		t.Fatalf("expected listen_port=9100, got %#v", cl["listen_port"])
	}

	// Import containing fixed fields must omit them from diff.
	impRaw := `{"rf":{"rfid":{"freq_band":3}},"operation":{"work_mode":1},"integrations":{"cluster_config":{"gate_number":5}}}`
	impRes, err := s.Import(context.Background(), json.RawMessage(impRaw), false)
	if err != nil {
		t.Fatalf("import failed: %v", err)
	}
	if len(impRes.Diff) != 0 {
		t.Fatalf("expected empty diff for fixed firmware fields, got %+v", impRes.Diff)
	}
}

func TestImportValidatesEmptyVersionRangesAndTextLength(t *testing.T) {
	s := NewSimulated("192.0.2.10", t.TempDir())
	if _, err := s.Connect(context.Background(), "192.0.2.10"); err != nil {
		t.Fatal(err)
	}
	longName := make([]byte, 50000)
	for i := range longName {
		longName[i] = 'X'
	}
	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"empty object", `{}`},
		{"wrong version", `{"version":99,"config":{"foo":"bar"}}`},
		{"invalid antenna power", `{"antennas":[{"enabled":true,"power_tenths":99999,"dwell_ms":-10}]}`},
		{"huge device name", `{"device":{"name":"` + string(longName) + `"}}`},
		{"invalid report port", `{"integrations":{"report":{"enable":1,"server_port":70000}}}`},
	} {
		if _, err := s.Import(context.Background(), json.RawMessage(tc.raw), false); err == nil {
			t.Fatalf("%s: expected error on import preview, got nil", tc.name)
		}
	}
}
