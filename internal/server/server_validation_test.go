package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Pacotez12/century-demo/internal/service"
)

func newValidationConnectedHandler(t *testing.T) http.Handler {
	t.Helper()
	svc := service.NewWithBackupDir(&routeCM{}, &routeGate{}, nil, t.TempDir())
	h := NewHandlerWithOptions(HandlerOptions{
		Index:     []byte("ui"),
		Version:   "test",
		RecentDir: t.TempDir(),
		Factory: func(context.Context, string, int) (*service.Service, error) {
			return svc, nil
		},
		AddLocal:    func(context.Context, string, string, int) error { return nil },
		RemoveLocal: func(context.Context, string, string, int) error { return nil },
		RestartADB:  func(context.Context, string) error { return nil },
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18765/api/connect", bytes.NewBufferString(`{"ip":"192.0.2.1"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("connect failed: %d %s", rec.Code, rec.Body.String())
	}
	return h
}

func TestLocalNetworkRejectsInvalidIPAndPrefix(t *testing.T) {
	called := false
	h := NewHandlerWithOptions(HandlerOptions{
		Index:     []byte("ui"),
		Version:   "test",
		RecentDir: t.TempDir(),
		AddLocal: func(context.Context, string, string, int) error {
			called = true
			return nil
		},
	})
	for _, body := range []string{
		`{"iface":"eth0","ip":"not-an-ip","prefix":24}`,
		`{"iface":"eth0","ip":"192.0.2.1","prefix":31}`,
		`{"iface":"eth0","ip":"192.0.2.1","prefix":-1}`,
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18765/api/net/local", bytes.NewBufferString(body)))
		if rec.Code != http.StatusBadRequest || called {
			t.Fatalf("body=%s status=%d called=%v resp=%s", body, rec.Code, called, rec.Body.String())
		}
	}
}

func TestConnectRejectsInvalidIPAndPort(t *testing.T) {
	called := false
	h := NewHandlerWithOptions(HandlerOptions{
		Index:     []byte("ui"),
		Version:   "test",
		RecentDir: t.TempDir(),
		Factory: func(context.Context, string, int) (*service.Service, error) {
			called = true
			return nil, nil
		},
	})
	for _, body := range []string{
		`{"ip":"not-an-ip","port":20058}`,
		`{"ip":"192.0.2.1","port":-1}`,
		`{"ip":"192.0.2.1","port":70000}`,
		`{"ip":"0.0.0.0","port":20058}`,
		`{"ip":"255.255.255.255","port":20058}`,
		`{"ip":"127.0.0.1","port":20058}`,
		`{"ip":"::1","port":20058}`,
		`{"ip":"224.0.0.1","port":20058}`,
		`{"ip":"ff02::1","port":20058}`,
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18765/api/connect", bytes.NewBufferString(body)))
		if rec.Code != http.StatusBadRequest || called {
			t.Fatalf("body=%s status=%d called=%v resp=%s", body, rec.Code, called, rec.Body.String())
		}
	}
}

func TestConnectSerializesConcurrentRequests(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	svc := service.NewWithBackupDir(&routeCM{}, &routeGate{}, nil, t.TempDir())
	h := NewHandlerWithOptions(HandlerOptions{
		Index:     []byte("ui"),
		Version:   "test",
		RecentDir: t.TempDir(),
		Factory: func(context.Context, string, int) (*service.Service, error) {
			close(entered)
			<-release
			return svc, nil
		},
	})

	var wg sync.WaitGroup
	wg.Add(1)
	first := httptest.NewRecorder()
	go func() {
		defer wg.Done()
		h.ServeHTTP(first, httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18765/api/connect", bytes.NewBufferString(`{"ip":"192.0.2.1"}`)))
	}()

	<-entered
	second := httptest.NewRecorder()
	h.ServeHTTP(second, httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18765/api/connect", bytes.NewBufferString(`{"ip":"192.0.2.2"}`)))
	close(release)
	wg.Wait()

	if first.Code != http.StatusOK {
		t.Fatalf("first status=%d body=%s", first.Code, first.Body.String())
	}
	if second.Code != http.StatusConflict {
		t.Fatalf("second status=%d body=%s, want 409", second.Code, second.Body.String())
	}
}

func TestUnknownConfigGroupAndFieldReturn4xx(t *testing.T) {
	h := newValidationConnectedHandler(t)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "http://127.0.0.1:18765/api/config/noexiste", bytes.NewBufferString(`{"foo":1}`)))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown group status=%d body=%s, want 404", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "http://127.0.0.1:18765/api/config/sound", bytes.NewBufferString(`{"campo_falso":123}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field status=%d body=%s, want 400", rec.Code, rec.Body.String())
	}
}

func TestBodyTooLargeReturns413(t *testing.T) {
	h := newValidationConnectedHandler(t)
	big := `{"a":"` + strings.Repeat("x", (2<<20)+100) + `"}`
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/import"},
		{http.MethodPut, "/api/config/sound"},
		{http.MethodPost, "/api/connect"},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(tc.method, "http://127.0.0.1:18765"+tc.path, bytes.NewBufferString(big)))
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("%s %s status=%d body=%s, want 413", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}

func TestNetworkNullReturns400(t *testing.T) {
	h := newValidationConnectedHandler(t)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "http://127.0.0.1:18765/api/network", bytes.NewBufferString(`null`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s, want 400", rec.Code, rec.Body.String())
	}
	if !strings.Contains(strings.ToLower(rec.Body.String()), "la red enviada no es válida") {
		t.Fatalf("unexpected error body=%s", rec.Body.String())
	}
}

func TestHealthReportsConnectedState(t *testing.T) {
	h := NewHandlerWithOptions(HandlerOptions{
		Index:     []byte("ui"),
		Version:   "test",
		RecentDir: t.TempDir(),
		Factory: func(context.Context, string, int) (*service.Service, error) {
			return service.NewWithBackupDir(&routeCM{}, &routeGate{}, nil, t.TempDir()), nil
		},
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18765/api/health", nil))
	var before struct {
		Connected bool   `json:"connected"`
		IP        string `json:"ip"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &before); err != nil {
		t.Fatal(err)
	}
	if before.Connected {
		t.Fatalf("expected disconnected before connect: %+v", before)
	}

	cRec := httptest.NewRecorder()
	h.ServeHTTP(cRec, httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18765/api/connect", bytes.NewBufferString(`{"ip":"192.0.2.5"}`)))
	if cRec.Code != http.StatusOK {
		t.Fatalf("connect failed: %d %s", cRec.Code, cRec.Body.String())
	}
	time.Sleep(10 * time.Millisecond)

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18765/api/health", nil))
	var after struct {
		Connected bool   `json:"connected"`
		IP        string `json:"ip"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &after); err != nil {
		t.Fatal(err)
	}
	if !after.Connected || after.IP != "192.0.2.5" {
		t.Fatalf("expected connected to 192.0.2.5, got %+v", after)
	}
}

func TestHealthReportsSimulatedFlagAndFaviconNoContent(t *testing.T) {
	h := NewHandlerWithOptions(HandlerOptions{
		Index:     []byte("ui"),
		Version:   "test",
		Simulated: true,
		RecentDir: t.TempDir(),
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18765/api/health", nil))
	var res struct {
		Simulated bool `json:"simulated"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if !res.Simulated {
		t.Fatalf("expected simulated=true in /api/health, got %+v", res)
	}

	fav := httptest.NewRecorder()
	h.ServeHTTP(fav, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18765/favicon.ico", nil))
	if fav.Code != http.StatusNoContent {
		t.Fatalf("expected 204 for /favicon.ico, got %d", fav.Code)
	}
}
