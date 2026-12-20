package adb

import (
	"bytes"
	"context"
	"encoding/binary"
	"net"
	"testing"
	"time"
)

// ADB-1: buildSetNetworkCommand bloquea inyección vía IP/gateway/DNS usando netip.ParseAddr.
func TestAdv_ADB_InjectionPayloadsRejected(t *testing.T) {
	cases := []NetworkConfig{
		{Method: "manual", IP: "10.0.0.2; id", Prefix: 24, Gateway: "10.0.0.1"},
		{Method: "manual", IP: "10.0.0.2", Prefix: 24, Gateway: "10.0.0.1 && reboot"},
		{Method: "manual", IP: "10.0.0.2", Prefix: 24, Gateway: "10.0.0.1", DNS: []string{"8.8.8.8'; id; echo '"}},
		{Method: "manual", IP: "10.0.0.2", Prefix: 24, Gateway: "10.0.0.1", DNS: []string{"8.8.8.8\nreboot"}},
		{Method: "manual", IP: "10.0.0.2", Prefix: 24, Gateway: "10.0.0.1", DNS: []string{"$(id)"}},
	}
	for _, cfg := range cases {
		if cmd, err := buildSetNetworkCommand(cfg); err == nil {
			t.Fatalf("inyección NO bloqueada para %+v: cmd=%s", cfg, cmd)
		}
	}
}

// ADB-2: Conn.Shell debe cortar con error cuando la salida supera el límite (4 MiB).
func TestAdv_ADB_ShellRejectsOversizedOutput(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	go func() {
		nc, err := ln.Accept()
		if err != nil {
			return
		}
		defer nc.Close()

		writePkt := func(cmd, arg0, arg1 uint32, payload []byte) {
			var hdr [24]byte
			binary.LittleEndian.PutUint32(hdr[0:4], cmd)
			binary.LittleEndian.PutUint32(hdr[4:8], arg0)
			binary.LittleEndian.PutUint32(hdr[8:12], arg1)
			binary.LittleEndian.PutUint32(hdr[12:16], uint32(len(payload)))
			binary.LittleEndian.PutUint32(hdr[16:20], payloadChecksum(payload))
			binary.LittleEndian.PutUint32(hdr[20:24], cmd^0xffffffff)
			_, _ = nc.Write(hdr[:])
			if len(payload) > 0 {
				_, _ = nc.Write(payload)
			}
		}

		readPkt := func() (packet, bool) {
			var hdr [24]byte
			if _, err := nc.Read(hdr[:]); err != nil {
				return packet{}, false
			}
			length := binary.LittleEndian.Uint32(hdr[12:16])
			if length > 0 {
				p := make([]byte, length)
				if _, err := nc.Read(p); err != nil {
					return packet{}, false
				}
				return packet{
					command: binary.LittleEndian.Uint32(hdr[0:4]),
					arg0:    binary.LittleEndian.Uint32(hdr[4:8]),
					arg1:    binary.LittleEndian.Uint32(hdr[8:12]),
					payload: p,
				}, true
			}
			return packet{
				command: binary.LittleEndian.Uint32(hdr[0:4]),
				arg0:    binary.LittleEndian.Uint32(hdr[4:8]),
				arg1:    binary.LittleEndian.Uint32(hdr[8:12]),
			}, true
		}

		if _, ok := readPkt(); !ok {
			return
		}
		writePkt(cmdCNXN, adbVersion, adbMaxData, []byte("device::\x00"))
		openPkt, ok := readPkt()
		if !ok {
			return
		}
		writePkt(cmdOKAY, 42, openPkt.arg0, nil)
		// Enviar 40 paquetes de 128 KiB = 5 MiB (> límite de 4 MiB).
		chunk := bytes.Repeat([]byte("X"), 128*1024)
		for i := 0; i < 40; i++ {
			writePkt(cmdWRTE, 42, openPkt.arg0, chunk)
			if resp, ok := readPkt(); !ok || resp.command == cmdCLSE {
				return
			}
		}
		writePkt(cmdCLSE, 42, openPkt.arg0, nil)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := Dial(ctx, ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	if _, err := conn.Shell(ctx, "cat /sys/class/net/eth0/address"); err == nil {
		t.Fatal("esperaba error por salida de shell > 4 MiB")
	}
}
