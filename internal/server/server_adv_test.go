package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// SRV-1: debe rechazar con 403 todo Host != 127.0.0.1:<puerto>/localhost:<puerto>,
// y en métodos != GET/HEAD exigir Origin http://127.0.0.1:<puerto>/http://localhost:<puerto>
// y Sec-Fetch-Site same-origin/none si vienen presentes.
func TestAdv_Server_RejectsBadHostOriginAndFetchSite(t *testing.T) {
	var restarted atomic.Bool
	h := NewHandlerWithOptions(HandlerOptions{
		Version:   "adv-test",
		Index:     []byte("<h1>demo</h1>"),
		RecentDir: "-",
		RestartADB: func(_ context.Context, ip string) error {
			restarted.Store(true)
			return nil
		},
	})

	cases := []struct {
		name      string
		method    string
		path      string
		host      string
		origin    string
		fetchSite string
		body      string
		wantCode  int
	}{
		{"bad host GET", http.MethodGet, "/api/health", "evil.example", "", "", "", http.StatusForbidden},
		{"bad host no port", http.MethodGet, "/api/health", "127.0.0.1", "", "", "", http.StatusForbidden},
		{"bad origin POST", http.MethodPost, "/api/device/restart", "127.0.0.1:18765", "https://evil.example", "", `{"ip":"10.10.60.13"}`, http.StatusForbidden},
		{"other local port origin POST", http.MethodPost, "/api/device/restart", "127.0.0.1:18765", "http://127.0.0.1:9999", "", `{"ip":"10.10.60.13"}`, http.StatusForbidden},
		{"cross-site Sec-Fetch-Site POST", http.MethodPost, "/api/device/restart", "127.0.0.1:18765", "", "cross-site", `{"ip":"10.10.60.13"}`, http.StatusForbidden},
		{"valid localhost GET", http.MethodGet, "/api/health", "localhost:18765", "", "", "", http.StatusOK},
		{"valid loopback POST", http.MethodPost, "/api/device/restart", "127.0.0.1:18765", "http://127.0.0.1:18765", "same-origin", `{"ip":"10.10.60.13"}`, http.StatusOK},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			req.Host = tc.host
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			if tc.fetchSite != "" {
				req.Header.Set("Sec-Fetch-Site", tc.fetchSite)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.wantCode {
				t.Fatalf("code=%d want=%d body=%s", rec.Code, tc.wantCode, rec.Body.String())
			}
		})
	}
	if !restarted.Load() {
		t.Fatal("el caso válido de restart debió ejecutarse")
	}
}

// SRV-2: debe enviar headers de seguridad en la raíz HTML.
func TestAdv_Server_SendsSecurityHeaders(t *testing.T) {
	h := NewHandlerWithOptions(HandlerOptions{
		Version:   "adv-test",
		Index:     []byte("<!doctype html><h1>demo</h1>"),
		RecentDir: "-",
	})
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18765/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options=%q", got)
	}
	if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
		t.Fatalf("X-Frame-Options=%q", got)
	}
	if got := rec.Header().Get("Referrer-Policy"); got != "no-referrer" {
		t.Fatalf("Referrer-Policy=%q", got)
	}
	if got := rec.Header().Get("Content-Security-Policy"); got == "" {
		t.Fatal("falta Content-Security-Policy")
	}
}

// SRV-3: POST /api/net/local desde un Origin externo debe rechazarse con 403.
func TestAdv_Server_NetLocalRejectsCSRF(t *testing.T) {
	var called atomic.Bool
	h := NewHandlerWithOptions(HandlerOptions{
		Version:   "adv-test",
		Index:     []byte("<h1>demo</h1>"),
		RecentDir: "-",
		AddLocal: func(_ context.Context, iface, ip string, prefix int) error {
			called.Store(true)
			return nil
		},
	})
	req := httptest.NewRequest(http.MethodPost, "/api/net/local", strings.NewReader(`{"iface":"eth0","ip":"10.10.60.251","prefix":24}`))
	req.Host = "attacker.example"
	req.Header.Set("Origin", "https://attacker.example")
	req.Header.Set("Content-Type", "text/plain")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden || called.Load() {
		t.Fatalf("esperaba 403 y AddLocal sin llamar; code=%d called=%v", rec.Code, called.Load())
	}
}
