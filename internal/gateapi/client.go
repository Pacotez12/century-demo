package gateapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	defaultTimeout   = 5 * time.Second
	maxResponseBytes = 4 << 20
	basePath         = "/eralink/api/gate"
)

// APIError indica que el lector respondió con un código distinto de 0.
type APIError struct {
	Path string
	Code int
}

func (e *APIError) Error() string {
	return fmt.Sprintf("el lector rechazó %s (código %d). revisá los parámetros enviados o el estado del equipo", e.Path, e.Code)
}

// Client es el cliente HTTP tipado para /eralink/api/gate/*.
type Client struct {
	baseURL    string
	httpClient *http.Client
}

// NewClient crea un cliente HTTP apuntando a http://<ip> (o URL completa) con el timeout indicado.
func NewClient(ipOrBaseURL string, timeout time.Duration) *Client {
	base := strings.TrimRight(strings.TrimSpace(ipOrBaseURL), "/")
	if !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
		base = "http://" + base
	}
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	return &Client{
		baseURL: base,
		httpClient: &http.Client{
			Timeout: timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

type envelope struct {
	Code int             `json:"code"`
	Data json.RawMessage `json:"data"`
}

func (c *Client) doJSON(ctx context.Context, method, route string, body any, out any) error {
	path := basePath + route
	var reqBody io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("no se pudo serializar la petición para %s: %w", path, err)
		}
		reqBody = bytes.NewReader(raw)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reqBody)
	if err != nil {
		return fmt.Errorf("no se pudo crear la petición a %s: %w", path, err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("no se pudo conectar con el lector en %s (%v). verificá la red y que el equipo esté encendido", path, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return fmt.Errorf("el lector devolvió una redirección HTTP %d en %s; no se siguen redirecciones por seguridad", resp.StatusCode, path)
	}
	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return fmt.Errorf("error leyendo la respuesta del lector en %s (%v). reintentá la operación", path, err)
	}
	if len(rawResp) > maxResponseBytes {
		return fmt.Errorf("la respuesta del lector en %s supera el límite de %d MB", path, maxResponseBytes>>20)
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("el lector respondió HTTP %d en %s. verificá la ruta y la versión del firmware", resp.StatusCode, path)
	}

	var env envelope
	if err := json.Unmarshal(rawResp, &env); err != nil {
		return fmt.Errorf("respuesta JSON inválida del lector en %s (%v). verificá la versión del firmware", path, err)
	}
	if env.Code != 0 {
		return &APIError{Path: path, Code: env.Code}
	}
	if out != nil {
		if len(env.Data) == 0 {
			return fmt.Errorf("el lector respondió sin campo data en %s. verificá el estado del equipo", path)
		}
		if err := json.Unmarshal(env.Data, out); err != nil {
			return fmt.Errorf("formato inesperado en data de %s (%v). verificá la versión del firmware", path, err)
		}
	}
	return nil
}

func getData[T any](ctx context.Context, c *Client, route string) (T, error) {
	var out T
	err := c.doJSON(ctx, http.MethodGet, route, nil, &out)
	return out, err
}

func (c *Client) post(ctx context.Context, route string, body any) error {
	return c.doJSON(ctx, http.MethodPost, route, body, nil)
}

// GetRFIDConfig obtiene la configuración RF (/eralink/api/gate/rfid_config).
func (c *Client) GetRFIDConfig(ctx context.Context) (RFIDConfig, error) {
	res, err := getData[struct {
		RFIDConfig RFIDConfig `json:"rfid_config"`
	}](ctx, c, "/rfid_config")
	return res.RFIDConfig, err
}

// SetRFIDConfig actualiza la configuración RF (/eralink/api/gate/rfid_config).
func (c *Client) SetRFIDConfig(ctx context.Context, cfg RFIDConfig) error {
	return c.post(ctx, "/rfid_config", cfg)
}

// GetWorkMode obtiene el modo maestro/esclavo (/eralink/api/gate/work_mode).
func (c *Client) GetWorkMode(ctx context.Context) (WorkMode, error) {
	res, err := getData[struct {
		WorkMode WorkMode `json:"work_mode"`
	}](ctx, c, "/work_mode")
	return res.WorkMode, err
}

// SetWorkMode actualiza el modo maestro/esclavo (/eralink/api/gate/work_mode).
func (c *Client) SetWorkMode(ctx context.Context, cfg WorkMode) error {
	return c.post(ctx, "/work_mode", cfg)
}

// GetReportConfig obtiene la configuración de reporte HTTP (/eralink/api/gate/report_config).
func (c *Client) GetReportConfig(ctx context.Context) (ReportConfig, error) {
	res, err := getData[struct {
		ReportConfig ReportConfig `json:"report_config"`
	}](ctx, c, "/report_config")
	return res.ReportConfig, err
}

// SetReportConfig actualiza la configuración de reporte HTTP (/eralink/api/gate/report_config).
func (c *Client) SetReportConfig(ctx context.Context, cfg ReportConfig) error {
	return c.post(ctx, "/report_config", cfg)
}

// GetWhitelist obtiene la whitelist (/eralink/api/gate/whitelist). Solo GET: el cuerpo POST no está documentado en C0.
func (c *Client) GetWhitelist(ctx context.Context) ([]WhitelistEntry, error) {
	res, err := getData[struct {
		Whitelist []WhitelistEntry `json:"whitelist"`
	}](ctx, c, "/whitelist")
	return res.Whitelist, err
}

// GetBlacklist obtiene la blacklist (/eralink/api/gate/blacklist). Solo GET: el cuerpo POST no está documentado en C0.
func (c *Client) GetBlacklist(ctx context.Context) ([]BlacklistEntry, error) {
	res, err := getData[struct {
		Blacklist []BlacklistEntry `json:"blacklist"`
	}](ctx, c, "/blacklist")
	return res.Blacklist, err
}

// GetEPCListWorkMode obtiene el modo de evaluación de listas (/eralink/api/gate/epc_list/work_mode).
func (c *Client) GetEPCListWorkMode(ctx context.Context) (int, error) {
	res, err := getData[struct {
		Mode int `json:"epc_list_work_mode"`
	}](ctx, c, "/epc_list/work_mode")
	return res.Mode, err
}

// SetEPCListWorkMode actualiza el modo de evaluación de listas (/eralink/api/gate/epc_list/work_mode).
func (c *Client) SetEPCListWorkMode(ctx context.Context, mode int) error {
	return c.post(ctx, "/epc_list/work_mode", struct {
		Mode int `json:"epc_list_work_mode"`
	}{Mode: mode})
}

// GetPeopleTraffic obtiene los contadores de personas (/eralink/api/gate/people_traffic).
func (c *Client) GetPeopleTraffic(ctx context.Context) (PeopleTraffic, error) {
	res, err := getData[struct {
		PeopleTraffic PeopleTraffic `json:"people_traffic"`
	}](ctx, c, "/people_traffic")
	return res.PeopleTraffic, err
}

// SetPeopleTraffic actualiza los contadores de personas (/eralink/api/gate/people_traffic).
func (c *Client) SetPeopleTraffic(ctx context.Context, cfg PeopleTraffic) error {
	return c.post(ctx, "/people_traffic", cfg)
}

// GetHeartbeatInterval obtiene el intervalo de heartbeat (/eralink/api/gate/heartbeat_interval).
func (c *Client) GetHeartbeatInterval(ctx context.Context) (int, error) {
	res, err := getData[struct {
		Interval int `json:"heartbeat_interval"`
	}](ctx, c, "/heartbeat_interval")
	return res.Interval, err
}

// SetHeartbeatInterval actualiza el intervalo de heartbeat (/eralink/api/gate/heartbeat_interval).
func (c *Client) SetHeartbeatInterval(ctx context.Context, interval int) error {
	return c.post(ctx, "/heartbeat_interval", struct {
		Interval int `json:"heartbeat_interval"`
	}{Interval: interval})
}

// GetWhitelistDuration obtiene la duración de validez de la whitelist (/eralink/api/gate/whitelist_duration).
func (c *Client) GetWhitelistDuration(ctx context.Context) (int64, error) {
	res, err := getData[struct {
		Duration int64 `json:"whitelist_duration"`
	}](ctx, c, "/whitelist_duration")
	return res.Duration, err
}

// SetWhitelistDuration actualiza la duración de validez de la whitelist (/eralink/api/gate/whitelist_duration).
func (c *Client) SetWhitelistDuration(ctx context.Context, duration int64) error {
	return c.post(ctx, "/whitelist_duration", struct {
		Duration int64 `json:"whitelist_duration"`
	}{Duration: duration})
}

// GetSecurityDefaultAlarm obtiene la alarma por defecto (/eralink/api/gate/security_default_alarm).
func (c *Client) GetSecurityDefaultAlarm(ctx context.Context) (int, error) {
	res, err := getData[struct {
		Alarm int `json:"security_default_alarm"`
	}](ctx, c, "/security_default_alarm")
	return res.Alarm, err
}

// SetSecurityDefaultAlarm actualiza la alarma por defecto (/eralink/api/gate/security_default_alarm).
func (c *Client) SetSecurityDefaultAlarm(ctx context.Context, alarm int) error {
	return c.post(ctx, "/security_default_alarm", struct {
		Alarm int `json:"security_default_alarm"`
	}{Alarm: alarm})
}

// GetCheckWhitelistEnable consulta si el chequeo de whitelist está habilitado (/eralink/api/gate/check_whitelist_enable).
func (c *Client) GetCheckWhitelistEnable(ctx context.Context) (bool, error) {
	res, err := getData[struct {
		Enable bool `json:"enable"`
	}](ctx, c, "/check_whitelist_enable")
	return res.Enable, err
}

// SetCheckWhitelistEnable habilita o deshabilita el chequeo de whitelist (/eralink/api/gate/check_whitelist_enable).
func (c *Client) SetCheckWhitelistEnable(ctx context.Context, enable bool) error {
	// el firmware V3.1.19 rechaza {"enable":1} con código 1; acepta booleano
	return c.post(ctx, "/check_whitelist_enable", struct {
		Enable bool `json:"enable"`
	}{Enable: enable})
}

// GetCheckWhitelist obtiene los parámetros de chequeo de whitelist (/eralink/api/gate/check_whitelist).
func (c *Client) GetCheckWhitelist(ctx context.Context) (CheckWhitelist, error) {
	return getData[CheckWhitelist](ctx, c, "/check_whitelist")
}

// SetCheckWhitelist actualiza los parámetros de chequeo de whitelist (/eralink/api/gate/check_whitelist).
func (c *Client) SetCheckWhitelist(ctx context.Context, cfg CheckWhitelist) error {
	return c.post(ctx, "/check_whitelist", cfg)
}

// GetSecurityEPCConfig obtiene la configuración del servidor de EPC de seguridad (/eralink/api/gate/security_epc_config).
func (c *Client) GetSecurityEPCConfig(ctx context.Context) (SecurityEPCConfig, error) {
	res, err := getData[struct {
		SecurityEPCConfig SecurityEPCConfig `json:"security_epc_config"`
	}](ctx, c, "/security_epc_config")
	return res.SecurityEPCConfig, err
}

// SetSecurityEPCConfig actualiza la configuración del servidor de EPC de seguridad (/eralink/api/gate/security_epc_config).
func (c *Client) SetSecurityEPCConfig(ctx context.Context, cfg SecurityEPCConfig) error {
	return c.post(ctx, "/security_epc_config", cfg)
}

// GetBackupSecurityEPCConfig obtiene la configuración del servidor de EPC de respaldo (/eralink/api/gate/backup_security_epc_config).
func (c *Client) GetBackupSecurityEPCConfig(ctx context.Context) (SecurityEPCConfig, error) {
	res, err := getData[struct {
		SecurityEPCConfig SecurityEPCConfig `json:"security_epc_config"`
	}](ctx, c, "/backup_security_epc_config")
	return res.SecurityEPCConfig, err
}

// SetBackupSecurityEPCConfig actualiza la configuración del servidor de EPC de respaldo (/eralink/api/gate/backup_security_epc_config).
func (c *Client) SetBackupSecurityEPCConfig(ctx context.Context, cfg SecurityEPCConfig) error {
	return c.post(ctx, "/backup_security_epc_config", cfg)
}

// GetClusterConfig obtiene la configuración de clúster (/eralink/api/gate/cluster_config).
func (c *Client) GetClusterConfig(ctx context.Context) (ClusterConfig, error) {
	res, err := getData[struct {
		ClusterConfig ClusterConfig `json:"cluster_config"`
	}](ctx, c, "/cluster_config")
	return res.ClusterConfig, err
}

// SetClusterConfig actualiza la configuración de clúster (/eralink/api/gate/cluster_config).
func (c *Client) SetClusterConfig(ctx context.Context, cfg ClusterConfig) error {
	return c.post(ctx, "/cluster_config", cfg)
}

// GetFactoryConfig obtiene los ticks de fábrica (/eralink/api/gate/factory_config).
func (c *Client) GetFactoryConfig(ctx context.Context) (FactoryConfig, error) {
	res, err := getData[struct {
		FactoryConfig FactoryConfig `json:"factory_config"`
	}](ctx, c, "/factory_config")
	return res.FactoryConfig, err
}

// SetFactoryConfig actualiza los ticks de fábrica (/eralink/api/gate/factory_config).
func (c *Client) SetFactoryConfig(ctx context.Context, cfg FactoryConfig) error {
	return c.post(ctx, "/factory_config", cfg)
}
