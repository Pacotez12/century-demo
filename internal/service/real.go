package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"time"

	"github.com/Pacotez12/century-demo/internal/adb"
	"github.com/Pacotez12/century-demo/internal/cm"
	"github.com/Pacotez12/century-demo/internal/gateapi"
)

var probePort, adbPort = "80", "5555"

// ErrUnreachable indica que nada responde en la IP indicada.
var ErrUnreachable = errors.New("no encontré una Century en esa IP")

// NewReal crea los clientes del lector. ADB es opcional: la conexión CM/HTTP
// sigue funcionando aunque el daemon ADB no responda.
func NewReal(ctx context.Context, ip string, port int) (*Service, error) {
	if port == 0 {
		port = 20058
	}
	// Antes de abrir CM/HTTP/ADB, confirmar que algo responde en la IP (HTTP 80, siempre activo en la
	// Century). No se sondea 20058: el equipo se traba con conexiones seguidas a ese puerto.
	probe, err := net.DialTimeout("tcp", net.JoinHostPort(ip, probePort), 2*time.Second)
	if err != nil {
		return nil, fmt.Errorf("%w (%s)", ErrUnreachable, ip)
	}
	_ = probe.Close()
	adbCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	// ADBClient queda nil de verdad si falla: un *realADB nil dentro de la interfaz no es nil y hace panic.
	var adbClient ADBClient
	if adbConn, _ := adb.Dial(adbCtx, net.JoinHostPort(ip, adbPort)); adbConn != nil {
		adbClient = &realADB{conn: adbConn}
	}
	cmAddress := net.JoinHostPort(ip, strconv.Itoa(port))
	// Una sola conexión CM: el equipo traba su servidor 20058 con varias conexiones.
	client := cm.NewClient(cmAddress, 0)
	s := New(&realCM{client: client}, &realGate{client: gateapi.NewClient(ip, 0)}, adbClient)
	s.SetInventory(NewInventoryWithSubscriber(client))
	return s, nil
}

type realCM struct{ client *cm.Client }

func (c *realCM) Snapshot(ctx context.Context) (map[string]any, error) { return c.snapshot(ctx) }
func (c *realCM) Set(ctx context.Context, group string, fields map[string]json.RawMessage) error {
	return setEach(fields, func(f map[string]json.RawMessage) error { return c.setOne(ctx, group, f) })
}

// setEach aplica los campos de a uno, en orden fijo, y junta los errores: setOne solo atiende un campo por llamada.
func setEach(fields map[string]json.RawMessage, one func(map[string]json.RawMessage) error) error {
	names := make([]string, 0, len(fields))
	for k := range fields {
		names = append(names, k)
	}
	sort.Strings(names)
	var errs []error
	for _, k := range names {
		if err := one(map[string]json.RawMessage{k: fields[k]}); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", k, err))
		}
	}
	return errors.Join(errs...)
}

func (c *realCM) setOne(_ context.Context, group string, fields map[string]json.RawMessage) error {
	if raw, ok := fields["antennas"]; ok && group == "antennas" {
		var v []cm.Antenna
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		return c.client.SetAntennas(v)
	}
	if raw, ok := fields["work_mode"]; ok && group == "operation" {
		var v cm.WorkMode
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		return c.client.SetWorkMode(v)
	}
	if raw, ok := fields["rssi_filter"]; ok && group == "rf" {
		var v cm.RSSIFilter
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		return c.client.SetRSSIFilter(v)
	}
	if raw, ok := fields["union_alarm_mode"]; ok && group == "operation" {
		var v cm.UnionAlarmMode
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		return c.client.SetUnionAlarmMode(v)
	}
	if raw, ok := fields["standalone"]; ok && group == "operation" {
		var v cm.StandaloneMode
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		return c.client.SetStandaloneMode(v)
	}
	if raw, ok := fields["match_list_type"]; ok && group == "operation" {
		var v cm.MatchListType
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		return c.client.SetMatchListType(v)
	}
	if raw, ok := fields["alarm_compare"]; ok && group == "operation" {
		var v cm.AlarmCompare
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		return c.client.SetAlarmCompare(v)
	}
	if raw, ok := fields["alarm_unit"]; ok && group == "operation" {
		var v cm.AlarmUnit
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		return c.client.SetAlarmUnit(v)
	}
	if raw, ok := fields["infrared_relay_mode"]; ok && group == "operation" {
		var v cm.InfraredRelayMode
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		return c.client.SetInfraredRelayMode(v)
	}
	if raw, ok := fields["beep"]; ok && group == "sound" {
		var v cm.BeepLight
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		return c.client.SetBeepLight(v)
	}
	if raw, ok := fields["volume"]; ok && group == "sound" {
		var v cm.BeepVolume
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		return c.client.SetBeepVolume(v)
	}
	if raw, ok := fields["name"]; ok && group == "device" {
		var v string
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		return c.client.SetDeviceName(v)
	}
	if raw, ok := fields["device_code"]; ok && group == "device" {
		var v string
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		return c.client.SetDeviceCode(v)
	}
	if raw, ok := fields["warehouse_code"]; ok && group == "device" {
		var v string
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		return c.client.SetWarehouseCode(v)
	}
	return fmt.Errorf("el grupo %q no tiene una operación SET implementada", group)
}
func (c *realCM) Close() error                                   { return c.client.Close() }
func (c *realCM) SyncClock(_ context.Context, t time.Time) error { return c.client.SetClock(t) }
func (c *realCM) ClearPeople(context.Context) error              { return c.client.ClearPeople() }
func (c *realCM) TestAlarm(ctx context.Context, d time.Duration) error {
	if e := c.client.ActivateHostAlarm(); e != nil {
		return e
	}
	select {
	case <-time.After(d):
	case <-ctx.Done():
		return ctx.Err()
	}
	return c.client.StopHostAlarm()
}
func (c *realCM) snapshot(_ context.Context) (map[string]any, error) {
	// The typed CM client serializes the actual firmware values; each read is
	// intentionally explicit so unsupported 0x5b is never requested.
	r := map[string]any{"antennas": nil, "rf": map[string]any{}, "operation": map[string]any{}, "sound": map[string]any{}, "device": map[string]any{}}
	var failures []error
	read := func(name string, f func() (any, error), group string) {
		v, e := f()
		if e != nil {
			r[group].(map[string]any)[name] = nil
			failures = append(failures, fmt.Errorf("%s: %w", name, e))
			return
		}
		r[group].(map[string]any)[name] = v
	}
	if v, e := c.client.GetAntennas(); e != nil {
		failures = append(failures, fmt.Errorf("antennas: %w", e))
	} else {
		r["antennas"] = v
	}
	read("rssi_filter", func() (any, error) { return c.client.GetRSSIFilter() }, "rf")
	read("work_mode", func() (any, error) { return c.client.GetWorkMode() }, "operation")
	read("union_alarm_mode", func() (any, error) { return c.client.GetUnionAlarmMode() }, "operation")
	read("standalone", func() (any, error) { return c.client.GetStandaloneMode() }, "operation")
	read("match_list_type", func() (any, error) { return c.client.GetMatchListType() }, "operation")
	read("alarm_compare", func() (any, error) { return c.client.GetAlarmCompare() }, "operation")
	read("alarm_unit", func() (any, error) { return c.client.GetAlarmUnit() }, "operation")
	read("infrared_inputs", func() (any, error) { return c.client.GetInfraredInputs() }, "operation")
	read("infrared_relay_mode", func() (any, error) { return c.client.GetInfraredRelayMode() }, "operation")
	read("people", func() (any, error) { return c.client.GetPeopleTraffic() }, "operation")
	read("beep", func() (any, error) { return c.client.GetBeepLight() }, "sound")
	read("volume", func() (any, error) { return c.client.GetBeepVolume() }, "sound")
	read("relay_alarm", func() (any, error) { return c.client.GetRelayAlarm() }, "sound")
	read("version", func() (any, error) { return c.client.GetVersion() }, "device")
	read("name", func() (any, error) { return c.client.GetDeviceName() }, "device")
	read("device_code", func() (any, error) { return c.client.GetDeviceCode() }, "device")
	read("warehouse_code", func() (any, error) { return c.client.GetWarehouseCode() }, "device")
	// Firmware V3.1.19 answers 0x52 with an unsupported frame. Keep the
	// field in the snapshot shape without opening another request.
	r["device"].(map[string]any)["address"] = nil
	if v, e := c.client.GetClock(time.Local); e != nil {
		failures = append(failures, fmt.Errorf("clock: %w", e))
	} else {
		r["device"].(map[string]any)["clock"] = map[string]any{"iso": v.Format(time.RFC3339), "difference_seconds": time.Since(v).Seconds()}
	}
	if len(failures) > 0 {
		return r, errors.Join(failures...)
	}
	return r, nil
}

type realGate struct{ client *gateapi.Client }

func (c *realGate) Snapshot(ctx context.Context) (map[string]any, error) {
	r := map[string]any{"rf": map[string]any{}, "operation": map[string]any{}, "sound": map[string]any{}, "lists": map[string]any{}, "integrations": map[string]any{}}
	var failures []error
	read := func(name string, f func() (any, error), group string) {
		v, e := f()
		if e != nil {
			r[group].(map[string]any)[name] = nil
			failures = append(failures, fmt.Errorf("%s: %w", name, e))
			return
		}
		r[group].(map[string]any)[name] = v
	}
	read("rfid", func() (any, error) { return c.client.GetRFIDConfig(ctx) }, "rf")
	read("people_traffic", func() (any, error) { return c.client.GetPeopleTraffic(ctx) }, "operation")
	read("heartbeat_interval", func() (any, error) { return c.client.GetHeartbeatInterval(ctx) }, "operation")
	read("whitelist_duration", func() (any, error) { return c.client.GetWhitelistDuration(ctx) }, "operation")
	read("check_whitelist_enable", func() (any, error) { return c.client.GetCheckWhitelistEnable(ctx) }, "operation")
	read("check_whitelist", func() (any, error) { return c.client.GetCheckWhitelist(ctx) }, "operation")
	read("security_default_alarm", func() (any, error) { return c.client.GetSecurityDefaultAlarm(ctx) }, "operation")
	read("epc_list_work_mode", func() (any, error) { return c.client.GetEPCListWorkMode(ctx) }, "lists")
	read("work_mode", func() (any, error) { return c.client.GetWorkMode(ctx) }, "integrations")
	read("report", func() (any, error) { return c.client.GetReportConfig(ctx) }, "integrations")
	read("security_epc_config", func() (any, error) { return c.client.GetSecurityEPCConfig(ctx) }, "integrations")
	read("backup_security_epc_config", func() (any, error) { return c.client.GetBackupSecurityEPCConfig(ctx) }, "integrations")
	read("cluster_config", func() (any, error) { return c.client.GetClusterConfig(ctx) }, "integrations")
	read("whitelist", func() (any, error) { return c.client.GetWhitelist(ctx) }, "lists")
	read("blacklist", func() (any, error) { return c.client.GetBlacklist(ctx) }, "lists")
	if len(failures) > 0 {
		return r, errors.Join(failures...)
	}
	return r, nil
}
func (c *realGate) Set(ctx context.Context, group string, fields map[string]json.RawMessage) error {
	return setEach(fields, func(f map[string]json.RawMessage) error { return c.setOne(ctx, group, f) })
}

func (c *realGate) setOne(ctx context.Context, group string, fields map[string]json.RawMessage) error {
	if raw, ok := fields["epc_list_work_mode"]; ok && group == "lists" {
		var v int
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		return c.client.SetEPCListWorkMode(ctx, v)
	}
	for name, set := range map[string]func(context.Context, gateapi.SecurityEPCConfig) error{
		"security_epc_config":        c.client.SetSecurityEPCConfig,
		"backup_security_epc_config": c.client.SetBackupSecurityEPCConfig,
	} {
		if raw, ok := fields[name]; ok && group == "integrations" {
			var v gateapi.SecurityEPCConfig
			if err := json.Unmarshal(raw, &v); err != nil {
				return err
			}
			return set(ctx, v)
		}
	}
	if raw, ok := fields["cluster_config"]; ok && group == "integrations" {
		var v gateapi.ClusterConfig
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		return c.client.SetClusterConfig(ctx, v)
	}
	if raw, ok := fields["rfid"]; ok && group == "rf" {
		var v gateapi.RFIDConfig
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		return c.client.SetRFIDConfig(ctx, v)
	}
	if raw, ok := fields["work_mode"]; ok && group == "integrations" {
		var v gateapi.WorkMode
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		return c.client.SetWorkMode(ctx, v)
	}
	if raw, ok := fields["report"]; ok && group == "integrations" {
		var v gateapi.ReportConfig
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		return c.client.SetReportConfig(ctx, v)
	}
	if raw, ok := fields["heartbeat_interval"]; ok && group == "operation" {
		var v int
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		return c.client.SetHeartbeatInterval(ctx, v)
	}
	if raw, ok := fields["whitelist_duration"]; ok && group == "operation" {
		var v int64
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		return c.client.SetWhitelistDuration(ctx, v)
	}
	if raw, ok := fields["check_whitelist_enable"]; ok && group == "operation" {
		var v bool
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		return c.client.SetCheckWhitelistEnable(ctx, v)
	}
	if raw, ok := fields["check_whitelist"]; ok && group == "operation" {
		var v gateapi.CheckWhitelist
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		return c.client.SetCheckWhitelist(ctx, v)
	}
	if raw, ok := fields["security_default_alarm"]; ok && group == "operation" {
		var v int
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		return c.client.SetSecurityDefaultAlarm(ctx, v)
	}
	return fmt.Errorf("el grupo %q no tiene una operación SET implementada", group)
}
func (c *realGate) Close() error { return nil }

type realADB struct{ conn *adb.Conn }

func (c *realADB) Snapshot(ctx context.Context) (map[string]any, error) {
	v, e := adb.GetNetwork(ctx, c.conn)
	if e != nil {
		return nil, e
	}
	return map[string]any{"method": v.Method, "ip": v.IP, "prefix": v.Prefix, "gateway": v.Gateway, "dns": v.DNS, "mac": v.MAC}, nil
}
func (c *realADB) SetNetwork(ctx context.Context, cfg map[string]any) error {
	b, e := json.Marshal(cfg)
	if e != nil {
		return e
	}
	var v adb.NetworkConfig
	if e = json.Unmarshal(b, &v); e != nil {
		return e
	}
	return adb.SetNetwork(ctx, c.conn, v)
}
func (c *realADB) Restart(ctx context.Context) error { return adb.Restart(ctx, c.conn) }
func (c *realADB) Close() error                      { return c.conn.Close() }
