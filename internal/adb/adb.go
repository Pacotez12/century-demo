package adb

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

const (
	adbVersion          uint32 = 0x01000000
	adbMaxData          uint32 = 256 * 1024
	maxShellOutputBytes        = 4 << 20

	cmdCNXN uint32 = 0x4e584e43
	cmdAUTH uint32 = 0x48545541
	cmdOPEN uint32 = 0x4e45504f
	cmdOKAY uint32 = 0x59414b4f
	cmdCLSE uint32 = 0x45534c43
	cmdWRTE uint32 = 0x45545257
)

const errAuthRequired = "El equipo pide autorización ADB. Esta demo solo funciona con equipos sin clave ADB."

// Conn represents an active ADB connection over TCP.
type Conn struct {
	conn   net.Conn
	mu     sync.Mutex
	nextID uint32
}

type packet struct {
	command uint32
	arg0    uint32
	arg1    uint32
	payload []byte
}

// Dial connects to an ADB daemon at addr and performs the CNXN handshake.
func Dial(ctx context.Context, addr string) (*Conn, error) {
	var d net.Dialer
	nc, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}

	c := &Conn{
		conn:   nc,
		nextID: 1,
	}

	cleanupDeadline := applyContextDeadline(ctx, nc)
	defer cleanupDeadline()

	if err := c.writePacket(cmdCNXN, adbVersion, adbMaxData, []byte("host::\x00")); err != nil {
		_ = nc.Close()
		return nil, contextOrErr(ctx, err)
	}

	pkt, err := c.readPacket()
	if err != nil {
		_ = nc.Close()
		return nil, contextOrErr(ctx, err)
	}

	if pkt.command == cmdAUTH {
		_ = nc.Close()
		return nil, errors.New(errAuthRequired)
	}
	if pkt.command != cmdCNXN {
		_ = nc.Close()
		return nil, fmt.Errorf("adb: respuesta inesperada en handshake (0x%08x)", pkt.command)
	}

	return c, nil
}

// Close closes the underlying TCP connection.
func (c *Conn) Close() error {
	if c == nil || c.conn == nil {
		return nil
	}
	return c.conn.Close()
}

// Shell executes cmd on the remote device via ADB shell and returns stdout/stderr combined.
func (c *Conn) Shell(ctx context.Context, cmd string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	cleanupDeadline := applyContextDeadline(ctx, c.conn)
	defer cleanupDeadline()

	localID := c.nextID
	c.nextID++

	payload := append([]byte("shell:"+cmd), 0)
	if err := c.writePacket(cmdOPEN, localID, 0, payload); err != nil {
		return "", contextOrErr(ctx, err)
	}

	var remoteID uint32
	for {
		pkt, err := c.readPacket()
		if err != nil {
			return "", contextOrErr(ctx, err)
		}
		if pkt.command == cmdOKAY && pkt.arg1 == localID {
			remoteID = pkt.arg0
			break
		}
		if pkt.command == cmdCLSE && pkt.arg1 == localID {
			return "", errors.New("adb: el equipo cerró el canal antes de iniciar shell")
		}
	}

	var out bytes.Buffer
	for {
		pkt, err := c.readPacket()
		if err != nil {
			return "", contextOrErr(ctx, err)
		}
		switch pkt.command {
		case cmdWRTE:
			if pkt.arg1 != localID {
				continue
			}
			if out.Len()+len(pkt.payload) > maxShellOutputBytes {
				_ = c.writePacket(cmdCLSE, localID, remoteID, nil)
				return "", fmt.Errorf("adb: la salida del shell supera el límite de %d MB", maxShellOutputBytes>>20)
			}
			out.Write(pkt.payload)
			if err := c.writePacket(cmdOKAY, localID, remoteID, nil); err != nil {
				return "", contextOrErr(ctx, err)
			}
		case cmdCLSE:
			if pkt.arg1 != localID {
				continue
			}
			_ = c.writePacket(cmdCLSE, localID, remoteID, nil)
			return out.String(), nil
		}
	}
}

func (c *Conn) writePacket(cmd, arg0, arg1 uint32, payload []byte) error {
	var hdr [24]byte
	binary.LittleEndian.PutUint32(hdr[0:4], cmd)
	binary.LittleEndian.PutUint32(hdr[4:8], arg0)
	binary.LittleEndian.PutUint32(hdr[8:12], arg1)
	binary.LittleEndian.PutUint32(hdr[12:16], uint32(len(payload)))
	binary.LittleEndian.PutUint32(hdr[16:20], payloadChecksum(payload))
	binary.LittleEndian.PutUint32(hdr[20:24], cmd^0xffffffff)

	if _, err := c.conn.Write(hdr[:]); err != nil {
		return err
	}
	if len(payload) > 0 {
		if _, err := c.conn.Write(payload); err != nil {
			return err
		}
	}
	return nil
}

func (c *Conn) readPacket() (packet, error) {
	var hdr [24]byte
	if _, err := io.ReadFull(c.conn, hdr[:]); err != nil {
		return packet{}, err
	}

	cmd := binary.LittleEndian.Uint32(hdr[0:4])
	arg0 := binary.LittleEndian.Uint32(hdr[4:8])
	arg1 := binary.LittleEndian.Uint32(hdr[8:12])
	length := binary.LittleEndian.Uint32(hdr[12:16])
	check := binary.LittleEndian.Uint32(hdr[16:20])
	magic := binary.LittleEndian.Uint32(hdr[20:24])

	if magic != cmd^0xffffffff {
		return packet{}, fmt.Errorf("adb: magic inválido (0x%08x)", magic)
	}
	if length > adbMaxData {
		return packet{}, fmt.Errorf("adb: payload demasiado grande (%d bytes)", length)
	}

	var payload []byte
	if length > 0 {
		payload = make([]byte, length)
		if _, err := io.ReadFull(c.conn, payload); err != nil {
			return packet{}, err
		}
	}

	if check != payloadChecksum(payload) {
		return packet{}, errors.New("adb: checksum inválido")
	}

	return packet{
		command: cmd,
		arg0:    arg0,
		arg1:    arg1,
		payload: payload,
	}, nil
}

func payloadChecksum(b []byte) uint32 {
	var sum uint32
	for _, v := range b {
		sum += uint32(v)
	}
	return sum
}

func applyContextDeadline(ctx context.Context, nc net.Conn) func() {
	if deadline, ok := ctx.Deadline(); ok {
		_ = nc.SetDeadline(deadline)
	}
	stop := context.AfterFunc(ctx, func() {
		_ = nc.SetDeadline(time.Now())
	})
	return func() {
		stop()
		_ = nc.SetDeadline(time.Time{})
	}
}

func contextOrErr(ctx context.Context, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	return err
}
