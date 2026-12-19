package adb

import (
	"context"
	"net"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestGetNetworkRealOutput(t *testing.T) {
	const nmcliOut = "ipv4.method:manual\n" +
		"ipv4.addresses:10.10.60.13/24\n" +
		"ipv4.gateway:10.10.60.254\n" +
		"ipv4.dns:1.1.1.1,8.8.8.8\n" +
		"connection.id:eth0\n"
	const macOut = "46:3d:63:1e:29:52\n"

	srv := startFakeADBServer(t, func(cmd string) [][]byte {
		switch {
		case strings.Contains(cmd, "nmcli"):
			return [][]byte{[]byte(nmcliOut)}
		case strings.Contains(cmd, "/sys/class/net/eth0/address"):
			return [][]byte{[]byte(macOut)}
		default:
			return nil
		}
	})

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	conn, err := Dial(ctx, srv.addr())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()

	cfg, err := GetNetwork(ctx, conn)
	if err != nil {
		t.Fatalf("GetNetwork: %v", err)
	}

	want := NetworkConfig{
		Method:  "manual",
		IP:      "10.10.60.13",
		Prefix:  24,
		Gateway: "10.10.60.254",
		DNS:     []string{"1.1.1.1", "8.8.8.8"},
		MAC:     "46:3d:63:1e:29:52",
	}
	if !reflect.DeepEqual(cfg, want) {
		t.Fatalf("got %+v, want %+v", cfg, want)
	}
}

func TestGetNetworkDHCP(t *testing.T) {
	const nmcliOut = "ipv4.method:auto\n" +
		"ipv4.addresses:\n" +
		"ipv4.gateway:\n" +
		"ipv4.dns:\n" +
		"connection.id:eth0\n"
	const macOut = "46:3d:63:1e:29:52\n"

	srv := startFakeADBServer(t, func(cmd string) [][]byte {
		if strings.Contains(cmd, "nmcli") {
			return [][]byte{[]byte(nmcliOut)}
		}
		return [][]byte{[]byte(macOut)}
	})

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	conn, err := Dial(ctx, srv.addr())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()

	cfg, err := GetNetwork(ctx, conn)
	if err != nil {
		t.Fatalf("GetNetwork: %v", err)
	}

	if cfg.Method != "auto" || cfg.IP != "" || cfg.Prefix != 0 || cfg.Gateway != "" || len(cfg.DNS) != 0 || cfg.MAC != "46:3d:63:1e:29:52" {
		t.Fatalf("unexpected DHCP config: %+v", cfg)
	}
}

func TestSetNetworkManualExactCommand(t *testing.T) {
	srv := startFakeADBServer(t, nil)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	conn, err := Dial(ctx, srv.addr())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()

	cfg := NetworkConfig{
		Method:  "manual",
		IP:      "10.10.60.13",
		Prefix:  24,
		Gateway: "10.10.60.254",
		DNS:     []string{"1.1.1.1", "8.8.8.8"},
	}
	if err := SetNetwork(ctx, conn, cfg); err != nil {
		t.Fatalf("SetNetwork: %v", err)
	}

	cmds := srv.recordedCommands()
	if len(cmds) != 1 {
		t.Fatalf("expected 1 command, got %d: %v", len(cmds), cmds)
	}
	want := `systemd-run --on-active=2 /bin/sh -c "nmcli con mod eth0 ipv4.method manual ipv4.addresses 10.10.60.13/24 ipv4.gateway 10.10.60.254 ipv4.dns '1.1.1.1,8.8.8.8' && nmcli con up eth0"`
	if cmds[0] != want {
		t.Fatalf("command = %q, want %q", cmds[0], want)
	}
}

func TestSetNetworkDHCPExactCommand(t *testing.T) {
	srv := startFakeADBServer(t, nil)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	conn, err := Dial(ctx, srv.addr())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()

	if err := SetNetwork(ctx, conn, NetworkConfig{Method: "dhcp"}); err != nil {
		t.Fatalf("SetNetwork dhcp: %v", err)
	}

	cmds := srv.recordedCommands()
	if len(cmds) != 1 {
		t.Fatalf("expected 1 command, got %d", len(cmds))
	}
	want := `systemd-run --on-active=2 /bin/sh -c "nmcli con mod eth0 ipv4.method auto ipv4.addresses '' ipv4.gateway '' ipv4.dns '' && nmcli con up eth0"`
	if cmds[0] != want {
		t.Fatalf("command = %q, want %q", cmds[0], want)
	}
}

func TestSetNetworkValidationRejectsMaliciousAndInvalid(t *testing.T) {
	srv := startFakeADBServer(t, nil)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	conn, err := Dial(ctx, srv.addr())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()

	cases := []struct {
		name string
		cfg  NetworkConfig
	}{
		{
			name: "shell injection in IP",
			cfg:  NetworkConfig{Method: "manual", IP: "1.2.3.4; reboot", Prefix: 24, Gateway: "1.2.3.1"},
		},
		{
			name: "prefix 33",
			cfg:  NetworkConfig{Method: "manual", IP: "10.10.60.13", Prefix: 33, Gateway: "10.10.60.254"},
		},
		{
			name: "prefix 0",
			cfg:  NetworkConfig{Method: "manual", IP: "10.10.60.13", Prefix: 0, Gateway: "10.10.60.254"},
		},
		{
			name: "gateway outside subnet",
			cfg:  NetworkConfig{Method: "manual", IP: "10.10.60.13", Prefix: 24, Gateway: "10.10.61.1"},
		},
		{
			name: "ipv6 address",
			cfg:  NetworkConfig{Method: "manual", IP: "fe80::1", Prefix: 24, Gateway: "fe80::2"},
		},
		{
			name: "shell injection in DNS",
			cfg:  NetworkConfig{Method: "manual", IP: "10.10.60.13", Prefix: 24, Gateway: "10.10.60.254", DNS: []string{"8.8.8.8 && reboot"}},
		},
		{
			name: "unknown method",
			cfg:  NetworkConfig{Method: "static"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := SetNetwork(ctx, conn, tc.cfg); err == nil {
				t.Fatalf("expected validation error for %s, got nil", tc.name)
			}
		})
	}

	if cmds := srv.recordedCommands(); len(cmds) != 0 {
		t.Fatalf("invalid configs must not execute shell commands, got: %v", cmds)
	}
}

func TestRestartExactCommand(t *testing.T) {
	srv := startFakeADBServer(t, nil)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	conn, err := Dial(ctx, srv.addr())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()

	if err := Restart(ctx, conn); err != nil {
		t.Fatalf("Restart: %v", err)
	}

	cmds := srv.recordedCommands()
	if len(cmds) != 1 {
		t.Fatalf("expected 1 command, got %d", len(cmds))
	}
	want := "reboot"
	if cmds[0] != want {
		t.Fatalf("command = %q, want %q", cmds[0], want)
	}
}

func TestRestartConnectionDropIsSuccess(t *testing.T) {
	for _, reset := range []bool{false, true} {
		name := "EOF"
		if reset {
			name = "RST"
		}
		t.Run(name, func(t *testing.T) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()

			done := make(chan struct{})
			go func() {
				defer close(done)
				c, err := ln.Accept()
				if err != nil {
					return
				}
				if _, err := readFakePacket(c); err != nil {
					_ = c.Close()
					return
				}
				_ = writeFakePacket(c, testCmdCNXN, 0x01000000, 256*1024, []byte("device::\x00"))
				if _, err := readFakePacket(c); err != nil {
					_ = c.Close()
					return
				}
				if reset {
					if tc, ok := c.(*net.TCPConn); ok {
						_ = tc.SetLinger(0)
					}
				}
				_ = c.Close()
			}()

			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()

			conn, err := Dial(ctx, ln.Addr().String())
			if err != nil {
				t.Fatalf("Dial: %v", err)
			}
			defer conn.Close()

			if err := Restart(ctx, conn); err != nil {
				t.Fatalf("Restart should treat %s as success, got: %v", name, err)
			}
			<-done
		})
	}
}
