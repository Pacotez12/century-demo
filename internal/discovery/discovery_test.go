package discovery

import (
	"context"
	"encoding/hex"
	"errors"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"
)

func TestParseProcNetARP(t *testing.T) {
	input := `IP address       HW type     Flags       HW address            Mask     Device
10.10.60.13      0x1         0x2         46:3d:63:1e:29:52     *        enp2s0
10.42.0.1        0x1         0x0         00:00:00:00:00:00     *        enp2s0
192.168.1.1      0x1         0x2         AA:BB:CC:DD:EE:FF     *        wlp3s0
`
	got := ParseProcNetARP(input)
	if len(got) != 2 {
		t.Fatalf("expected 2 entries, got %d: %+v", len(got), got)
	}
	if got[0].IP != "10.10.60.13" || got[0].MAC != "46:3d:63:1e:29:52" || got[0].Iface != "enp2s0" {
		t.Errorf("unexpected entry 0: %+v", got[0])
	}
	if got[1].IP != "192.168.1.1" || got[1].MAC != "aa:bb:cc:dd:ee:ff" || got[1].Iface != "wlp3s0" {
		t.Errorf("unexpected entry 1: %+v", got[1])
	}
}

func TestParseIP6Neigh(t *testing.T) {
	input := `fe80::34ee:b13b:c3da:e09c dev enp2s0 lladdr 46:3d:63:1e:29:52 router STALE
fe80::2 dev enp2s0  FAILED
fe80::1 dev wlp3s0 lladdr 00:11:22:33:44:55 REACHABLE
`
	got := ParseIP6Neigh(input)
	if len(got) != 2 {
		t.Fatalf("expected 2 entries, got %d: %+v", len(got), got)
	}
	if got[0].IP != "fe80::34ee:b13b:c3da:e09c" || got[0].MAC != "46:3d:63:1e:29:52" || got[0].Iface != "enp2s0" {
		t.Errorf("unexpected entry 0: %+v", got[0])
	}
	if got[1].IP != "fe80::1" || got[1].MAC != "00:11:22:33:44:55" || got[1].Iface != "wlp3s0" {
		t.Errorf("unexpected entry 1: %+v", got[1])
	}
}

func TestParseWindowsARP(t *testing.T) {
	input := `
Interface: 10.10.60.251 --- 0xc
  Internet Address      Physical Address      Type
  10.10.60.13           46-3D-63-1E-29-52     dynamic
  10.10.60.255          ff-ff-ff-ff-ff-ff     static
  224.0.0.22            01-00-5e-00-00-16     static
`
	got := ParseWindowsARP(input)
	if len(got) != 3 {
		t.Fatalf("expected 3 entries, got %d: %+v", len(got), got)
	}
	if got[0].IP != "10.10.60.13" || got[0].MAC != "46:3d:63:1e:29:52" {
		t.Errorf("unexpected entry 0: %+v", got[0])
	}
}

func TestDiscover_KnownSweepAndCableLinux(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()

	_, portStr, _ := net.SplitHostPort(ln.Addr().String())
	_ = portStr

	var dialedMu sync.Mutex
	dialed := map[string]bool{}
	fakeDial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		dialedMu.Lock()
		dialed[addr] = true
		dialedMu.Unlock()
		return nil, errors.New("20058 must not be touched")
	}
	fakeHTTP := func(ctx context.Context, url string) ([]byte, error) {
		dialedMu.Lock()
		dialed[url] = true
		dialedMu.Unlock()
		if url == "http://10.10.60.13:80/eralink/api/gate/heartbeat_interval" || url == "http://10.10.60.20:80/eralink/api/gate/heartbeat_interval" {
			return []byte(`{"code":0}`), nil
		}
		return nil, errors.New("connection refused")
	}

	fakeIfaces := func() ([]IfaceInfo, error) {
		return []IfaceInfo{
			{Name: "lo", Flags: net.FlagUp | net.FlagLoopback, Addrs: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/8")}},
			{Name: "docker0", Flags: net.FlagUp, Addrs: []netip.Prefix{netip.MustParsePrefix("172.17.0.1/16")}},
			{Name: "br-abc", Flags: net.FlagUp, Addrs: []netip.Prefix{netip.MustParsePrefix("172.18.0.1/16")}},
			{Name: "veth123", Flags: net.FlagUp, Addrs: []netip.Prefix{netip.MustParsePrefix("172.19.0.1/16")}},
			{Name: "tailscale0", Flags: net.FlagUp, Addrs: []netip.Prefix{netip.MustParsePrefix("100.64.0.1/32")}},
			{Name: "enp2s0", Flags: net.FlagUp, Addrs: []netip.Prefix{netip.MustParsePrefix("10.10.60.251/24")}},
		}, nil
	}

	fakeReadFile := func(path string) ([]byte, error) {
		if path == "/proc/net/arp" {
			return []byte("IP address       HW type     Flags       HW address            Mask     Device\n" +
				"10.10.60.13      0x1         0x2         46:3d:63:1e:29:52     *        enp2s0\n" +
				"10.42.0.99       0x1         0x2         46:3d:63:aa:bb:cc     *        enp2s0\n"), nil
		}
		return nil, errors.New("not found")
	}

	fakeRunCmd := func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name == "ip" && len(args) == 2 && args[0] == "-6" && args[1] == "neigh" {
			return []byte("fe80::34ee:b13b:c3da:e09c dev enp2s0 lladdr 46:3d:63:1e:29:52 router STALE\n" +
				"fe80::1111 dev enp2s0 lladdr 46:3d:63:dd:ee:ff STALE\n"), nil
		}
		return nil, errors.New("unexpected command")
	}

	got, err := Discover(context.Background(), Options{
		Known:        []string{"10.10.60.13"},
		GOOS:         "linux",
		Dial:         fakeDial,
		HTTPGet:      fakeHTTP,
		Interfaces:   fakeIfaces,
		ReadFile:     fakeReadFile,
		RunCmd:       fakeRunCmd,
		QueryLLMNR:   func(context.Context, string) ([]string, error) { return nil, nil },
		KnownTimeout: 400 * time.Millisecond,
		SweepTimeout: 300 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("Discover error: %v", err)
	}

	// Should NOT dial filtered interfaces or host's own IP.
	if dialed["http://172.17.0.2:80/eralink/api/gate/heartbeat_interval"] || dialed["http://172.18.0.2:80/eralink/api/gate/heartbeat_interval"] || dialed["http://172.19.0.2:80/eralink/api/gate/heartbeat_interval"] || dialed["http://100.64.0.2:80/eralink/api/gate/heartbeat_interval"] {
		t.Errorf("probed filtered interface subnet")
	}
	if dialed["http://10.10.60.251:80/eralink/api/gate/heartbeat_interval"] {
		t.Errorf("probed own interface IP")
	}
	if !dialed["http://10.10.60.1:80/eralink/api/gate/heartbeat_interval"] || !dialed["http://10.10.60.254:80/eralink/api/gate/heartbeat_interval"] {
		t.Errorf("expected /24 sweep to include .1 and .254")
	}

	byIP := map[string]Found{}
	for _, f := range got {
		byIP[f.IP] = f
	}

	if f, ok := byIP["10.10.60.13"]; !ok || !f.Reachable || f.Source != "conocida" || f.MAC != "46:3d:63:1e:29:52" || f.Iface != "enp2s0" {
		t.Errorf("unexpected known entry: %+v (ok=%v)", f, ok)
	}
	if f, ok := byIP["10.10.60.20"]; !ok || !f.Reachable || f.Source != "barrido" || f.Iface != "enp2s0" {
		t.Errorf("unexpected sweep entry: %+v (ok=%v)", f, ok)
	}
	if f, ok := byIP["10.42.0.99"]; !ok || f.Reachable || f.Source != "cable" || f.MAC != "46:3d:63:aa:bb:cc" || f.Iface != "enp2s0" {
		t.Errorf("unexpected cable IPv4 entry: %+v (ok=%v)", f, ok)
	}
	if f, ok := byIP["fe80::1111"]; !ok || f.Reachable || f.Source != "cable" || f.MAC != "46:3d:63:dd:ee:ff" || f.Iface != "enp2s0" {
		t.Errorf("unexpected cable IPv6 entry: %+v (ok=%v)", f, ok)
	}
	// 46:3d:63:1e:29:52 is already reachable at 10.10.60.13, so its IPv6 neighbor must NOT be added as cable.
	if _, ok := byIP["fe80::34ee:b13b:c3da:e09c"]; ok {
		t.Errorf("duplicate cable entry added for already-reachable MAC")
	}
}

func TestDiscover_CableWindows(t *testing.T) {
	fakeDial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		return nil, errors.New("refused")
	}
	fakeIfaces := func() ([]IfaceInfo, error) {
		return []IfaceInfo{
			{Name: "Ethernet", Flags: net.FlagUp, Addrs: []netip.Prefix{netip.MustParsePrefix("10.42.0.1/24")}},
		}, nil
	}
	fakeRunCmd := func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name == "arp" && len(args) == 1 && args[0] == "-a" {
			return []byte("Interface: 10.42.0.1 --- 0xc\n  Internet Address      Physical Address      Type\n  10.10.60.13           46-3d-63-1e-29-52     dynamic\n"), nil
		}
		return nil, errors.New("unexpected command")
	}

	got, err := Discover(context.Background(), Options{
		GOOS:       "windows",
		Dial:       fakeDial,
		Interfaces: fakeIfaces,
		RunCmd:     fakeRunCmd,
		QueryLLMNR: func(context.Context, string) ([]string, error) { return nil, nil },
	})
	if err != nil {
		t.Fatalf("Discover error: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("expected 1 cable device, got %+v", got)
	}
	if got[0].IP != "10.10.60.13" || got[0].MAC != "46:3d:63:1e:29:52" || got[0].Reachable || got[0].Source != "cable" {
		t.Errorf("unexpected windows cable device: %+v", got[0])
	}
}

func TestParseLLMNRResponse_RealHex(t *testing.T) {
	rawHex := "001c800000010001000000000b6c696e61726f2d616c697000001c0001c00c001c00010000001e0010fe8000000000000034eeb13bc3dae09c"
	pkt, err := hex.DecodeString(rawHex)
	if err != nil {
		t.Fatal(err)
	}
	addrs, err := ParseLLMNRResponse(pkt)
	if err != nil {
		t.Fatalf("ParseLLMNRResponse error: %v", err)
	}
	if len(addrs) != 1 || addrs[0] != "fe80::34ee:b13b:c3da:e09c" {
		t.Fatalf("got %v, want [fe80::34ee:b13b:c3da:e09c]", addrs)
	}
}

func TestBuildLLMNRQuery(t *testing.T) {
	q := BuildLLMNRQuery(0x001c, "linaro-alip")
	wantHex := "001c000000010000000000000b6c696e61726f2d616c697000001c0001"
	if gotHex := hex.EncodeToString(q); gotHex != wantHex {
		t.Fatalf("query hex = %s, want %s", gotHex, wantHex)
	}
}

func TestParseWindowsIP6Neighbors(t *testing.T) {
	input := `
Interface 12: Ethernet

Internet Address                              Physical Address   Type
--------------------------------------------  -----------------  -----------
fe80::34ee:b13b:c3da:e09c                     46-3d-63-1e-29-52  Stale
ff02::1                                       33-33-00-00-00-01  Permanent
`
	got := ParseWindowsIP6Neighbors(input)
	if len(got) != 2 {
		t.Fatalf("expected 2 entries, got %+v", got)
	}
	if got[0].IP != "fe80::34ee:b13b:c3da:e09c" || got[0].MAC != "46:3d:63:1e:29:52" || got[0].Iface != "Ethernet" {
		t.Errorf("unexpected entry 0: %+v", got[0])
	}
}

func TestDiscover_LLMNR_Cable(t *testing.T) {
	fakeDial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		return nil, errors.New("refused")
	}
	fakeIfaces := func() ([]IfaceInfo, error) {
		return []IfaceInfo{
			{Name: "enp2s0", Flags: net.FlagUp, Addrs: []netip.Prefix{netip.MustParsePrefix("10.42.0.1/24")}},
		}, nil
	}
	fakeRunCmd := func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name == "ip" && len(args) == 2 && args[0] == "-6" && args[1] == "neigh" {
			return []byte("fe80::34ee:b13b:c3da:e09c dev enp2s0 lladdr 46:3d:63:1e:29:52 router STALE\n"), nil
		}
		return nil, errors.New("unexpected")
	}
	fakeLLMNR := func(ctx context.Context, iface string) ([]string, error) {
		if iface == "enp2s0" {
			return []string{"fe80::34ee:b13b:c3da:e09c"}, nil
		}
		return nil, nil
	}

	got, err := Discover(context.Background(), Options{
		GOOS:       "linux",
		Dial:       fakeDial,
		Interfaces: fakeIfaces,
		ReadFile:   func(string) ([]byte, error) { return nil, errors.New("no arp") },
		RunCmd:     fakeRunCmd,
		QueryLLMNR: fakeLLMNR,
	})
	if err != nil {
		t.Fatalf("Discover error: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("expected 1 device, got %+v", got)
	}
	f := got[0]
	if f.IP != "" || f.IPv6 != "fe80::34ee:b13b:c3da:e09c" || f.MAC != "46:3d:63:1e:29:52" || f.Iface != "enp2s0" || f.Reachable || f.Source != "cable" {
		t.Errorf("unexpected LLMNR cable device: %+v", f)
	}
}

func TestDiscover_LLMNRWithoutMACSkippedWhenIfaceAlreadyHasReachableCentury(t *testing.T) {
	got, err := Discover(context.Background(), Options{
		GOOS:  "linux",
		Known: []string{"10.10.60.13"},
		Dial:  func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("refused") },
		HTTPGet: func(_ context.Context, url string) ([]byte, error) {
			if url == "http://10.10.60.13:80/eralink/api/gate/heartbeat_interval" {
				return []byte(`{"code":0}`), nil
			}
			return nil, errors.New("refused")
		},
		Interfaces: func() ([]IfaceInfo, error) {
			return []IfaceInfo{{Name: "wlp3s0", Flags: net.FlagUp, Addrs: []netip.Prefix{netip.MustParsePrefix("10.10.60.250/24")}}}, nil
		},
		ReadFile: func(string) ([]byte, error) {
			return []byte("IP address HW type Flags HW address Mask Device\n10.10.60.13 0x1 0x2 46:3d:63:1e:29:52 * wlp3s0\n"), nil
		},
		RunCmd: func(context.Context, string, ...string) ([]byte, error) { return nil, nil },
		QueryLLMNR: func(_ context.Context, iface string) ([]string, error) {
			return []string{"2803:2a00::478:af96"}, nil
		},
		SweepTimeout: time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].IP != "10.10.60.13" {
		t.Fatalf("esperaba solo la Century alcanzable, got %+v", got)
	}
}
