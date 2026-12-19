package localnet

import (
	"context"
	"errors"
	"net"
	"reflect"
	"strings"
	"testing"
)

func fakeIfaces(names ...string) func() ([]net.Interface, error) {
	return func() ([]net.Interface, error) {
		out := make([]net.Interface, 0, len(names))
		for i, n := range names {
			out = append(out, net.Interface{Index: i + 1, Name: n, Flags: net.FlagUp})
		}
		return out, nil
	}
}

func TestManager_AddAndRemoveAddress_Linux(t *testing.T) {
	var calls [][]string
	m := &Manager{
		GOOS:       "linux",
		Interfaces: fakeIfaces("enp2s0", "wlp3s0"),
		RunCmd: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			calls = append(calls, append([]string{name}, args...))
			return nil, nil
		},
	}

	if err := m.AddAddress(context.Background(), "enp2s0", "10.10.60.251", 24); err != nil {
		t.Fatalf("AddAddress error: %v", err)
	}
	if err := m.RemoveAddress(context.Background(), "enp2s0", "10.10.60.251", 24); err != nil {
		t.Fatalf("RemoveAddress error: %v", err)
	}

	want := [][]string{
		{"nmcli", "dev", "modify", "enp2s0", "+ipv4.addresses", "10.10.60.251/24"},
		{"nmcli", "dev", "modify", "enp2s0", "-ipv4.addresses", "10.10.60.251/24"},
	}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls = %#v, want %#v", calls, want)
	}
}

func TestManager_AddAndRemoveAddress_Windows(t *testing.T) {
	var calls [][]string
	m := &Manager{
		GOOS:       "windows",
		Interfaces: fakeIfaces("Ethernet 2"),
		RunCmd: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			calls = append(calls, append([]string{name}, args...))
			return nil, nil
		},
	}

	if err := m.AddAddress(context.Background(), "Ethernet 2", "10.10.60.251", 24); err != nil {
		t.Fatalf("AddAddress error: %v", err)
	}
	if err := m.RemoveAddress(context.Background(), "Ethernet 2", "10.10.60.251", 24); err != nil {
		t.Fatalf("RemoveAddress error: %v", err)
	}

	want := [][]string{
		{"netsh", "interface", "ipv4", "add", "address", "name=Ethernet 2", "10.10.60.251", "255.255.255.0"},
		{"netsh", "interface", "ipv4", "delete", "address", "name=Ethernet 2", "10.10.60.251"},
	}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls = %#v, want %#v", calls, want)
	}
}

func TestManager_WindowsPermissionError(t *testing.T) {
	m := &Manager{
		GOOS:       "windows",
		Interfaces: fakeIfaces("Ethernet"),
		RunCmd: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return []byte("The requested operation requires elevation (Run as administrator)."), errors.New("exit status 1")
		},
	}

	err := m.AddAddress(context.Background(), "Ethernet", "10.10.60.251", 24)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	wantMsg := "No tengo permiso para cambiar la placa. Abrí la demo como administrador."
	if !strings.Contains(err.Error(), wantMsg) {
		t.Fatalf("error = %q, want substring %q", err.Error(), wantMsg)
	}
}

func TestManager_ValidationRejectsInvalidInputs(t *testing.T) {
	called := false
	m := &Manager{
		GOOS:       "linux",
		Interfaces: fakeIfaces("enp2s0"),
		RunCmd: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			called = true
			return nil, nil
		},
	}

	cases := []struct {
		name   string
		iface  string
		ip     string
		prefix int
	}{
		{"unknown iface", "eth99", "10.10.60.251", 24},
		{"empty iface", "", "10.10.60.251", 24},
		{"shell injection iface", "enp2s0; rm -rf /", "10.10.60.251", 24},
		{"invalid ip", "enp2s0", "999.999.999.999", 24},
		{"ipv6 rejected", "enp2s0", "fe80::1", 24},
		{"prefix too low", "enp2s0", "10.10.60.251", 0},
		{"prefix too high", "enp2s0", "10.10.60.251", 33},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := m.AddAddress(context.Background(), tc.iface, tc.ip, tc.prefix); err == nil {
				t.Errorf("AddAddress(%q, %q, %d) expected error, got nil", tc.iface, tc.ip, tc.prefix)
			}
			if err := m.RemoveAddress(context.Background(), tc.iface, tc.ip, tc.prefix); err == nil {
				t.Errorf("RemoveAddress(%q, %q, %d) expected error, got nil", tc.iface, tc.ip, tc.prefix)
			}
		})
	}
	if called {
		t.Fatalf("RunCmd should not be called on invalid inputs")
	}
}

func TestSuggestAddress(t *testing.T) {
	cases := []struct {
		deviceIP string
		prefix   int
		want     string
		wantErr  bool
	}{
		{"10.10.60.13", 24, "10.10.60.251", false},
		{"10.10.60.251", 24, "10.10.60.250", false},
		{"192.168.1.5", 24, "192.168.1.251", false},
		{"10.10.60.1", 29, "10.10.60.6", false},
		{"invalid", 24, "", true},
		{"fe80::1", 64, "", true},
		{"10.10.60.13", 32, "", true},
	}
	for _, tc := range cases {
		got, err := SuggestAddress(tc.deviceIP, tc.prefix)
		if tc.wantErr {
			if err == nil {
				t.Errorf("SuggestAddress(%q, %d) expected error, got %q", tc.deviceIP, tc.prefix, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("SuggestAddress(%q, %d) unexpected error: %v", tc.deviceIP, tc.prefix, err)
			continue
		}
		if got != tc.want {
			t.Errorf("SuggestAddress(%q, %d) = %q, want %q", tc.deviceIP, tc.prefix, got, tc.want)
		}
	}
}
