//go:build linux && (amd64 || arm64)

package kvm

import (
	"sync"
)

// Minimal PL011 UART model for arm64 guests: polled serial output plus register
// readback. Interrupts are not generated; the Linux console and early boot only
// need TX readiness and a writable data register. The PrimeCell ID registers
// matter as well: Linux's AMBA bus refuses to probe the UART driver when the
// peripheral ID and cell ID read back as zero.
type pl011Device struct {
	base uint64
	sink *serialSink

	mu   sync.Mutex
	regs [20]uint32
}

func newPL011Device(base uint64, sink *serialSink) *pl011Device {
	device := &pl011Device{base: base, sink: sink}
	// UARTCR reset value: TXE | RXE (the driver enables UARTEN itself).
	device.regs[0x30/4] = 0x300
	return device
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
		case 0xfe0: // UARTPeriphID0
			value = 0x11
		case 0xfe4: // UARTPeriphID1
			value = 0x10
		case 0xfe8: // UARTPeriphID2: revision 1, PL011 part 4
			value = 0x14
		case 0xfec: // UARTPeriphID3
			value = 0
		case 0xff0: // UARTPCellID0
			value = 0x0d
		case 0xff4: // UARTPCellID1
			value = 0xf0
		case 0xff8: // UARTPCellID2
			value = 0x05
		case 0xffc: // UARTPCellID3
			value = 0xb1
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
