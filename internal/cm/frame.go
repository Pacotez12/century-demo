package cm

import (
	"encoding/binary"
	"errors"
	"fmt"
)

var (
	ErrInvalidBCC    = errors.New("cm: BCC inválido")
	ErrInvalidLength = errors.New("cm: longitud de frame inválida")
	ErrInvalidHeader = errors.New("cm: cabecera inválida")
	ErrUnsupported   = errors.New("cm: operación no soportada por el equipo")
	ErrRedialTooSoon = errors.New("La Century no responde. Esperá unos segundos y reintentá.")
)

type Response struct {
	Opcode  byte
	Payload []byte
}

func EncodeRequest(opcode byte, payload []byte) []byte {
	frame := make([]byte, 7+len(payload))
	frame[0], frame[1], frame[2] = 'C', 'M', opcode
	binary.BigEndian.PutUint16(frame[4:6], uint16(len(payload)))
	copy(frame[6:], payload)
	frame[len(frame)-1] = xor(payload)
	return frame
}

func EncodeResponse(opcode byte, payload []byte) []byte {
	frame := make([]byte, 7+len(payload))
	frame[0], frame[1], frame[2] = 'C', 'M', opcode
	binary.LittleEndian.PutUint16(frame[4:6], uint16(len(payload)))
	copy(frame[6:], payload)
	frame[len(frame)-1] = xor(payload)
	return frame
}

func DecodeFrame(frame []byte) (Response, error) {
	if len(frame) < 7 || frame[0] != 'C' || frame[1] != 'M' {
		return Response{}, ErrInvalidHeader
	}
	length := int(binary.LittleEndian.Uint16(frame[4:6]))
	if len(frame) != 7+length {
		return Response{}, fmt.Errorf("%w: header=%d bytes=%d", ErrInvalidLength, length, len(frame))
	}
	payload := frame[6 : 6+length]
	if frame[len(frame)-1] != xor(payload) {
		return Response{}, ErrInvalidBCC
	}
	return Response{Opcode: frame[2], Payload: append([]byte(nil), payload...)}, nil
}

func xor(data []byte) byte {
	var result byte
	for _, value := range data {
		result ^= value
	}
	return result
}
