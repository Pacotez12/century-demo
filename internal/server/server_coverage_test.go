package server

import (
	"context"
	"testing"
	"time"
)

func TestDeviceInfoAndRestartADBOnClosedPort(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, _, err := deviceInfo(ctx, "192.0.2.1"); err == nil {
		t.Fatal("expected deviceInfo error on unreachable address")
	}
	if err := restartADB(ctx, "192.0.2.1"); err == nil {
		t.Fatal("expected restartADB error on unreachable address")
	}
}
