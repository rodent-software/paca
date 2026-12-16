//go:build linux && amd64

package main

import (
	"encoding/binary"
	"fmt"
)

// pciBAR describes one memory BAR of a PCI function. The spike only needs
// 32-bit memory BARs (and the bookkeeping for 64-bit BAR probes), because the
// only device it exposes so far is modern virtio-pci.
type pciBAR struct {
	index    int
	offset   int
	size     uint64
	is64     bool
	prefetch bool
	probe    bool
	low      uint32
	high     uint32
}

func (b *pciBAR) flags() uint32 {
	var f uint32
	if b.prefetch {
		f |= 8
	}
	if b.is64 {
		f |= 4
	}
	return f
}

func (b *pciBAR) lowValue() uint32 {
	if b.probe {
		return uint32(^(b.size - 1)) | b.flags()
	}
	return (b.low & ^uint32(b.size-1)) | b.flags()
}

func (b *pciBAR) highValue() uint32 {
	if !b.is64 {
		return 0
	}
	if b.probe {
		return 0xffffffff
	}
	return b.high
}

func (b *pciBAR) address() uint64 {
	if b.probe || b.low == 0 && b.high == 0 {
		return 0
	}
	base := uint64(b.low) & ^(b.size - 1)
	if b.is64 {
		base |= uint64(b.high) << 32
	}
	return base
}

type pciDevice struct {
	bus, dev, fn uint8
	cfg          [256]byte
	bars         map[int]*pciBAR
	mmio         func(offset uint64, data []byte, write bool)
}

func (d *pciDevice) addBAR(index int, size uint64, is64, prefetch bool) *pciBAR {
	b := &pciBAR{
		index:    index,
		offset:   0x10 + index*4,
		size:     size,
		is64:     is64,
		prefetch: prefetch,
	}
	d.bars[index] = b
	return b
}

func (d *pciDevice) barForConfigOffset(off int) *pciBAR {
	for _, b := range d.bars {
		end := b.offset + 4
		if b.is64 {
			end += 4
		}
		if off >= b.offset && off < end {
			return b
		}
	}
	return nil
}

func (d *pciDevice) readConfig(off int) byte {
	if off < 0 || off >= len(d.cfg) {
		return 0xff
	}
	if b := d.barForConfigOffset(off); b != nil {
		var v uint32
		rel := off - b.offset
		if rel < 4 {
			v = b.lowValue()
		} else {
			v = b.highValue()
			rel -= 4
		}
		return byte(v >> (8 * uint(rel)))
	}
	// Unimplemented BAR and ROM slots read as zero, not as a size probe.
	if (off >= 0x10 && off < 0x28) || (off >= 0x30 && off < 0x34) {
		return 0
	}
	return d.cfg[off]
}

func (d *pciDevice) configWrite(off int, data []byte) {
	if off < 0 || off >= len(d.cfg) || len(data) == 0 {
		return
	}
	// Ignore writes to unimplemented BAR/ROM slots.
	if (off >= 0x10 && off < 0x28) || (off >= 0x30 && off < 0x34) {
		if b := d.barForConfigOffset(off); b != nil && len(data) == 4 && off%4 == 0 {
			v := binary.LittleEndian.Uint32(data)
			if off == b.offset {
				if v == 0xffffffff {
					b.probe = true
					return
				}
				b.probe = false
				b.low = v &^ uint32(0x0f)
				b.low &^= uint32(b.size - 1)
				if !b.is64 {
					b.high = 0
				}
				return
			}
			if b.is64 && off == b.offset+4 {
				if v == 0xffffffff {
					b.probe = true
					return
				}
				b.probe = false
				b.high = v
				return
			}
		}
		return
	}
	copy(d.cfg[off:], data)
}

func (d *pciDevice) command() uint16 {
	return binary.LittleEndian.Uint16(d.cfg[4:6])
}

func (d *pciDevice) memoryEnabled() bool {
	return d.command()&0x2 != 0
}

// pciConfig implements PCI configuration mechanism #1 (0xcf8/0xcfc) and
// ECAM/MMCONFIG, plus dispatch to memory BARs for attached devices.
type pciConfig struct {
	addrBytes [4]byte
	addr      uint32
	devices   map[uint32]*pciDevice
	order     []*pciDevice
	ecamBase  uint64
}

func newPCIConfig() *pciConfig {
	p := &pciConfig{
		devices:  make(map[uint32]*pciDevice),
		ecamBase: ecamBase,
	}
	hostBridge := p.addDevice(0, 0, 0)
	binary.LittleEndian.PutUint16(hostBridge.cfg[0x00:], 0x8086)
	binary.LittleEndian.PutUint16(hostBridge.cfg[0x02:], 0x29c0) // Q35 MCH
	binary.LittleEndian.PutUint16(hostBridge.cfg[0x04:], 0x0006)
	binary.LittleEndian.PutUint16(hostBridge.cfg[0x06:], 0x0010)
	hostBridge.cfg[0x08] = 0x02
	hostBridge.cfg[0x0b] = 0x06 // host bridge
	hostBridge.cfg[0x0e] = 0x00
	binary.LittleEndian.PutUint16(hostBridge.cfg[0x2c:], 0x1af4)
	binary.LittleEndian.PutUint16(hostBridge.cfg[0x2e:], 0x1100)
	binary.LittleEndian.PutUint32(hostBridge.cfg[0x60:], 0xe0000001) // PCIEXBAR

	lpc := p.addDevice(0, 0x1f, 0)
	binary.LittleEndian.PutUint16(lpc.cfg[0x00:], 0x8086)
	binary.LittleEndian.PutUint16(lpc.cfg[0x02:], 0x2918) // ICH9 LPC
	binary.LittleEndian.PutUint16(lpc.cfg[0x04:], 0x0007)
	binary.LittleEndian.PutUint16(lpc.cfg[0x06:], 0x0210)
	lpc.cfg[0x08] = 0x02
	lpc.cfg[0x0a] = 0x01
	lpc.cfg[0x0b] = 0x06 // ISA bridge
	lpc.cfg[0x0e] = 0x80
	binary.LittleEndian.PutUint16(lpc.cfg[0x2c:], 0x1af4)
	binary.LittleEndian.PutUint16(lpc.cfg[0x2e:], 0x1100)
	binary.LittleEndian.PutUint32(lpc.cfg[0x40:], 0x00000600) // PMBASE default 0x600
	binary.LittleEndian.PutUint32(lpc.cfg[0xf0:], 0x00000000) // RCBA
	return p
}

func (p *pciConfig) addDevice(bus, dev, fn uint8) *pciDevice {
	key := (uint32(bus) << 8) | (uint32(dev) << 3) | uint32(fn)
	d := &pciDevice{bus: bus, dev: dev, fn: fn, bars: make(map[int]*pciBAR)}
	p.devices[key] = d
	p.order = append(p.order, d)
	return d
}

func (p *pciConfig) device(bus, dev, fn uint8) *pciDevice {
	key := (uint32(bus) << 8) | (uint32(dev) << 3) | uint32(fn)
	return p.devices[key]
}

func (p *pciConfig) setAddrBytes(data []byte) {
	copy(p.addrBytes[:], data)
	p.addr = binary.LittleEndian.Uint32(p.addrBytes[:])
}

func (p *pciConfig) ioWrite(port uint16, data []byte) {
	if port >= 0xcf8 && port <= 0xcfb {
		off := int(port - 0xcf8)
		if off+len(data) <= 4 {
			copy(p.addrBytes[off:], data)
			p.addr = binary.LittleEndian.Uint32(p.addrBytes[:])
		}
		return
	}
	if port >= 0xcfc && port <= 0xcff {
		off := int(port - 0xcfc)
		if p.addr&0x80000000 == 0 {
			return
		}
		bus := uint8(p.addr >> 16)
		dev := uint8((p.addr >> 11) & 0x1f)
		fn := uint8((p.addr >> 8) & 0x07)
		d := p.device(bus, dev, fn)
		if d == nil {
			return
		}
		reg := int(p.addr&0xfc) + off
		d.configWrite(reg, data)
	}
}

func (p *pciConfig) ioRead(port uint16, data []byte) {
	if port >= 0xcf8 && port <= 0xcfb {
		off := int(port - 0xcf8)
		for i := range data {
			if off+i < 4 {
				data[i] = p.addrBytes[off+i]
			} else {
				data[i] = 0xff
			}
		}
		return
	}
	if port >= 0xcfc && port <= 0xcff {
		off := int(port - 0xcfc)
		if p.addr&0x80000000 == 0 {
			for i := range data {
				data[i] = 0xff
			}
			return
		}
		bus := uint8(p.addr >> 16)
		dev := uint8((p.addr >> 11) & 0x1f)
		fn := uint8((p.addr >> 8) & 0x07)
		d := p.device(bus, dev, fn)
		reg := int(p.addr&0xfc) + off
		for i := range data {
			if d == nil {
				data[i] = 0xff
			} else {
				data[i] = d.readConfig(reg + i)
			}
		}
	}
}

func (p *pciConfig) ecamAccess(off uint64, data []byte, write bool) {
	bus := uint8((off >> 20) & 0xff)
	dev := uint8((off >> 15) & 0x1f)
	fn := uint8((off >> 12) & 0x07)
	reg := int(off & 0xfff)
	d := p.device(bus, dev, fn)
	if d == nil {
		if !write {
			for i := range data {
				data[i] = 0xff
			}
		}
		return
	}
	if write {
		d.configWrite(reg, data)
	} else {
		for i := range data {
			data[i] = d.readConfig(reg + i)
		}
	}
}

// mmioAccess dispatches an MMIO exit to an attached device BAR. It returns
// true when the address belongs to a device (even if the BAR is disabled, in
// which case reads return all ones and writes are ignored, as for absent
// decoding).
func (p *pciConfig) mmioAccess(addr uint64, data []byte, write bool) bool {
	length := uint64(len(data))
	for _, d := range p.order {
		if d.mmio == nil {
			continue
		}
		for _, b := range d.bars {
			base := b.address()
			if base == 0 || addr < base || addr+length > base+b.size || addr+length < addr {
				continue
			}
			if !d.memoryEnabled() {
				if !write {
					for i := range data {
						data[i] = 0xff
					}
				}
				return true
			}
			d.mmio(addr-base, data, write)
			return true
		}
	}
	return false
}

func (p *pciConfig) dump() string {
	out := ""
	for _, d := range p.order {
		out += fmt.Sprintf("%02x:%02x.%x vendor=%04x device=%04x cmd=%04x", d.bus, d.dev, d.fn,
			binary.LittleEndian.Uint16(d.cfg[0:]), binary.LittleEndian.Uint16(d.cfg[2:]), d.command())
		for _, b := range d.bars {
			out += fmt.Sprintf(" bar%d[%#x size=%#x low=%#x high=%#x]", b.index, b.address(), b.size, b.low, b.high)
		}
		out += "\n"
	}
	return out
}
