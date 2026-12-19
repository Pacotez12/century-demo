package gateapi

import "encoding/json"

// RFIDConfig representa la configuración RF en /eralink/api/gate/rfid_config.
type RFIDConfig struct {
	InventoryMode int `json:"inventory_mode"`
	SessionValue  int `json:"session_value"`
	TargetState   int `json:"target_state"`
	TargetValue   int `json:"target_value"`
	FreqBand      int `json:"freq_band"`
}

// WorkMode representa el rol maestro/esclavo en /eralink/api/gate/work_mode.
type WorkMode struct {
	Role              int    `json:"role"`
	MasterIP          string `json:"master_ip"`
	ConnectionTimeout int    `json:"connection_timeout"`
	ReadTimeout       int    `json:"read_timeout"`
}

// ReportConfig representa el reporte HTTP en /eralink/api/gate/report_config.
type ReportConfig struct {
	Enable            int    `json:"enable"`
	ServerIP          string `json:"server_ip"`
	ServerPort        int    `json:"server_port"`
	AuthToken         string `json:"auth_token"`
	Interval          int    `json:"interval"`
	ConnectionTimeout int    `json:"connection_timeout"`
	ReadTimeout       int    `json:"read_timeout"`
}

// WhitelistEntry representa una entrada de /eralink/api/gate/whitelist.
type WhitelistEntry struct {
	Ant int    `json:"ant"`
	EPC string `json:"epc"`
}

// BlacklistEntry representa una entrada de /eralink/api/gate/blacklist.
type BlacklistEntry struct {
	EPC string `json:"epc"`
}

// UnmarshalJSON acepta tanto un string EPC como un objeto {"epc": "..."}.
func (b *BlacklistEntry) UnmarshalJSON(data []byte) error {
	var epc string
	if err := json.Unmarshal(data, &epc); err == nil {
		b.EPC = epc
		return nil
	}
	type alias BlacklistEntry
	var obj alias
	if err := json.Unmarshal(data, &obj); err != nil {
		return err
	}
	*b = BlacklistEntry(obj)
	return nil
}

// PeopleTraffic representa los contadores de tráfico en /eralink/api/gate/people_traffic.
type PeopleTraffic struct {
	PeopleIn  uint `json:"people_in"`
	PeopleOut uint `json:"people_out"`
}

// CheckWhitelist representa los parámetros de chequeo en /eralink/api/gate/check_whitelist.
type CheckWhitelist struct {
	Time  int `json:"time"`
	Count int `json:"count"`
	Power int `json:"power"`
}

// SecurityEPCConfig representa la configuración del servidor de EPC de seguridad (principal o respaldo).
type SecurityEPCConfig struct {
	Enable            int    `json:"enable"`
	ServerIP          string `json:"server_ip"`
	ServerPort        int    `json:"server_port"`
	ConnectionTimeout int    `json:"connection_timeout"`
	ReadTimeout       int    `json:"read_timeout"`
}

// ClusterConfig representa la configuración de clúster en /eralink/api/gate/cluster_config.
type ClusterConfig struct {
	Enable     int `json:"enable"`
	Role       int `json:"role"`
	ListenPort int `json:"listen_port"`
	GateNumber int `json:"gate_number"`
}

// FactoryConfig representa los ticks de fábrica en /eralink/api/gate/factory_config.
type FactoryConfig struct {
	BeepOnTick  int `json:"beep_on_tick"`
	BeepOffTick int `json:"beep_off_tick"`
}
