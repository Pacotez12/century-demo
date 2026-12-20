package cm

import (
	"errors"
	"net"
	"testing"
	"time"
)

// CM-1: readFrame debe respetar un deadline de lectura y no colgarse ante tramas truncadas.
func TestAdv_CM_TruncatedFrameTimesOut(t *testing.T) {
	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()

	go func() {
		_, _ = c2.Write([]byte{'C', 'M', 0x31, 0x00, 0xFF, 0xFF})
	}()

	done := make(chan error, 1)
	go func() {
		_, err := readFrameWithTimeout(c1, 150*time.Millisecond)
		done <- err
	}()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("esperaba error de timeout ante trama truncada")
		}
		var netErr net.Error
		if !errors.As(err, &netErr) || !netErr.Timeout() {
			t.Fatalf("esperaba net.Error con Timeout()=true, obtuvo: %v", err)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("readFrameWithTimeout se colgó ante trama truncada")
	}
}

// CM-2: Close() no debe bloquear más de ~1 s cuando reconnectInventory() está esperando
// tras una desconexión / BCC inválido durante inventario.
func TestAdv_CM_CloseDoesNotWaitForReconnectSleep(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	conns := make(chan struct{}, 4)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			conns <- struct{}{}
			go func(nc net.Conn) {
				defer nc.Close()
				buf := make([]byte, 32)
				if _, err := nc.Read(buf); err != nil {
					return
				}
				_, _ = nc.Write(EncodeResponse(0x2b, []byte{0}))
				bad := EncodeResponse(0x2a, []byte{1, 2, 3, 4})
				bad[len(bad)-1] ^= 0xFF
				_, _ = nc.Write(bad)
				time.Sleep(200 * time.Millisecond)
			}(conn)
		}
	}()

	client := NewClient(ln.Addr().String(), 200*time.Millisecond)
	if err := client.StartWithRSSI(nil); err != nil {
		t.Fatalf("StartWithRSSI falló: %v", err)
	}
	select {
	case <-conns:
	case <-time.After(time.Second):
		t.Fatal("no se recibió conexión")
	}

	// Dar tiempo a que readLoop procese el BCC inválido y lance reconnectInventory().
	time.Sleep(150 * time.Millisecond)

	start := time.Now()
	_ = client.Close()
	elapsed := time.Since(start)
	if elapsed > time.Second {
		t.Fatalf("Close() tardó %v (máximo esperado 1s)", elapsed)
	}
}

// CM-4: DecodeClock debe rechazar fechas imposibles (mes 13, día 99, feb 30, hora 99).
func TestAdv_CM_DecodeClockRejectsInvalidDate(t *testing.T) {
	cases := [][]byte{
		{26, 0, 10, 12, 0, 0},
		{26, 13, 10, 12, 0, 0},
		{26, 1, 0, 12, 0, 0},
		{26, 1, 32, 12, 0, 0},
		{26, 2, 30, 12, 0, 0},
		{26, 13, 99, 99, 99, 99},
		{26, 1, 10, 24, 0, 0},
		{26, 1, 10, 12, 60, 0},
		{26, 1, 10, 12, 0, 60},
	}
	for _, raw := range cases {
		if got, err := DecodeClock(raw, time.UTC); err == nil {
			t.Fatalf("DecodeClock(%v) aceptó fecha inválida y devolvió %s", raw, got.Format(time.RFC3339))
		}
	}
}
