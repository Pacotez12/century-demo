package cm

import (
	"bytes"
	"errors"
	"testing"
)

func TestEncodeRequestUsesBigEndianLengthAndPayloadBCC(t *testing.T) {
	got := EncodeRequest(0x56, []byte{0x01, 0xee, 0x02})
	want := []byte{0x43, 0x4d, 0x56, 0x00, 0x00, 0x03, 0x01, 0xee, 0x02, 0xed}
	if !bytes.Equal(got, want) {
		t.Fatalf("frame = %x, want %x", got, want)
	}
}

func TestDecodeResponseUsesLittleEndianLength(t *testing.T) {
	frame := EncodeResponse(0x56, []byte{0x01, 0xee, 0x02})
	response, err := DecodeFrame(frame)
	if err != nil {
		t.Fatal(err)
	}
	if response.Opcode != 0x56 || !bytes.Equal(response.Payload, []byte{0x01, 0xee, 0x02}) {
		t.Fatalf("response = %#v", response)
	}
}

func TestDecodeFrameRejectsBadBCCAndLength(t *testing.T) {
	frame := EncodeResponse(0x31, []byte{0x01})
	frame[len(frame)-1] ^= 0xff
	if !errors.Is(mustDecodeError(frame), ErrInvalidBCC) {
		t.Fatalf("bad BCC error = %v", mustDecodeError(frame))
	}
	frame = EncodeResponse(0x31, []byte{0x01})
	frame[4] = 0x02
	if !errors.Is(mustDecodeError(frame), ErrInvalidLength) {
		t.Fatalf("bad length error = %v", mustDecodeError(frame))
	}
}

func mustDecodeError(frame []byte) error {
	_, err := DecodeFrame(frame)
	return err
}
