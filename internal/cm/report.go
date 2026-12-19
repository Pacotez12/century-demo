package cm

import (
	"encoding/binary"
	"encoding/hex"
	"io"
	"net"
	"strings"
	"time"
)

type TagReport struct {
	EPC     string
	Antenna int
	RSSI    float64
	Raw     []byte
}

// ParseTagReportDetails decodes the 0x2a report payload used by the Century reader.
func ParseTagReportDetails(payload []byte) (TagReport, bool) {
	if len(payload) < 18 {
		return TagReport{}, false
	}
	epcBytes := int((payload[0]>>3)&31) * 2
	if len(payload) != 18+epcBytes {
		return TagReport{}, false
	}
	antenna := int(payload[len(payload)-1])
	if antenna < 1 || antenna > 8 {
		return TagReport{}, false
	}
	epc := strings.ToUpper(hex.EncodeToString(payload[2 : 2+epcBytes]))
	rssi := -float64(binary.BigEndian.Uint16(payload[2+epcBytes:4+epcBytes])) / 10
	return TagReport{EPC: epc, Antenna: antenna, RSSI: rssi, Raw: append([]byte(nil), payload...)}, true
}

// ParseTagReport keeps the original report API for callers that do not need RSSI.
func ParseTagReport(payload []byte) (string, int, []byte, bool) {
	report, ok := ParseTagReportDetails(payload)
	if !ok {
		return "", 0, nil, false
	}
	return report.EPC, report.Antenna, report.Raw, true
}

type ReportCallback func(epc string, antenna int, raw []byte)
type ReportCallbackWithRSSI func(epc string, antenna int, rssi float64, raw []byte)

type Subscriber struct {
	client *Client
}

func NewSubscriber(address string, timeout time.Duration) *Subscriber {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	return &Subscriber{client: NewClient(address, timeout)}
}

func (s *Subscriber) Start(callback ReportCallback) error {
	return s.StartWithRSSI(func(epc string, antenna int, _ float64, raw []byte) {
		if callback != nil {
			callback(epc, antenna, raw)
		}
	})
}

func (s *Subscriber) StartWithRSSI(callback ReportCallbackWithRSSI) error {
	return s.client.StartWithRSSI(callback)
}

func (s *Subscriber) Stop() error {
	return s.client.Stop()
}

func readFrame(conn net.Conn) (Response, error) {
	header := make([]byte, 6)
	if _, err := io.ReadFull(conn, header); err != nil {
		return Response{}, err
	}
	if header[0] != 'C' || header[1] != 'M' {
		return Response{}, ErrInvalidHeader
	}
	length := int(binary.LittleEndian.Uint16(header[4:6]))
	rest := make([]byte, length+1)
	if _, err := io.ReadFull(conn, rest); err != nil {
		return Response{}, err
	}
	return DecodeFrame(append(header, rest...))
}
