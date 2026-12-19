package gateapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func loadFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return b
}

func TestNewClient_BaseURLAndTimeout(t *testing.T) {
	c1 := NewClient("10.3.0.8", 2*time.Second)
	if c1.baseURL != "http://10.3.0.8" {
		t.Fatalf("expected http://10.3.0.8, got %q", c1.baseURL)
	}
	if c1.httpClient.Timeout != 2*time.Second {
		t.Fatalf("expected 2s timeout, got %v", c1.httpClient.Timeout)
	}

	c2 := NewClient("http://127.0.0.1:8080/", 0)
	if c2.baseURL != "http://127.0.0.1:8080" {
		t.Fatalf("expected http://127.0.0.1:8080, got %q", c2.baseURL)
	}
	if c2.httpClient.Timeout <= 0 {
		t.Fatalf("expected positive default timeout, got %v", c2.httpClient.Timeout)
	}
}

func TestClient_Timeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(100 * time.Millisecond)
		_, _ = w.Write([]byte(`{"code":0,"data":{"heartbeat_interval":10}}`))
	}))
	defer srv.Close()

	c := NewClient(srv.URL, 20*time.Millisecond)
	_, err := c.GetHeartbeatInterval(context.Background())
	if err == nil {
		t.Fatal("expected timeout error, got nil")
	}
}

func TestClient_GetAllRoutesWithRealFixtures(t *testing.T) {
	fixtures := map[string]string{
		"/eralink/api/gate/rfid_config":                "http-rfid_config.json",
		"/eralink/api/gate/work_mode":                  "http-work_mode.json",
		"/eralink/api/gate/report_config":              "http-report_config.json",
		"/eralink/api/gate/whitelist":                  "http-whitelist.json",
		"/eralink/api/gate/blacklist":                  "http-blacklist.json",
		"/eralink/api/gate/epc_list/work_mode":         "http-epc_list_work_mode.json",
		"/eralink/api/gate/people_traffic":             "http-people_traffic.json",
		"/eralink/api/gate/heartbeat_interval":         "http-gate_heartbeat_interval.json",
		"/eralink/api/gate/whitelist_duration":         "http-gate_whitelist_duration.json",
		"/eralink/api/gate/security_default_alarm":     "http-gate_security_default_alarm.json",
		"/eralink/api/gate/check_whitelist_enable":     "http-gate_check_whitelist_enable.json",
		"/eralink/api/gate/check_whitelist":            "http-gate_check_whitelist.json",
		"/eralink/api/gate/security_epc_config":        "http-gate_security_epc_config.json",
		"/eralink/api/gate/backup_security_epc_config": "http-gate_backup_security_epc_config.json",
		"/eralink/api/gate/cluster_config":             "http-gate_cluster_config.json",
		"/eralink/api/gate/factory_config":             "http-gate_factory_config.json",
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("expected GET for %s, got %s", r.URL.Path, r.Method)
		}
		name, ok := fixtures[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(loadFixture(t, name))
	}))
	defer srv.Close()

	c := NewClient(srv.URL, time.Second)
	ctx := context.Background()

	rfid, err := c.GetRFIDConfig(ctx)
	if err != nil {
		t.Fatalf("GetRFIDConfig: %v", err)
	}
	wantRFID := RFIDConfig{FreqBand: 1, InventoryMode: 0, SessionValue: 0, TargetState: 1, TargetValue: 0}
	if rfid != wantRFID {
		t.Fatalf("GetRFIDConfig = %+v, want %+v", rfid, wantRFID)
	}

	wm, err := c.GetWorkMode(ctx)
	if err != nil {
		t.Fatalf("GetWorkMode: %v", err)
	}
	wantWM := WorkMode{ConnectionTimeout: 3000, MasterIP: "10.3.0.8", ReadTimeout: 3000, Role: 1}
	if wm != wantWM {
		t.Fatalf("GetWorkMode = %+v, want %+v", wm, wantWM)
	}

	rep, err := c.GetReportConfig(ctx)
	if err != nil {
		t.Fatalf("GetReportConfig: %v", err)
	}
	wantRep := ReportConfig{
		AuthToken:         "ccode=;api=report",
		ConnectionTimeout: 300,
		Enable:            1,
		Interval:          1,
		ReadTimeout:       5000,
		ServerIP:          "10.3.0.88",
		ServerPort:        8080,
	}
	if rep != wantRep {
		t.Fatalf("GetReportConfig = %+v, want %+v", rep, wantRep)
	}

	wl, err := c.GetWhitelist(ctx)
	if err != nil {
		t.Fatalf("GetWhitelist: %v", err)
	}
	if len(wl) != 50 {
		t.Fatalf("GetWhitelist len = %d, want 50", len(wl))
	}
	if wl[0] != (WhitelistEntry{Ant: 1, EPC: "E28011700000000000000001"}) {
		t.Fatalf("GetWhitelist[0] = %+v", wl[0])
	}

	bl, err := c.GetBlacklist(ctx)
	if err != nil {
		t.Fatalf("GetBlacklist: %v", err)
	}
	if len(bl) != 0 {
		t.Fatalf("GetBlacklist len = %d, want 0", len(bl))
	}

	epcMode, err := c.GetEPCListWorkMode(ctx)
	if err != nil {
		t.Fatalf("GetEPCListWorkMode: %v", err)
	}
	if epcMode != 1 {
		t.Fatalf("GetEPCListWorkMode = %d, want 1", epcMode)
	}

	pt, err := c.GetPeopleTraffic(ctx)
	if err != nil {
		t.Fatalf("GetPeopleTraffic: %v", err)
	}
	if pt != (PeopleTraffic{PeopleIn: 0, PeopleOut: 0}) {
		t.Fatalf("GetPeopleTraffic = %+v", pt)
	}

	hb, err := c.GetHeartbeatInterval(ctx)
	if err != nil {
		t.Fatalf("GetHeartbeatInterval: %v", err)
	}
	if hb != 10 {
		t.Fatalf("GetHeartbeatInterval = %d, want 10", hb)
	}

	dur, err := c.GetWhitelistDuration(ctx)
	if err != nil {
		t.Fatalf("GetWhitelistDuration: %v", err)
	}
	if dur != 84600000 {
		t.Fatalf("GetWhitelistDuration = %d, want 84600000", dur)
	}

	alarm, err := c.GetSecurityDefaultAlarm(ctx)
	if err != nil {
		t.Fatalf("GetSecurityDefaultAlarm: %v", err)
	}
	if alarm != 0 {
		t.Fatalf("GetSecurityDefaultAlarm = %d, want 0", alarm)
	}

	cwe, err := c.GetCheckWhitelistEnable(ctx)
	if err != nil {
		t.Fatalf("GetCheckWhitelistEnable: %v", err)
	}
	if !cwe {
		t.Fatalf("GetCheckWhitelistEnable = %v, want true", cwe)
	}

	cw, err := c.GetCheckWhitelist(ctx)
	if err != nil {
		t.Fatalf("GetCheckWhitelist: %v", err)
	}
	if cw != (CheckWhitelist{Count: 3, Time: 10, Power: 0}) {
		t.Fatalf("GetCheckWhitelist = %+v", cw)
	}

	sec, err := c.GetSecurityEPCConfig(ctx)
	if err != nil {
		t.Fatalf("GetSecurityEPCConfig: %v", err)
	}
	wantSec := SecurityEPCConfig{ConnectionTimeout: 300, Enable: 0, ReadTimeout: 500, ServerIP: "127.0.0.1", ServerPort: 6768}
	if sec != wantSec {
		t.Fatalf("GetSecurityEPCConfig = %+v, want %+v", sec, wantSec)
	}

	bsec, err := c.GetBackupSecurityEPCConfig(ctx)
	if err != nil {
		t.Fatalf("GetBackupSecurityEPCConfig: %v", err)
	}
	if bsec != wantSec {
		t.Fatalf("GetBackupSecurityEPCConfig = %+v, want %+v", bsec, wantSec)
	}

	cl, err := c.GetClusterConfig(ctx)
	if err != nil {
		t.Fatalf("GetClusterConfig: %v", err)
	}
	if cl != (ClusterConfig{Enable: 1, ListenPort: 10000, Role: 1, GateNumber: 0}) {
		t.Fatalf("GetClusterConfig = %+v", cl)
	}

	fc, err := c.GetFactoryConfig(ctx)
	if err != nil {
		t.Fatalf("GetFactoryConfig: %v", err)
	}
	if fc != (FactoryConfig{BeepOffTick: 17, BeepOnTick: 17}) {
		t.Fatalf("GetFactoryConfig = %+v", fc)
	}
}

func TestClient_SetRoutesVerifyMethodPathAndBody(t *testing.T) {
	type recorded struct {
		method string
		path   string
		body   map[string]any
	}
	var got []recorded

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("unmarshal body %q: %v", string(raw), err)
		}
		got = append(got, recorded{method: r.Method, path: r.URL.Path, body: m})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0}`))
	}))
	defer srv.Close()

	c := NewClient(srv.URL, time.Second)
	ctx := context.Background()

	mustNoErr := func(name string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}

	mustNoErr("SetRFIDConfig", c.SetRFIDConfig(ctx, RFIDConfig{InventoryMode: 1, SessionValue: 2, TargetState: 1, TargetValue: 0, FreqBand: 6}))
	mustNoErr("SetWorkMode", c.SetWorkMode(ctx, WorkMode{Role: 1, MasterIP: "10.3.0.8", ConnectionTimeout: 3000, ReadTimeout: 3000}))
	mustNoErr("SetReportConfig", c.SetReportConfig(ctx, ReportConfig{Enable: 1, ServerIP: "10.3.0.88", ServerPort: 8080, AuthToken: "tok", Interval: 5, ConnectionTimeout: 300, ReadTimeout: 5000}))
	mustNoErr("SetEPCListWorkMode", c.SetEPCListWorkMode(ctx, 2))
	mustNoErr("SetPeopleTraffic", c.SetPeopleTraffic(ctx, PeopleTraffic{PeopleIn: 10, PeopleOut: 4}))
	mustNoErr("SetHeartbeatInterval", c.SetHeartbeatInterval(ctx, 15))
	mustNoErr("SetWhitelistDuration", c.SetWhitelistDuration(ctx, 3600000))
	mustNoErr("SetSecurityDefaultAlarm", c.SetSecurityDefaultAlarm(ctx, 1))
	mustNoErr("SetCheckWhitelistEnable", c.SetCheckWhitelistEnable(ctx, true))
	mustNoErr("SetCheckWhitelist", c.SetCheckWhitelist(ctx, CheckWhitelist{Time: 10, Count: 3, Power: 25}))
	mustNoErr("SetSecurityEPCConfig", c.SetSecurityEPCConfig(ctx, SecurityEPCConfig{Enable: 1, ServerIP: "10.3.0.9", ServerPort: 6768, ConnectionTimeout: 300, ReadTimeout: 500}))
	mustNoErr("SetBackupSecurityEPCConfig", c.SetBackupSecurityEPCConfig(ctx, SecurityEPCConfig{Enable: 0, ServerIP: "127.0.0.1", ServerPort: 6768, ConnectionTimeout: 300, ReadTimeout: 500}))
	mustNoErr("SetClusterConfig", c.SetClusterConfig(ctx, ClusterConfig{Enable: 1, Role: 1, ListenPort: 10000, GateNumber: 2}))
	mustNoErr("SetFactoryConfig", c.SetFactoryConfig(ctx, FactoryConfig{BeepOnTick: 20, BeepOffTick: 10}))

	expected := []recorded{
		{
			method: http.MethodPost,
			path:   "/eralink/api/gate/rfid_config",
			body:   map[string]any{"inventory_mode": float64(1), "session_value": float64(2), "target_state": float64(1), "target_value": float64(0), "freq_band": float64(6)},
		},
		{
			method: http.MethodPost,
			path:   "/eralink/api/gate/work_mode",
			body:   map[string]any{"role": float64(1), "master_ip": "10.3.0.8", "connection_timeout": float64(3000), "read_timeout": float64(3000)},
		},
		{
			method: http.MethodPost,
			path:   "/eralink/api/gate/report_config",
			body:   map[string]any{"enable": float64(1), "server_ip": "10.3.0.88", "server_port": float64(8080), "auth_token": "tok", "interval": float64(5), "connection_timeout": float64(300), "read_timeout": float64(5000)},
		},
		{
			method: http.MethodPost,
			path:   "/eralink/api/gate/epc_list/work_mode",
			body:   map[string]any{"epc_list_work_mode": float64(2)},
		},
		{
			method: http.MethodPost,
			path:   "/eralink/api/gate/people_traffic",
			body:   map[string]any{"people_in": float64(10), "people_out": float64(4)},
		},
		{
			method: http.MethodPost,
			path:   "/eralink/api/gate/heartbeat_interval",
			body:   map[string]any{"heartbeat_interval": float64(15)},
		},
		{
			method: http.MethodPost,
			path:   "/eralink/api/gate/whitelist_duration",
			body:   map[string]any{"whitelist_duration": float64(3600000)},
		},
		{
			method: http.MethodPost,
			path:   "/eralink/api/gate/security_default_alarm",
			body:   map[string]any{"security_default_alarm": float64(1)},
		},
		{
			method: http.MethodPost,
			path:   "/eralink/api/gate/check_whitelist_enable",
			body:   map[string]any{"enable": float64(1)},
		},
		{
			method: http.MethodPost,
			path:   "/eralink/api/gate/check_whitelist",
			body:   map[string]any{"time": float64(10), "count": float64(3), "power": float64(25)},
		},
		{
			method: http.MethodPost,
			path:   "/eralink/api/gate/security_epc_config",
			body:   map[string]any{"enable": float64(1), "server_ip": "10.3.0.9", "server_port": float64(6768), "connection_timeout": float64(300), "read_timeout": float64(500)},
		},
		{
			method: http.MethodPost,
			path:   "/eralink/api/gate/backup_security_epc_config",
			body:   map[string]any{"enable": float64(0), "server_ip": "127.0.0.1", "server_port": float64(6768), "connection_timeout": float64(300), "read_timeout": float64(500)},
		},
		{
			method: http.MethodPost,
			path:   "/eralink/api/gate/cluster_config",
			body:   map[string]any{"enable": float64(1), "role": float64(1), "listen_port": float64(10000), "gate_number": float64(2)},
		},
		{
			method: http.MethodPost,
			path:   "/eralink/api/gate/factory_config",
			body:   map[string]any{"beep_on_tick": float64(20), "beep_off_tick": float64(10)},
		},
	}

	if len(got) != len(expected) {
		t.Fatalf("recorded %d requests, want %d", len(got), len(expected))
	}
	for i := range expected {
		if got[i].method != expected[i].method || got[i].path != expected[i].path {
			t.Errorf("[%d] got %s %s, want %s %s", i, got[i].method, got[i].path, expected[i].method, expected[i].path)
		}
		if !reflect.DeepEqual(got[i].body, expected[i].body) {
			t.Errorf("[%d] %s body = %#v, want %#v", i, expected[i].path, got[i].body, expected[i].body)
		}
	}
}

func TestClient_ErrorsInSpanish(t *testing.T) {
	t.Run("non-zero code from real fixture", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(loadFixture(t, "http-gates.json"))
		}))
		defer srv.Close()

		c := NewClient(srv.URL, time.Second)
		_, err := c.GetHeartbeatInterval(context.Background())
		if err == nil {
			t.Fatal("expected error for code=1, got nil")
		}
		var apiErr *APIError
		if !errors.As(err, &apiErr) {
			t.Fatalf("expected *APIError, got %T: %v", err, err)
		}
		if apiErr.Code != 1 {
			t.Fatalf("expected code 1, got %d", apiErr.Code)
		}
		msg := err.Error()
		if !strings.Contains(msg, "1") || !strings.Contains(msg, ".") {
			t.Fatalf("expected Spanish error with code and action, got %q", msg)
		}
	})

	t.Run("http 404 html error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write(loadFixture(t, "http-gate_gate_number.json"))
		}))
		defer srv.Close()

		c := NewClient(srv.URL, time.Second)
		err := c.SetHeartbeatInterval(context.Background(), 10)
		if err == nil {
			t.Fatal("expected error for 404, got nil")
		}
		if !strings.Contains(err.Error(), "404") {
			t.Fatalf("expected 404 in error message, got %q", err.Error())
		}
	})
}
