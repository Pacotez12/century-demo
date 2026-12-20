package gateapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// HTTP-1: doJSON debe rechazar respuestas mayores a 4 MiB.
func TestAdv_GateAPI_RejectsOversizedResponseBody(t *testing.T) {
	const bigSize = 5 << 20
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"data":{"heartbeat_interval":10,"pad":"`))
		chunk := strings.Repeat("A", 32*1024)
		for written := 0; written < bigSize; written += len(chunk) {
			_, _ = w.Write([]byte(chunk))
		}
		_, _ = w.Write([]byte(`"}}`))
	}))
	defer srv.Close()

	c := NewClient(srv.URL, 5*time.Second)
	if _, err := c.GetHeartbeatInterval(context.Background()); err == nil {
		t.Fatal("esperaba error por cuerpo > 4 MiB")
	}
}

// HTTP-2: gateapi.Client no debe seguir redirecciones HTTP.
func TestAdv_GateAPI_RejectsRedirects(t *testing.T) {
	var internalHit atomic.Bool
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		internalHit.Store(true)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"data":{"heartbeat_interval":99}}`))
	}))
	defer internal.Close()

	device := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, internal.URL+"/secret", http.StatusFound)
	}))
	defer device.Close()

	c := NewClient(device.URL, 2*time.Second)
	if _, err := c.GetHeartbeatInterval(context.Background()); err == nil {
		t.Fatal("esperaba error cuando el equipo devuelve redirección 3xx")
	}
	if internalHit.Load() {
		t.Fatal("el cliente no debió seguir la redirección hacia otro host")
	}
}
