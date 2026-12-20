package service

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/Pacotez12/century-demo/internal/cm"
)

type simCM struct {
	mu   sync.Mutex
	snap map[string]any
}

func newSimCM() *simCM {
	antennas := make([]map[string]any, 8)
	for i := range antennas {
		antennas[i] = map[string]any{
			"enabled":      i < 4,
			"power_tenths": 300,
			"dwell_ms":     1000,
		}
	}
	return &simCM{
		snap: map[string]any{
			"antennas": antennas,
			"rf": map[string]any{
				"rssi_filter": map[string]any{"enabled": true, "threshold": 750},
			},
			"operation": map[string]any{
				"work_mode":           0,
				"union_alarm_mode":    0,
				"standalone":          0,
				"match_list_type":     0,
				"alarm_compare":       0,
				"alarm_unit":          0,
				"infrared_inputs":     0,
				"infrared_relay_mode": 0,
				"people":              map[string]any{"in": 3, "out": 2},
			},
			"sound": map[string]any{
				"beep":        map[string]any{"mode": 2, "active_tick": 10, "active_time": 10, "stop_tick": 5},
				"volume":      2,
				"relay_alarm": 0,
			},
			"device": map[string]any{
				"name":           "Century-SIM",
				"device_code":    "SIM-001",
				"warehouse_code": "DEP-01",
				"version":        "V3.1.19-sim",
				"address":        nil,
				"clock":          map[string]any{"iso": time.Now().Format(time.RFC3339), "difference_seconds": 0},
			},
		},
	}
}

func (c *simCM) Snapshot(context.Context) (map[string]any, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b, _ := json.Marshal(c.snap)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return out, nil
}

func (c *simCM) Set(_ context.Context, group string, fields map[string]json.RawMessage) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if group == "antennas" {
		if raw, ok := fields["antennas"]; ok {
			var v []map[string]any
			if err := json.Unmarshal(raw, &v); err != nil {
				return err
			}
			c.snap["antennas"] = v
		}
		return nil
	}
	target, _ := c.snap[group].(map[string]any)
	if target == nil {
		target = map[string]any{}
		c.snap[group] = target
	}
	for k, raw := range fields {
		var v any
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		target[k] = v
	}
	return nil
}

func (c *simCM) Close() error                                 { return nil }
func (c *simCM) SyncClock(_ context.Context, t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if dev, ok := c.snap["device"].(map[string]any); ok {
		dev["clock"] = map[string]any{"iso": t.Format(time.RFC3339), "difference_seconds": 0}
	}
	return nil
}
func (c *simCM) ClearPeople(context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if op, ok := c.snap["operation"].(map[string]any); ok {
		op["people"] = map[string]any{"in": 0, "out": 0}
	}
	return nil
}
func (c *simCM) TestAlarm(context.Context, time.Duration) error { return nil }

type simGate struct {
	mu   sync.Mutex
	snap map[string]any
}

func newSimGate() *simGate {
	return &simGate{
		snap: map[string]any{
			"rf": map[string]any{
				"rfid": map[string]any{
					"freq_band":      1,
					"inventory_mode": 0,
					"session_value":  0,
					"target_value":   0,
					"target_state":   0,
				},
			},
			"operation": map[string]any{
				"people_traffic":         map[string]any{"in": 3, "out": 2},
				"heartbeat_interval":     10,
				"whitelist_duration":     1000,
				"check_whitelist_enable": false,
				"check_whitelist":        map[string]any{"count": 1, "time": 5},
				"security_default_alarm": 0,
			},
			"lists": map[string]any{
				"epc_list_work_mode": 0,
				"whitelist": []map[string]any{
					{"epc": "E28011606000020100000001", "ant": 1},
					{"epc": "E28011606000020100000002", "ant": 2},
				},
				"blacklist": []map[string]any{
					{"epc": "E28011606000020100000099", "ant": 1},
				},
			},
			"integrations": map[string]any{
				"work_mode":                  map[string]any{"role": 1, "master_ip": "10.10.60.1", "connection_timeout": 2000, "read_timeout": 2000},
				"report":                     map[string]any{"enable": false, "server_ip": "10.10.60.1", "server_port": 8080, "auth_token": "", "interval": 5, "connection_timeout": 2000, "read_timeout": 2000},
				"security_epc_config":        map[string]any{"enable": false, "server_ip": "", "server_port": 0},
				"backup_security_epc_config": map[string]any{"enable": false, "server_ip": "", "server_port": 0},
				"cluster_config":             map[string]any{"enable": false, "role": 0, "listen_port": 9000, "gate_number": 1},
			},
		},
	}
}

func (g *simGate) Snapshot(context.Context) (map[string]any, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	b, _ := json.Marshal(g.snap)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return out, nil
}

func (g *simGate) Set(_ context.Context, group string, fields map[string]json.RawMessage) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	target, _ := g.snap[group].(map[string]any)
	if target == nil {
		target = map[string]any{}
		g.snap[group] = target
	}
	for k, raw := range fields {
		var v any
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		target[k] = v
	}
	return nil
}

func (g *simGate) Close() error { return nil }

type simADB struct {
	mu  sync.Mutex
	net map[string]any
}

func newSimADB(ip string) *simADB {
	return &simADB{
		net: map[string]any{
			"method":  "manual",
			"ip":      ip,
			"prefix":  24,
			"gateway": "10.10.60.1",
			"dns":     []string{"8.8.8.8"},
			"mac":     "AA:BB:CC:DD:EE:01",
		},
	}
}

func (a *simADB) Snapshot(context.Context) (map[string]any, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return cloneMap(a.net), nil
}
func (a *simADB) SetNetwork(context.Context, map[string]any) error { return nil }
func (a *simADB) Restart(context.Context) error                    { return nil }
func (a *simADB) Close() error                                     { return nil }

type simSubscriber struct {
	mu   sync.Mutex
	stop chan struct{}
}

func (s *simSubscriber) StartWithRSSI(cb cm.ReportCallbackWithRSSI) error {
	s.mu.Lock()
	if s.stop != nil {
		s.mu.Unlock()
		return nil
	}
	ch := make(chan struct{})
	s.stop = ch
	s.mu.Unlock()

	for i := 0; i < 10; i++ {
		epc := fmt.Sprintf("E2801160600002010000%04X", i+1)
		ant := (i % 4) + 1
		rssi := float64(-42 - i*3)
		cb(epc, ant, rssi, []byte{0xE2, 0x80, byte(i + 1)})
	}
	go func() {
		ticker := time.NewTicker(400 * time.Millisecond)
		defer ticker.Stop()
		idx := 0
		for {
			select {
			case <-ch:
				return
			case <-ticker.C:
				i := idx % 10
				idx++
				epc := fmt.Sprintf("E2801160600002010000%04X", i+1)
				ant := (i % 4) + 1
				rssi := float64(-42 - i*3)
				cb(epc, ant, rssi, []byte{0xE2, 0x80, byte(i + 1)})
			}
		}
	}()
	return nil
}

func (s *simSubscriber) Stop() error {
	s.mu.Lock()
	ch := s.stop
	s.stop = nil
	s.mu.Unlock()
	if ch != nil {
		close(ch)
	}
	return nil
}

// NewSimulated crea un Service en memoria con configuración realista e inventario ficticio.
func NewSimulated(ip, backupDir string) *Service {
	s := NewWithBackupDir(newSimCM(), newSimGate(), newSimADB(ip), backupDir)
	s.inventoryPause = 20 * time.Millisecond
	s.verifyWait = 20 * time.Millisecond
	s.SetInventory(NewInventoryWithSubscriber(&simSubscriber{}))
	return s
}
