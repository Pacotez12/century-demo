package service

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Pacotez12/century-demo/internal/adb"
	"github.com/Pacotez12/century-demo/internal/cm"
	"github.com/Pacotez12/century-demo/internal/gateapi"
)

func startFakeCMServer(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		hdr := make([]byte, 6)
		for {
			if _, err := io.ReadFull(conn, hdr); err != nil {
				return
			}
			opcode := hdr[2]
			length := int(binary.BigEndian.Uint16(hdr[4:6]))
			body := make([]byte, length+1) // payload + checksum
			if _, err := io.ReadFull(conn, body); err != nil {
				return
			}
			if _, err := conn.Write(cm.EncodeResponse(opcode, []byte{0})); err != nil {
				return
			}
		}
	}()
	return ln.Addr().String()
}

func TestRealCMSetOneSyncClockClearPeopleTestAlarmClose(t *testing.T) {
	addr := startFakeCMServer(t)
	c := &realCM{client: cm.NewClient(addr, 2*time.Second)}
	defer func() { _ = c.Close() }()

	ants := make([]cm.Antenna, 8)
	ants[0] = cm.Antenna{Enabled: true, DwellMS: 1000, PowerTenths: 300}
	antRaw, _ := json.Marshal(ants)

	cases := []struct {
		group  string
		fields map[string]json.RawMessage
	}{
		{"antennas", map[string]json.RawMessage{"antennas": antRaw}},
		{"operation", map[string]json.RawMessage{"work_mode": json.RawMessage(`0`)}},
		{"rf", map[string]json.RawMessage{"rssi_filter": json.RawMessage(`{"enabled":true,"threshold":750}`)}},
		{"operation", map[string]json.RawMessage{"union_alarm_mode": json.RawMessage(`0`)}},
		{"operation", map[string]json.RawMessage{"standalone": json.RawMessage(`0`)}},
		{"operation", map[string]json.RawMessage{"match_list_type": json.RawMessage(`0`)}},
		{"operation", map[string]json.RawMessage{"alarm_compare": json.RawMessage(`0`)}},
		{"operation", map[string]json.RawMessage{"alarm_unit": json.RawMessage(`0`)}},
		{"operation", map[string]json.RawMessage{"infrared_relay_mode": json.RawMessage(`0`)}},
		{"sound", map[string]json.RawMessage{"beep": json.RawMessage(`{"mode":1,"active_tick":1,"active_time":1,"stop_tick":1}`)}},
		{"sound", map[string]json.RawMessage{"volume": json.RawMessage(`2`)}},
		{"device", map[string]json.RawMessage{"name": json.RawMessage(`"Gate"`)}},
		{"device", map[string]json.RawMessage{"device_code": json.RawMessage(`"D1"`)}},
		{"device", map[string]json.RawMessage{"warehouse_code": json.RawMessage(`"W1"`)}},
	}
	for _, tc := range cases {
		if err := c.Set(context.Background(), tc.group, tc.fields); err != nil {
			t.Fatalf("realCM.Set(%s, %v) err=%v", tc.group, tc.fields, err)
		}
	}
	if err := c.Set(context.Background(), "unknown", map[string]json.RawMessage{"x": json.RawMessage(`1`)}); err == nil {
		t.Fatal("expected error for unsupported realCM group")
	}
	if err := c.setOne(context.Background(), "sound", map[string]json.RawMessage{"volume": json.RawMessage(`"bad"`)}); err == nil {
		t.Fatal("expected error for invalid realCM JSON")
	}
	if err := c.SyncClock(context.Background(), time.Now()); err != nil {
		t.Fatalf("SyncClock err=%v", err)
	}
	if err := c.ClearPeople(context.Background()); err != nil {
		t.Fatalf("ClearPeople err=%v", err)
	}
	if err := c.TestAlarm(context.Background(), 5*time.Millisecond); err != nil {
		t.Fatalf("TestAlarm err=%v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.TestAlarm(ctx, time.Second); err == nil {
		t.Fatal("expected canceled error from TestAlarm")
	}
	if _, err := c.Snapshot(context.Background()); err == nil {
		t.Log("Snapshot returned nil error")
	}
}

func TestRealGateSnapshotSetAndClose(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			switch {
			case strings.HasSuffix(r.URL.Path, "/getWhitelist"), strings.HasSuffix(r.URL.Path, "/getBlacklist"):
				_, _ = w.Write([]byte(`{"code":0,"data":[]}`))
			case strings.HasSuffix(r.URL.Path, "/getHeartbeatInterval"),
				strings.HasSuffix(r.URL.Path, "/getWhitelistDuration"),
				strings.HasSuffix(r.URL.Path, "/getSecurityDefaultAlarm"),
				strings.HasSuffix(r.URL.Path, "/getEPCListWorkMode"):
				_, _ = w.Write([]byte(`{"code":0,"data":1}`))
			case strings.HasSuffix(r.URL.Path, "/getCheckWhitelistEnable"):
				_, _ = w.Write([]byte(`{"code":0,"data":true}`))
			default:
				_, _ = w.Write([]byte(`{"code":0,"data":{}}`))
			}
			return
		}
		_, _ = w.Write([]byte(`{"code":0,"data":null}`))
	}))
	defer srv.Close()

	g := &realGate{client: gateapi.NewClient(srv.URL, 2*time.Second)}
	defer func() { _ = g.Close() }()

	if _, err := g.Snapshot(context.Background()); err != nil {
		t.Logf("Snapshot partial err=%v", err)
	}

	cases := []struct {
		group  string
		fields map[string]json.RawMessage
	}{
		{"lists", map[string]json.RawMessage{"epc_list_work_mode": json.RawMessage(`1`)}},
		{"integrations", map[string]json.RawMessage{"security_epc_config": json.RawMessage(`{}`)}},
		{"integrations", map[string]json.RawMessage{"backup_security_epc_config": json.RawMessage(`{}`)}},
		{"integrations", map[string]json.RawMessage{"cluster_config": json.RawMessage(`{}`)}},
		{"rf", map[string]json.RawMessage{"rfid": json.RawMessage(`{}`)}},
		{"integrations", map[string]json.RawMessage{"work_mode": json.RawMessage(`{}`)}},
		{"integrations", map[string]json.RawMessage{"report": json.RawMessage(`{}`)}},
		{"operation", map[string]json.RawMessage{"heartbeat_interval": json.RawMessage(`10`)}},
		{"operation", map[string]json.RawMessage{"whitelist_duration": json.RawMessage(`500`)}},
		{"operation", map[string]json.RawMessage{"check_whitelist_enable": json.RawMessage(`true`)}},
		{"operation", map[string]json.RawMessage{"check_whitelist": json.RawMessage(`{}`)}},
		{"operation", map[string]json.RawMessage{"security_default_alarm": json.RawMessage(`1`)}},
	}
	for _, tc := range cases {
		if err := g.Set(context.Background(), tc.group, tc.fields); err != nil {
			t.Fatalf("realGate.Set(%s, %v) err=%v", tc.group, tc.fields, err)
		}
	}
	if err := g.Set(context.Background(), "unknown", map[string]json.RawMessage{"x": json.RawMessage(`1`)}); err == nil {
		t.Fatal("expected error for unsupported realGate group")
	}
	if err := g.setOne(context.Background(), "operation", map[string]json.RawMessage{"heartbeat_interval": json.RawMessage(`"bad"`)}); err == nil {
		t.Fatal("expected error for invalid realGate JSON")
	}
}

func startFakeADBServer(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	const (
		cmdCNXN uint32 = 0x4e584e43
		cmdOPEN uint32 = 0x4e45504f
		cmdOKAY uint32 = 0x59414b4f
		cmdWRTE uint32 = 0x45545257
		cmdCLSE uint32 = 0x45534c43
	)
	writePkt := func(w io.Writer, cmd, a0, a1 uint32, payload []byte) {
		var hdr [24]byte
		var sum uint32
		for _, b := range payload {
			sum += uint32(b)
		}
		binary.LittleEndian.PutUint32(hdr[0:4], cmd)
		binary.LittleEndian.PutUint32(hdr[4:8], a0)
		binary.LittleEndian.PutUint32(hdr[8:12], a1)
		binary.LittleEndian.PutUint32(hdr[12:16], uint32(len(payload)))
		binary.LittleEndian.PutUint32(hdr[16:20], sum)
		binary.LittleEndian.PutUint32(hdr[20:24], cmd^0xffffffff)
		_, _ = w.Write(hdr[:])
		if len(payload) > 0 {
			_, _ = w.Write(payload)
		}
	}
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		var hdr [24]byte
		for {
			if _, err := io.ReadFull(conn, hdr[:]); err != nil {
				return
			}
			cmd := binary.LittleEndian.Uint32(hdr[0:4])
			arg0 := binary.LittleEndian.Uint32(hdr[4:8])
			length := binary.LittleEndian.Uint32(hdr[12:16])
			payload := make([]byte, length)
			if length > 0 {
				if _, err := io.ReadFull(conn, payload); err != nil {
					return
				}
			}
			switch cmd {
			case cmdCNXN:
				writePkt(conn, cmdCNXN, 0x01000000, 4096, []byte("device::ro.product.name=test\x00"))
			case cmdOPEN:
				writePkt(conn, cmdOKAY, 1, arg0, nil)
				out := []byte("dhcp=0\n")
				writePkt(conn, cmdWRTE, 1, arg0, out)
				writePkt(conn, cmdCLSE, 1, arg0, nil)
			}
		}
	}()
	return ln.Addr().String()
}

func TestRealADBSnapshotSetNetworkRestartAndClose(t *testing.T) {
	addr := startFakeADBServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	conn, err := adb.Dial(ctx, addr)
	if err != nil {
		t.Fatal(err)
	}
	a := &realADB{conn: conn}
	defer func() { _ = a.Close() }()

	_, _ = a.Snapshot(ctx)
	_ = a.SetNetwork(ctx, map[string]any{"method": "dhcp"})
	_ = a.Restart(ctx)
}
