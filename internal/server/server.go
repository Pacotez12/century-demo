package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Pacotez12/century-demo/internal/adb"
	"github.com/Pacotez12/century-demo/internal/cm"
	"github.com/Pacotez12/century-demo/internal/discovery"
	"github.com/Pacotez12/century-demo/internal/gateapi"
	"github.com/Pacotez12/century-demo/internal/httpx"
	"github.com/Pacotez12/century-demo/internal/localnet"
	"github.com/Pacotez12/century-demo/internal/service"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type HandlerOptions struct {
	Version          string
	Index            []byte
	Factory          func(context.Context, string, int) (*service.Service, error)
	Discover         func(context.Context, discovery.Options) ([]discovery.Found, error)
	DeviceInfo       func(context.Context, string) (string, string, error)
	AddLocal         func(context.Context, string, string, int) error
	RemoveLocal      func(context.Context, string, string, int) error
	SuggestAddress   func(string, int) (string, error)
	HeartbeatHealthy func(context.Context, string) error
	RestartADB       func(context.Context, string) error
	Known            []string
	RecentDir        string
	Simulated        bool
	Shutdown         <-chan struct{}
}

type PortStatus uint8

const (
	PortAvailable PortStatus = iota
	PortOccupiedByCenturyDemo
	PortOccupiedByOther
)

func NewHandler(version string, index []byte) http.Handler {
	return NewHandlerWithOptions(HandlerOptions{Version: version, Index: index})
}
func NewHandlerWithFactory(version string, index []byte, factory func(context.Context, string, int) (*service.Service, error)) http.Handler {
	return NewHandlerWithOptions(HandlerOptions{Version: version, Index: index, Factory: factory, RecentDir: "-"})
}

func NewHandlerWithOptions(options HandlerOptions) http.Handler {
	if options.Factory == nil {
		options.Factory = func(ctx context.Context, ip string, port int) (*service.Service, error) {
			return service.NewReal(ctx, ip, port)
		}
	}
	if options.Discover == nil {
		options.Discover = discovery.Discover
	}
	if options.DeviceInfo == nil {
		options.DeviceInfo = deviceInfo
	}
	if options.AddLocal == nil {
		options.AddLocal = localnet.AddAddress
	}
	if options.RemoveLocal == nil {
		options.RemoveLocal = localnet.RemoveAddress
	}
	if options.SuggestAddress == nil {
		options.SuggestAddress = localnet.SuggestAddress
	}
	if options.HeartbeatHealthy == nil {
		options.HeartbeatHealthy = func(ctx context.Context, ip string) error {
			_, err := gateapi.NewClient(ip, time.Second).GetHeartbeatInterval(ctx)
			return err
		}
	}
	if options.RestartADB == nil {
		options.RestartADB = restartADB
	}
	if options.RecentDir == "" {
		if dir, err := os.UserConfigDir(); err == nil {
			options.RecentDir = filepath.Join(dir, "century-demo")
		}
	}
	var mu sync.Mutex
	var active *service.Service
	var connecting bool
	const maxBodyBytes = 2 << 20
	errBodyTooLarge := errors.New("El cuerpo es demasiado grande (máximo 2 MB).")
	if options.Shutdown != nil {
		go func() {
			<-options.Shutdown
			mu.Lock()
			current := active
			active = nil
			mu.Unlock()
			if current != nil {
				_ = current.Disconnect()
			}
		}()
	}
	write := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	errWrite := func(w http.ResponseWriter, status int, e error) { httpx.WriteError(w, status, e.Error()) }
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setSecurityHeaders(w)
		if !isAllowedHost(r.Host) {
			errWrite(w, http.StatusForbidden, errors.New("Host no permitido. Abrí la demo en http://127.0.0.1 o http://localhost."))
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" && !isAllowedOrigin(origin, r.Host) {
				errWrite(w, http.StatusForbidden, errors.New("Origen no permitido para esta operación."))
				return
			}
			if sfs := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))); sfs != "" && sfs != "same-origin" && sfs != "none" {
				errWrite(w, http.StatusForbidden, errors.New("Solicitud cross-site bloqueada por seguridad."))
				return
			}
		}
		mu.Lock()
		current := active
		mu.Unlock()
		readBody := func() ([]byte, error) {
			b, e := io.ReadAll(io.LimitReader(r.Body, maxBodyBytes+1))
			if e != nil {
				return nil, e
			}
			if len(b) > maxBodyBytes {
				return nil, errBodyTooLarge
			}
			return b, nil
		}
		read := func(v any) error {
			b, e := readBody()
			if e != nil {
				return e
			}
			return json.Unmarshal(b, v)
		}
		if r.URL.Path == "/api/health" {
			if r.Method != http.MethodGet {
				errWrite(w, 405, fmt.Errorf("Método no permitido. Usá GET para consultar la salud."))
				return
			}
			ip := ""
			if current != nil {
				ip = current.ConnectedIP()
			}
			write(w, map[string]any{"ok": true, "app": "century-demo", "version": options.Version, "simulated": options.Simulated, "connected": current != nil, "ip": ip})
			return
		}
		if r.URL.Path == "/favicon.ico" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.URL.Path == "/" {
			if r.Method != http.MethodGet {
				errWrite(w, 405, fmt.Errorf("Método no permitido. Usá GET para abrir la interfaz."))
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(options.Index)
			return
		}
		switch {
		case r.URL.Path == "/api/discover" && r.Method == http.MethodGet:
			known := append([]string(nil), options.Known...)
			known = append(known, readRecent(options.RecentDir)...)
			discoveryOpts := discovery.Options{Known: known}
			if current != nil {
				if ip := current.ConnectedIP(); ip != "" {
					discoveryOpts.ExcludeIP = ip
				}
			}
			found, e := options.Discover(r.Context(), discoveryOpts)
			if e != nil {
				errWrite(w, 502, e)
				return
			}
			result := make([]map[string]any, 0, len(found))
			for _, device := range found {
				row := map[string]any{
					"ip": device.IP, "ipv6": device.IPv6, "mac": device.MAC, "iface": device.Iface,
					"reachable": device.Reachable, "source": device.Source, "name": nil, "version": nil, "suggested": nil,
				}
				if device.Prefix > 0 {
					row["mask"] = net.IP(net.CIDRMask(device.Prefix, 32)).String()
				}
				if device.Reachable && device.IP != "" && current != nil {
					if name, version, ok := current.DiscoveryInfo(device.IP); ok {
						row["name"], row["version"] = name, version
					}
				}
				if !device.Reachable && net.ParseIP(device.IP) != nil && device.Prefix > 0 {
					if suggested, suggestErr := options.SuggestAddress(device.IP, device.Prefix); suggestErr == nil {
						row["suggested"] = suggested
					}
				}
				result = append(result, row)
			}
			write(w, result)
			return
		case r.URL.Path == "/api/net/local" && (r.Method == http.MethodPost || r.Method == http.MethodDelete):
			var q struct {
				Iface  string `json:"iface"`
				IP     string `json:"ip"`
				Prefix int    `json:"prefix"`
				Mask   string `json:"mask"`
			}
			if e := read(&q); e != nil {
				if errors.Is(e, errBodyTooLarge) {
					errWrite(w, http.StatusRequestEntityTooLarge, e)
					return
				}
				errWrite(w, 400, fmt.Errorf("La interfaz y la IP son obligatorias."))
				return
			}
			q.Iface = strings.TrimSpace(q.Iface)
			q.IP = strings.TrimSpace(q.IP)
			if q.Iface == "" || q.IP == "" {
				errWrite(w, 400, fmt.Errorf("La interfaz y la IP son obligatorias."))
				return
			}
			if _, parseErr := netip.ParseAddr(q.IP); parseErr != nil {
				errWrite(w, 400, fmt.Errorf("La IP local no es válida."))
				return
			}
			if q.Prefix == 0 && q.Mask != "" {
				if mask := net.ParseIP(q.Mask); mask != nil {
					q.Prefix, _ = net.IPMask(mask.To4()).Size()
				}
			}
			if q.Prefix < 1 || q.Prefix > 30 {
				errWrite(w, 400, fmt.Errorf("El prefijo debe estar entre 1 y 30."))
				return
			}
			var e error
			if r.Method == http.MethodPost {
				e = options.AddLocal(r.Context(), q.Iface, q.IP, q.Prefix)
			} else {
				e = options.RemoveLocal(r.Context(), q.Iface, q.IP, q.Prefix)
			}
			if e != nil {
				errWrite(w, 400, e)
				return
			}
			write(w, map[string]any{"ok": true})
			return
		case r.URL.Path == "/api/inventory/start" && r.Method == http.MethodPost:
			if current == nil {
				errWrite(w, 409, fmt.Errorf("No hay un equipo conectado. Conectá primero una Century."))
				return
			}
			if e := current.StartInventory(); e != nil {
				errWrite(w, 502, e)
				return
			}
			write(w, map[string]any{"ok": true})
			return
		case r.URL.Path == "/api/inventory/stop" && r.Method == http.MethodPost:
			if current == nil {
				errWrite(w, 409, fmt.Errorf("No hay un equipo conectado. Conectá primero una Century."))
				return
			}
			if e := current.StopInventory(); e != nil {
				errWrite(w, 502, e)
				return
			}
			write(w, map[string]any{"ok": true})
			return
		case r.URL.Path == "/api/inventory" && r.Method == http.MethodGet:
			if current == nil {
				errWrite(w, 409, fmt.Errorf("No hay un equipo conectado. Conectá primero una Century."))
				return
			}
			running, paused, items, e := current.InventoryState()
			if e != nil {
				errWrite(w, 409, e)
				return
			}
			write(w, map[string]any{"running": running, "paused": paused, "items": items})
			return
		case r.URL.Path == "/api/inventory" && r.Method == http.MethodDelete:
			if current == nil {
				errWrite(w, 409, fmt.Errorf("No hay un equipo conectado. Conectá primero una Century."))
				return
			}
			if e := current.ClearInventory(); e != nil {
				errWrite(w, 409, e)
				return
			}
			write(w, map[string]any{"ok": true})
			return
		case r.URL.Path == "/api/connect" && r.Method == http.MethodPost:
			var q struct {
				IP   string `json:"ip"`
				Port int    `json:"port"`
			}
			if e := read(&q); e != nil {
				if errors.Is(e, errBodyTooLarge) {
					errWrite(w, http.StatusRequestEntityTooLarge, e)
					return
				}
				errWrite(w, 400, fmt.Errorf("La IP es obligatoria. Escribí la IP del lector y reintentá."))
				return
			}
			q.IP = strings.TrimSpace(q.IP)
			if q.IP == "" {
				errWrite(w, 400, fmt.Errorf("La IP es obligatoria. Escribí la IP del lector y reintentá."))
				return
			}
			addr, parseErr := netip.ParseAddr(q.IP)
			if parseErr != nil {
				errWrite(w, 400, fmt.Errorf("La IP ingresada no es válida. Revisá la dirección y reintentá."))
				return
			}
			if addr.IsUnspecified() || addr.IsLoopback() || addr.IsMulticast() || addr == netip.AddrFrom4([4]byte{255, 255, 255, 255}) {
				errWrite(w, 400, fmt.Errorf("Esa IP es especial (no corresponde a un lector). Usá la IP real de la Century."))
				return
			}
			if q.Port == 0 {
				q.Port = 20058
			}
			if q.Port < 1 || q.Port > 65535 {
				errWrite(w, 400, fmt.Errorf("El puerto debe estar entre 1 y 65535."))
				return
			}
			mu.Lock()
			if connecting {
				mu.Unlock()
				errWrite(w, http.StatusConflict, fmt.Errorf("Ya hay una conexión en curso."))
				return
			}
			connecting = true
			mu.Unlock()
			defer func() {
				mu.Lock()
				connecting = false
				mu.Unlock()
			}()
			svc, e := options.Factory(r.Context(), q.IP, q.Port)
			if errors.Is(e, service.ErrUnreachable) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusGatewayTimeout)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": e.Error(), "code": "unreachable", "ip": q.IP})
				return
			}
			if e != nil {
				errWrite(w, 502, e)
				return
			}
			result, e := svc.Connect(r.Context(), q.IP)
			if errors.Is(e, service.ErrNotCentury) {
				_ = svc.Disconnect()
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadGateway)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": e.Error(), "code": "not_century", "ip": q.IP})
				return
			}
			if e != nil {
				_ = svc.Disconnect()
				errWrite(w, 502, e)
				return
			}
			if result.CMError != nil {
				if heartbeatErr := options.HeartbeatHealthy(r.Context(), q.IP); heartbeatErr == nil {
					_ = svc.Disconnect()
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusServiceUnavailable)
					_ = json.NewEncoder(w).Encode(map[string]string{
						"error": "La Century trabó su puerto de configuración. Es una falla conocida del equipo: reiniciala con Reiniciar equipo (tarda un minuto y medio).",
						"code":  "cm_stuck",
						"ip":    q.IP,
					})
					return
				}
			}
			mu.Lock()
			if active != nil {
				_ = active.Disconnect()
			}
			active = svc
			mu.Unlock()
			saveRecent(options.RecentDir, q.IP)
			write(w, result)
			return
		case r.URL.Path == "/api/disconnect" && r.Method == http.MethodPost:
			if current != nil {
				_ = current.Disconnect()
			}
			mu.Lock()
			active = nil
			mu.Unlock()
			write(w, map[string]any{"ok": true})
			return
		case r.URL.Path == "/api/config" && r.Method == http.MethodGet:
			if current == nil {
				errWrite(w, 409, fmt.Errorf("No hay un equipo conectado. Conectá primero una Century."))
				return
			}
			v, e := current.Config()
			if e != nil {
				errWrite(w, 409, e)
				return
			}
			write(w, v)
			return
		case strings.HasPrefix(r.URL.Path, "/api/config/") && r.Method == http.MethodPut:
			if current == nil {
				errWrite(w, 409, fmt.Errorf("No hay un equipo conectado. Conectá primero una Century."))
				return
			}
			b, readErr := readBody()
			if readErr != nil {
				if errors.Is(readErr, errBodyTooLarge) {
					errWrite(w, http.StatusRequestEntityTooLarge, readErr)
					return
				}
				errWrite(w, 400, readErr)
				return
			}
			v, e := current.Update(r.Context(), strings.TrimPrefix(r.URL.Path, "/api/config/"), b)
			if e != nil {
				if errors.Is(e, service.ErrUnknownGroup) {
					errWrite(w, http.StatusNotFound, e)
					return
				}
				errWrite(w, 400, e)
				return
			}
			write(w, v)
			return
		case r.URL.Path == "/api/network" && r.Method == http.MethodPut:
			if current == nil {
				errWrite(w, 409, fmt.Errorf("No hay un equipo conectado. Conectá primero una Century."))
				return
			}
			var cfg map[string]any
			if e := read(&cfg); e != nil || cfg == nil {
				if errors.Is(e, errBodyTooLarge) {
					errWrite(w, http.StatusRequestEntityTooLarge, e)
					return
				}
				errWrite(w, 400, fmt.Errorf("La red enviada no es válida. Revisá los campos e intentá de nuevo."))
				return
			}
			if e := current.SetNetwork(r.Context(), cfg); e != nil {
				errWrite(w, 400, e)
				return
			}
			write(w, map[string]any{"ok": true, "warning": "La conexión se va a cortar. Volvé a conectar usando la nueva IP.", "ip": cfg["ip"]})
			return
		case r.URL.Path == "/api/export" && r.Method == http.MethodGet:
			if current == nil {
				errWrite(w, 409, fmt.Errorf("No hay un equipo conectado. Conectá primero una Century."))
				return
			}
			b, e := current.Export()
			if e != nil {
				errWrite(w, 409, e)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(b)
			return
		case r.URL.Path == "/api/import" && r.Method == http.MethodPost:
			if current == nil {
				errWrite(w, 409, fmt.Errorf("No hay un equipo conectado. Conectá primero una Century."))
				return
			}
			b, readErr := readBody()
			if readErr != nil {
				if errors.Is(readErr, errBodyTooLarge) {
					errWrite(w, http.StatusRequestEntityTooLarge, readErr)
					return
				}
				errWrite(w, 400, readErr)
				return
			}
			v, e := current.Import(r.Context(), b, r.URL.Query().Get("apply") == "1")
			if e != nil {
				errWrite(w, 400, e)
				return
			}
			write(w, v)
			return
		case (r.URL.Path == "/api/clock/sync" || r.URL.Path == "/api/people/clear" || r.URL.Path == "/api/alarm/test" || r.URL.Path == "/api/device/restart") && r.Method == http.MethodPost:
			if current == nil {
				if r.URL.Path == "/api/device/restart" {
					var q struct {
						IP string `json:"ip"`
					}
					payload, readErr := readBody()
					if readErr != nil {
						if errors.Is(readErr, errBodyTooLarge) {
							errWrite(w, http.StatusRequestEntityTooLarge, readErr)
							return
						}
						errWrite(w, http.StatusBadRequest, readErr)
						return
					}
					if len(strings.TrimSpace(string(payload))) > 0 {
						if jsonErr := json.Unmarshal(payload, &q); jsonErr != nil {
							errWrite(w, http.StatusBadRequest, fmt.Errorf("El cuerpo del reinicio no es válido."))
							return
						}
					}
					q.IP = strings.TrimSpace(q.IP)
					if q.IP == "" {
						errWrite(w, http.StatusConflict, fmt.Errorf("No hay un equipo conectado. Conectá primero una Century."))
						return
					}
					if _, parseErr := netip.ParseAddr(q.IP); parseErr != nil {
						errWrite(w, http.StatusBadRequest, fmt.Errorf("La IP del reinicio no es válida."))
						return
					}
					if restartErr := options.RestartADB(r.Context(), q.IP); restartErr != nil {
						errWrite(w, http.StatusBadGateway, restartErr)
						return
					}
					write(w, map[string]any{"ok": true, "ip": q.IP})
					return
				}
				errWrite(w, 409, fmt.Errorf("No hay un equipo conectado. Conectá primero una Century."))
				return
			}
			var e error
			switch r.URL.Path {
			case "/api/clock/sync":
				e = current.SyncClock(r.Context())
			case "/api/people/clear":
				e = current.ClearPeople(r.Context())
			case "/api/alarm/test":
				var body struct {
					ForceBeep bool `json:"force_beep"`
				}
				payload, readErr := readBody()
				if readErr != nil {
					if errors.Is(readErr, errBodyTooLarge) {
						errWrite(w, http.StatusRequestEntityTooLarge, readErr)
						return
					}
					errWrite(w, http.StatusBadRequest, readErr)
					return
				}
				if len(strings.TrimSpace(string(payload))) > 0 {
					if jsonErr := json.Unmarshal(payload, &body); jsonErr != nil {
						errWrite(w, http.StatusBadRequest, fmt.Errorf("El cuerpo de la prueba de alarma no es válido."))
						return
					}
				}
				result, alarmErr := current.TestAlarm(r.Context(), body.ForceBeep)
				if alarmErr != nil {
					var beepOff *service.BeepOffError
					if errors.As(alarmErr, &beepOff) {
						httpx.WriteErrorCode(w, http.StatusConflict, beepOff.Error(), "beep_off")
						return
					}
					e = alarmErr
				} else if result.Restored {
					write(w, map[string]any{"ok": true, "restored": result.Restored})
					return
				}
			default:
				e = current.Restart(r.Context())
			}
			if e != nil {
				errWrite(w, 502, e)
				return
			}
			write(w, map[string]any{"ok": true})
			return
		default:
			httpx.WriteError(w, 404, "No encontré la ruta. Revisá la URL.")
		}
	})
}

func deviceInfo(ctx context.Context, ip string) (string, string, error) {
	client := cm.NewClient(net.JoinHostPort(ip, "20058"), time.Second)
	defer client.Close()
	name, err := client.GetDeviceName()
	if err != nil {
		return "", "", err
	}
	version, err := client.GetVersion()
	if err != nil {
		return "", "", err
	}
	return name, version, nil
}

func restartADB(ctx context.Context, ip string) error {
	conn, err := adb.Dial(ctx, net.JoinHostPort(ip, "5555"))
	if err != nil {
		return fmt.Errorf("no pude conectar por ADB para reiniciar la Century: %w", err)
	}
	defer conn.Close()
	return adb.Restart(ctx, conn)
}

func readRecent(dir string) []string {
	if dir == "" || dir == "-" {
		return nil
	}
	b, err := os.ReadFile(filepath.Join(dir, "recientes.json"))
	if err != nil {
		return nil
	}
	var ips []string
	if json.Unmarshal(b, &ips) != nil {
		return nil
	}
	if len(ips) > 10 {
		ips = ips[:10]
	}
	return ips
}

func saveRecent(dir, ip string) {
	if dir == "" || dir == "-" || strings.TrimSpace(ip) == "" {
		return
	}
	ips := readRecent(dir)
	filtered := []string{ip}
	for _, old := range ips {
		if old != ip {
			filtered = append(filtered, old)
		}
		if len(filtered) == 10 {
			break
		}
	}
	if os.MkdirAll(dir, 0700) != nil {
		return
	}
	b, err := json.Marshal(filtered)
	if err == nil {
		_ = os.WriteFile(filepath.Join(dir, "recientes.json"), b, 0600)
	}
}
func setSecurityHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; connect-src 'self'; font-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'")
}

func isAllowedHost(host string) bool {
	h, portStr, err := net.SplitHostPort(strings.TrimSpace(host))
	if err != nil {
		return false
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return false
	}
	hl := strings.ToLower(h)
	return hl == "127.0.0.1" || hl == "localhost"
}

func isAllowedOrigin(origin, reqHost string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	return isAllowedHost(u.Host) && strings.EqualFold(u.Host, strings.TrimSpace(reqHost))
}

func CheckPort(address string) PortStatus {
	listener, e := net.Listen("tcp", address)
	if e == nil {
		_ = listener.Close()
		return PortAvailable
	}
	client := http.Client{Timeout: 150 * time.Millisecond}
	resp, e := client.Get("http://" + address + "/api/health")
	if e != nil {
		return PortOccupiedByOther
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return PortOccupiedByOther
	}
	var h struct {
		OK      bool   `json:"ok"`
		App     string `json:"app"`
		Version string `json:"version"`
	}
	if e = json.NewDecoder(resp.Body).Decode(&h); e != nil || !h.OK || h.App != "century-demo" || h.Version == "" {
		return PortOccupiedByOther
	}
	return PortOccupiedByCenturyDemo
}
