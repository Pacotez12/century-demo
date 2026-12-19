package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Pacotez12/century-demo/internal/cm"
	"github.com/Pacotez12/century-demo/internal/gateapi"
)

func TestRealCMSnapshotDoesNotRequestUnsupportedOpcodesOrRedial(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	serverResult := make(chan struct {
		connections int
		opcodes     []byte
	}, 1)
	go func() {
		connections := 0
		var opcodes []byte
		for {
			conn, err := listener.Accept()
			if err != nil {
				serverResult <- struct {
					connections int
					opcodes     []byte
				}{connections, opcodes}
				return
			}
			connections++
			for {
				request := make([]byte, 7)
				if _, err := io.ReadFull(conn, request); err != nil {
					_ = conn.Close()
					break
				}
				opcodes = append(opcodes, request[2])
				if _, err := conn.Write(cm.EncodeResponse(0x10, nil)); err != nil {
					_ = conn.Close()
					break
				}
			}
		}
	}()

	client := cm.NewClient(listener.Addr().String(), time.Second)
	_, _ = (&realCM{client: client}).snapshot(context.Background())
	_ = client.Close()
	listener.Close()
	result := <-serverResult
	if result.connections != 1 {
		t.Fatalf("connections = %d, want 1", result.connections)
	}
	for _, opcode := range result.opcodes {
		if opcode == 0x52 || opcode == 0x5b {
			t.Fatalf("snapshot requested unsupported opcode 0x%02x; opcodes=% x", opcode, result.opcodes)
		}
	}
}

type fakeCM struct {
	config       map[string]any
	sets         []setCall
	events       *[]string
	rejectVolume bool
	setCalls     int
	failSetAt    int
	testAlarmErr error
}

type fakeSubscriber struct {
	events *[]string
	starts int
	failOn int
}

func (f *fakeSubscriber) StartWithRSSI(cm.ReportCallbackWithRSSI) error {
	f.starts++
	if f.events != nil {
		*f.events = append(*f.events, "start")
	}
	if f.failOn > 0 && f.starts >= f.failOn {
		return errors.New("start falló")
	}
	return nil
}
func (f *fakeSubscriber) Stop() error {
	if f.events != nil {
		*f.events = append(*f.events, "stop")
	}
	return nil
}

type fakeGate struct {
	config map[string]any
	sets   []setCall
	err    error
}

type sequenceGate struct {
	sets      []setCall
	responses []map[string]any
	reads     int
}

func (f *sequenceGate) Snapshot(context.Context) (map[string]any, error) {
	index := f.reads
	if index >= len(f.responses) {
		index = len(f.responses) - 1
	}
	f.reads++
	return cloneMap(f.responses[index]), nil
}
func (f *sequenceGate) Set(_ context.Context, group string, fields map[string]json.RawMessage) error {
	f.sets = append(f.sets, setCall{group, fields})
	return nil
}
func (f *sequenceGate) Close() error { return nil }

type fakeADB struct {
	network map[string]any
	set     map[string]any
	err     error
}

type setCall struct {
	group  string
	fields map[string]json.RawMessage
}

func testAntennas() []cm.Antenna {
	result := make([]cm.Antenna, 8)
	for i := range result {
		result[i] = cm.Antenna{Enabled: true, DwellMS: 1000, PowerTenths: 300}
	}
	return result
}

func (f *fakeCM) Snapshot(context.Context) (map[string]any, error) {
	if f.events != nil {
		*f.events = append(*f.events, "snapshot")
	}
	return cloneMap(f.config), nil
}
func (f *fakeCM) Set(_ context.Context, group string, fields map[string]json.RawMessage) error {
	if f.events != nil {
		*f.events = append(*f.events, "set")
	}
	f.sets = append(f.sets, setCall{group, fields})
	f.setCalls++
	if f.failSetAt == f.setCalls {
		return errors.New("set falló")
	}
	if f.rejectVolume && group == "sound" {
		return nil
	}
	if group == "antennas" {
		var value any
		_ = json.Unmarshal(fields["antennas"], &value)
		f.config[group] = value
		return nil
	}
	current, _ := f.config[group].(map[string]any)
	for key, raw := range fields {
		var value any
		_ = json.Unmarshal(raw, &value)
		current[key] = value
	}
	return nil
}
func (f *fakeCM) SyncClock(context.Context, time.Time) error { return nil }
func (f *fakeCM) ClearPeople(context.Context) error          { return nil }
func (f *fakeCM) TestAlarm(context.Context, time.Duration) error {
	if f.events != nil {
		*f.events = append(*f.events, "alarm")
	}
	return f.testAlarmErr
}
func (f *fakeCM) Close() error { return nil }

func (f *fakeGate) Snapshot(context.Context) (map[string]any, error) {
	return cloneMap(f.config), f.err
}
func (f *fakeGate) Set(_ context.Context, group string, fields map[string]json.RawMessage) error {
	f.sets = append(f.sets, setCall{group, fields})
	return nil
}
func (f *fakeGate) Close() error { return nil }

func (f *fakeADB) Snapshot(context.Context) (map[string]any, error) {
	return cloneMap(f.network), f.err
}
func (f *fakeADB) SetNetwork(context.Context, map[string]any) error { return nil }
func (f *fakeADB) Restart(context.Context) error                    { return nil }
func (f *fakeADB) Close() error                                     { return nil }

func TestConnectSavesCompleteBackupAndToleratesADBFailure(t *testing.T) {
	backupDir := t.TempDir()
	cm := &fakeCM{config: map[string]any{"antennas": map[string]any{"count": 8}}}
	gate := &fakeGate{config: map[string]any{"rf": map[string]any{"freq_band": 1}}}
	adb := &fakeADB{err: os.ErrNotExist}
	svc := NewWithBackupDir(cm, gate, adb, backupDir)

	result, err := svc.Connect(context.Background(), "10.0.0.8")
	if err != nil {
		t.Fatal(err)
	}
	if result.BackupFile == "" {
		t.Fatal("backupFile vacío")
	}
	if result.Config["network"] != nil {
		t.Fatalf("network = %#v, want null on ADB failure", result.Config["network"])
	}
	if len(result.Warnings) == 0 {
		t.Fatal("falta aviso de ADB")
	}
	data, err := os.ReadFile(result.BackupFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"rf"`) {
		t.Fatalf("backup sin configuración: %s", data)
	}
	if !strings.HasPrefix(result.BackupFile, backupDir) {
		t.Fatal(result.BackupFile)
	}
	if !strings.Contains(filepath.Base(result.BackupFile), "10.0.0.8-") {
		t.Fatalf("fallback de MAC incorrecto: %s", result.BackupFile)
	}
}

func TestServiceExposesInventoryBuffer(t *testing.T) {
	svc := NewWithBackupDir(&fakeCM{}, &fakeGate{}, &fakeADB{}, t.TempDir())
	buffer := NewInventory(nil)
	svc.SetInventory(buffer)
	buffer.Record("3000AA", 1, []byte{1})

	items, err := svc.InventoryList()
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].EPC != "3000AA" {
		t.Fatalf("InventoryList() = %#v", items)
	}
	if err := svc.ClearInventory(); err != nil {
		t.Fatal(err)
	}
	items, err = svc.InventoryList()
	if err != nil || len(items) != 0 {
		t.Fatalf("InventoryList() after clear = %#v, %v", items, err)
	}
}

func TestCMOperationPausesAndResumesInventoryInOrder(t *testing.T) {
	events := []string{}
	cmClient := &fakeCM{config: map[string]any{"antennas": testAntennas()}, events: &events}
	svc := NewWithBackupDir(cmClient, &fakeGate{config: map[string]any{}}, &fakeADB{}, t.TempDir())
	if _, err := svc.Connect(context.Background(), "10.0.0.8"); err != nil {
		t.Fatal(err)
	}
	subscriber := &fakeSubscriber{events: &events}
	svc.SetInventory(NewInventoryWithSubscriber(subscriber))
	if err := svc.StartInventory(); err != nil {
		t.Fatal(err)
	}
	events = nil
	svc.inventoryPause = 0
	if _, err := svc.Update(context.Background(), "antennas", json.RawMessage(`[{"port":1,"power_tenths":330}]`)); err != nil {
		t.Fatal(err)
	}
	want := []string{"stop", "set", "snapshot", "start"}
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("events = %v, want %v", events, want)
	}
	if !svc.inventory.Running() || svc.inventory.Paused() {
		t.Fatalf("inventory should be running and not paused: running=%v paused=%v", svc.inventory.Running(), svc.inventory.Paused())
	}
}

func TestCMOperationLeavesInventoryStoppedWhenResubscribeFails(t *testing.T) {
	events := []string{}
	cmClient := &fakeCM{config: map[string]any{"antennas": testAntennas()}, events: &events}
	svc := NewWithBackupDir(cmClient, &fakeGate{config: map[string]any{}}, &fakeADB{}, t.TempDir())
	if _, err := svc.Connect(context.Background(), "10.0.0.8"); err != nil {
		t.Fatal(err)
	}
	subscriber := &fakeSubscriber{events: &events, failOn: 2}
	svc.SetInventory(NewInventoryWithSubscriber(subscriber))
	if err := svc.StartInventory(); err != nil {
		t.Fatal(err)
	}
	events = nil
	svc.inventoryPause = 0
	if _, err := svc.Update(context.Background(), "antennas", json.RawMessage(`[{"port":1,"power_tenths":330}]`)); err == nil || !strings.Contains(err.Error(), "inventario") {
		t.Fatalf("err = %v", err)
	}
	if svc.inventory.Running() || svc.inventory.Paused() {
		t.Fatalf("inventory state = running %v paused %v", svc.inventory.Running(), svc.inventory.Paused())
	}
}

func TestBackupUsesMACWhenADBProvidesIt(t *testing.T) {
	dir := t.TempDir()
	svc := NewWithBackupDir(&fakeCM{config: map[string]any{}}, &fakeGate{config: map[string]any{}}, &fakeADB{network: map[string]any{"mac": "46:3D:63:1E:29:52"}}, dir)
	result, err := svc.Connect(context.Background(), "10.0.0.8")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(filepath.Base(result.BackupFile), "463D631E2952-") {
		t.Fatalf("backup = %s", result.BackupFile)
	}
}

func TestConnectKeepsPartialConfigWhenAGetFails(t *testing.T) {
	svc := NewWithBackupDir(&fakeCM{config: map[string]any{"antennas": map[string]any{"enabled": true}}}, &fakeGate{config: map[string]any{}, err: os.ErrNotExist}, &fakeADB{err: os.ErrNotExist}, t.TempDir())
	result, err := svc.Connect(context.Background(), "10.0.0.8")
	if err != nil {
		t.Fatal(err)
	}
	if result.Config["antennas"] == nil || len(result.Warnings) < 2 {
		t.Fatalf("config=%#v warnings=%#v", result.Config, result.Warnings)
	}
}

func TestUpdateMergesOnlyFieldsSentAndReturnsFieldResults(t *testing.T) {
	cmClient := &fakeCM{config: map[string]any{"antennas": testAntennas()}}
	svc := NewWithBackupDir(cmClient, &fakeGate{config: map[string]any{}}, &fakeADB{}, t.TempDir())
	if _, err := svc.Connect(context.Background(), "10.0.0.8"); err != nil {
		t.Fatal(err)
	}
	result, err := svc.Update(context.Background(), "antennas", json.RawMessage(`[{"port":1,"power_tenths":330}]`))
	if err != nil {
		t.Fatal(err)
	}
	if len(cmClient.sets) != 1 {
		t.Fatalf("sets = %d", len(cmClient.sets))
	}
	var sent []cm.Antenna
	if err := json.Unmarshal(cmClient.sets[0].fields["antennas"], &sent); err != nil || len(sent) != 8 || sent[1].DwellMS != 1000 {
		t.Fatal("el merge no conservó los valores leídos")
	}
	if len(result.Results) != 1 || !result.Results[0].OK {
		t.Fatalf("results = %#v", result.Results)
	}
}

func TestNetworkValidationRejectsInvalidGateway(t *testing.T) {
	svc := NewWithBackupDir(&fakeCM{}, &fakeGate{}, &fakeADB{}, t.TempDir())
	err := svc.SetNetwork(context.Background(), map[string]any{"method": "manual", "ip": "10.0.0.8", "prefix": 24, "gateway": "10.0.1.1", "dns": []any{"8.8.8.8"}})
	if err == nil || !strings.Contains(err.Error(), "gateway") {
		t.Fatalf("err = %v", err)
	}
}

func TestImportDiffDoesNotApplyWithoutFlag(t *testing.T) {
	cm := &fakeCM{config: map[string]any{"antennas": map[string]any{"power": 30}}}
	svc := NewWithBackupDir(cm, &fakeGate{config: map[string]any{}}, &fakeADB{}, t.TempDir())
	if _, err := svc.Connect(context.Background(), "10.0.0.8"); err != nil {
		t.Fatal(err)
	}
	result, err := svc.Import(context.Background(), json.RawMessage(`{"antennas":{"power":33}}`), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Diff) != 1 || len(cm.sets) != 0 {
		t.Fatalf("diff=%#v sets=%d", result.Diff, len(cm.sets))
	}
}

func TestUpdateAntennasMergesIndexedPatchAndAlwaysWritesEight(t *testing.T) {
	cmClient := &fakeCM{config: map[string]any{"antennas": []cm.Antenna{
		{Enabled: true, DwellMS: 1000, PowerTenths: 330},
		{Enabled: true, DwellMS: 1000, PowerTenths: 330},
		{Enabled: true, DwellMS: 1000, PowerTenths: 330},
		{Enabled: true, DwellMS: 1000, PowerTenths: 330},
		{Enabled: true, DwellMS: 1000, PowerTenths: 330},
		{Enabled: true, DwellMS: 1000, PowerTenths: 330},
		{Enabled: true, DwellMS: 1000, PowerTenths: 330},
		{Enabled: true, DwellMS: 1000, PowerTenths: 330},
	}}}
	svc := NewWithBackupDir(cmClient, &fakeGate{}, &fakeADB{}, t.TempDir())
	if _, err := svc.Connect(context.Background(), "10.0.0.8"); err != nil {
		t.Fatal(err)
	}
	result, err := svc.Update(context.Background(), "antennas", json.RawMessage(`[{"port":1,"power_tenths":300}]`))
	if err != nil {
		t.Fatal(err)
	}
	var sent []cm.Antenna
	if err := json.Unmarshal(cmClient.sets[0].fields["antennas"], &sent); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 8 || sent[0].PowerTenths != 300 || sent[1].PowerTenths != 330 {
		t.Fatalf("sent = %#v", sent)
	}
	if len(result.Results) != 1 || !result.Results[0].OK {
		t.Fatalf("results = %#v", result.Results)
	}
}

func TestUpdateDeepMergesNestedHTTPObject(t *testing.T) {
	gate := &fakeGate{config: map[string]any{"rf": map[string]any{"rfid": gateapi.RFIDConfig{
		SessionValue: 0, TargetState: 1, TargetValue: 7, FreqBand: 6,
	}}}}
	svc := NewWithBackupDir(&fakeCM{}, gate, &fakeADB{}, t.TempDir())
	svc.verifyWait = 0
	if _, err := svc.Connect(context.Background(), "10.0.0.8"); err != nil {
		t.Fatal(err)
	}
	_, err := svc.Update(context.Background(), "rf", json.RawMessage(`{"rfid":{"session_value":1}}`))
	if err != nil {
		t.Fatal(err)
	}
	var sent map[string]any
	if err := json.Unmarshal(gate.sets[0].fields["rfid"], &sent); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 5 || sent["target_state"] != float64(1) || sent["target_value"] != float64(7) {
		t.Fatalf("sent = %#v", sent)
	}
}

func TestUpdateRetriesHTTPVerificationAndComparesRequestedFields(t *testing.T) {
	gate := &sequenceGate{responses: []map[string]any{
		{"rf": map[string]any{"rfid": map[string]any{"session_value": 0, "target_state": 1}}},
		{"rf": map[string]any{"rfid": map[string]any{"session_value": 167, "target_state": 46}}},
		{"rf": map[string]any{"rfid": map[string]any{"session_value": 1, "target_state": 1}}},
	}}
	svc := NewWithBackupDir(&fakeCM{}, gate, &fakeADB{}, t.TempDir())
	svc.verifyWait = 0
	if _, err := svc.Connect(context.Background(), "10.0.0.8"); err != nil {
		t.Fatal(err)
	}
	result, err := svc.Update(context.Background(), "rf", json.RawMessage(`{"rfid":{"session_value":1}}`))
	if err != nil {
		t.Fatal(err)
	}
	if gate.reads != 3 || len(result.Results) != 1 || !result.Results[0].OK {
		t.Fatalf("reads=%d results=%#v", gate.reads, result.Results)
	}
}

func TestUpdateReportsVolumeRejectedByDevice(t *testing.T) {
	cmClient := &fakeCM{config: map[string]any{"sound": map[string]any{"volume": cm.BeepVolume(2)}}, rejectVolume: true}
	svc := NewWithBackupDir(cmClient, &fakeGate{}, &fakeADB{}, t.TempDir())
	if _, err := svc.Connect(context.Background(), "10.0.0.8"); err != nil {
		t.Fatal(err)
	}
	result, err := svc.Update(context.Background(), "sound", json.RawMessage(`{"volume":3}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Results) != 1 || result.Results[0].OK || result.Results[0].Message != "El equipo no aceptó este valor." {
		t.Fatalf("results = %#v", result.Results)
	}
}

func TestUpdateAntennasRejectsUnsafePreconditionsWithoutWriting(t *testing.T) {
	for name, tc := range map[string]struct {
		current []cm.Antenna
		request string
	}{
		"short GET": {current: testAntennas()[:7], request: `[{"port":1,"enabled":true}]`},
		"all off":   {current: testAntennas(), request: `[{"port":1,"enabled":false},{"port":2,"enabled":false},{"port":3,"enabled":false},{"port":4,"enabled":false},{"port":5,"enabled":false},{"port":6,"enabled":false},{"port":7,"enabled":false},{"port":8,"enabled":false}]`},
	} {
		t.Run(name, func(t *testing.T) {
			client := &fakeCM{config: map[string]any{"antennas": tc.current}}
			svc := NewWithBackupDir(client, &fakeGate{}, &fakeADB{}, t.TempDir())
			if _, err := svc.Connect(context.Background(), "10.0.0.8"); err != nil {
				t.Fatal(err)
			}
			_, err := svc.Update(context.Background(), "antennas", json.RawMessage(tc.request))
			if err == nil || len(client.sets) != 0 {
				t.Fatalf("err=%v sets=%d", err, len(client.sets))
			}
		})
	}
}

func TestMergeAntennaPatchAcceptsUIWrapper(t *testing.T) {
	current := make([]map[string]any, 8)
	for i := range current {
		current[i] = map[string]any{"enabled": i == 0, "dwell_ms": 1000, "power_tenths": 250}
	}
	full, err := mergeAntennaPatch(current, json.RawMessage(`{"antennas":[{"port":1,"power_tenths":300}]}`))
	if err != nil {
		t.Fatal(err)
	}
	var got []map[string]any
	if err := json.Unmarshal(full, &got); err != nil || len(got) != 8 || got[0]["power_tenths"].(float64) != 300 || got[1]["power_tenths"].(float64) != 250 {
		t.Fatalf("merge = %s, err %v", full, err)
	}
}

func TestTestAlarmRejectsBeepOffUnlessForced(t *testing.T) {
	events := []string{}
	cmClient := &fakeCM{events: &events, config: map[string]any{"sound": map[string]any{"beep": cm.BeepLight{Mode: 2, ActiveTick: 7, ActiveTime: 8, StopTick: 9}}}}
	svc := NewWithBackupDir(cmClient, &fakeGate{}, &fakeADB{}, t.TempDir())
	var beepOff *BeepOffError
	if _, err := svc.TestAlarm(context.Background(), false); !errors.As(err, &beepOff) {
		t.Fatalf("err = %v, want beep_off", err)
	}
	if !reflect.DeepEqual(events, []string{"snapshot"}) {
		t.Fatalf("events = %v", events)
	}
}

func TestForcedTestAlarmRestoresBeepAndPreservesSettings(t *testing.T) {
	events := []string{}
	cmClient := &fakeCM{events: &events, config: map[string]any{"sound": map[string]any{"beep": cm.BeepLight{Mode: 2, ActiveTick: 7, ActiveTime: 8, StopTick: 9}}}}
	svc := NewWithBackupDir(cmClient, &fakeGate{}, &fakeADB{}, t.TempDir())
	result, err := svc.TestAlarm(context.Background(), true)
	if err != nil || !result.Restored {
		t.Fatalf("result=%#v err=%v", result, err)
	}
	if !reflect.DeepEqual(events, []string{"snapshot", "set", "alarm", "set", "snapshot"}) {
		t.Fatalf("events = %v", events)
	}
	beep := cmClient.config["sound"].(map[string]any)["beep"].(map[string]any)
	if beep["mode"] != float64(2) || beep["active_tick"] != float64(7) || beep["active_time"] != float64(8) || beep["stop_tick"] != float64(9) {
		t.Fatalf("restored beep = %#v", beep)
	}
}

func TestForcedTestAlarmRestoresAfterAlarmError(t *testing.T) {
	events := []string{}
	cmClient := &fakeCM{events: &events, testAlarmErr: errors.New("alarma falló"), config: map[string]any{"sound": map[string]any{"beep": cm.BeepLight{Mode: 2}}}}
	svc := NewWithBackupDir(cmClient, &fakeGate{}, &fakeADB{}, t.TempDir())
	if _, err := svc.TestAlarm(context.Background(), true); err == nil || !strings.Contains(err.Error(), "alarma falló") {
		t.Fatalf("err = %v", err)
	}
	if !reflect.DeepEqual(events, []string{"snapshot", "set", "alarm", "set", "snapshot"}) {
		t.Fatalf("events = %v", events)
	}
}

func TestForcedTestAlarmReportsRestoreFailureClearly(t *testing.T) {
	cmClient := &fakeCM{failSetAt: 2, config: map[string]any{"sound": map[string]any{"beep": cm.BeepLight{Mode: 2}}}}
	svc := NewWithBackupDir(cmClient, &fakeGate{}, &fakeADB{}, t.TempDir())
	if _, err := svc.TestAlarm(context.Background(), true); err == nil || !strings.Contains(err.Error(), "No pude volver a apagar Beep y luz. Apagalo en Sonido y alarma.") {
		t.Fatalf("err = %v", err)
	}
}

type errSnapshotCM struct{ fakeCM }

func (f *errSnapshotCM) Snapshot(context.Context) (map[string]any, error) {
	return nil, errors.New("connection refused")
}

func TestConnectRejectsDeviceWhenNeitherCMNorHTTPAnswer(t *testing.T) {
	s := NewWithBackupDir(&errSnapshotCM{}, &fakeGate{err: errors.New("404")}, nil, t.TempDir())
	if _, err := s.Connect(context.Background(), "192.168.0.1"); !errors.Is(err, ErrNotCentury) {
		t.Fatalf("err = %v", err)
	}
}

func TestImportAppliesOnlyChangedWritableFields(t *testing.T) {
	cmFake := &fakeCM{config: map[string]any{"sound": map[string]any{"volume": 2.0}, "device": map[string]any{"version": "V3", "name": "A"}}}
	gate := &fakeGate{config: map[string]any{"lists": map[string]any{"whitelist": []any{}}}}
	s := NewWithBackupDir(cmFake, gate, nil, t.TempDir())
	if _, err := s.Connect(context.Background(), "10.0.0.8"); err != nil {
		t.Fatal(err)
	}
	file := []byte(`{"sound":{"volume":3},"device":{"version":"V9","name":"A"},"network":{"ip":"1.2.3.4"},"lists":{"whitelist":[{"ant":1,"epc":"AA"}]}}`)
	if _, err := s.Import(context.Background(), file, true); err != nil {
		t.Fatal(err)
	}
	if len(cmFake.sets) != 1 || cmFake.sets[0].group != "sound" {
		t.Fatalf("sets = %#v", cmFake.sets)
	}
	if len(gate.sets) != 0 {
		t.Fatalf("gate sets = %#v", gate.sets)
	}
}
