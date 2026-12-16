//go:build linux && (amd64 || arm64)

package kvm

import (
	"sync"
)

// Minimal PL011 UART model for arm64 guests: polled serial output plus register
// readback. Interrupts are not generated; the Linux console and early boot only
// need TX readiness and a writable data register.
type pl011Device struct {
	base uint64
	sink *serialSink

	mu   sync.Mutex
	regs [20]uint32
}

func newPL011Device(base uint64, sink *serialSink) *pl011Device {
	return &pl011Device{base: base, sink: sink}
}

func (d *pl011Device) inRange(addr, size uint64) bool {
	return addr >= d.base && addr+size <= d.base+virtioMMIORegionSize && addr+size >= addr
}

func (d *pl011Device) handleMMIO(offset uint64, data []byte, write bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !write {
		var value uint32
		switch offset &^ 3 {
		case 0x00: // UARTDR
			value = 0
		case 0x04: // UARTRSR/UARTECR
			value = 0
		case 0x18: // UARTFR: TXFE | RXFE, not busy
			value = 0x90
		case 0x3c, 0x40: // UARTRIS, UARTMIS
			value = 0
		default:
			index := int((offset &^ 3) / 4)
			if index >= 0 && index < len(d.regs) {
				value = d.regs[index]
			}
		}
		putUintLE(data, value)
		return
	}
	value := getUintLE(data)
	switch offset &^ 3 {
	case 0x00: // UARTDR
		d.sink.write(byte(value))
	case 0x44: // UARTICR
	default:
		index := int((offset &^ 3) / 4)
		if index >= 0 && index < len(d.regs) {
			d.regs[index] = value
		}
	}
}
