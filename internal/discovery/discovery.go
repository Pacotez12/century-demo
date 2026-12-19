package discovery

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultKnownTimeout     = 400 * time.Millisecond
	defaultSweepTimeout     = 400 * time.Millisecond
	defaultLLMNRTimeout     = 1500 * time.Millisecond
	defaultSweepConcurrency = 128
	centuryMACPrefix        = "46:3d:63"
	llmnrHostname           = "linaro-alip"
	llmnrPort               = 5355
)

// Found represents a discovered Century reader or candidate on the local network.
type Found struct {
	IP        string `json:"ip"`
	IPv6      string `json:"ipv6,omitempty"`
	MAC       string `json:"mac,omitempty"`
	Iface     string `json:"iface,omitempty"`
	Prefix    int    `json:"-"`
	Reachable bool   `json:"reachable"`
	Source    string `json:"source"`
}

// Neighbor represents a parsed ARP or IPv6 neighbor table entry.
type Neighbor struct {
	IP    string
	MAC   string
	Iface string
}

// IfaceInfo describes a local network interface and its IPv4 prefixes.
type IfaceInfo struct {
	Name  string
	Flags net.Flags
	Addrs []netip.Prefix
}

// Options configures device discovery and allows injecting dependencies for tests.
type Options struct {
	Known            []string
	ExcludeIP        string
	Port             int
	KnownTimeout     time.Duration
	SweepTimeout     time.Duration
	LLMNRTimeout     time.Duration
	SweepConcurrency int
	GOOS             string
	Dial             func(ctx context.Context, network, addr string) (net.Conn, error)
	Interfaces       func() ([]IfaceInfo, error)
	ReadFile         func(path string) ([]byte, error)
	RunCmd           func(ctx context.Context, name string, args ...string) ([]byte, error)
	QueryLLMNR       func(ctx context.Context, iface string) ([]string, error)
	HTTPGet          func(ctx context.Context, url string) ([]byte, error)
}

func (o *Options) withDefaults() Options {
	out := *o
	if out.KnownTimeout <= 0 {
		out.KnownTimeout = defaultKnownTimeout
	}
	if out.SweepTimeout <= 0 {
		out.SweepTimeout = defaultSweepTimeout
	}
	if out.LLMNRTimeout <= 0 {
		out.LLMNRTimeout = defaultLLMNRTimeout
	}
	if out.SweepConcurrency <= 0 {
		out.SweepConcurrency = defaultSweepConcurrency
	}
	if out.GOOS == "" {
		out.GOOS = runtime.GOOS
	}
	if out.Dial == nil {
		d := &net.Dialer{}
		out.Dial = d.DialContext
	}
	if out.Interfaces == nil {
		out.Interfaces = defaultInterfaces
	}
	if out.ReadFile == nil {
		out.ReadFile = os.ReadFile
	}
	if out.RunCmd == nil {
		out.RunCmd = func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return exec.CommandContext(ctx, name, args...).CombinedOutput()
		}
	}
	if out.QueryLLMNR == nil {
		timeout := out.LLMNRTimeout
		out.QueryLLMNR = func(ctx context.Context, iface string) ([]string, error) {
			return defaultQueryLLMNR(ctx, iface, timeout)
		}
	}
	if out.HTTPGet == nil {
		out.HTTPGet = func(ctx context.Context, url string) ([]byte, error) {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
			if err != nil {
				return nil, err
			}
			resp, err := (&http.Client{}).Do(req)
			if err != nil {
				return nil, err
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				return nil, fmt.Errorf("http status %d", resp.StatusCode)
			}
			return io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		}
	}
	return out
}

func defaultInterfaces() ([]IfaceInfo, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	out := make([]IfaceInfo, 0, len(ifaces))
	for _, iface := range ifaces {
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		var prefixes []netip.Prefix
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip4 := ipNet.IP.To4()
			if ip4 == nil {
				continue
			}
			addr, ok := netip.AddrFromSlice(ip4)
			if !ok {
				continue
			}
			ones, _ := ipNet.Mask.Size()
			prefixes = append(prefixes, netip.PrefixFrom(addr, ones))
		}
		out = append(out, IfaceInfo{
			Name:  iface.Name,
			Flags: iface.Flags,
			Addrs: prefixes,
		})
	}
	return out, nil
}

func isEligibleIface(iface IfaceInfo) bool {
	if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
		return false
	}
	lower := strings.ToLower(iface.Name)
	for _, prefix := range []string{"docker", "br-", "veth", "tailscale"} {
		if strings.HasPrefix(lower, prefix) {
			return false
		}
	}
	for _, p := range iface.Addrs {
		if p.Addr().Is4() {
			return true
		}
	}
	return false
}

// Discover probes known IPs and eligible /24 subnets through HTTP port 80.
func Discover(ctx context.Context, opts Options) ([]Found, error) {
	cfg := opts.withDefaults()

	allIfaces, err := cfg.Interfaces()
	if err != nil {
		return nil, fmt.Errorf("list interfaces: %w", err)
	}
	var ifaces []IfaceInfo
	for _, iface := range allIfaces {
		if isEligibleIface(iface) {
			ifaces = append(ifaces, iface)
		}
	}

	neighbors := readNeighbors(ctx, cfg)
	macByIP := make(map[string]string, len(neighbors))
	ifaceByIP := make(map[string]string, len(neighbors))
	for _, n := range neighbors {
		if n.MAC != "" {
			macByIP[n.IP] = n.MAC
		}
		if n.Iface != "" {
			ifaceByIP[n.IP] = n.Iface
		}
	}

	results := make(map[string]Found)
	var mu sync.Mutex

	// 1. Probe known IPs. The active connection is returned without touching it.
	knownIPs := uniqueValidIPs(cfg.Known)
	for _, ip := range knownIPs {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		ifaceName, prefix := matchIfaceForIP(ifaces, ip)
		if ip == cfg.ExcludeIP {
			results[ip] = Found{IP: ip, MAC: macByIP[ip], Iface: ifaceName, Prefix: prefix, Reachable: true, Source: "conectada"}
			continue
		}
		reachable := probeHTTP(ctx, cfg, ip, cfg.KnownTimeout)
		if reachable {
			if ifaceName == "" {
				ifaceName = ifaceByIP[ip]
			}
			mu.Lock()
			results[ip] = Found{
				IP:        ip,
				MAC:       macByIP[ip],
				Iface:     ifaceName,
				Prefix:    prefix,
				Reachable: reachable,
				Source:    "conocida",
			}
			mu.Unlock()
		}
	}

	// 2. Sweep /24 through HTTP port 80.
	type sweepTarget struct {
		ip    string
		iface string
	}
	var targets []sweepTarget
	seenTarget := make(map[string]bool)
	for _, iface := range ifaces {
		for _, p := range iface.Addrs {
			addr := p.Addr()
			if !addr.Is4() {
				continue
			}
			b := addr.As4()
			for last := 1; last <= 254; last++ {
				cand := netip.AddrFrom4([4]byte{b[0], b[1], b[2], byte(last)}).String()
				if byte(last) == b[3] || cand == cfg.ExcludeIP {
					continue
				}
				mu.Lock()
				_, alreadyFound := results[cand]
				mu.Unlock()
				if alreadyFound || seenTarget[cand] {
					continue
				}
				seenTarget[cand] = true
				targets = append(targets, sweepTarget{ip: cand, iface: iface.Name})
			}
		}
	}

	if len(targets) > 0 {
		ch := make(chan sweepTarget, len(targets))
		for _, t := range targets {
			ch <- t
		}
		close(ch)

		workers := cfg.SweepConcurrency
		if workers > len(targets) {
			workers = len(targets)
		}
		var wg sync.WaitGroup
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for t := range ch {
					if ctx.Err() != nil {
						return
					}
					if probeHTTP(ctx, cfg, t.ip, cfg.SweepTimeout) {
						mu.Lock()
						if _, exists := results[t.ip]; !exists {
							results[t.ip] = Found{
								IP:        t.ip,
								MAC:       macByIP[t.ip],
								Iface:     t.iface,
								Prefix:    prefixForIface(ifaces, t.iface),
								Reachable: true,
								Source:    "barrido",
							}
						}
						mu.Unlock()
					}
				}
			}()
		}
		wg.Wait()
	}

	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	// 3. Query LLMNR over IPv6 multicast on each eligible interface.
	type llmnrHit struct {
		ipv6  string
		iface string
	}
	var llmnrHits []llmnrHit
	var llmnrMu sync.Mutex
	var llmnrWG sync.WaitGroup
	for _, iface := range ifaces {
		llmnrWG.Add(1)
		go func(ifName string) {
			defer llmnrWG.Done()
			addrs, err := cfg.QueryLLMNR(ctx, ifName)
			if err != nil {
				return
			}
			llmnrMu.Lock()
			for _, a := range addrs {
				llmnrHits = append(llmnrHits, llmnrHit{ipv6: a, iface: ifName})
			}
			llmnrMu.Unlock()
		}(iface.Name)
	}
	llmnrWG.Wait()

	// Refresh neighbor tables after LLMNR so freshly resolved IPv6 neighbors are visible.
	if len(llmnrHits) > 0 {
		neighbors = readNeighbors(ctx, cfg)
		for _, n := range neighbors {
			if n.MAC != "" {
				macByIP[n.IP] = n.MAC
			}
			if n.Iface != "" {
				ifaceByIP[n.IP] = n.Iface
			}
		}
		for ip, f := range results {
			if f.MAC == "" && macByIP[ip] != "" {
				f.MAC = macByIP[ip]
				results[ip] = f
			}
		}
	}

	// 4. Add Century candidates from LLMNR and neighbor tables that are not reachable.
	reachableMACs := make(map[string]bool)
	reachableIfaces := make(map[string]bool)
	for _, f := range results {
		if f.MAC != "" {
			reachableMACs[f.MAC] = true
		}
		if f.Reachable && f.Iface != "" {
			reachableIfaces[f.Iface] = true
		}
	}

	cableIPv6Seen := make(map[string]bool)
	cableMACSeen := make(map[string]bool)
	for _, h := range llmnrHits {
		if cableIPv6Seen[h.ipv6] {
			continue
		}
		mac := macByIP[h.ipv6]
		if mac != "" && reachableMACs[mac] {
			continue
		}
		// Sin MAC no se puede distinguir de la Century ya alcanzable en esa placa: casi siempre es la misma.
		if mac == "" && reachableIfaces[h.iface] {
			continue
		}
		cableIPv6Seen[h.ipv6] = true
		if mac != "" {
			cableMACSeen[mac] = true
		}
		results["llmnr:"+h.ipv6] = Found{
			IP:        "",
			IPv6:      h.ipv6,
			MAC:       mac,
			Iface:     h.iface,
			Reachable: false,
			Source:    "cable",
		}
	}

	cableByMAC := make(map[string]Neighbor)
	for _, n := range neighbors {
		if !strings.HasPrefix(n.MAC, centuryMACPrefix) {
			continue
		}
		if _, ipReachable := results[n.IP]; ipReachable {
			continue
		}
		if reachableMACs[n.MAC] || cableMACSeen[n.MAC] || cableIPv6Seen[n.IP] {
			continue
		}
		prev, exists := cableByMAC[n.MAC]
		if !exists || (!isIPv4(prev.IP) && isIPv4(n.IP)) {
			cableByMAC[n.MAC] = n
		}
	}
	for _, n := range cableByMAC {
		results[n.IP] = Found{
			IP:        n.IP,
			MAC:       n.MAC,
			Iface:     n.Iface,
			Reachable: false,
			Source:    "cable",
		}
	}

	out := make([]Found, 0, len(results))
	for _, f := range results {
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Reachable != out[j].Reachable {
			return out[i].Reachable
		}
		if out[i].Source != out[j].Source {
			return sourceRank(out[i].Source) < sourceRank(out[j].Source)
		}
		return out[i].IP < out[j].IP
	})
	return out, nil
}

func sourceRank(s string) int {
	switch s {
	case "conocida":
		return 0
	case "barrido":
		return 1
	case "cable":
		return 2
	default:
		return 3
	}
}

func probeTCP(ctx context.Context, dial func(context.Context, string, string) (net.Conn, error), ip string, port int, timeout time.Duration) bool {
	dCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	conn, err := dial(dCtx, "tcp", net.JoinHostPort(ip, strconv.Itoa(port)))
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func probeHTTP(ctx context.Context, cfg Options, ip string, timeout time.Duration) bool {
	dCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	body, err := cfg.HTTPGet(dCtx, "http://"+net.JoinHostPort(ip, "80")+"/eralink/api/gate/heartbeat_interval")
	if err != nil {
		return false
	}
	var response struct {
		Code *int `json:"code"`
	}
	if err := json.Unmarshal(body, &response); err != nil || response.Code == nil {
		return false
	}
	return *response.Code == 0
}

func uniqueValidIPs(ips []string) []string {
	seen := make(map[string]bool, len(ips))
	var out []string
	for _, raw := range ips {
		s := strings.TrimSpace(raw)
		addr, err := netip.ParseAddr(s)
		if err != nil {
			continue
		}
		norm := addr.String()
		if seen[norm] {
			continue
		}
		seen[norm] = true
		out = append(out, norm)
	}
	return out
}

func matchIfaceForIP(ifaces []IfaceInfo, ip string) (string, int) {
	addr, err := netip.ParseAddr(ip)
	if err != nil || !addr.Is4() {
		return "", 0
	}
	for _, iface := range ifaces {
		for _, p := range iface.Addrs {
			if p.Contains(addr) {
				return iface.Name, p.Bits()
			}
		}
	}
	return "", 0
}

func prefixForIface(ifaces []IfaceInfo, name string) int {
	for _, iface := range ifaces {
		if iface.Name == name {
			for _, p := range iface.Addrs {
				if p.Addr().Is4() {
					return p.Bits()
				}
			}
		}
	}
	return 0
}

func isIPv4(ip string) bool {
	addr, err := netip.ParseAddr(ip)
	return err == nil && addr.Is4()
}

func readNeighbors(ctx context.Context, cfg Options) []Neighbor {
	var out []Neighbor
	switch cfg.GOOS {
	case "linux":
		if data, err := cfg.ReadFile("/proc/net/arp"); err == nil {
			out = append(out, ParseProcNetARP(string(data))...)
		}
		if data, err := cfg.RunCmd(ctx, "ip", "-6", "neigh"); err == nil {
			out = append(out, ParseIP6Neigh(string(data))...)
		}
	case "windows":
		if data, err := cfg.RunCmd(ctx, "arp", "-a"); err == nil {
			out = append(out, ParseWindowsARP(string(data))...)
		}
		if data, err := cfg.RunCmd(ctx, "netsh", "interface", "ipv6", "show", "neighbors"); err == nil {
			out = append(out, ParseWindowsIP6Neighbors(string(data))...)
		}
	}
	return out
}

// ParseWindowsIP6Neighbors parses `netsh interface ipv6 show neighbors` output.
func ParseWindowsIP6Neighbors(data string) []Neighbor {
	var out []Neighbor
	var currentIface string
	for _, line := range strings.Split(data, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "Interface ") || strings.HasPrefix(trimmed, "Interfaz ") {
			if idx := strings.Index(trimmed, ":"); idx >= 0 {
				currentIface = strings.TrimSpace(trimmed[idx+1:])
			}
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) < 3 {
			continue
		}
		if _, err := netip.ParseAddr(fields[0]); err != nil {
			continue
		}
		mac := normalizeMAC(fields[1])
		if mac == "" {
			continue
		}
		out = append(out, Neighbor{
			IP:    fields[0],
			MAC:   mac,
			Iface: currentIface,
		})
	}
	return out
}

// BuildLLMNRQuery builds an LLMNR AAAA (IN) query packet for hostname.
func BuildLLMNRQuery(id uint16, hostname string) []byte {
	var pkt []byte
	hdr := make([]byte, 12)
	binary.BigEndian.PutUint16(hdr[0:2], id)
	binary.BigEndian.PutUint16(hdr[2:4], 0) // flags = 0
	binary.BigEndian.PutUint16(hdr[4:6], 1) // QDCOUNT = 1
	pkt = append(pkt, hdr...)

	for _, label := range strings.Split(hostname, ".") {
		if label == "" {
			continue
		}
		pkt = append(pkt, byte(len(label)))
		pkt = append(pkt, label...)
	}
	pkt = append(pkt, 0x00)
	pkt = append(pkt, 0x00, 0x1c) // QTYPE = 28 (AAAA)
	pkt = append(pkt, 0x00, 0x01) // QCLASS = 1 (IN)
	return pkt
}

// ParseLLMNRResponse extracts AAAA IPv6 addresses from an LLMNR response packet.
func ParseLLMNRResponse(data []byte) ([]string, error) {
	if len(data) < 12 {
		return nil, errors.New("llmnr response too short")
	}
	flags := binary.BigEndian.Uint16(data[2:4])
	if flags&0x8000 == 0 {
		return nil, errors.New("llmnr packet is not a response")
	}
	if flags&0x000f != 0 {
		return nil, fmt.Errorf("llmnr error rcode=%d", flags&0x000f)
	}
	qdCount := int(binary.BigEndian.Uint16(data[4:6]))
	anCount := int(binary.BigEndian.Uint16(data[6:8]))

	off := 12
	for i := 0; i < qdCount; i++ {
		next, err := skipDNSName(data, off)
		if err != nil {
			return nil, err
		}
		if next+4 > len(data) {
			return nil, errors.New("llmnr truncated question")
		}
		off = next + 4
	}

	var addrs []string
	for i := 0; i < anCount; i++ {
		next, err := skipDNSName(data, off)
		if err != nil {
			return nil, err
		}
		if next+10 > len(data) {
			return nil, errors.New("llmnr truncated answer")
		}
		rrType := binary.BigEndian.Uint16(data[next : next+2])
		rrClass := binary.BigEndian.Uint16(data[next+2 : next+4])
		rdLen := int(binary.BigEndian.Uint16(data[next+8 : next+10]))
		rdataOff := next + 10
		if rdataOff+rdLen > len(data) {
			return nil, errors.New("llmnr truncated rdata")
		}
		if rrType == 28 && rrClass == 1 && rdLen == 16 {
			var b [16]byte
			copy(b[:], data[rdataOff:rdataOff+16])
			addrs = append(addrs, netip.AddrFrom16(b).String())
		}
		off = rdataOff + rdLen
	}
	return addrs, nil
}

func skipDNSName(data []byte, off int) (int, error) {
	for {
		if off >= len(data) {
			return 0, errors.New("llmnr truncated name")
		}
		l := int(data[off])
		if l == 0 {
			return off + 1, nil
		}
		if l&0xc0 == 0xc0 {
			if off+2 > len(data) {
				return 0, errors.New("llmnr truncated pointer")
			}
			return off + 2, nil
		}
		off += 1 + l
	}
}

func defaultQueryLLMNR(ctx context.Context, iface string, timeout time.Duration) ([]string, error) {
	conn, err := net.ListenUDP("udp6", &net.UDPAddr{IP: net.IPv6unspecified})
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	deadline := time.Now().Add(timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetDeadline(deadline)

	dst := &net.UDPAddr{
		IP:   net.ParseIP("ff02::1:3"),
		Port: llmnrPort,
		Zone: iface,
	}
	query := BuildLLMNRQuery(0x001c, llmnrHostname)
	if _, err := conn.WriteToUDP(query, dst); err != nil {
		return nil, err
	}

	seen := make(map[string]bool)
	var out []string
	buf := make([]byte, 1500)
	for {
		if ctx.Err() != nil {
			break
		}
		n, _, err := conn.ReadFromUDP(buf)
		if err != nil {
			break
		}
		addrs, err := ParseLLMNRResponse(buf[:n])
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if !seen[a] {
				seen[a] = true
				out = append(out, a)
			}
		}
	}
	return out, nil
}

// ParseProcNetARP parses Linux /proc/net/arp contents into Neighbor entries.
func ParseProcNetARP(data string) []Neighbor {
	var out []Neighbor
	for _, line := range strings.Split(data, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 6 {
			continue
		}
		if _, err := netip.ParseAddr(fields[0]); err != nil {
			continue
		}
		mac := normalizeMAC(fields[3])
		if mac == "" {
			continue
		}
		out = append(out, Neighbor{
			IP:    fields[0],
			MAC:   mac,
			Iface: fields[5],
		})
	}
	return out
}

// ParseIP6Neigh parses the output of `ip -6 neigh` into Neighbor entries.
func ParseIP6Neigh(data string) []Neighbor {
	var out []Neighbor
	for _, line := range strings.Split(data, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		if _, err := netip.ParseAddr(fields[0]); err != nil {
			continue
		}
		var iface, mac string
		for i := 1; i+1 < len(fields); i++ {
			switch fields[i] {
			case "dev":
				iface = fields[i+1]
			case "lladdr":
				mac = normalizeMAC(fields[i+1])
			}
		}
		if mac == "" {
			continue
		}
		out = append(out, Neighbor{
			IP:    fields[0],
			MAC:   mac,
			Iface: iface,
		})
	}
	return out
}

// ParseWindowsARP parses the output of `arp -a` on Windows into Neighbor entries.
func ParseWindowsARP(data string) []Neighbor {
	var out []Neighbor
	for _, line := range strings.Split(data, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		if _, err := netip.ParseAddr(fields[0]); err != nil {
			continue
		}
		mac := normalizeMAC(fields[1])
		if mac == "" {
			continue
		}
		out = append(out, Neighbor{
			IP:  fields[0],
			MAC: mac,
		})
	}
	return out
}

func normalizeMAC(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.ReplaceAll(s, "-", ":")
	hw, err := net.ParseMAC(s)
	if err != nil || len(hw) != 6 {
		return ""
	}
	norm := hw.String()
	if norm == "00:00:00:00:00:00" {
		return ""
	}
	return norm
}
