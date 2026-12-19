package adb

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strings"
	"syscall"
)

// NetworkConfig represents the eth0 IPv4 and MAC configuration of a Century reader.
type NetworkConfig struct {
	Method  string   `json:"method"`
	IP      string   `json:"ip"`
	Prefix  int      `json:"prefix"`
	Gateway string   `json:"gateway"`
	DNS     []string `json:"dns"`
	MAC     string   `json:"mac"`
}

// GetNetwork reads the current eth0 network configuration and MAC address via ADB shell.
func GetNetwork(ctx context.Context, conn *Conn) (NetworkConfig, error) {
	nmOut, err := conn.Shell(ctx, "nmcli -t -f ipv4.method,ipv4.addresses,ipv4.gateway,ipv4.dns,connection.id con show eth0")
	if err != nil {
		return NetworkConfig{}, err
	}
	macOut, err := conn.Shell(ctx, "cat /sys/class/net/eth0/address")
	if err != nil {
		return NetworkConfig{}, err
	}

	var cfg NetworkConfig
	for _, rawLine := range strings.Split(nmOut, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.TrimSpace(parts[0])
		val := strings.TrimSpace(parts[1])

		switch key {
		case "ipv4.method":
			cfg.Method = val
		case "ipv4.addresses":
			if val != "" {
				first := strings.TrimSpace(strings.Split(val, ",")[0])
				if p, err := netip.ParsePrefix(first); err == nil {
					cfg.IP = p.Addr().String()
					cfg.Prefix = p.Bits()
				}
			}
		case "ipv4.gateway":
			if val != "" && val != "--" {
				cfg.Gateway = val
			}
		case "ipv4.dns":
			if val != "" {
				for _, d := range strings.Split(val, ",") {
					d = strings.TrimSpace(d)
					if d != "" {
						cfg.DNS = append(cfg.DNS, d)
					}
				}
			}
		}
	}

	cfg.MAC = strings.TrimSpace(macOut)
	return cfg, nil
}

// SetNetwork validates cfg with net/netip and applies the eth0 network change detached via nmcli.
func SetNetwork(ctx context.Context, conn *Conn, cfg NetworkConfig) error {
	cmd, err := buildSetNetworkCommand(cfg)
	if err != nil {
		return err
	}
	_, err = conn.Shell(ctx, cmd)
	return err
}

// Restart sends a direct reboot command on the device and treats an immediate
// connection drop (EOF / reset) as success since reboot cuts the ADB socket.
func Restart(ctx context.Context, conn *Conn) error {
	_, err := conn.Shell(ctx, "reboot")
	if err != nil && ctx.Err() == nil && isConnDropErr(err) {
		return nil
	}
	return err
}

func isConnDropErr(err error) bool {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, net.ErrClosed) || errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.EPIPE) {
		return true
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "connection reset") ||
		strings.Contains(lower, "broken pipe") ||
		strings.Contains(lower, "eof")
}

func buildSetNetworkCommand(cfg NetworkConfig) (string, error) {
	switch cfg.Method {
	case "dhcp", "auto":
		return `systemd-run --on-active=2 /bin/sh -c "nmcli con mod eth0 ipv4.method auto ipv4.addresses '' ipv4.gateway '' ipv4.dns '' && nmcli con up eth0"`, nil
	case "manual":
		ip, err := netip.ParseAddr(cfg.IP)
		if err != nil || !ip.Is4() {
			return "", errors.New("IPv4 inválida")
		}
		if cfg.Prefix < 1 || cfg.Prefix > 30 {
			return "", fmt.Errorf("prefijo inválido (%d): debe estar entre 1 y 30", cfg.Prefix)
		}
		gw, err := netip.ParseAddr(cfg.Gateway)
		if err != nil || !gw.Is4() {
			return "", errors.New("gateway IPv4 inválido")
		}
		netPrefix := netip.PrefixFrom(ip, cfg.Prefix).Masked()
		if !netPrefix.Contains(gw) {
			return "", fmt.Errorf("el gateway %s no pertenece a la red %s", gw.String(), netPrefix.String())
		}

		dnsList := make([]string, 0, len(cfg.DNS))
		for _, rawDNS := range cfg.DNS {
			d, err := netip.ParseAddr(rawDNS)
			if err != nil || !d.Is4() {
				return "", fmt.Errorf("DNS IPv4 inválido: %q", rawDNS)
			}
			dnsList = append(dnsList, d.String())
		}

		return fmt.Sprintf(
			`systemd-run --on-active=2 /bin/sh -c "nmcli con mod eth0 ipv4.method manual ipv4.addresses %s/%d ipv4.gateway %s ipv4.dns '%s' && nmcli con up eth0"`,
			ip.String(),
			cfg.Prefix,
			gw.String(),
			strings.Join(dnsList, ","),
		), nil
	default:
		return "", fmt.Errorf("método de red inválido %q: debe ser manual o dhcp", cfg.Method)
	}
}
