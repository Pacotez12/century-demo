package localnet

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// ErrPermission is returned when the OS denies permission to modify the network adapter.
var ErrPermission = errors.New("No tengo permiso para cambiar la placa. Abrí la demo como administrador.")

// Manager configures temporary IPv4 addresses on local network interfaces.
type Manager struct {
	GOOS       string
	Interfaces func() ([]net.Interface, error)
	RunCmd     func(ctx context.Context, name string, args ...string) ([]byte, error)
}

var defaultManager = &Manager{}

// AddAddress adds a temporary IPv4 address (ip/prefix) to iface.
func AddAddress(ctx context.Context, iface, ip string, prefix int) error {
	return defaultManager.AddAddress(ctx, iface, ip, prefix)
}

// RemoveAddress removes an IPv4 address (ip/prefix) from iface.
func RemoveAddress(ctx context.Context, iface, ip string, prefix int) error {
	return defaultManager.RemoveAddress(ctx, iface, ip, prefix)
}

// AddAddress adds a temporary IPv4 address (ip/prefix) to iface.
func (m *Manager) AddAddress(ctx context.Context, iface, ip string, prefix int) error {
	return m.modifyAddress(ctx, true, iface, ip, prefix)
}

// RemoveAddress removes an IPv4 address (ip/prefix) from iface.
func (m *Manager) RemoveAddress(ctx context.Context, iface, ip string, prefix int) error {
	return m.modifyAddress(ctx, false, iface, ip, prefix)
}

func (m *Manager) modifyAddress(ctx context.Context, add bool, iface, ip string, prefix int) error {
	addr, err := m.validateInputs(iface, ip, prefix)
	if err != nil {
		return err
	}

	goos := m.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}

	var cmdName string
	var args []string
	switch goos {
	case "linux":
		op := "+ipv4.addresses"
		if !add {
			op = "-ipv4.addresses"
		}
		cmdName = "nmcli"
		args = []string{"dev", "modify", iface, op, fmt.Sprintf("%s/%d", addr.String(), prefix)}
	case "windows":
		cmdName = "netsh"
		if add {
			mask := net.IP(net.CIDRMask(prefix, 32)).String()
			args = []string{"interface", "ipv4", "add", "address", "name=" + iface, addr.String(), mask}
		} else {
			args = []string{"interface", "ipv4", "delete", "address", "name=" + iface, addr.String()}
		}
	default:
		return fmt.Errorf("sistema operativo no soportado: %s", goos)
	}

	run := m.RunCmd
	if run == nil {
		run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return exec.CommandContext(ctx, name, args...).CombinedOutput()
		}
	}

	out, err := run(ctx, cmdName, args...)
	if err != nil {
		if isPermissionError(err, out) {
			return fmt.Errorf("%w: %s", ErrPermission, strings.TrimSpace(string(out)))
		}
		return fmt.Errorf("%s %v: %w (%s)", cmdName, args, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (m *Manager) validateInputs(iface, ip string, prefix int) (netip.Addr, error) {
	if iface == "" || strings.TrimSpace(iface) != iface || strings.ContainsAny(iface, "\r\n\t\x00") {
		return netip.Addr{}, fmt.Errorf("interfaz inválida: %q", iface)
	}

	listIfaces := m.Interfaces
	if listIfaces == nil {
		listIfaces = net.Interfaces
	}
	ifaces, err := listIfaces()
	if err != nil {
		return netip.Addr{}, fmt.Errorf("error listando interfaces: %w", err)
	}
	found := false
	for _, item := range ifaces {
		if item.Name == iface {
			found = true
			break
		}
	}
	if !found {
		return netip.Addr{}, fmt.Errorf("interfaz %q no encontrada", iface)
	}

	addr, err := netip.ParseAddr(strings.TrimSpace(ip))
	if err != nil || !addr.Is4() || addr.IsUnspecified() || addr.IsMulticast() {
		return netip.Addr{}, fmt.Errorf("IPv4 inválida: %q", ip)
	}
	if prefix < 1 || prefix > 32 {
		return netip.Addr{}, fmt.Errorf("prefijo inválido: %d", prefix)
	}
	return addr, nil
}

func isPermissionError(err error, out []byte) bool {
	if errors.Is(err, os.ErrPermission) {
		return true
	}
	lower := strings.ToLower(string(out))
	for _, marker := range []string{
		"requires elevation",
		"run as administrator",
		"access is denied",
		"requiere elevación",
		"acceso denegado",
		"not authorized",
		"permission denied",
		"insufficient privileges",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// SuggestAddress returns a free host IPv4 address in the same subnet as deviceIP/prefix
// (preferring .251 when available and avoiding deviceIP, network, and broadcast).
func SuggestAddress(deviceIP string, prefix int) (string, error) {
	addr, err := netip.ParseAddr(strings.TrimSpace(deviceIP))
	if err != nil || !addr.Is4() {
		return "", fmt.Errorf("IPv4 inválida: %q", deviceIP)
	}
	if prefix < 1 || prefix > 30 {
		return "", fmt.Errorf("prefijo sin direcciones de host disponibles: /%d", prefix)
	}

	netPrefix := netip.PrefixFrom(addr, prefix).Masked()
	netBytes := netPrefix.Addr().As4()
	netU32 := binary.BigEndian.Uint32(netBytes[:])
	hostMask := uint32(1)<<(32-prefix) - 1
	bcastU32 := netU32 | hostMask

	devBytes := addr.As4()
	for _, last := range []byte{251, 250, 252, 253, 254} {
		preferred := netip.AddrFrom4([4]byte{devBytes[0], devBytes[1], devBytes[2], last})
		if netPrefix.Contains(preferred) && preferred != addr {
			prefU32 := binary.BigEndian.Uint32(preferred.AsSlice())
			if prefU32 > netU32 && prefU32 < bcastU32 {
				return preferred.String(), nil
			}
		}
	}

	devU32 := binary.BigEndian.Uint32(devBytes[:])
	for cand := bcastU32 - 1; cand > netU32; cand-- {
		if cand == devU32 {
			continue
		}
		var b [4]byte
		binary.BigEndian.PutUint32(b[:], cand)
		return netip.AddrFrom4(b).String(), nil
	}
	return "", fmt.Errorf("no hay IP libre en %s/%d", deviceIP, prefix)
}
