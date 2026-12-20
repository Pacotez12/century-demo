package cm

import (
	"net"
	"testing"
	"time"
)

// Una conexión sin pedidos ni inventario no debe cerrarse sola: el equipo se traba si se redial seguido.
func TestIdleConnectionStaysOpenPastTimeout(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	accepted := make(chan net.Conn, 4)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			accepted <- conn
		}
	}()
	c := NewClient(ln.Addr().String(), 100*time.Millisecond)
	defer c.Close()
	c.requestMu.Lock()
	err = c.connectLocked()
	c.requestMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	server := <-accepted
	defer server.Close()
	time.Sleep(400 * time.Millisecond)
	c.stateMu.Lock()
	open := c.conn != nil
	c.stateMu.Unlock()
	if !open {
		t.Fatal("la conexión ociosa se cerró sola tras el timeout")
	}
}
