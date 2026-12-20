package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Pacotez12/century-demo/internal/cm"
	"github.com/Pacotez12/century-demo/internal/discovery"
	"github.com/Pacotez12/century-demo/internal/service"
)

func TestDiscoverRouteEnrichesDevicesAndUsesRecentIPs(t *testing.T) {
	recentDir := t.TempDir()
	var gotKnown []string
	handler := NewHandlerWithOptions(HandlerOptions{
		Index:     []byte("ui"),
		Version:   "dev",
		RecentDir: recentDir,
		Known:     []string{"10.3.0.8", "10.10.60.13"},
		Discover: func(_ context.Context, opts discovery.Options) ([]discovery.Found, error) {
			gotKnown = append([]string(nil), opts.Known...)
			return []discovery.Found{
				{IP: "10.10.60.13", Reachable: true, Source: "conocida"},
				{IP: "10.3.0.8", Reachable: false, Source: "conocida", Prefix: 24},
			}, nil
		},
		SuggestAddress: func(ip string, prefix int) (string, error) {
			if ip != "10.3.0.8" || prefix != 24 {
				t.Fatalf("suggestion args = %s/%d", ip, prefix)
			}
			return "10.3.0.251", nil
		},
	})

	recent := filepath.Join(recentDir, "recientes.json")
	if err := os.WriteFile(recent, []byte(`["192.168.1.9"]`), 0600); err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18765/api/discover", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", recorder.Code, recorder.Body)
	}
	var got []map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0]["name"] != nil || got[0]["version"] != nil || got[1]["suggested"] != "10.3.0.251" {
		t.Fatalf("discover = %#v", got)
	}
	if len(gotKnown) != 3 || gotKnown[2] != "192.168.1.9" {
		t.Fatalf("known IPs = %#v", gotKnown)
	}
}

func TestConnectRouteStoresAtMostTenRecentIPs(t *testing.T) {
	recentDir := t.TempDir()
	svc := service.NewWithBackupDir(&routeCM{}, &routeGate{}, nil, t.TempDir())
	handler := NewHandlerWithOptions(HandlerOptions{
		Index:     []byte("ui"),
		Version:   "dev",
		RecentDir: recentDir,
		Factory:   func(context.Context, string, int) (*service.Service, error) { return svc, nil },
	})
	for _, ip := range []string{"1.1.1.1", "1.1.1.2", "1.1.1.3", "1.1.1.4", "1.1.1.5", "1.1.1.6", "1.1.1.7", "1.1.1.8", "1.1.1.9", "1.1.1.10", "1.1.1.11"} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18765/api/connect", bytes.NewBufferString(`{"ip":"`+ip+`"}`)))
		if recorder.Code != http.StatusOK {
			t.Fatalf("connect %s: status=%d body=%s", ip, recorder.Code, recorder.Body)
		}
	}
	data, err := os.ReadFile(filepath.Join(recentDir, "recientes.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 10 || got[0] != "1.1.1.11" || got[9] != "1.1.1.2" {
		t.Fatalf("recent IPs = %#v", got)
	}
}

func TestLocalNetworkRoutesUsePrefix(t *testing.T) {
	var calls []string
	handler := NewHandlerWithOptions(HandlerOptions{
		Index: []byte("ui"), Version: "dev", RecentDir: t.TempDir(),
		AddLocal: func(_ context.Context, iface, ip string, prefix int) error {
			calls = append(calls, "add:"+iface+":"+ip+":"+fmt.Sprint(prefix))
			return nil
		},
		RemoveLocal: func(_ context.Context, iface, ip string, prefix int) error {
			calls = append(calls, "remove:"+iface+":"+ip+":"+fmt.Sprint(prefix))
			return nil
		},
	})
	for _, method := range []string{http.MethodPost, http.MethodDelete} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(method, "http://127.0.0.1:18765/api/net/local", bytes.NewBufferString(`{"iface":"enp2s0","ip":"10.3.0.251","prefix":24}`)))
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s status=%d body=%s", method, recorder.Code, recorder.Body)
		}
	}
	if len(calls) != 2 || calls[0] != "add:enp2s0:10.3.0.251:24" || calls[1] != "remove:enp2s0:10.3.0.251:24" {
		t.Fatalf("calls=%v", calls)
	}
}

func TestHealthReturnsVersion(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18765/api/health", nil)
	recorder := httptest.NewRecorder()
	NewHandler("test-version", []byte("ui")).ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}
	var body struct {
		OK      bool   `json:"ok"`
		App     string `json:"app"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("response is not JSON: %v", err)
	}
	if !body.OK || body.App != "century-demo" || body.Version != "test-version" {
		t.Fatalf("health = %#v", body)
	}
}

func TestAlarmRouteReturnsBeepOffConflict(t *testing.T) {
	svc := service.NewWithBackupDir(&routeCM{}, &routeGate{}, nil, t.TempDir())
	handler := NewHandlerWithFactory("dev", []byte("ui"), func(context.Context, string, int) (*service.Service, error) {
		return svc, nil
	})
	connect := httptest.NewRecorder()
	handler.ServeHTTP(connect, httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18765/api/connect", bytes.NewBufferString(`{"ip":"10.0.0.8"}`)))
	if connect.Code != http.StatusOK {
		t.Fatalf("connect status = %d, body=%s", connect.Code, connect.Body)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18765/api/alarm/test", nil))
	if recorder.Code != http.StatusConflict {
		t.Fatalf("status = %d, body=%s", recorder.Code, recorder.Body)
	}
	var body map[string]string
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil || body["code"] != "beep_off" {
		t.Fatalf("body = %#v, err = %v", body, err)
	}
}

func TestConnectReportsKnownStuckPortWhenHeartbeatIsHealthy(t *testing.T) {
	svc := service.NewWithBackupDir(&stuckCM{}, &routeGate{}, nil, t.TempDir())
	handler := NewHandlerWithOptions(HandlerOptions{
		Index:     []byte("ui"),
		Version:   "dev",
		RecentDir: "-",
		Factory: func(context.Context, string, int) (*service.Service, error) {
			return svc, nil
		},
		HeartbeatHealthy: func(context.Context, string) error { return nil },
	})

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18765/api/connect", bytes.NewBufferString(`{"ip":"10.0.0.8"}`)))

	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, body=%s", recorder.Code, recorder.Body)
	}
	var body map[string]string
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["code"] != "cm_stuck" || body["ip"] != "10.0.0.8" || body["error"] != "La Century trabó su puerto de configuración. Es una falla conocida del equipo: reiniciala con Reiniciar equipo (tarda un minuto y medio)." {
		t.Fatalf("body = %#v", body)
	}
}

func TestRestartRouteUsesDirectADBWhenNoDeviceIsConnected(t *testing.T) {
	var gotIP string
	handler := NewHandlerWithOptions(HandlerOptions{
		Index:   []byte("ui"),
		Version: "dev",
		RestartADB: func(_ context.Context, ip string) error {
			gotIP = ip
			return nil
		},
	})

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18765/api/device/restart", bytes.NewBufferString(`{"ip":"10.0.0.8"}`)))

	if recorder.Code != http.StatusOK || gotIP != "10.0.0.8" {
		t.Fatalf("status=%d body=%s ip=%q", recorder.Code, recorder.Body, gotIP)
	}
}

func TestRestartRouteRejectsInvalidDirectADBIP(t *testing.T) {
	called := false
	handler := NewHandlerWithOptions(HandlerOptions{
		Index:   []byte("ui"),
		Version: "dev",
		RestartADB: func(context.Context, string) error {
			called = true
			return nil
		},
	})

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18765/api/device/restart", bytes.NewBufferString(`{"ip":"not-an-ip"}`)))

	if recorder.Code != http.StatusBadRequest || called {
		t.Fatalf("status=%d body=%s called=%v", recorder.Code, recorder.Body, called)
	}
}

func TestUnknownRouteReturnsJSONError(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18765/missing", nil)
	recorder := httptest.NewRecorder()
	NewHandler("dev", []byte("ui")).ServeHTTP(recorder, request)

	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", recorder.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("response is not JSON: %v", err)
	}
	if body["error"] == "" {
		t.Fatal("missing error message")
	}
}

func TestCheckPortRecognizesCenturyDemo(t *testing.T) {
	server := httptest.NewServer(NewHandler("dev", []byte("ui")))
	defer server.Close()

	status := CheckPort(server.Listener.Addr().String())
	if status != PortOccupiedByCenturyDemo {
		t.Fatalf("status = %v, want century-demo", status)
	}
}

func TestCheckPortRecognizesOtherProgram(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer server.Close()

	if status := CheckPort(server.Listener.Addr().String()); status != PortOccupiedByOther {
		t.Fatalf("status = %v, want other program", status)
	}
}

func TestInventoryRoutesStartListClearAndStop(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	serverErr := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			serverErr <- err
			return
		}
		defer conn.Close()
		for _, want := range []byte{1, 0} {
			request := make([]byte, 8)
			if _, err := io.ReadFull(conn, request); err != nil {
				serverErr <- err
				return
			}
			if request[2] != 0x2b || request[6] != want {
				serverErr <- &unexpectedRequest{got: request, want: want}
				return
			}
			if _, err := conn.Write(cm.EncodeResponse(0x2b, []byte{0})); err != nil {
				serverErr <- err
				return
			}
		}
		serverErr <- nil
	}()

	svc := service.NewWithBackupDir(&routeCM{}, &routeGate{}, nil, t.TempDir())
	svc.SetInventory(service.NewInventory(cm.NewSubscriber(listener.Addr().String(), time.Second)))
	handler := NewHandlerWithFactory("dev", []byte("ui"), func(_ context.Context, _ string, _ int) (*service.Service, error) {
		return svc, nil
	})

	call := func(method, path string, body io.Reader) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(method, "http://127.0.0.1:18765"+path, body))
		return recorder
	}
	connectBody := bytes.NewBufferString(`{"ip":"192.0.2.1","port":20058}`)
	if response := call(http.MethodPost, "/api/connect", connectBody); response.Code != http.StatusOK {
		t.Fatalf("connect status = %d, body=%s", response.Code, response.Body)
	}
	if response := call(http.MethodPost, "/api/inventory/start", nil); response.Code != http.StatusOK {
		t.Fatalf("start status = %d, body=%s", response.Code, response.Body)
	}
	if response := call(http.MethodGet, "/api/inventory", nil); response.Code != http.StatusOK {
		t.Fatalf("list status = %d, body=%s", response.Code, response.Body)
	} else {
		var body struct {
			Running bool                    `json:"running"`
			Paused  bool                    `json:"paused"`
			Items   []service.InventoryItem `json:"items"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if !body.Running || body.Paused || body.Items == nil {
			t.Fatalf("inventory state = %#v", body)
		}
	}
	if response := call(http.MethodDelete, "/api/inventory", nil); response.Code != http.StatusOK {
		t.Fatalf("clear status = %d, body=%s", response.Code, response.Body)
	}
	if response := call(http.MethodPost, "/api/inventory/stop", nil); response.Code != http.StatusOK {
		t.Fatalf("stop status = %d, body=%s", response.Code, response.Body)
	}
	if err := <-serverErr; err != nil {
		t.Fatal(err)
	}
}

type unexpectedRequest struct {
	got  []byte
	want byte
}

func (e *unexpectedRequest) Error() string {
	return "unexpected request payload: got " + string(bytes.TrimSpace(e.got))
}

type routeCM struct{}

type stuckCM struct{}

func (*stuckCM) Snapshot(context.Context) (map[string]any, error) {
	return nil, fmt.Errorf("connection refused")
}
func (*stuckCM) Set(context.Context, string, map[string]json.RawMessage) error { return nil }
func (*stuckCM) SyncClock(context.Context, time.Time) error                    { return nil }
func (*stuckCM) ClearPeople(context.Context) error                             { return nil }
func (*stuckCM) TestAlarm(context.Context, time.Duration) error                { return nil }
func (*stuckCM) Close() error                                                  { return nil }

func (*routeCM) Snapshot(context.Context) (map[string]any, error) {
	return map[string]any{"sound": map[string]any{"beep": map[string]any{"mode": 2, "active_tick": 1, "active_time": 1, "stop_tick": 1}}}, nil
}
func (*routeCM) Set(context.Context, string, map[string]json.RawMessage) error {
	return nil
}
func (*routeCM) SyncClock(context.Context, time.Time) error     { return nil }
func (*routeCM) ClearPeople(context.Context) error              { return nil }
func (*routeCM) TestAlarm(context.Context, time.Duration) error { return nil }
func (*routeCM) Close() error                                   { return nil }

type routeGate struct{}

func (*routeGate) Snapshot(context.Context) (map[string]any, error) { return map[string]any{}, nil }
func (*routeGate) Set(context.Context, string, map[string]json.RawMessage) error {
	return nil
}
func (*routeGate) Close() error { return nil }

func TestConnectReportsUnreachableIP(t *testing.T) {
	handler := NewHandlerWithOptions(HandlerOptions{
		Index:     []byte("ui"),
		Version:   "dev",
		RecentDir: "-",
		Factory: func(context.Context, string, int) (*service.Service, error) {
			return nil, fmt.Errorf("%w (10.0.0.9)", service.ErrUnreachable)
		},
	})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18765/api/connect", bytes.NewBufferString(`{"ip":"10.0.0.9"}`)))
	var body map[string]string
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil || recorder.Code != http.StatusGatewayTimeout || body["code"] != "unreachable" || body["ip"] != "10.0.0.9" {
		t.Fatalf("status=%d body=%#v err=%v", recorder.Code, body, err)
	}
}
