package service

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"
)

func freePort(t *testing.T) (string, net.Listener) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	return port, ln
}

func TestNewRealFailsFastWhenDeviceDoesNotAnswer(t *testing.T) {
	port, ln := freePort(t)
	_ = ln.Close()
	old := probePort
	probePort = port
	defer func() { probePort = old }()

	start := time.Now()
	_, err := NewReal(context.Background(), "127.0.0.1", 20058)
	if err == nil || !strings.Contains(err.Error(), "127.0.0.1") {
		t.Fatalf("esperaba error con la IP, got %v", err)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatalf("tardó %v", time.Since(start))
	}
}

func TestNewRealWithoutADBLeavesADBNil(t *testing.T) {
	port, ln := freePort(t)
	defer ln.Close()
	old, oldADB := probePort, adbPort
	probePort = port
	var adbLn net.Listener
	adbPort, adbLn = freePort(t)
	_ = adbLn.Close()
	defer func() { probePort, adbPort = old, oldADB }()

	s, err := NewReal(context.Background(), "127.0.0.1", 20058)
	if err != nil {
		t.Fatal(err)
	}
	if s.adb != nil {
		t.Fatal("s.adb debe ser nil cuando ADB no responde")
	}
}
