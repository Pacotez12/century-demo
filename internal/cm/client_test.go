package cm

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"testing"
	"time"
)

func TestGetAlarmConditionReturnsUnsupportedForEmptyOpcode10Frame(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	serverErr := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			serverErr <- err
			return
		}
		defer conn.Close()
		request := make([]byte, 7)
		if _, err := io.ReadFull(conn, request); err != nil {
			serverErr <- err
			return
		}
		// CM, opcode 0x10, reserved 0x00, little-endian length 0, BCC 0x00.
		_, err = conn.Write([]byte{0x43, 0x4d, 0x10, 0x00, 0x00, 0x00, 0x00})
		serverErr <- err
	}()

	client := NewClient(listener.Addr().String(), time.Second)
	defer client.Close()
	_, err = client.GetAlarmCondition()
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("error = %v, want ErrUnsupported", err)
	}
	if err := <-serverErr; err != nil {
		t.Fatal(err)
	}
}

func TestUnsupportedResponseKeepsConnectionForNextRequest(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	serverErr := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			serverErr <- err
			return
		}
		defer conn.Close()
		first, err := readTestFrame(conn)
		if err != nil {
			serverErr <- err
			return
		}
		if first.Opcode != 0x5b {
			serverErr <- fmt.Errorf("first opcode = 0x%02x", first.Opcode)
			return
		}
		if _, err := conn.Write(EncodeResponse(0x10, nil)); err != nil {
			serverErr <- err
			return
		}
		second, err := readTestFrame(conn)
		if err != nil {
			serverErr <- err
			return
		}
		if second.Opcode != 0x31 {
			serverErr <- fmt.Errorf("second opcode = 0x%02x", second.Opcode)
			return
		}
		_, err = conn.Write(EncodeResponse(0x31, []byte("v1")))
		serverErr <- err
	}()

	client := NewClient(listener.Addr().String(), time.Second)
	defer client.Close()
	if _, err := client.GetAlarmCondition(); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("unsupported error = %v", err)
	}
	if version, err := client.GetVersion(); err != nil || version != "v1" {
		t.Fatalf("version = %q, err = %v", version, err)
	}
	if err := <-serverErr; err != nil {
		t.Fatal(err)
	}
}

func TestTimeoutDoesNotRedialWithinFiveSeconds(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	accepted := make(chan int, 1)
	go func() {
		count := 0
		for {
			_ = listener.(*net.TCPListener).SetDeadline(time.Now().Add(120 * time.Millisecond))
			conn, err := listener.Accept()
			if err != nil {
				accepted <- count
				return
			}
			count++
			go func() {
				defer conn.Close()
				_, _ = readTestFrame(conn)
				time.Sleep(80 * time.Millisecond)
			}()
		}
	}()

	client := NewClient(listener.Addr().String(), 20*time.Millisecond)
	_, _ = client.Do(0x31, nil)
	_ = client.Close()
	if got := <-accepted; got != 1 {
		t.Fatalf("accepted connections = %d, want 1", got)
	}
}

func TestNewClientUsesFiveSecondDefaultTimeout(t *testing.T) {
	if got := NewClient("127.0.0.1:20058", 0).timeout; got != 5*time.Second {
		t.Fatalf("timeout = %v, want 5s", got)
	}
}

func TestClientClosesConnectionAfterTimeout(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	closed := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			closed <- err
			return
		}
		defer conn.Close()
		request := make([]byte, 7)
		if _, err := io.ReadFull(conn, request); err != nil {
			closed <- err
			return
		}
		time.Sleep(60 * time.Millisecond)
		_ = conn.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
		var one [1]byte
		_, err = conn.Read(one[:])
		closed <- err
	}()

	client := NewClient(listener.Addr().String(), 20*time.Millisecond)
	_, _ = client.Do(0x31, nil)
	_ = client.Close()
	if err := <-closed; err == nil {
		t.Fatal("server connection remained open after client timeout")
	}
}

func TestClientSendsExactRequestAndDecodesResponse(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	serverErr := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			serverErr <- err
			return
		}
		defer conn.Close()
		request := make([]byte, 10)
		if _, err := io.ReadFull(conn, request); err != nil {
			serverErr <- err
			return
		}
		want := EncodeRequest(0x56, []byte{1, 0xee, 2})
		if !bytes.Equal(request, want) {
			serverErr <- &unexpectedBytes{got: request, want: want}
			return
		}
		_, err = conn.Write(EncodeResponse(0x56, []byte{1, 0xee, 2}))
		serverErr <- err
	}()

	client := NewClient(listener.Addr().String(), time.Second)
	defer client.Close()
	response, err := client.Do(0x56, []byte{1, 0xee, 2})
	if err != nil {
		t.Fatal(err)
	}
	if response.Opcode != 0x56 || !bytes.Equal(response.Payload, []byte{1, 0xee, 2}) {
		t.Fatalf("response = %#v", response)
	}
	if err := <-serverErr; err != nil {
		t.Fatal(err)
	}
}

func TestClientSkipsInterleavedInventoryReports(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	serverErr := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			serverErr <- err
			return
		}
		defer conn.Close()
		request := make([]byte, 7)
		if _, err := io.ReadFull(conn, request); err != nil {
			serverErr <- err
			return
		}
		if _, err := conn.Write(EncodeResponse(0x2a, make([]byte, 30))); err != nil {
			serverErr <- err
			return
		}
		_, err = conn.Write(EncodeResponse(request[2], []byte{1}))
		serverErr <- err
	}()

	client := NewClient(listener.Addr().String(), time.Second)
	defer client.Close()
	response, err := client.Do(0x55, nil)
	if err != nil {
		t.Fatal(err)
	}
	if response.Opcode != 0x55 || !bytes.Equal(response.Payload, []byte{1}) {
		t.Fatalf("response = %#v", response)
	}
	if err := <-serverErr; err != nil {
		t.Fatal(err)
	}
}

func TestClientUsesOneConnectionForInventoryAndRequests(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	connCount := make(chan int, 1)
	serverErr := make(chan error, 1)
	go func() {
		count := 0
		conn, err := listener.Accept()
		if err != nil {
			serverErr <- err
			return
		}
		count++
		defer conn.Close()
		for {
			frame, err := readTestFrame(conn)
			if err != nil {
				connCount <- count
				serverErr <- nil
				return
			}
			switch frame.Opcode {
			case 0x2b:
				if _, err = conn.Write(EncodeResponse(0x2b, []byte{0})); err != nil {
					serverErr <- err
					return
				}
				if frame.Payload[0] == 1 {
					_, err = conn.Write(EncodeResponse(0x2a, testTagPayload(1, 1)))
				}
			case 0x55:
				_, err = conn.Write(EncodeResponse(0x2a, testTagPayload(2, 2)))
				if err == nil {
					_, err = conn.Write(EncodeResponse(0x55, make([]byte, 12)))
				}
			}
			if err != nil {
				serverErr <- err
				return
			}
		}
	}()

	client := NewClient(listener.Addr().String(), time.Second)
	reports := make(chan string, 2)
	if err := client.StartWithRSSI(func(epc string, antenna int, _ float64, _ []byte) {
		reports <- epc + ":" + string(rune('0'+antenna))
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Do(0x55, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-reports:
		if got != "0002:2" && got != "0001:1" {
			t.Fatalf("report = %q", got)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for report")
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	if got := <-connCount; got != 1 {
		t.Fatalf("connection count = %d, want 1", got)
	}
	if err := <-serverErr; err != nil {
		t.Fatal(err)
	}
}

func TestClientReconnectsOnceAndResubscribesInventory(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	serverErr := make(chan error, 1)
	go func() {
		for connection := 1; connection <= 2; connection++ {
			conn, err := listener.Accept()
			if err != nil {
				serverErr <- err
				return
			}
			frame, err := readTestFrame(conn)
			if err != nil || frame.Opcode != 0x2b || len(frame.Payload) != 1 || frame.Payload[0] != 1 {
				serverErr <- err
				return
			}
			if _, err = conn.Write(EncodeResponse(0x2b, nil)); err != nil {
				serverErr <- err
				return
			}
			_, _ = conn.Write(EncodeResponse(0x2a, testTagPayload(byte(connection), 1)))
			if connection == 1 {
				_ = conn.Close()
				continue
			}
			frame, err = readTestFrame(conn)
			if err != nil || frame.Opcode != 0x2b || frame.Payload[0] != 0 {
				serverErr <- err
				return
			}
			_, err = conn.Write(EncodeResponse(0x2b, nil))
			_ = conn.Close()
			serverErr <- err
			return
		}
	}()

	client := NewClient(listener.Addr().String(), 200*time.Millisecond)
	reports := make(chan string, 2)
	if err := client.Start(func(epc string, _ int, _ []byte) { reports <- epc }); err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	for range 2 {
		select {
		case <-reports:
		case <-time.After(7 * time.Second):
			t.Fatal("timed out waiting for reconnected inventory report")
		}
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-serverErr; err != nil {
		t.Fatal(err)
	}
}

type unexpectedBytes struct{ got, want []byte }

func (e *unexpectedBytes) Error() string { return "request bytes differ" }

func TestStopRetriesOnceWhenDeviceAnswersUnsupported(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	serverErr := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			serverErr <- err
			return
		}
		defer conn.Close()
		replies := []byte{0x2b, 0x10, 0x2b} // start ok, primera parada 0x10, segunda ok
		for _, reply := range replies {
			frame, err := readTestFrame(conn)
			if err != nil {
				serverErr <- err
				return
			}
			if frame.Opcode != 0x2b {
				serverErr <- fmt.Errorf("opcode = 0x%02x", frame.Opcode)
				return
			}
			if _, err := conn.Write(EncodeResponse(reply, nil)); err != nil {
				serverErr <- err
				return
			}
		}
		serverErr <- nil
	}()

	client := NewClient(listener.Addr().String(), time.Second)
	defer client.Close()
	if err := client.StartWithRSSI(nil); err != nil {
		t.Fatal(err)
	}
	if err := client.Stop(); err != nil {
		t.Fatalf("stop = %v", err)
	}
	if err := <-serverErr; err != nil {
		t.Fatal(err)
	}
}
