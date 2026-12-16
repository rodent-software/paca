//go:build linux && amd64

package main

import "encoding/binary"

// pciConfig is a minimal PCI configuration mechanism used by OVMF during
// platform bring-up. It exposes the Q35 host bridge and LPC function so OVMF
// identifies the machine as q35; PCI devices proper will be added in the next
// spike stage.
type pciConfig struct {
	addrBytes [4]byte
	addr      uint32
	devices   map[uint32][]byte
}

func newPCIConfig() *pciConfig {
	p := &pciConfig{devices: make(map[uint32][]byte)}
	hostBridge := p.addDevice(0, 0, 0)
	binary.LittleEndian.PutUint16(hostBridge[0x00:], 0x8086)
	binary.LittleEndian.PutUint16(hostBridge[0x02:], 0x29c0) // Q35 MCH
	binary.LittleEndian.PutUint16(hostBridge[0x04:], 0x0006)
	binary.LittleEndian.PutUint16(hostBridge[0x06:], 0x0010)
	hostBridge[0x08] = 0x02
	hostBridge[0x0b] = 0x06 // host bridge
	hostBridge[0x0e] = 0x00
	binary.LittleEndian.PutUint32(hostBridge[0x60:], 0xe0000001) // PCIEXBAR

	lpc := p.addDevice(0, 0x1f, 0)
	binary.LittleEndian.PutUint16(lpc[0x00:], 0x8086)
	binary.LittleEndian.PutUint16(lpc[0x02:], 0x2918) // ICH9 LPC
	binary.LittleEndian.PutUint16(lpc[0x04:], 0x0007)
	binary.LittleEndian.PutUint16(lpc[0x06:], 0x0210)
	lpc[0x08] = 0x02
	lpc[0x0a] = 0x01
	lpc[0x0b] = 0x06 // ISA bridge
	lpc[0x0e] = 0x80
	binary.LittleEndian.PutUint32(lpc[0x40:], 0x00000600) // PMBASE default 0x600
	binary.LittleEndian.PutUint32(lpc[0xf0:], 0x00000000) // RCBA
	return p
}

func (p *pciConfig) addDevice(bus, dev, fn uint8) []byte {
	key := (uint32(bus) << 8) | (uint32(dev) << 3) | uint32(fn)
	cfg := make([]byte, 256)
	p.devices[key] = cfg
	return cfg
}

func (p *pciConfig) device(bus, dev, fn uint8) []byte {
	key := (uint32(bus) << 8) | (uint32(dev) << 3) | uint32(fn)
	return p.devices[key]
}

func (p *pciConfig) readByte(bus, dev, fn uint8, off int) byte {
	if off < 0 || off >= 256 {
		return 0xff
	}
	cfg := p.device(bus, dev, fn)
	if cfg == nil {
		return 0xff
	}
	return cfg[off]
}

func (p *pciConfig) writeByte(bus, dev, fn uint8, off int, v byte) {
	if off < 0 || off >= 256 {
		return
	}
	cfg := p.device(bus, dev, fn)
	if cfg == nil {
		return
	}
	cfg[off] = v
}

func (p *pciConfig) setAddrBytes(data []byte) {
	if len(data) == 4 {
		copy(p.addrBytes[:], data)
	} else {
		// Most OVMF accesses write a full dword.
		copy(p.addrBytes[:], data)
	}
	p.addr = binary.LittleEndian.Uint32(p.addrBytes[:])
}

func (p *pciConfig) ioWrite(port uint16, data []byte) {
	if port == 0xcf8 || port == 0xcf9 || port == 0xcfa || port == 0xcfb {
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
		reg := int(p.addr&0xfc) + off
		for i, b := range data {
			p.writeByte(bus, dev, fn, reg+i, b)
		}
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
		reg := int(p.addr&0xfc) + off
		for i := range data {
			data[i] = p.readByte(bus, dev, fn, reg+i)
		}
	}
}

func (p *pciConfig) ecamAccess(off uint64, data []byte, write bool) {
	bus := uint8(off >> 20)
	dev := uint8((off >> 15) & 0x1f)
	fn := uint8((off >> 12) & 0x07)
	reg := int(off & 0xfff)
	for i := range data {
		if write {
			p.writeByte(bus, dev, fn, reg+i, data[i])
		} else {
			data[i] = p.readByte(bus, dev, fn, reg+i)
		}
	}
}
