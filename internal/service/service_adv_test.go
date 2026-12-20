package service

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Pacotez12/century-demo/internal/cm"
)

type advFakeCM struct{}

func (advFakeCM) Snapshot(context.Context) (map[string]any, error) {
	return map[string]any{"device": map[string]any{"name": "Fake"}}, nil
}
func (advFakeCM) Set(context.Context, string, map[string]json.RawMessage) error { return nil }
func (advFakeCM) Close() error                                                   { return nil }
func (advFakeCM) SyncClock(context.Context, time.Time) error                     { return nil }
func (advFakeCM) ClearPeople(context.Context) error                              { return nil }
func (advFakeCM) TestAlarm(context.Context, time.Duration) error                 { return nil }

type advFakeGate struct{}

func (advFakeGate) Snapshot(context.Context) (map[string]any, error)             { return map[string]any{}, nil }
func (advFakeGate) Set(context.Context, string, map[string]json.RawMessage) error { return nil }
func (advFakeGate) Close() error                                                  { return nil }

type advFakeADB struct{ mac string }

func (a advFakeADB) Snapshot(context.Context) (map[string]any, error) {
	return map[string]any{"mac": a.mac}, nil
}
func (advFakeADB) SetNetwork(context.Context, map[string]any) error { return nil }
func (advFakeADB) Restart(context.Context) error                    { return nil }
func (advFakeADB) Close() error                                     { return nil }

// FILE-1: saveBackup debe sanitizar network.mac dejando solo [0-9a-f] (o "desconocido")
// y garantizar que el archivo quede dentro de respaldos/.
func TestAdv_Service_BackupSanitizesMACAndStaysInsideDir(t *testing.T) {
	cases := []struct {
		name string
		mac  string
		want string
	}{
		{"traversal", "../escaped", "ecaed"},
		{"empty after sanitize", "../../..///", "desconocido"},
		{"normal mac", "46:3D:63:AA:BB:CC", "463D63AABBCC"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			backupDir := filepath.Join(root, "respaldos")
			svc := NewWithBackupDir(advFakeCM{}, advFakeGate{}, advFakeADB{mac: tc.mac}, backupDir)

			res, err := svc.Connect(context.Background(), "10.10.60.13")
			if err != nil {
				t.Fatalf("Connect falló: %v", err)
			}

			cleanBackupDir := filepath.Clean(backupDir) + string(os.PathSeparator)
			cleanWritten := filepath.Clean(res.BackupFile)
			if !strings.HasPrefix(cleanWritten, cleanBackupDir) {
				t.Fatalf("path traversal: %s está fuera de %s", cleanWritten, backupDir)
			}
			base := filepath.Base(cleanWritten)
			if !strings.HasPrefix(base, tc.want+"-") {
				t.Fatalf("nombre=%q esperaba prefijo %q-", base, tc.want)
			}
		})
	}
}

type advRaceSubscriber struct {
	mu      sync.Mutex
	entered chan struct{}
	release chan struct{}
	started bool
}

func (s *advRaceSubscriber) StartWithRSSI(cm.ReportCallbackWithRSSI) error {
	s.mu.Lock()
	entered := s.entered
	release := s.release
	s.mu.Unlock()
	if entered != nil {
		close(entered)
	}
	if release != nil {
		<-release
	}
	s.mu.Lock()
	s.started = true
	s.mu.Unlock()
	return nil
}

func (s *advRaceSubscriber) Stop() error {
	s.mu.Lock()
	s.started = false
	s.mu.Unlock()
	return nil
}

// CONC-4: Start y Stop concurrentes no deben dejar running=false mientras el subscriber quedó iniciado.
func TestAdv_Service_InventoryStartStopNoRace(t *testing.T) {
	sub := &advRaceSubscriber{
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	inv := NewInventoryWithSubscriber(sub)

	startDone := make(chan error, 1)
	go func() {
		startDone <- inv.Start()
	}()

	<-sub.entered
	stopDone := make(chan error, 1)
	go func() {
		stopDone <- inv.Stop()
	}()

	// Dar oportunidad a que Stop se cruce si no hay serialización.
	time.Sleep(30 * time.Millisecond)
	close(sub.release)

	if err := <-startDone; err != nil {
		t.Fatalf("Start falló: %v", err)
	}
	if err := <-stopDone; err != nil {
		t.Fatalf("Stop falló: %v", err)
	}

	sub.mu.Lock()
	actualStarted := sub.started
	sub.mu.Unlock()
	if inv.Running() != actualStarted {
		t.Fatalf("estado inconsistente: inv.Running()=%v pero subscriber.started=%v", inv.Running(), actualStarted)
	}
}
