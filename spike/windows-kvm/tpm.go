//go:build linux && amd64

package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"time"
)

const (
	tpmTISBase = uint64(0x90000000)
	tpmTISSize = uint64(0x5000)

	tpmTISNumLocalities = 5
	tpmTISBufferMax     = 4096

	tpmAccessValid          = 0x80
	tpmAccessActiveLocality = 0x20
	tpmAccessRequestUse     = 0x02
	tpmAccessSeize          = 0x08
	tpmAccessEstablishment  = 0x01

	tpmSTSValid         = 0x80
	tpmSTSCommandReady  = 0x40
	tpmSTSGo            = 0x20
	tpmSTSDataAvail     = 0x10
	tpmSTSDataExpect    = 0x08
	tpmSTSResponseRetry = 0x02
	tpmSTSFamily2       = 1 << 26

	tpmTISCapsTPM20   = 0x30000697
	tpmTISInterfaceID = 0x2100 // FIFO/TIS 1.3 + 5 localities
	tpmTISDIDVID      = 0x00011014
	tpmTISRID         = 0x0001
)

type tpmTISState int

const (
	tpmStateIdle tpmTISState = iota
	tpmStateReady
	tpmStateReception
	tpmStateCompletion
)

type tpmTISLocality struct {
	access uint8
	sts    uint32
	inte   uint32
	ints   uint32
	state  tpmTISState
}

type tpmTISDevice struct {
	conn     net.Conn
	locals   [tpmTISNumLocalities]tpmTISLocality
	active   int
	buffer   []byte
	cmdLen   int
	resp     []byte
	respOff  int
	lastErr  string
	requests int
}

func newTPMTISDevice(socket string) (*tpmTISDevice, error) {
	if socket == "" {
		return nil, errors.New("tpm: empty swtpm socket path")
	}
	conn, err := net.DialTimeout("unix", socket, 5*time.Second)
	if err != nil {
		return nil, fmt.Errorf("tpm: connect swtpm %s: %w", socket, err)
	}
	d := &tpmTISDevice{
		conn:   conn,
		active: 0,
		buffer: make([]byte, tpmTISBufferMax),
	}
	for i := range d.locals {
		d.locals[i].access = tpmAccessValid | tpmAccessEstablishment
		d.locals[i].state = tpmStateIdle
	}
	d.locals[0].access |= tpmAccessActiveLocality
	return d, nil
}

func (d *tpmTISDevice) Close() error {
	if d == nil || d.conn == nil {
		return nil
	}
	return d.conn.Close()
}

func (d *tpmTISDevice) transact(cmd []byte) ([]byte, error) {
	if err := d.conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return nil, err
	}
	if _, err := d.conn.Write(cmd); err != nil {
		return nil, err
	}
	header := make([]byte, 10)
	if _, err := io.ReadFull(d.conn, header); err != nil {
		return nil, err
	}
	if header[0] != 0x80 || header[1] != 0x01 {
		return nil, fmt.Errorf("tpm: unexpected response tag %02x%02x", header[0], header[1])
	}
	size := int(binary.BigEndian.Uint32(header[2:6]))
	if size < len(header) || size > tpmTISBufferMax {
		return nil, fmt.Errorf("tpm: invalid response size %d", size)
	}
	resp := make([]byte, size)
	copy(resp, header)
	if size > len(header) {
		if _, err := io.ReadFull(d.conn, resp[len(header):]); err != nil {
			return nil, err
		}
	}
	return resp, nil
}

func (d *tpmTISDevice) execute(locty int) {
	cmd := append([]byte(nil), d.buffer[:d.cmdLen]...)
	d.requests++
	resp, err := d.transact(cmd)
	if err != nil {
		d.lastErr = err.Error()
		resp = append(make([]byte, 0, 10), 0x80, 0x01, 0, 0, 0, 10, 0, 0, 0, 0x09)
	}
	d.resp = resp
	d.respOff = 0
	d.locals[locty].state = tpmStateCompletion
	d.locals[locty].sts = tpmSTSFamily2 | tpmSTSValid | tpmSTSDataAvail
}

func (d *tpmTISDevice) MMIORead(off uint64, dst []byte) {
	if off >= tpmTISSize {
		for i := range dst {
			dst[i] = 0xff
		}
		return
	}
	locty := int((off >> 12) & 0x7)
	reg := off & 0xfff
	if locty >= tpmTISNumLocalities {
		for i := range dst {
			dst[i] = 0xff
		}
		return
	}
	switch reg {
	case 0x0000:
		val := uint32(d.locals[locty].access &^ tpmAccessSeize)
		if locty == d.active {
			val |= tpmAccessActiveLocality
		}
		d.fillRead(dst, val)
	case 0x0008:
		d.fillRead(dst, d.locals[locty].inte)
	case 0x000c:
		d.fillRead(dst, 0)
	case 0x0010:
		d.fillRead(dst, d.locals[locty].ints)
	case 0x0014:
		d.fillRead(dst, tpmTISCapsTPM20)
	case 0x0018:
		if locty != d.active {
			d.fillRead(dst, 0)
			return
		}
		burst := uint32(0x40) << 8
		if d.locals[locty].state == tpmStateCompletion && len(d.resp) > d.respOff {
			remaining := uint32(len(d.resp) - d.respOff)
			if remaining > 0xffff {
				remaining = 0xffff
			}
			burst = remaining << 8
		}
		d.fillRead(dst, d.locals[locty].sts|burst)
	case 0x0024:
		for i := range dst {
			if locty == d.active && d.locals[locty].state == tpmStateCompletion && d.respOff < len(d.resp) {
				dst[i] = d.resp[d.respOff]
				d.respOff++
			} else {
				dst[i] = 0xff
			}
		}
	case 0x0030:
		d.fillRead(dst, tpmTISInterfaceID)
	case 0x0f00:
		d.fillRead(dst, tpmTISDIDVID)
	case 0x0f04:
		d.fillRead(dst, tpmTISRID)
	default:
		d.fillRead(dst, 0)
	}
}

func (d *tpmTISDevice) fillRead(dst []byte, v uint32) {
	var raw [4]byte
	binary.LittleEndian.PutUint32(raw[:], v)
	for i := range dst {
		if i < len(raw) {
			dst[i] = raw[i]
		} else {
			dst[i] = 0
		}
	}
}

func (d *tpmTISDevice) MMIOWrite(off uint64, src []byte) {
	if off >= tpmTISSize || len(src) == 0 {
		return
	}
	locty := int((off >> 12) & 0x7)
	reg := off & 0xfff
	if locty >= tpmTISNumLocalities {
		return
	}
	val := uint32(0)
	for i := 0; i < len(src) && i < 4; i++ {
		val |= uint32(src[i]) << (8 * i)
	}
	switch reg {
	case 0x0000:
		access := byte(val)
		if access&tpmAccessSeize != 0 {
			d.active = locty
			d.locals[locty].access = tpmAccessValid | tpmAccessEstablishment | tpmAccessActiveLocality
			for i := range d.locals {
				if i != locty {
					d.locals[i].access &^= tpmAccessActiveLocality
				}
			}
			return
		}
		if access&tpmAccessActiveLocality != 0 {
			// Relinquish locality.
			if d.active == locty {
				d.active = -1
				d.locals[locty].access &^= tpmAccessActiveLocality
			}
		}
		if access&tpmAccessRequestUse != 0 {
			d.active = locty
			for i := range d.locals {
				d.locals[i].access &^= tpmAccessActiveLocality
			}
			d.locals[locty].access = tpmAccessValid | tpmAccessEstablishment | tpmAccessActiveLocality
		}
	case 0x0008:
		d.locals[locty].inte = val
	case 0x000c:
		// Interrupt vector is fixed at 0; no interrupt generation.
	case 0x0010:
		d.locals[locty].ints &^= val
	case 0x0018:
		if locty != d.active {
			return
		}
		switch {
		case val&tpmSTSCommandReady != 0:
			d.locals[locty].state = tpmStateReady
			d.locals[locty].sts = tpmSTSFamily2 | tpmSTSValid | tpmSTSCommandReady
			d.cmdLen = 0
			d.resp = nil
			d.respOff = 0
		case val&tpmSTSGo != 0:
			if d.locals[locty].state == tpmStateReception && d.locals[locty].sts&tpmSTSDataExpect == 0 {
				d.execute(locty)
			}
		case val&tpmSTSResponseRetry != 0:
			if d.locals[locty].state == tpmStateCompletion {
				d.respOff = 0
				d.locals[locty].sts = tpmSTSFamily2 | tpmSTSValid | tpmSTSDataAvail
			}
		}
	case 0x0024:
		if locty != d.active {
			return
		}
		if d.locals[locty].state == tpmStateReady {
			d.locals[locty].state = tpmStateReception
			d.cmdLen = 0
			d.locals[locty].sts = tpmSTSFamily2 | tpmSTSValid | tpmSTSDataExpect
		}
		if d.locals[locty].state != tpmStateReception {
			return
		}
		for _, b := range src {
			if d.cmdLen < len(d.buffer) {
				d.buffer[d.cmdLen] = b
				d.cmdLen++
			}
		}
		if d.cmdLen >= 6 {
			expected := int(binary.BigEndian.Uint32(d.buffer[2:6]))
			if expected >= 6 && expected <= len(d.buffer) {
				if d.cmdLen >= expected {
					d.cmdLen = expected
					d.locals[locty].sts = tpmSTSFamily2 | tpmSTSValid
				} else {
					d.locals[locty].sts = tpmSTSFamily2 | tpmSTSValid | tpmSTSDataExpect
				}
			}
		}
	case 0x0030:
		// Interface ID lock bit is ignored; TIS is the only interface.
	}
}

func (d *tpmTISDevice) debugState() string {
	return fmt.Sprintf("active=%d requests=%d lastErr=%q", d.active, d.requests, d.lastErr)
}
