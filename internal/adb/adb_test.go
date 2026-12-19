package adb

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	testCmdCNXN uint32 = 0x4e584e43
	testCmdAUTH uint32 = 0x48545541
	testCmdOPEN uint32 = 0x4e45504f
	testCmdOKAY uint32 = 0x59414b4f
	testCmdCLSE uint32 = 0x45534c43
	testCmdWRTE uint32 = 0x45545257
)

type fakePacket struct {
	command uint32
	arg0    uint32
	arg1    uint32
	payload []byte
}

func readFakePacket(r io.Reader) (fakePacket, error) {
	var hdr [24]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return fakePacket{}, err
	}
	cmd := binary.LittleEndian.Uint32(hdr[0:4])
	arg0 := binary.LittleEndian.Uint32(hdr[4:8])
	arg1 := binary.LittleEndian.Uint32(hdr[8:12])
	length := binary.LittleEndian.Uint32(hdr[12:16])
	check := binary.LittleEndian.Uint32(hdr[16:20])
	magic := binary.LittleEndian.Uint32(hdr[20:24])

	if magic != cmd^0xffffffff {
		return fakePacket{}, errors.New("invalid magic")
	}
	payload := make([]byte, length)
	if length > 0 {
		if _, err := io.ReadFull(r, payload); err != nil {
			return fakePacket{}, err
		}
	}
	var sum uint32
	for _, b := range payload {
		sum += uint32(b)
	}
	if check != sum {
		return fakePacket{}, errors.New("invalid checksum")
	}
	return fakePacket{
		command: cmd,
		arg0:    arg0,
		arg1:    arg1,
		payload: payload,
	}, nil
}

func writeFakePacket(w io.Writer, cmd, arg0, arg1 uint32, payload []byte) error {
	var hdr [24]byte
	var sum uint32
	for _, b := range payload {
		sum += uint32(b)
	}
	binary.LittleEndian.PutUint32(hdr[0:4], cmd)
	binary.LittleEndian.PutUint32(hdr[4:8], arg0)
	binary.LittleEndian.PutUint32(hdr[8:12], arg1)
	binary.LittleEndian.PutUint32(hdr[12:16], uint32(len(payload)))
	binary.LittleEndian.PutUint32(hdr[16:20], sum)
	binary.LittleEndian.PutUint32(hdr[20:24], cmd^0xffffffff)
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	if len(payload) > 0 {
		if _, err := w.Write(payload); err != nil {
			return err
		}
	}
	return nil
}

type fakeADBServer struct {
	listener    net.Listener
	requireAuth bool
	hangOpen    bool
	handler     func(cmd string) [][]byte

	mu       sync.Mutex
	commands []string
	errs     []error
	wg       sync.WaitGroup
}

func startFakeADBServer(t *testing.T, handler func(cmd string) [][]byte) *fakeADBServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	s := &fakeADBServer{
		listener: ln,
		handler:  handler,
	}
	s.wg.Add(1)
	go s.serve()
	t.Cleanup(func() {
		_ = ln.Close()
		s.wg.Wait()
	})
	return s
}

func (s *fakeADBServer) addr() string {
	return s.listener.Addr().String()
}

func (s *fakeADBServer) recordedCommands() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, len(s.commands))
	copy(out, s.commands)
	return out
}

func (s *fakeADBServer) recordErr(err error) {
	if err == nil {
		return
	}
	s.mu.Lock()
	s.errs = append(s.errs, err)
	s.mu.Unlock()
}

func (s *fakeADBServer) serve() {
	defer s.wg.Done()
	for {
		c, err := s.listener.Accept()
		if err != nil {
			return
		}
		s.wg.Add(1)
		go func(conn net.Conn) {
			defer s.wg.Done()
			defer conn.Close()
			s.handleConn(conn)
		}(c)
	}
}

func (s *fakeADBServer) handleConn(conn net.Conn) {
	pkt, err := readFakePacket(conn)
	if err != nil {
		s.recordErr(err)
		return
	}
	if pkt.command != testCmdCNXN {
		s.recordErr(errors.New("expected CNXN"))
		return
	}
	if pkt.arg0 != 0x01000000 || pkt.arg1 != 256*1024 || string(pkt.payload) != "host::\x00" {
		s.recordErr(errors.New("unexpected CNXN fields"))
		return
	}

	if s.requireAuth {
		_ = writeFakePacket(conn, testCmdAUTH, 1, 0, []byte("token-1234567890"))
		return
	}

	if err := writeFakePacket(conn, testCmdCNXN, 0x01000000, 256*1024, []byte("device::\x00")); err != nil {
		s.recordErr(err)
		return
	}

	var nextRemoteID uint32 = 100
	for {
		pkt, err := readFakePacket(conn)
		if err != nil {
			return
		}
		if pkt.command != testCmdOPEN {
			s.recordErr(errors.New("expected OPEN"))
			return
		}
		dest := string(pkt.payload)
		if !strings.HasPrefix(dest, "shell:") || !strings.HasSuffix(dest, "\x00") {
			s.recordErr(errors.New("invalid OPEN payload"))
			return
		}
		cmd := strings.TrimSuffix(strings.TrimPrefix(dest, "shell:"), "\x00")
		s.mu.Lock()
		s.commands = append(s.commands, cmd)
		s.mu.Unlock()

		if s.hangOpen {
			time.Sleep(500 * time.Millisecond)
			return
		}

		localID := pkt.arg0
		remoteID := nextRemoteID
		nextRemoteID++

		if err := writeFakePacket(conn, testCmdOKAY, remoteID, localID, nil); err != nil {
			return
		}

		var chunks [][]byte
		if s.handler != nil {
			chunks = s.handler(cmd)
		}
		for _, ch := range chunks {
			if err := writeFakePacket(conn, testCmdWRTE, remoteID, localID, ch); err != nil {
				return
			}
			ack, err := readFakePacket(conn)
			if err != nil {
				return
			}
			if ack.command != testCmdOKAY || ack.arg0 != localID || ack.arg1 != remoteID {
				s.recordErr(errors.New("expected OKAY ack for WRTE"))
				return
			}
		}

		if err := writeFakePacket(conn, testCmdCLSE, remoteID, localID, nil); err != nil {
			return
		}
		clseAck, err := readFakePacket(conn)
		if err == nil && clseAck.command != testCmdCLSE {
			s.recordErr(errors.New("expected CLSE ack"))
		}
	}
}

func TestDialAndShellMultipleChunks(t *testing.T) {
	srv := startFakeADBServer(t, func(cmd string) [][]byte {
		if cmd == "echo hola" {
			return [][]byte{[]byte("ho"), []byte("la\n")}
		}
		return nil
	})

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	conn, err := Dial(ctx, srv.addr())
	if err != nil {
		t.Fatalf("Dial failed: %v", err)
	}
	defer conn.Close()

	out, err := conn.Shell(ctx, "echo hola")
	if err != nil {
		t.Fatalf("Shell failed: %v", err)
	}
	if out != "hola\n" {
		t.Fatalf("got %q, want %q", out, "hola\n")
	}

	if len(srv.errs) > 0 {
		t.Fatalf("server errors: %v", srv.errs)
	}
}

func TestDialAuthError(t *testing.T) {
	srv := startFakeADBServer(t, nil)
	srv.requireAuth = true

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	_, err := Dial(ctx, srv.addr())
	if err == nil {
		t.Fatal("expected error when server responds AUTH, got nil")
	}
	want := "El equipo pide autorización ADB. Esta demo solo funciona con equipos sin clave ADB."
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %q, want substring %q", err.Error(), want)
	}
}

func TestShellContextTimeout(t *testing.T) {
	srv := startFakeADBServer(t, nil)
	srv.hangOpen = true

	dialCtx, dialCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer dialCancel()

	conn, err := Dial(dialCtx, srv.addr())
	if err != nil {
		t.Fatalf("Dial failed: %v", err)
	}
	defer conn.Close()

	shellCtx, shellCancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer shellCancel()

	_, err = conn.Shell(shellCtx, "sleep 10")
	if err == nil {
		t.Fatal("expected timeout error, got nil")
	}
}
