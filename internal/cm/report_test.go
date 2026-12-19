package cm

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"
)

func TestNewSubscriberUsesFiveSecondDefaultTimeout(t *testing.T) {
	if got := NewSubscriber("127.0.0.1:20058", 0).client.timeout; got != 5*time.Second {
		t.Fatalf("timeout = %v, want 5s", got)
	}
}

func TestParseTagReportReturnsEPCAndAntennaFromProductionLayout(t *testing.T) {
	payload := make([]byte, 18+8)
	payload[0] = 4 << 3 // EPC length: 4 words = 8 bytes.
	copy(payload[2:], []byte{0x30, 0x00, 0x11, 0x22, 0x33, 0x44, 0x55, 0x66})
	payload[len(payload)-1] = 3

	epc, antenna, raw, ok := ParseTagReport(payload)
	if !ok || epc != "3000112233445566" || antenna != 3 {
		t.Fatalf("ParseTagReport() = %q, %d, %v, %v", epc, antenna, raw, ok)
	}
	if !bytes.Equal(raw, payload) {
		t.Fatalf("raw = %x, want %x", raw, payload)
	}
	payload[2] = 0
	if raw[2] == 0 {
		t.Fatal("raw aliases payload")
	}
}

func TestParseTagReportDetailsReturnsUppercaseEPCAndRSSI(t *testing.T) {
	payload := []byte{
		0x30, 0x00,
		0xe2, 0x80, 0x11, 0xb0, 0xa5, 0x05, 0x00, 0x72, 0x73, 0xf8, 0x83, 0x7b,
		0x01, 0xa3,
		0x1a, 0x0c, 0x02, 0x16, 0x32, 0x0d,
		0x00,
		0x46, 0x3d, 0x63, 0x1e, 0x29, 0x52,
		0x01,
	}
	report, ok := ParseTagReportDetails(payload)
	if !ok {
		t.Fatal("ParseTagReportDetails rejected production payload")
	}
	if report.EPC != "E28011B0A505007273F8837B" || report.Antenna != 1 || report.RSSI != -41.9 {
		t.Fatalf("report = %#v", report)
	}
}

func TestParseTagReportRejectsWrongLengthAndAntenna(t *testing.T) {
	for name, payload := range map[string][]byte{
		"wrong length": make([]byte, 18),
		"zero antenna": func() []byte {
			p := make([]byte, 20)
			p[0] = 1 << 3
			return p
		}(),
		"antenna too high": func() []byte {
			p := make([]byte, 20)
			p[0] = 1 << 3
			p[len(p)-1] = 9
			return p
		}(),
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, _, ok := ParseTagReport(payload); ok {
				t.Fatal("ParseTagReport() accepted invalid report")
			}
		})
	}
}

func TestSubscriberEnablesReadsReportsAndDisables(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	enabled := make(chan struct{})
	disabled := make(chan struct{})
	serverErr := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			serverErr <- err
			return
		}
		defer conn.Close()
		frame, err := readTestFrame(conn)
		if err != nil {
			serverErr <- err
			return
		}
		if frame.Opcode != 0x2b || !bytes.Equal(frame.Payload, []byte{1}) {
			serverErr <- &unexpectedReportFrame{got: frame, want: "0x2b payload 01"}
			return
		}
		close(enabled)
		_, _ = conn.Write(EncodeResponse(0x2b, []byte{0}))
		_, _ = conn.Write(EncodeResponse(0x2a, testTagPayload(1, 1)))
		_, _ = conn.Write(EncodeResponse(0x2a, testTagPayload(2, 2)))
		frame, err = readTestFrame(conn)
		if err != nil {
			serverErr <- err
			return
		}
		if frame.Opcode != 0x2b || !bytes.Equal(frame.Payload, []byte{0}) {
			serverErr <- &unexpectedReportFrame{got: frame, want: "0x2b payload 00"}
			return
		}
		if _, err := conn.Write(EncodeResponse(0x2b, []byte{0})); err != nil {
			serverErr <- err
			return
		}
		close(disabled)
		serverErr <- nil
	}()

	subscriber := NewSubscriber(listener.Addr().String(), time.Second)
	reports := make(chan string, 2)
	if err := subscriber.Start(func(epc string, antenna int, _ []byte) {
		reports <- epc + ":" + string(rune('0'+antenna))
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-reports:
		if got != "0001:1" {
			t.Fatalf("first report = %q", got)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for first report")
	}
	select {
	case got := <-reports:
		if got != "0002:2" {
			t.Fatalf("second report = %q", got)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for second report")
	}
	if err := subscriber.Stop(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-enabled:
	case <-time.After(time.Second):
		t.Fatal("server did not observe enable")
	}
	select {
	case <-disabled:
	case <-time.After(time.Second):
		t.Fatal("server did not observe disable")
	}
	if err := <-serverErr; err != nil {
		t.Fatal(err)
	}
}

func testTagPayload(epcByte, antenna byte) []byte {
	p := make([]byte, 20)
	p[0] = 1 << 3
	p[3] = epcByte
	p[len(p)-1] = antenna
	return p
}

type unexpectedReportFrame struct {
	got  Response
	want string
}

func (e *unexpectedReportFrame) Error() string { return "unexpected frame: want " + e.want }

func readTestFrame(conn net.Conn) (Response, error) {
	header := make([]byte, 6)
	if _, err := io.ReadFull(conn, header); err != nil {
		return Response{}, err
	}
	length := int(binary.BigEndian.Uint16(header[4:6]))
	rest := make([]byte, length+1)
	if _, err := io.ReadFull(conn, rest); err != nil {
		return Response{}, err
	}
	return Response{Opcode: header[2], Payload: append([]byte(nil), rest[:length]...)}, nil
}
