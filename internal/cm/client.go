package cm

import (
	"errors"
	"fmt"
	"net"
	"sync"
	"time"
)

type Client struct {
	address   string
	timeout   time.Duration
	requestMu sync.Mutex
	stateMu   sync.Mutex
	conn      net.Conn
	pending   *pendingRequest
	callback  ReportCallbackWithRSSI
	active    bool
	closed    bool
	stopCh    chan struct{}
	lastDial  time.Time
}

type pendingRequest struct {
	opcode byte
	result chan requestResult
}
type requestResult struct {
	response Response
	err      error
}

func NewClient(address string, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	return &Client{address: address, timeout: timeout, stopCh: make(chan struct{})}
}

func (c *Client) Close() error {
	c.stateMu.Lock()
	if !c.closed {
		c.closed = true
		close(c.stopCh)
	}
	active := c.active
	conn := c.conn
	c.stateMu.Unlock()

	if conn != nil {
		// Acota cualquier lectura/escritura en curso para que Close no espere más de ~1 s.
		_ = conn.SetDeadline(time.Now().Add(800 * time.Millisecond))
	}

	c.requestMu.Lock()
	defer c.requestMu.Unlock()
	var stopErr error
	if active && c.conn != nil {
		stopTimeout := c.timeout
		if stopTimeout > 800*time.Millisecond {
			stopTimeout = 800 * time.Millisecond
		}
		_, stopErr = c.requestLocked(0x2b, []byte{0}, stopTimeout)
	}
	c.stateMu.Lock()
	c.active = false
	c.callback = nil
	c.stateMu.Unlock()
	closeErr := c.closeLocked()
	return errors.Join(stopErr, closeErr)
}

func (c *Client) Do(opcode byte, payload []byte) (Response, error) {
	c.requestMu.Lock()
	defer c.requestMu.Unlock()
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		if err := c.connectLocked(); err != nil {
			lastErr = err
			continue
		}
		response, err := c.requestLocked(opcode, payload, c.timeout)
		if err == nil {
			return response, nil
		}
		if errors.Is(err, ErrUnsupported) {
			return Response{}, err
		}
		lastErr = err
		_ = c.closeLocked()
	}
	return Response{}, fmt.Errorf("cm: request 0x%02x: %w", opcode, lastErr)
}

// StartWithRSSI starts inventory on the same CM connection used by Do.
func (c *Client) StartWithRSSI(callback ReportCallbackWithRSSI) error {
	c.requestMu.Lock()
	defer c.requestMu.Unlock()
	c.stateMu.Lock()
	if c.active {
		c.stateMu.Unlock()
		return errors.New("cm: inventario ya iniciado")
	}
	c.active, c.callback = true, callback
	c.stateMu.Unlock()
	if err := c.connectLocked(); err != nil {
		c.setInactive()
		return err
	}
	if _, err := c.requestLocked(0x2b, []byte{1}, c.timeout); err != nil {
		c.setInactive()
		_ = c.closeLocked()
		return err
	}
	return nil
}

func (c *Client) Start(callback ReportCallback) error {
	return c.StartWithRSSI(func(epc string, antenna int, _ float64, raw []byte) {
		if callback != nil {
			callback(epc, antenna, raw)
		}
	})
}

// Stop disables inventory without closing the shared CM connection.
func (c *Client) Stop() error {
	c.requestMu.Lock()
	defer c.requestMu.Unlock()
	c.stateMu.Lock()
	active := c.active
	c.stateMu.Unlock()
	if !active {
		return nil
	}
	// El ack de 0x2b 00 llega al terminar la ronda en curso (dwell hasta 1 s más la red).
	_, err := c.requestLocked(0x2b, []byte{0}, c.timeout)
	if errors.Is(err, ErrUnsupported) {
		// Con reportes en curso el equipo a veces responde 0x10 a la parada; reintentar es inocuo.
		time.Sleep(300 * time.Millisecond)
		_, err = c.requestLocked(0x2b, []byte{0}, c.timeout)
	}
	c.setInactive()
	if err != nil {
		_ = c.closeLocked()
	}
	return err
}

func (c *Client) GetVersion() (string, error)       { return c.getString(0x31) }
func (c *Client) GetDeviceCode() (string, error)    { return c.getString(0x50) }
func (c *Client) GetWarehouseCode() (string, error) { return c.getString(0x51) }
func (c *Client) GetDeviceName() (string, error)    { return c.getString(0x60) }
func (c *Client) GetDeviceAddress() (DeviceAddress, error) {
	return c.getTyped(0x52, func(v any) (DeviceAddress, error) { return v.(DeviceAddress), nil })
}
func (c *Client) GetAntennas() ([]Antenna, error) {
	response, err := c.Do(0x55, nil)
	if err != nil {
		return nil, err
	}
	return DecodeAntennas(response.Payload)
}
func (c *Client) GetWorkMode() (WorkMode, error)         { return c.getTyped(0x53, cast[WorkMode]) }
func (c *Client) GetAlarmCompare() (AlarmCompare, error) { return c.getTyped(0x5a, cast[AlarmCompare]) }
func (c *Client) GetAlarmUnit() (AlarmUnit, error)       { return c.getTyped(0x63, cast[AlarmUnit]) }
func (c *Client) GetRSSIFilter() (RSSIFilter, error)     { return c.getTyped(0x56, cast[RSSIFilter]) }
func (c *Client) GetUnionAlarmMode() (UnionAlarmMode, error) {
	return c.getTyped(0x57, cast[UnionAlarmMode])
}
func (c *Client) GetBeepLight() (BeepLight, error) { return c.getTyped(0x58, cast[BeepLight]) }
func (c *Client) GetInfraredInputs() (InfraredInputs, error) {
	return c.getTyped(0x62, cast[InfraredInputs])
}
func (c *Client) GetBeepVolume() (BeepVolume, error) { return c.getTyped(0x61, cast[BeepVolume]) }
func (c *Client) GetRelayAlarm() (RelayAlarm, error) { return c.getTyped(0x59, cast[RelayAlarm]) }
func (c *Client) GetStandaloneMode() (StandaloneMode, error) {
	return c.getTyped(0x5c, cast[StandaloneMode])
}
func (c *Client) GetMatchListType() (MatchListType, error) {
	return c.getTyped(0x5d, cast[MatchListType])
}
func (c *Client) GetClock(location *time.Location) (time.Time, error) {
	response, err := c.Do(0x5f, nil)
	if err != nil {
		return time.Time{}, err
	}
	return DecodeClock(response.Payload, location)
}
func (c *Client) GetPeopleTraffic() (PeopleTraffic, error) {
	return c.getTyped(0x54, cast[PeopleTraffic])
}
func (c *Client) GetInfraredRelayMode() (InfraredRelayMode, error) {
	return c.getTyped(0x64, cast[InfraredRelayMode])
}

func (c *Client) GetAlarmCondition() ([]byte, error) {
	response, err := c.Do(0x5b, nil)
	if err != nil {
		return nil, err
	}
	return response.Payload, nil
}

func (c *Client) SetDeviceCode(value string) error    { return c.set(0x70, []byte(value)) }
func (c *Client) SetWarehouseCode(value string) error { return c.set(0x71, []byte(value)) }
func (c *Client) SetDeviceName(value string) error    { return c.set(0x80, []byte(value)) }
func (c *Client) SetHeartbeat(interval byte) error    { return c.set(0x10, []byte{interval}) }
func (c *Client) SetDeviceAddress(value DeviceAddress) error {
	return c.set(0x72, EncodeDeviceAddress(value))
}
func (c *Client) SetAntennas(value []Antenna) error {
	payload, err := EncodeAntennas(value)
	if err != nil {
		return err
	}
	return c.set(0x75, payload)
}
func (c *Client) SetWorkMode(value WorkMode) error { return c.set(0x73, EncodeWorkMode(value)) }
func (c *Client) SetAlarmCompare(value AlarmCompare) error {
	return c.set(0x7a, EncodeAlarmCompare(value))
}
func (c *Client) SetAlarmUnit(value AlarmUnit) error   { return c.set(0x83, EncodeAlarmUnit(value)) }
func (c *Client) SetRSSIFilter(value RSSIFilter) error { return c.set(0x76, EncodeRSSIFilter(value)) }
func (c *Client) SetUnionAlarmMode(value UnionAlarmMode) error {
	return c.set(0x77, EncodeUnionAlarmMode(value))
}
func (c *Client) SetBeepLight(value BeepLight) error     { return c.set(0x78, EncodeBeepLight(value)) }
func (c *Client) SetBeepVolume(value BeepVolume) error   { return c.set(0x81, EncodeBeepVolume(value)) }
func (c *Client) SetRelayAlarm(value RelayAlarm) error   { return c.set(0x79, EncodeRelayAlarm(value)) }
func (c *Client) ActivateHostAlarm() error               { return c.set(0x33, nil) }
func (c *Client) StopHostAlarm() error                   { return c.set(0x34, nil) }
func (c *Client) SetAlarmCondition(payload []byte) error { return c.set(0x7b, payload) }
func (c *Client) SetStandaloneMode(value StandaloneMode) error {
	return c.set(0x7c, EncodeStandaloneMode(value))
}
func (c *Client) SetMatchListType(value MatchListType) error {
	return c.set(0x7d, EncodeMatchListType(value))
}
func (c *Client) SetClock(value time.Time) error {
	payload, err := EncodeClock(value)
	if err != nil {
		return err
	}
	return c.set(0x7f, payload)
}
func (c *Client) ClearPeople() error     { return c.set(0x74, nil) }
func (c *Client) RefreshAntennas() error { return c.set(0x82, nil) }
func (c *Client) SetOppositeDirection(enabled bool) error {
	if enabled {
		return c.set(0x32, []byte{1})
	}
	return c.set(0x32, []byte{0})
}
func (c *Client) SubscribeReports(enabled bool) error {
	if enabled {
		return c.set(0x2b, []byte{1})
	}
	return c.set(0x2b, []byte{0})
}
func (c *Client) SetInfraredRelayMode(value InfraredRelayMode) error {
	return c.set(0x84, EncodeInfraredRelayMode(value))
}

func (c *Client) getString(opcode byte) (string, error) {
	response, err := c.Do(opcode, nil)
	if err != nil {
		return "", err
	}
	value, err := DecodePayload(opcode, response.Payload)
	if err != nil {
		return "", err
	}
	return value.(string), nil
}

func (c *Client) getTyped[T any](opcode byte, cast func(any) (T, error)) (T, error) {
	response, err := c.Do(opcode, nil)
	if err != nil {
		var zero T
		return zero, err
	}
	value, err := DecodePayload(opcode, response.Payload)
	if err != nil {
		var zero T
		return zero, err
	}
	return cast(value)
}

func cast[T any](value any) (T, error) {
	typed, ok := value.(T)
	if !ok {
		var zero T
		return zero, fmt.Errorf("cm: tipo inesperado %T", value)
	}
	return typed, nil
}
func (c *Client) set(opcode byte, payload []byte) error { _, err := c.Do(opcode, payload); return err }

func (c *Client) connectLocked() error {
	c.stateMu.Lock()
	if c.conn != nil {
		c.stateMu.Unlock()
		return nil
	}
	closed := c.closed
	c.stateMu.Unlock()
	if closed {
		return errors.New("cm: cliente cerrado")
	}
	c.stateMu.Lock()
	if !c.lastDial.IsZero() && time.Since(c.lastDial) < 5*time.Second {
		c.stateMu.Unlock()
		return ErrRedialTooSoon
	}
	c.lastDial = time.Now()
	c.stateMu.Unlock()
	conn, err := net.DialTimeout("tcp", c.address, c.timeout)
	if err != nil {
		return err
	}
	if tcp, ok := conn.(*net.TCPConn); ok {
		_ = tcp.SetKeepAlive(true)
		_ = tcp.SetKeepAlivePeriod(30 * time.Second)
	}
	c.stateMu.Lock()
	c.conn = conn
	c.stateMu.Unlock()
	go c.readLoop(conn)
	return nil
}

func (c *Client) requestLocked(opcode byte, payload []byte, timeout time.Duration) (Response, error) {
	c.stateMu.Lock()
	conn := c.conn
	if conn == nil {
		c.stateMu.Unlock()
		return Response{}, errors.New("cm: conexión no disponible")
	}
	pending := &pendingRequest{opcode: opcode, result: make(chan requestResult, 1)}
	c.pending = pending
	c.stateMu.Unlock()
	if err := conn.SetWriteDeadline(time.Now().Add(timeout)); err != nil {
		c.clearPending(pending)
		return Response{}, err
	}
	if _, err := conn.Write(EncodeRequest(opcode, payload)); err != nil {
		c.clearPending(pending)
		return Response{}, err
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case result := <-pending.result:
		return result.response, result.err
	case <-timer.C:
		c.clearPending(pending)
		_ = conn.SetReadDeadline(time.Now())
		return Response{}, fmt.Errorf("cm: timeout esperando respuesta 0x%02x", opcode)
	}
}

func (c *Client) closeLocked() error {
	c.stateMu.Lock()
	conn := c.conn
	c.conn = nil
	c.stateMu.Unlock()
	if conn == nil {
		return nil
	}
	return conn.Close()
}

func (c *Client) clearPending(p *pendingRequest) {
	c.stateMu.Lock()
	if c.pending == p {
		c.pending = nil
	}
	c.stateMu.Unlock()
}

func (c *Client) setInactive() {
	c.stateMu.Lock()
	c.active, c.callback = false, nil
	c.stateMu.Unlock()
}

func (c *Client) readLoop(conn net.Conn) {
	for {
		c.stateMu.Lock()
		// sin pedido pendiente la conexión puede quedar ociosa sin límite: cerrarla obligaría a
		// redial y el equipo se traba con reconexiones seguidas. requestLocked corta la espera
		// con su propio temporizador cuando hay pedido.
		headerTimeout := c.timeout
		if c.pending == nil {
			headerTimeout = 0
		}
		c.stateMu.Unlock()
		response, err := readFrameWithDeadlines(conn, headerTimeout, c.timeout)
		if err != nil {
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Timeout() {
				c.stateMu.Lock()
				idleInventory := c.conn == conn && c.active && !c.closed && c.pending == nil
				c.stateMu.Unlock()
				if idleInventory {
					continue
				}
			}
			reconnect := false
			c.stateMu.Lock()
			if c.conn == conn {
				c.conn = nil
				reconnect = c.active && !c.closed
				if c.pending != nil {
					c.pending.result <- requestResult{err: err}
					c.pending = nil
				}
			}
			c.stateMu.Unlock()
			_ = conn.Close()
			if reconnect {
				go c.reconnectInventory()
			}
			return
		}
		c.stateMu.Lock()
		if response.Opcode == 0x2a {
			callback := c.callback
			c.stateMu.Unlock()
			if report, ok := ParseTagReportDetails(response.Payload); ok && callback != nil {
				callback(report.EPC, report.Antenna, report.RSSI, report.Raw)
			}
			continue
		}
		pending := c.pending
		if pending != nil && (response.Opcode == pending.opcode || response.Opcode == 0x10) {
			c.pending = nil
			result := requestResult{response: response}
			if response.Opcode == 0x10 && len(response.Payload) == 0 {
				result.err = ErrUnsupported
			}
			pending.result <- result
		}
		c.stateMu.Unlock()
	}
}

func (c *Client) reconnectInventory() {
	c.stateMu.Lock()
	active := c.active && !c.closed && c.conn == nil
	wait := 5*time.Second - time.Since(c.lastDial)
	stopCh := c.stopCh
	c.stateMu.Unlock()
	if !active {
		return
	}
	if wait < 10*time.Millisecond {
		wait = 10 * time.Millisecond
	}
	// Espera sin retener requestMu para no bloquear Close/Disconnect/Start.
	timer := time.NewTimer(wait)
	select {
	case <-stopCh:
		if !timer.Stop() {
			<-timer.C
		}
		return
	case <-timer.C:
	}

	c.requestMu.Lock()
	defer c.requestMu.Unlock()
	c.stateMu.Lock()
	active = c.active && !c.closed && c.conn == nil
	c.stateMu.Unlock()
	if !active {
		return
	}
	if err := c.connectLocked(); err != nil {
		return
	}
	if _, err := c.requestLocked(0x2b, []byte{1}, c.timeout); err != nil {
		_ = c.closeLocked()
	}
}
