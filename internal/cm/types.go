package cm

import (
	"encoding/binary"
	"fmt"
	"time"
)

type Antenna struct {
	Enabled     bool   `json:"enabled"`
	DwellMS     uint32 `json:"dwell_ms"`
	PowerTenths uint32 `json:"power_tenths"`
}

type DeviceAddress struct {
	High byte `json:"high"`
	Low  byte `json:"low"`
}
type WorkMode byte
type AlarmCompare byte
type AlarmUnit byte
type UnionAlarmMode byte
type InfraredInputs byte
type BeepVolume byte
type RelayAlarm byte
type StandaloneMode byte
type MatchListType byte
type InfraredRelayMode byte

type RSSIFilter struct {
	Enabled   bool   `json:"enabled"`
	Threshold uint16 `json:"threshold"`
}

type BeepLight struct {
	Mode       byte `json:"mode"`
	ActiveTick byte `json:"active_tick"`
	ActiveTime byte `json:"active_time"`
	StopTick   byte `json:"stop_tick"`
}

type PeopleTraffic struct {
	In  uint32 `json:"in"`
	Out uint32 `json:"out"`
}

func DecodePayload(opcode byte, payload []byte) (any, error) {
	switch opcode {
	case 0x31, 0x50, 0x51, 0x60:
		return stringValue(payload)
	case 0x52:
		return decodeDeviceAddress(payload)
	case 0x55:
		return DecodeAntennas(payload)
	case 0x53:
		return decodeByte(payload, "modo de trabajo", func(v byte) any { return WorkMode(v) })
	case 0x5a:
		return decodeByte(payload, "comparación de alarma", func(v byte) any { return AlarmCompare(v) })
	case 0x63:
		return decodeByte(payload, "unidad de alarma", func(v byte) any { return AlarmUnit(v) })
	case 0x56:
		return decodeRSSIFilter(payload)
	case 0x57:
		return decodeByte(payload, "modo de alarma unificada", func(v byte) any { return UnionAlarmMode(v) })
	case 0x58:
		return decodeBeepLight(payload)
	case 0x62:
		return decodeByte(payload, "entradas infrarrojas", func(v byte) any { return InfraredInputs(v) })
	case 0x61:
		return decodeByte(payload, "volumen", func(v byte) any { return BeepVolume(v) })
	case 0x59:
		return decodeByte(payload, "relé de alarma", func(v byte) any { return RelayAlarm(v) })
	case 0x5b:
		if len(payload) == 0 {
			return nil, ErrUnsupported
		}
	case 0x5c:
		return decodeByte(payload, "modo autónomo", func(v byte) any { return StandaloneMode(v) })
	case 0x5d:
		return decodeByte(payload, "tipo de lista", func(v byte) any { return MatchListType(v) })
	case 0x5f:
		return DecodeClock(payload, time.Local)
	case 0x54:
		return decodePeopleTraffic(payload)
	case 0x64:
		return decodeByte(payload, "modo de relé infrarrojo", func(v byte) any { return InfraredRelayMode(v) })
	}
	return nil, fmt.Errorf("cm: opcode 0x%02x no tiene decodificador", opcode)
}

func DecodeAntennas(payload []byte) ([]Antenna, error) {
	if len(payload) == 0 || len(payload)%12 != 0 || len(payload)/12 > 8 {
		return nil, fmt.Errorf("cm: antenas: longitud %d inválida", len(payload))
	}
	result := make([]Antenna, len(payload)/12)
	for i := range result {
		offset := i * 12
		result[i] = Antenna{
			Enabled:     binary.BigEndian.Uint32(payload[offset:offset+4]) != 0,
			DwellMS:     binary.BigEndian.Uint32(payload[offset+4 : offset+8]),
			PowerTenths: binary.BigEndian.Uint32(payload[offset+8 : offset+12]),
		}
	}
	return result, nil
}

func EncodeAntennas(antennas []Antenna) ([]byte, error) {
	if len(antennas) == 0 || len(antennas) > 8 {
		return nil, fmt.Errorf("cm: antenas: cantidad %d inválida", len(antennas))
	}
	result := make([]byte, len(antennas)*12)
	for i, antenna := range antennas {
		offset := i * 12
		if antenna.Enabled {
			binary.BigEndian.PutUint32(result[offset:offset+4], 1)
		}
		binary.BigEndian.PutUint32(result[offset+4:offset+8], antenna.DwellMS)
		binary.BigEndian.PutUint32(result[offset+8:offset+12], antenna.PowerTenths)
	}
	return result, nil
}

func DecodeClock(payload []byte, location *time.Location) (time.Time, error) {
	if len(payload) != 6 {
		return time.Time{}, fmt.Errorf("cm: reloj: se esperaban 6 bytes, llegaron %d", len(payload))
	}
	year := 2000 + int(payload[0])
	month := int(payload[1])
	day := int(payload[2])
	hour := int(payload[3])
	minute := int(payload[4])
	second := int(payload[5])
	if month < 1 || month > 12 || day < 1 || day > 31 || hour > 23 || minute > 59 || second > 59 {
		return time.Time{}, fmt.Errorf("cm: reloj: fecha u hora inválida (%04d-%02d-%02d %02d:%02d:%02d)", year, month, day, hour, minute, second)
	}
	if location == nil {
		location = time.Local
	}
	t := time.Date(year, time.Month(month), day, hour, minute, second, 0, location)
	if t.Year() != year || int(t.Month()) != month || t.Day() != day || t.Hour() != hour || t.Minute() != minute || t.Second() != second {
		return time.Time{}, fmt.Errorf("cm: reloj: fecha inválida (%04d-%02d-%02d %02d:%02d:%02d)", year, month, day, hour, minute, second)
	}
	return t, nil
}

func EncodeClock(value time.Time) ([]byte, error) {
	if value.Year() < 2000 || value.Year() > 2255 {
		return nil, fmt.Errorf("cm: reloj: año %d fuera de rango", value.Year())
	}
	return []byte{byte(value.Year() - 2000), byte(value.Month()), byte(value.Day()), byte(value.Hour()), byte(value.Minute()), byte(value.Second())}, nil
}

func EncodeDeviceAddress(value DeviceAddress) []byte         { return []byte{value.High, value.Low} }
func EncodeWorkMode(value WorkMode) []byte                   { return []byte{byte(value)} }
func EncodeAlarmCompare(value AlarmCompare) []byte           { return []byte{byte(value)} }
func EncodeAlarmUnit(value AlarmUnit) []byte                 { return []byte{byte(value)} }
func EncodeUnionAlarmMode(value UnionAlarmMode) []byte       { return []byte{byte(value)} }
func EncodeInfraredInputs(value InfraredInputs) []byte       { return []byte{byte(value)} }
func EncodeBeepVolume(value BeepVolume) []byte               { return []byte{byte(value)} }
func EncodeRelayAlarm(value RelayAlarm) []byte               { return []byte{byte(value)} }
func EncodeStandaloneMode(value StandaloneMode) []byte       { return []byte{byte(value)} }
func EncodeMatchListType(value MatchListType) []byte         { return []byte{byte(value)} }
func EncodeInfraredRelayMode(value InfraredRelayMode) []byte { return []byte{byte(value)} }

// El hardware real Century Ci-S43G (V3.1.19) es asimétrico: SET (0x76) acepta BigEndian
// y GET (0x56) devuelve LittleEndian (ej. 01 ee 02 = 750). No cambiar sin validar en equipo real.
func EncodeRSSIFilter(value RSSIFilter) []byte {
	result := []byte{0, 0, 0}
	if value.Enabled {
		result[0] = 1
	}
	binary.BigEndian.PutUint16(result[1:], value.Threshold)
	return result
}

func EncodeBeepLight(value BeepLight) []byte {
	return []byte{value.Mode, value.ActiveTick, value.ActiveTime, value.StopTick}
}

func EncodePeopleTraffic(value PeopleTraffic) []byte {
	result := make([]byte, 8)
	binary.BigEndian.PutUint32(result[0:4], value.In)
	binary.BigEndian.PutUint32(result[4:8], value.Out)
	return result
}

func decodeByte(payload []byte, name string, makeValue func(byte) any) (any, error) {
	if len(payload) != 1 {
		return nil, fmt.Errorf("cm: %s: se esperaba 1 byte, llegaron %d", name, len(payload))
	}
	return makeValue(payload[0]), nil
}

func stringValue(payload []byte) (string, error) { return string(payload), nil }

func decodeDeviceAddress(payload []byte) (DeviceAddress, error) {
	if len(payload) != 2 {
		return DeviceAddress{}, fmt.Errorf("cm: dirección: se esperaban 2 bytes, llegaron %d", len(payload))
	}
	return DeviceAddress{High: payload[0], Low: payload[1]}, nil
}

func decodeRSSIFilter(payload []byte) (RSSIFilter, error) {
	if len(payload) != 3 {
		return RSSIFilter{}, fmt.Errorf("cm: filtro RSSI: se esperaban 3 bytes, llegaron %d", len(payload))
	}
	return RSSIFilter{Enabled: payload[0] != 0, Threshold: binary.LittleEndian.Uint16(payload[1:])}, nil
}

func decodeBeepLight(payload []byte) (BeepLight, error) {
	if len(payload) != 4 {
		return BeepLight{}, fmt.Errorf("cm: beep: se esperaban 4 bytes, llegaron %d", len(payload))
	}
	return BeepLight{Mode: payload[0], ActiveTick: payload[1], ActiveTime: payload[2], StopTick: payload[3]}, nil
}

func decodePeopleTraffic(payload []byte) (PeopleTraffic, error) {
	if len(payload) != 8 {
		return PeopleTraffic{}, fmt.Errorf("cm: personas: se esperaban 8 bytes, llegaron %d", len(payload))
	}
	return PeopleTraffic{In: binary.BigEndian.Uint32(payload[:4]), Out: binary.BigEndian.Uint32(payload[4:])}, nil
}
