package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Pacotez12/century-demo/internal/cm"
)

type Client interface {
	Snapshot(context.Context) (map[string]any, error)
	Set(context.Context, string, map[string]json.RawMessage) error
	Close() error
}
type CMClient interface {
	Client
	SyncClock(context.Context, time.Time) error
	ClearPeople(context.Context) error
	TestAlarm(context.Context, time.Duration) error
}

type AlarmTestResult struct {
	Restored bool
}

type BeepOffError struct {
	Message string
}

func (e *BeepOffError) Error() string { return e.Message }

type GateClient interface{ Client }
type ADBClient interface {
	Snapshot(context.Context) (map[string]any, error)
	SetNetwork(context.Context, map[string]any) error
	Restart(context.Context) error
	Close() error
}

type Service struct {
	cm             CMClient
	gate           GateClient
	adb            ADBClient
	inventory      *Inventory
	mu             sync.Mutex
	config         map[string]any
	ip             string
	backupDir      string
	inventoryPause time.Duration
	verifyWait     time.Duration
}
type ConnectResult struct {
	Config     map[string]any `json:"config"`
	BackupFile string         `json:"backup_file"`
	Warnings   []string       `json:"warnings,omitempty"`
	Device     map[string]any `json:"device,omitempty"`
	CMError    error          `json:"-"`
}
type FieldResult struct {
	Field     string `json:"field"`
	Requested any    `json:"requested"`
	Actual    any    `json:"actual"`
	OK        bool   `json:"ok"`
	Message   string `json:"message,omitempty"`
}
type UpdateResult struct {
	Results []FieldResult  `json:"results"`
	Config  map[string]any `json:"config"`
}
type DiffEntry struct {
	Field     string `json:"field"`
	Current   any    `json:"current"`
	Requested any    `json:"requested"`
}
type ImportResult struct {
	Diff   []DiffEntry    `json:"diff"`
	Config map[string]any `json:"config"`
}

func New(cm CMClient, gate GateClient, adb ADBClient) *Service {
	return &Service{cm: cm, gate: gate, adb: adb, inventoryPause: 300 * time.Millisecond, verifyWait: time.Second}
}

func (s *Service) SetInventory(inventory *Inventory) { s.inventory = inventory }

func (s *Service) StartInventory() error {
	if s.inventory == nil {
		return errors.New("inventario no configurado")
	}
	return s.inventory.Start()
}

func (s *Service) StopInventory() error {
	if s.inventory == nil {
		return nil
	}
	return s.inventory.Stop()
}

func (s *Service) InventoryList() ([]InventoryItem, error) {
	if s.inventory == nil {
		return nil, errors.New("inventario no configurado")
	}
	return s.inventory.List(), nil
}

func (s *Service) InventoryState() (running, paused bool, items []InventoryItem, err error) {
	if s.inventory == nil {
		return false, false, nil, errors.New("inventario no configurado")
	}
	return s.inventory.Running(), s.inventory.Paused(), s.inventory.List(), nil
}

func (s *Service) ClearInventory() error {
	if s.inventory == nil {
		return errors.New("inventario no configurado")
	}
	s.inventory.Clear()
	return nil
}

func NewWithBackupDir(cm CMClient, gate GateClient, adb ADBClient, dir string) *Service {
	s := New(cm, gate, adb)
	s.backupDir = dir
	return s
}

// ErrNotCentury indica que la IP responde pero no habla como una Century.
var ErrNotCentury = errors.New("La IP responde pero no parece una Century.")

// ErrUnknownGroup indica que el grupo de configuración solicitado no existe.
var ErrUnknownGroup = errors.New("El grupo de configuración no existe.")

var knownGroupFields = map[string]map[string]bool{
	"rf": {
		"rfid": true, "rssi_filter": true,
	},
	"operation": {
		"work_mode": true, "union_alarm_mode": true, "standalone": true,
		"match_list_type": true, "alarm_compare": true, "alarm_unit": true,
		"infrared_inputs": true, "infrared_relay_mode": true, "people": true,
		"people_traffic": true, "heartbeat_interval": true, "whitelist_duration": true,
		"check_whitelist_enable": true, "check_whitelist": true, "security_default_alarm": true,
	},
	"sound": {
		"beep": true, "volume": true, "relay_alarm": true,
	},
	"device": {
		"name": true, "device_code": true, "warehouse_code": true,
		"version": true, "clock": true, "address": true,
	},
	"lists": {
		"epc_list_work_mode": true, "whitelist": true, "blacklist": true,
	},
	"integrations": {
		"work_mode": true, "report": true, "security_epc_config": true,
		"backup_security_epc_config": true, "cluster_config": true,
	},
}

func (s *Service) Connect(ctx context.Context, ip string) (ConnectResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cm == nil || s.gate == nil {
		return ConnectResult{}, errors.New("no hay clientes de comunicación configurados. reiniciá la demo")
	}
	warnings := []string{}
	var cmCfg map[string]any
	var cmErr error
	err := s.withCMOperation(ctx, func() error {
		var err error
		cmCfg, err = s.cm.Snapshot(ctx)
		return err
	})
	if err != nil {
		cmErr = err
		warnings = append(warnings, fmt.Sprintf("No pude leer toda la configuración TCP. Revisá la conexión CM: %v.", err))
	}
	gateCfg, err := s.gate.Snapshot(ctx)
	if err != nil && cmErr != nil {
		return ConnectResult{}, fmt.Errorf("%w: %s no responde ni por el puerto de configuración ni por la API web", ErrNotCentury, ip)
	}
	if err != nil {
		warnings = append(warnings, fmt.Sprintf("No pude leer toda la configuración HTTP. Revisá la API del lector: %v.", err))
	}
	config := mergeMaps(cmCfg, gateCfg)
	if s.adb != nil {
		network, e := s.adb.Snapshot(ctx)
		if e == nil {
			config["network"] = network
		} else {
			config["network"] = nil
			warnings = append(warnings, "No pude leer la red por ADB. Podés continuar, pero la red no quedó respaldada.")
		}
	} else {
		config["network"] = nil
		warnings = append(warnings, "ADB no está disponible. Podés continuar, pero la red no quedó respaldada.")
	}
	s.config, s.ip = config, ip
	backupName := sanitizeBackupIP(ip)
	if network, ok := config["network"].(map[string]any); ok {
		if mac, ok := network["mac"].(string); ok && strings.TrimSpace(mac) != "" {
			backupName = sanitizeBackupHex(mac)
		}
	}
	file, err := saveBackup(config, backupName, s.backupDir)
	if err != nil {
		return ConnectResult{}, fmt.Errorf("conecté el equipo pero no pude guardar el respaldo. revisá permisos de tu carpeta de configuración: %w", err)
	}
	return ConnectResult{Config: cloneMap(config), BackupFile: file, Warnings: warnings, Device: map[string]any{"ip": ip}, CMError: cmErr}, nil
}

func (s *Service) Disconnect() error {
	_ = s.StopInventory()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cm != nil {
		_ = s.cm.Close()
	}
	if s.gate != nil {
		_ = s.gate.Close()
	}
	if s.adb != nil {
		_ = s.adb.Close()
	}
	s.config = nil
	s.ip = ""
	return nil
}
func (s *Service) Config() (map[string]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.config == nil {
		return nil, errors.New("No hay un equipo conectado. Conectá primero una Century.")
	}
	return cloneMap(s.config), nil
}

// DiscoveryInfo exposes identity only for the device this service currently owns.
func (s *Service) DiscoveryInfo(ip string) (name, version string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ip != ip || s.config == nil {
		return "", "", false
	}
	device, _ := s.config["device"].(map[string]any)
	name, _ = device["name"].(string)
	version, _ = device["version"].(string)
	return name, version, name != "" || version != ""
}

func (s *Service) ConnectedIP() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ip
}

func (s *Service) Update(ctx context.Context, group string, raw json.RawMessage) (UpdateResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.config == nil {
		return UpdateResult{}, errors.New("No hay un equipo conectado. Conectá primero una Century.")
	}
	if group != "antennas" {
		if _, ok := knownGroupFields[group]; !ok {
			return UpdateResult{}, fmt.Errorf("%w: %q.", ErrUnknownGroup, group)
		}
	}
	var fields map[string]json.RawMessage
	verifyFields := map[string]json.RawMessage{}
	if group == "antennas" {
		full, err := mergeAntennaPatch(s.config[group], raw)
		if err != nil {
			return UpdateResult{}, err
		}
		fields = map[string]json.RawMessage{"antennas": full}
		verifyFields["antennas"] = raw
	} else if err := json.Unmarshal(raw, &fields); err != nil || len(fields) == 0 {
		return UpdateResult{}, errors.New("La configuración enviada no es un objeto válido. Enviá al menos un campo.")
	} else {
		allowed := knownGroupFields[group]
		for k := range fields {
			if !allowed[k] {
				return UpdateResult{}, fmt.Errorf("El campo %q no es válido para el grupo %q.", k, group)
			}
		}
		if group == "operation" {
			delete(fields, "work_mode")
		}
		if err := validateGroupFields(group, fields); err != nil {
			return UpdateResult{}, err
		}
		if group == "rf" {
			if rawRFID, ok := fields["rfid"]; ok {
				fields["rfid"] = stripNestedField(rawRFID, "freq_band")
			}
		}
		if group == "integrations" {
			if rawCl, ok := fields["cluster_config"]; ok {
				fields["cluster_config"] = stripNestedField(rawCl, "gate_number")
			}
		}
		if len(fields) == 0 {
			config := cloneMap(s.config[group].(map[string]any))
			return UpdateResult{Results: []FieldResult{}, Config: config}, nil
		}
		verifyFields = fields
	}
	current, _ := s.config[group].(map[string]any)
	merged := deepMergedFields(current, fields)
	if group == "antennas" {
		merged = fields
	}
	targets := s.clientsFor(group, merged)
	if len(targets) == 0 {
		return UpdateResult{}, fmt.Errorf("el grupo %q no está disponible. revisá la configuración solicitada", group)
	}
	for client, fields := range targets {
		apply := func() error {
			if err := client.Set(ctx, group, fields); err != nil {
				return fmt.Errorf("no pude aplicar %s. revisá los valores y reintentá: %w", group, err)
			}
			attempts := 1
			if client == s.gate && group == "rf" && fields["rfid"] != nil {
				attempts = 4
			}
			for attempt := 0; attempt < attempts; attempt++ {
				after, err := client.Snapshot(ctx)
				if err != nil {
					return fmt.Errorf("apliqué %s pero no pude verificarlo. volvé a leer el equipo: %w", group, err)
				}
				if v, ok := after[group]; ok {
					s.config[group] = mergeValue(s.config[group], v)
				}
				if v, ok := after[group]; ok && requestedMatches(group, verifyFields, v) {
					break
				}
				if attempt+1 < attempts && s.verifyWait > 0 {
					timer := time.NewTimer(s.verifyWait)
					select {
					case <-timer.C:
					case <-ctx.Done():
						if !timer.Stop() {
							<-timer.C
						}
						return ctx.Err()
					}
				}
			}
			return nil
		}
		var err error
		if client == s.cm {
			err = s.withCMOperation(ctx, apply)
		} else {
			err = apply()
		}
		if err != nil {
			return UpdateResult{}, err
		}
	}
	actual, _ := s.config[group].(map[string]any)
	actualValue := s.config[group]
	results := make([]FieldResult, 0, len(fields))
	for k, want := range fields {
		var requested any
		_ = json.Unmarshal(want, &requested)
		var got any
		if actual != nil {
			got = actual[k]
		} else if group == "antennas" && k == "antennas" {
			got = actualValue
		}
		ok := requestedMatchesValue(k, requested, got)
		message := ""
		if group == "sound" && k == "volume" && !ok {
			message = "El equipo no aceptó este valor."
		}
		results = append(results, FieldResult{Field: k, Requested: requested, Actual: got, OK: ok, Message: message})
	}
	config := cloneMap(actual)
	if actual == nil && group == "antennas" {
		config = map[string]any{"antennas": actualValue}
	}
	return UpdateResult{Results: results, Config: config}, nil
}

func (s *Service) SetNetwork(ctx context.Context, cfg map[string]any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.adb == nil {
		return errors.New("ADB no está disponible. Conectá un equipo con ADB habilitado.")
	}
	if err := validateNetwork(cfg); err != nil {
		return err
	}
	return s.adb.SetNetwork(ctx, cfg)
}
func (s *Service) Restart(ctx context.Context) error {
	if s.adb == nil {
		return errors.New("ADB no está disponible. Conectá un equipo con ADB habilitado.")
	}
	return s.adb.Restart(ctx)
}
func (s *Service) SyncClock(ctx context.Context) error {
	if s.cm == nil {
		return errors.New("No hay un equipo conectado. Conectá primero una Century.")
	}
	now := time.Now()
	if err := s.withCMOperation(ctx, func() error { return s.cm.SyncClock(ctx, now) }); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if device, ok := s.config["device"].(map[string]any); ok {
		device["clock"] = map[string]any{"iso": now.Format(time.RFC3339), "difference_seconds": 0}
	}
	return nil
}
func (s *Service) ClearPeople(ctx context.Context) error {
	if s.cm == nil {
		return errors.New("No hay un equipo conectado. Conectá primero una Century.")
	}
	return s.withCMOperation(ctx, func() error { return s.cm.ClearPeople(ctx) })
}
func (s *Service) TestAlarm(ctx context.Context, forceBeep bool) (AlarmTestResult, error) {
	if s.cm == nil {
		return AlarmTestResult{}, errors.New("No hay un equipo conectado. Conectá primero una Century.")
	}
	result := AlarmTestResult{}
	err := s.withCMOperation(ctx, func() error {
		config, err := s.cm.Snapshot(ctx)
		if err != nil {
			return fmt.Errorf("no pude leer Beep y luz antes de probar la alarma: %w", err)
		}
		beep, err := beepFromSnapshot(config)
		if err != nil {
			return err
		}
		if beep.Mode != 2 {
			return s.cm.TestAlarm(ctx, 2*time.Second)
		}
		if !forceBeep {
			return &BeepOffError{Message: "Beep y luz está apagado: la alarma no va a sonar. Prendelo solo para la prueba."}
		}

		original := beep
		return func() (operationErr error) {
			defer func() {
				restoreErr := s.restoreBeep(ctx, original)
				if restoreErr != nil {
					operationErr = fmt.Errorf("No pude volver a apagar Beep y luz. Apagalo en Sonido y alarma. Detalle: %w", restoreErr)
					return
				}
				result.Restored = true
			}()

			beep.Mode = 1
			if err := s.setBeep(ctx, beep); err != nil {
				return fmt.Errorf("no pude prender Beep y luz para la prueba: %w", err)
			}
			return s.cm.TestAlarm(ctx, 2*time.Second)
		}()
	})
	return result, err
}

func beepFromSnapshot(config map[string]any) (cm.BeepLight, error) {
	sound, ok := config["sound"].(map[string]any)
	if !ok {
		return cm.BeepLight{}, errors.New("no pude leer Beep y luz antes de probar la alarma")
	}
	raw, ok := sound["beep"]
	if !ok || raw == nil {
		return cm.BeepLight{}, errors.New("no pude leer Beep y luz antes de probar la alarma")
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return cm.BeepLight{}, fmt.Errorf("no pude leer Beep y luz antes de probar la alarma: %w", err)
	}
	var beep cm.BeepLight
	if err := json.Unmarshal(b, &beep); err != nil {
		return cm.BeepLight{}, fmt.Errorf("no pude leer Beep y luz antes de probar la alarma: %w", err)
	}
	return beep, nil
}

func (s *Service) setBeep(ctx context.Context, beep cm.BeepLight) error {
	raw, err := json.Marshal(beep)
	if err != nil {
		return err
	}
	return s.cm.Set(ctx, "sound", map[string]json.RawMessage{"beep": raw})
}

func (s *Service) restoreBeep(ctx context.Context, beep cm.BeepLight) error {
	if err := s.setBeep(ctx, beep); err != nil {
		return err
	}
	config, err := s.cm.Snapshot(ctx)
	if err != nil {
		return err
	}
	actual, err := beepFromSnapshot(config)
	if err != nil {
		return err
	}
	if actual != beep {
		return fmt.Errorf("el equipo informó %#v en vez de %#v", actual, beep)
	}
	return nil
}

func (s *Service) withCMOperation(ctx context.Context, operation func() error) error {
	if s.inventory == nil || !s.inventory.Running() {
		return operation()
	}
	if err := s.inventory.Stop(); err != nil {
		return fmt.Errorf("no pude detener el inventario antes de usar CM: %w", err)
	}
	s.inventory.setPaused(true)
	if s.inventoryPause > 0 {
		timer := time.NewTimer(s.inventoryPause)
		select {
		case <-timer.C:
		case <-ctx.Done():
			if !timer.Stop() {
				<-timer.C
			}
			_ = s.inventory.Start()
			s.inventory.setPaused(false)
			return ctx.Err()
		}
	}
	opErr := operation()
	startErr := s.inventory.Start()
	if startErr != nil {
		s.inventory.setPaused(false)
		if opErr != nil {
			return errors.Join(opErr, fmt.Errorf("el inventario quedó detenido: no pude volver a suscribirlo: %w", startErr))
		}
		return fmt.Errorf("el inventario quedó detenido: no pude volver a suscribirlo: %w", startErr)
	}
	s.inventory.setPaused(false)
	return opErr
}

func (s *Service) Export() ([]byte, error) {
	c, e := s.Config()
	if e != nil {
		return nil, e
	}
	return json.MarshalIndent(c, "", "  ")
}

// readOnlyOnImport lista grupos y campos que la importación no escribe: la red cambia la IP,
// y las listas y algunos campos no tienen escritura conocida en este firmware.
var readOnlyOnImport = map[string]bool{
	"network": true, "device.version": true, "device.clock": true, "device.address": true,
	"operation.infrared_inputs": true, "operation.people": true, "operation.people_traffic": true,
	"sound.relay_alarm": true, "lists.whitelist": true, "lists.blacklist": true,
	// V3.1.19: POST check_whitelist da 404 y epc_list/work_mode responde código 2 con cualquier cuerpo
	"operation.check_whitelist": true, "lists.epc_list_work_mode": true,
	// V3.1.19: campos que el equipo acepta pero no aplica (fijos de fábrica)
	"operation.work_mode": true,
}

func (s *Service) Import(ctx context.Context, raw json.RawMessage, apply bool) (ImportResult, error) {
	var requested map[string]any
	if e := json.Unmarshal(raw, &requested); e != nil || requested == nil {
		return ImportResult{}, errors.New("El archivo no contiene JSON válido. Elegí un respaldo de Century.")
	}
	if len(requested) == 0 {
		return ImportResult{}, errors.New("El archivo está vacío o no contiene configuración de Century.")
	}
	if _, hasVer := requested["version"]; hasVer {
		return ImportResult{}, errors.New("El archivo no tiene el formato esperado de respaldo de Century.")
	}
	if _, hasSchema := requested["schema_version"]; hasSchema {
		return ImportResult{}, errors.New("El archivo no tiene el formato esperado de respaldo de Century.")
	}
	current, e := s.Config()
	if e != nil {
		return ImportResult{}, e
	}
	// Validar los grupos conocidos antes de armar el diff.
	if antsRaw, hasAnts := requested["antennas"]; hasAnts {
		b, _ := json.Marshal(antsRaw)
		var curAnts []map[string]any
		cb, _ := json.Marshal(current["antennas"])
		if json.Unmarshal(cb, &curAnts) == nil && len(curAnts) == 8 {
			if _, err := mergeAntennaPatch(current["antennas"], b); err != nil {
				return ImportResult{}, fmt.Errorf("Antenas inválidas en la importación: %w", err)
			}
		} else if _, isSlice := antsRaw.([]any); isSlice {
			if err := validateAntennaElements(b); err != nil {
				return ImportResult{}, fmt.Errorf("Antenas inválidas en la importación: %w", err)
			}
		}
	}
	for g, v := range requested {
		if g == "antennas" || g == "network" || knownGroupFields[g] == nil {
			continue
		}
		m, ok := v.(map[string]any)
		if !ok {
			continue
		}
		rawFields := map[string]json.RawMessage{}
		for k, fv := range m {
			if !knownGroupFields[g][k] {
				continue
			}
			fb, _ := json.Marshal(fv)
			rawFields[k] = fb
		}
		if err := validateGroupFields(g, rawFields); err != nil {
			return ImportResult{}, err
		}
	}
	// Omitir campos fijos de fábrica anidados antes del diff.
	cleaned := cloneMap(requested)
	if rf, ok := cleaned["rf"].(map[string]any); ok {
		rfCopy := cloneMap(rf)
		if rfid, ok := rf["rfid"].(map[string]any); ok {
			rfidCopy := cloneMap(rfid)
			delete(rfidCopy, "freq_band")
			if len(rfidCopy) == 0 {
				delete(rfCopy, "rfid")
			} else {
				if curRF, ok := current["rf"].(map[string]any); ok {
					if curRFID, ok := curRF["rfid"].(map[string]any); ok {
						if fb, exists := curRFID["freq_band"]; exists {
							rfidCopy["freq_band"] = fb
						}
					}
				}
				rfCopy["rfid"] = rfidCopy
			}
		}
		if len(rfCopy) == 0 {
			delete(cleaned, "rf")
		} else {
			cleaned["rf"] = rfCopy
		}
	}
	if ig, ok := cleaned["integrations"].(map[string]any); ok {
		igCopy := cloneMap(ig)
		if cl, ok := ig["cluster_config"].(map[string]any); ok {
			clCopy := cloneMap(cl)
			delete(clCopy, "gate_number")
			if len(clCopy) == 0 {
				delete(igCopy, "cluster_config")
			} else {
				if curIG, ok := current["integrations"].(map[string]any); ok {
					if curCL, ok := curIG["cluster_config"].(map[string]any); ok {
						if gn, exists := curCL["gate_number"]; exists {
							clCopy["gate_number"] = gn
						}
					}
				}
				igCopy["cluster_config"] = clCopy
			}
		}
		if len(igCopy) == 0 {
			delete(cleaned, "integrations")
		} else {
			cleaned["integrations"] = igCopy
		}
	}
	diff := []DiffEntry{}
	for _, d := range diffMaps(current, cleaned) {
		group := strings.SplitN(d.Field, ".", 2)[0]
		if group != "antennas" && knownGroupFields[group] == nil {
			continue
		}
		if !readOnlyOnImport[group] && !readOnlyOnImport[d.Field] {
			diff = append(diff, d)
		}
	}
	if apply {
		patches := map[string]map[string]any{}
		for _, d := range diff {
			parts := strings.SplitN(d.Field, ".", 2)
			if patches[parts[0]] == nil {
				patches[parts[0]] = map[string]any{}
			}
			patches[parts[0]][parts[1]] = d.Requested
		}
		groups := make([]string, 0, len(patches))
		for g := range patches {
			groups = append(groups, g)
		}
		sort.Strings(groups)
		for _, group := range groups {
			b, _ := json.Marshal(patches[group])
			if _, e := s.Update(ctx, group, b); e != nil {
				return ImportResult{}, e
			}
		}
	}
	c, _ := s.Config()
	return ImportResult{Diff: diff, Config: c}, nil
}

func stripNestedField(raw json.RawMessage, key string) json.RawMessage {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return raw
	}
	delete(m, key)
	out, err := json.Marshal(m)
	if err != nil {
		return raw
	}
	return out
}

func validateAntennaElements(raw json.RawMessage) error {
	var patches []map[string]any
	if err := json.Unmarshal(raw, &patches); err != nil || len(patches) == 0 {
		return errors.New("las antenas deben enviarse como un array no vacío")
	}
	for _, patch := range patches {
		for key, value := range patch {
			switch key {
			case "port":
				p, ok := value.(float64)
				if !ok || p < 1 || p > 8 || p != float64(int(p)) {
					return errors.New("port de antena inválido; debe estar entre 1 y 8")
				}
			case "enabled":
				if _, ok := value.(bool); !ok {
					return errors.New("El campo enabled de antena debe ser booleano.")
				}
			case "power_tenths":
				n, ok := value.(float64)
				if !ok || n != float64(int(n)) || n < 0 || n > 330 {
					return errors.New("La potencia (power_tenths) debe ser un entero entre 0 y 330 (0 a 33 dBm).")
				}
			case "dwell_ms":
				n, ok := value.(float64)
				if !ok || n != float64(int(n)) || n < 1 || n > 65535 {
					return errors.New("La permanencia (dwell_ms) debe ser un entero entre 1 y 65535.")
				}
			default:
				return fmt.Errorf("El campo %q no es válido para antenas.", key)
			}
		}
	}
	return nil
}

func validateGroupFields(group string, fields map[string]json.RawMessage) error {
	const maxTextLen = 128
	checkText := func(label string, raw json.RawMessage) error {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return fmt.Errorf("El campo %s debe ser texto.", label)
		}
		if len(s) > maxTextLen {
			return fmt.Errorf("El campo %s supera el largo máximo de %d caracteres.", label, maxTextLen)
		}
		return nil
	}
	checkPort := func(label string, v any, allowZero bool) error {
		n, ok := v.(float64)
		if !ok || n != float64(int(n)) {
			return fmt.Errorf("El campo %s debe ser un puerto entero.", label)
		}
		if allowZero && n == 0 {
			return nil
		}
		if n < 1 || n > 65535 {
			return fmt.Errorf("El campo %s debe estar entre 1 y 65535.", label)
		}
		return nil
	}
	switch group {
	case "device":
		for _, k := range []string{"name", "device_code", "warehouse_code"} {
			if raw, ok := fields[k]; ok {
				if err := checkText("device."+k, raw); err != nil {
					return err
				}
			}
		}
	case "integrations":
		for _, section := range []string{"report", "security_epc_config", "backup_security_epc_config"} {
			if raw, ok := fields[section]; ok {
				var m map[string]any
				if err := json.Unmarshal(raw, &m); err != nil || m == nil {
					continue
				}
				enabled := false
				if en, ok := m["enable"].(float64); ok && en != 0 {
					enabled = true
				} else if eb, ok := m["enable"].(bool); ok && eb {
					enabled = true
				}
				if p, ok := m["server_port"]; ok {
					if err := checkPort(section+".server_port", p, !enabled); err != nil {
						return err
					}
				}
				if ip, ok := m["server_ip"].(string); ok && len(ip) > maxTextLen {
					return fmt.Errorf("El campo %s.server_ip supera el largo máximo de %d caracteres.", section, maxTextLen)
				}
				if tok, ok := m["auth_token"].(string); ok && len(tok) > maxTextLen {
					return fmt.Errorf("El campo %s.auth_token supera el largo máximo de %d caracteres.", section, maxTextLen)
				}
			}
		}
		if raw, ok := fields["cluster_config"]; ok {
			var m map[string]any
			if err := json.Unmarshal(raw, &m); err == nil && m != nil {
				if p, ok := m["listen_port"]; ok {
					if err := checkPort("cluster_config.listen_port", p, false); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

func (s *Service) clientsFor(group string, fields map[string]json.RawMessage) map[Client]map[string]json.RawMessage {
	result := map[Client]map[string]json.RawMessage{}
	add := func(c Client, keys ...string) {
		if c == nil {
			return
		}
		out := map[string]json.RawMessage{}
		for _, k := range keys {
			if v, ok := fields[k]; ok {
				out[k] = v
			}
		}
		if len(out) > 0 {
			result[c] = out
		}
	}
	switch group {
	case "antennas", "sound", "device":
		add(s.cm, keys(fields)...)
	case "rf":
		add(s.cm, "rssi_filter")
		add(s.gate, "rfid")
	case "operation":
		add(s.cm, "work_mode", "union_alarm_mode", "standalone", "match_list_type", "alarm_compare", "alarm_unit", "infrared_inputs", "infrared_relay_mode", "people")
		add(s.gate, "people_traffic", "heartbeat_interval", "whitelist_duration", "check_whitelist_enable", "check_whitelist", "security_default_alarm")
	default:
		add(s.gate, keys(fields)...)
	}
	return result
}

func keys(m map[string]json.RawMessage) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
func validateNetwork(c map[string]any) error {
	method, _ := c["method"].(string)
	if method != "manual" && method != "dhcp" && method != "auto" {
		return errors.New("método de red inválido. elegí manual o dhcp")
	}
	if method != "manual" {
		return nil
	}
	ip, _ := c["ip"].(string)
	gw, _ := c["gateway"].(string)
	prefix, ok := c["prefix"].(float64)
	if !ok {
		if n, yes := c["prefix"].(int); yes {
			prefix = float64(n)
		}
	}
	a, e := netip.ParseAddr(ip)
	if e != nil || !a.Is4() {
		return errors.New("IP IPv4 inválida. revisá la dirección")
	}
	g, e := netip.ParseAddr(gw)
	if e != nil || !g.Is4() {
		return errors.New("gateway IPv4 inválido. revisá la dirección")
	}
	if prefix < 1 || prefix > 30 {
		return errors.New("prefijo inválido. usá un valor entre 1 y 30")
	}
	if !netip.PrefixFrom(a, int(prefix)).Masked().Contains(g) {
		return errors.New("el gateway no pertenece a la red de la IP. revisá IP y prefijo")
	}
	return nil
}
func sanitizeBackupHex(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F') {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "desconocido"
	}
	return b.String()
}

func sanitizeBackupIP(raw string) string {
	addr, err := netip.ParseAddr(strings.TrimSpace(raw))
	if err != nil {
		return "desconocido"
	}
	return strings.ReplaceAll(addr.String(), ":", "")
}

func saveBackup(config map[string]any, name, injectedDir string) (string, error) {
	dir := injectedDir
	var e error
	if dir == "" {
		dir, e = os.UserConfigDir()
		if e != nil {
			return "", e
		}
		dir = filepath.Join(dir, "century-demo", "respaldos")
	}
	if e = os.MkdirAll(dir, 0700); e != nil {
		return "", e
	}
	base := filepath.Base(strings.TrimSpace(name))
	if base == "" || base == "." || base == ".." || base != name {
		base = "desconocido"
	}
	safeName := base + "-" + time.Now().Format("20060102-150405") + ".json"
	absDir, e := filepath.Abs(dir)
	if e != nil {
		return "", e
	}
	path := filepath.Join(absDir, safeName)
	rel, e := filepath.Rel(absDir, path)
	if e != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return "", errors.New("ruta de respaldo inválida")
	}
	b, e := json.MarshalIndent(config, "", "  ")
	if e == nil {
		e = os.WriteFile(path, b, 0600)
	}
	return path, e
}
func mergeMaps(a, b map[string]any) map[string]any {
	r := cloneMap(a)
	for k, v := range b {
		if left, ok := r[k].(map[string]any); ok {
			if right, ok := v.(map[string]any); ok {
				r[k] = mergeMaps(left, right)
				continue
			}
		}
		r[k] = v
	}
	return r
}

func mergeValue(a, b any) any {
	var left, right any
	if raw, err := json.Marshal(a); err != nil || json.Unmarshal(raw, &left) != nil {
		return b
	}
	if raw, err := json.Marshal(b); err != nil || json.Unmarshal(raw, &right) != nil {
		return b
	}
	return deepMergeAny(left, right)
}

func deepMergeAny(a, b any) any {
	left, lok := a.(map[string]any)
	right, rok := b.(map[string]any)
	if !lok || !rok {
		return b
	}
	result := cloneMap(left)
	for key, value := range right {
		if old, ok := result[key]; ok {
			result[key] = deepMergeAny(old, value)
		} else {
			result[key] = value
		}
	}
	return result
}

func deepMergedFields(current map[string]any, fields map[string]json.RawMessage) map[string]json.RawMessage {
	result := map[string]json.RawMessage{}
	for key, patch := range fields {
		var value any
		_ = json.Unmarshal(patch, &value)
		if base, ok := current[key]; ok {
			value = mergeValue(base, value)
		}
		result[key], _ = json.Marshal(value)
	}
	return result
}

func mergeAntennaPatch(current any, raw json.RawMessage) (json.RawMessage, error) {
	var existing []map[string]any
	b, _ := json.Marshal(current)
	if err := json.Unmarshal(b, &existing); err != nil || len(existing) != 8 {
		return nil, errors.New("no se puede actualizar antenas: el GET previo no devolvió exactamente 8 antenas; no se escribió nada")
	}
	// La UI manda {"antennas":[...]}; también se acepta el array solo.
	var wrapped struct {
		Antennas json.RawMessage `json:"antennas"`
	}
	if json.Unmarshal(raw, &wrapped) == nil && len(wrapped.Antennas) > 0 {
		raw = wrapped.Antennas
	}
	var patches []map[string]any
	if err := json.Unmarshal(raw, &patches); err != nil || len(patches) == 0 {
		return nil, errors.New("las antenas deben enviarse como un array no vacío")
	}
	indexed := false
	for _, patch := range patches {
		if _, ok := patch["port"]; ok {
			indexed = true
			break
		}
	}
	if !indexed && len(patches) != 8 {
		return nil, errors.New("un array parcial de antenas debe indicar port (1..8) en cada elemento")
	}
	for i, patch := range patches {
		index := i
		if port, ok := patch["port"]; ok {
			p, ok := port.(float64)
			if !ok || p < 1 || p > 8 || p != float64(int(p)) {
				return nil, errors.New("port de antena inválido; debe estar entre 1 y 8")
			}
			index = int(p) - 1
		}
		for key, value := range patch {
			if key == "port" {
				continue
			}
			switch key {
			case "enabled":
				if _, ok := value.(bool); !ok {
					return nil, errors.New("El campo enabled de antena debe ser booleano.")
				}
			case "power_tenths":
				n, ok := value.(float64)
				if !ok || n != float64(int(n)) || n < 0 || n > 330 {
					return nil, errors.New("La potencia (power_tenths) debe ser un entero entre 0 y 330 (0 a 33 dBm).")
				}
			case "dwell_ms":
				n, ok := value.(float64)
				if !ok || n != float64(int(n)) || n < 1 || n > 65535 {
					return nil, errors.New("La permanencia (dwell_ms) debe ser un entero entre 1 y 65535.")
				}
			default:
				return nil, fmt.Errorf("El campo %q no es válido para antenas.", key)
			}
			existing[index][key] = value
		}
	}
	allOff := true
	for _, antenna := range existing {
		if enabled, ok := antenna["enabled"].(bool); ok && enabled {
			allOff = false
			break
		}
	}
	if allOff {
		return nil, errors.New("no se pueden apagar todas las antenas")
	}
	return json.Marshal(existing)
}

func requestedMatches(group string, fields map[string]json.RawMessage, actual any) bool {
	if group == "antennas" {
		var patches, got []map[string]any
		b, _ := json.Marshal(actual)
		if json.Unmarshal(fields["antennas"], &patches) != nil || json.Unmarshal(b, &got) != nil || len(got) != 8 {
			return false
		}
		for i, patch := range patches {
			index := i
			if port, ok := patch["port"].(float64); ok {
				index = int(port) - 1
			}
			for key, want := range patch {
				if key != "port" && !jsonEqual(want, got[index][key]) {
					return false
				}
			}
		}
		return true
	}
	return requestedMatchesValueMap(fields, actual)
}

func requestedMatchesValueMap(fields map[string]json.RawMessage, actual any) bool {
	values, _ := actual.(map[string]any)
	for key, raw := range fields {
		var want any
		if json.Unmarshal(raw, &want) != nil || !requestedMatchesValue(key, want, values[key]) {
			return false
		}
	}
	return true
}

func requestedMatchesValue(_ string, requested, actual any) bool {
	wantMap, wok := requested.(map[string]any)
	gotMap, gok := actual.(map[string]any)
	if wok && gok {
		for key, want := range wantMap {
			if !requestedMatchesValue(key, want, gotMap[key]) {
				return false
			}
		}
		return true
	}
	return jsonEqual(requested, actual)
}
func cloneMap(in map[string]any) map[string]any {
	r := map[string]any{}
	for k, v := range in {
		r[k] = v
	}
	return r
}
func jsonEqual(a, b any) bool {
	return string(normalizedJSON(a)) == string(normalizedJSON(b))
}

// normalizedJSON pasa structs y mapas por any para que el orden de campos no cuente.
func normalizedJSON(v any) []byte {
	b, _ := json.Marshal(v)
	var generic any
	if json.Unmarshal(b, &generic) != nil {
		return b
	}
	out, _ := json.Marshal(generic)
	return out
}
func diffMaps(a, b map[string]any) []DiffEntry {
	r := []DiffEntry{}
	for g, v := range b {
		am, _ := a[g].(map[string]any)
		bm, _ := v.(map[string]any)
		for k, w := range bm {
			if !jsonEqual(am[k], w) {
				r = append(r, DiffEntry{g + "." + k, am[k], w})
			}
		}
	}
	return r
}
