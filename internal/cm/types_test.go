package cm

import (
	"reflect"
	"testing"
	"time"
)

func TestDecodeRealPayloads(t *testing.T) {
	cases := []struct {
		name string
		op   byte
		data []byte
		want any
	}{
		{"version", 0x31, []byte("V3.1.19"), "V3.1.19"},
		{"device code", 0x50, []byte("001"), "001"},
		{"warehouse code", 0x51, []byte("001"), "001"},
		{"device name", 0x60, []byte("Ci-S43G"), "Ci-S43G"},
		{"address", 0x52, []byte{3, 5}, DeviceAddress{High: 3, Low: 5}},
		{"work mode", 0x53, []byte{0}, WorkMode(0)},
		{"alarm compare", 0x5a, []byte{0}, AlarmCompare(0)},
		{"alarm unit", 0x63, []byte{0}, AlarmUnit(0)},
		{"rssi", 0x56, []byte{1, 0xee, 2}, RSSIFilter{Enabled: true, Threshold: 750}},
		{"union alarm", 0x57, []byte{1}, UnionAlarmMode(1)},
		{"beep", 0x58, []byte{2, 1, 1, 1}, BeepLight{Mode: 2, ActiveTick: 1, ActiveTime: 1, StopTick: 1}},
		{"infrared inputs", 0x62, []byte{5}, InfraredInputs(5)},
		{"volume", 0x61, []byte{2}, BeepVolume(2)},
		{"relay", 0x59, []byte{0}, RelayAlarm(0)},
		{"standalone", 0x5c, []byte{0}, StandaloneMode(0)},
		{"match list", 0x5d, []byte{0}, MatchListType(0)},
		{"people", 0x54, []byte{0, 0, 0, 0, 0, 0, 0, 0}, PeopleTraffic{}},
		{"infrared relay", 0x64, []byte{2}, InfraredRelayMode(2)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := DecodePayload(tc.op, tc.data)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("decoded = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestClockFixtureRoundTrip(t *testing.T) {
	want := time.Date(2026, time.December, 3, 2, 48, 35, 0, time.Local)
	got, err := DecodeClock([]byte{0x1a, 0x0c, 0x03, 0x02, 0x30, 0x23}, time.Local)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Equal(want) {
		t.Fatalf("clock = %s, want %s", got, want)
	}
	encoded, err := EncodeClock(want)
	if err != nil {
		t.Fatal(err)
	}
	if string(encoded) != string([]byte{0x1a, 0x0c, 0x03, 0x02, 0x30, 0x23}) {
		t.Fatalf("clock bytes = %x", encoded)
	}
}

func TestAntennaRoundTrip(t *testing.T) {
	want := []Antenna{{Enabled: true, DwellMS: 1000, PowerTenths: 330}, {DwellMS: 1000, PowerTenths: 230}}
	data, err := EncodeAntennas(want)
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeAntennas(data)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("antennas = %#v, want %#v", got, want)
	}
}

func TestSetPayloadsRoundTripThroughTheirGetDecoders(t *testing.T) {
	cases := []struct {
		name string
		get  byte
		data []byte
	}{
		{"work mode", 0x53, EncodeWorkMode(WorkMode(1))},
		{"alarm compare", 0x5a, EncodeAlarmCompare(AlarmCompare(1))},
		{"alarm unit", 0x63, EncodeAlarmUnit(AlarmUnit(2))},
		{"rssi", 0x56, EncodeRSSIFilter(RSSIFilter{Enabled: true, Threshold: 750})},
		{"union alarm", 0x57, EncodeUnionAlarmMode(UnionAlarmMode(1))},
		{"beep", 0x58, EncodeBeepLight(BeepLight{Mode: 2, ActiveTick: 1, ActiveTime: 2, StopTick: 3})},
		{"volume", 0x61, EncodeBeepVolume(BeepVolume(3))},
		{"relay", 0x59, EncodeRelayAlarm(RelayAlarm(1))},
		{"standalone", 0x5c, EncodeStandaloneMode(StandaloneMode(1))},
		{"match list", 0x5d, EncodeMatchListType(MatchListType(1))},
		{"infrared relay", 0x64, EncodeInfraredRelayMode(InfraredRelayMode(2))},
		{"address", 0x52, EncodeDeviceAddress(DeviceAddress{High: 3, Low: 5})},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := DecodePayload(tc.get, tc.data); err != nil {
				t.Fatal(err)
			}
		})
	}
}
