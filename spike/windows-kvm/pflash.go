//go:build linux && amd64

package main

// pflashChip implements the subset of QEMU's cfi.pflash01 command state
// machine that OVMF's QemuFlashFvbServices driver uses.
type pflashChip struct {
	mem         []byte
	wcycle      int
	cmd         byte
	status      byte
	sectorBytes int
	dirty       bool
}

func newPFlash(data []byte) *pflashChip {
	return &pflashChip{mem: data, sectorBytes: 64 << 10}
}

func (f *pflashChip) readByte(off int) byte {
	if off < 0 || off >= len(f.mem) {
		return 0xff
	}
	switch f.cmd {
	case 0x00, 0xff:
		return f.mem[off]
	case 0x10, 0x20, 0x28, 0x40, 0x50, 0x60, 0x70, 0xe8:
		return f.status
	case 0x90:
		// Device ID query: return zeroes; OVMF does not use it for boot.
		return 0
	default:
		return f.mem[off]
	}
}

func (f *pflashChip) readInto(off int, dst []byte) {
	for i := range dst {
		dst[i] = f.readByte(off + i)
	}
}

func (f *pflashChip) write(off int, data []byte) {
	if len(data) == 0 {
		return
	}
	width := len(data)
	var value uint32
	for i := 0; i < width && i < 4; i++ {
		value |= uint32(data[i]) << (8 * i)
	}
	cmd := byte(value)
	switch f.wcycle {
	case 0:
		switch cmd {
		case 0x00, 0xf0, 0xff:
			f.readArray()
		case 0x10, 0x40:
			f.wcycle = 1
			f.cmd = 0x10
		case 0x20, 0x28:
			start := off &^ (f.sectorBytes - 1)
			if start >= 0 && start < len(f.mem) {
				end := start + f.sectorBytes
				if end > len(f.mem) {
					end = len(f.mem)
				}
				for i := start; i < end; i++ {
					f.mem[i] = 0xff
				}
				f.dirty = true
			}
			f.status |= 0x80
			f.wcycle = 1
			f.cmd = cmd
		case 0x50:
			f.status = 0
			f.readArray()
		case 0x60:
			f.wcycle = 1
			f.cmd = cmd
		case 0x70:
			f.cmd = cmd
		case 0x90:
			f.cmd = cmd
		case 0x98:
			f.wcycle = 1
			f.cmd = cmd
		case 0xe8:
			f.status |= 0x80
			f.wcycle = 1
			f.cmd = cmd
		default:
			f.readArray()
		}
	case 1:
		switch f.cmd {
		case 0x10, 0x40:
			if off >= 0 && off+width <= len(f.mem) {
				copy(f.mem[off:off+width], data)
				f.dirty = true
			}
			f.status |= 0x80
			f.wcycle = 0
		case 0x20, 0x28, 0x60:
			if cmd == 0xd0 || cmd == 0x01 {
				f.wcycle = 0
				f.status |= 0x80
			} else if cmd == 0xff {
				f.readArray()
			} else {
				f.readArray()
			}
		case 0x98:
			if cmd == 0xff {
				f.readArray()
			}
		case 0xe8:
			if cmd == 0xd0 {
				f.wcycle = 0
				f.status |= 0x80
			}
		default:
			f.readArray()
		}
	default:
		f.readArray()
	}
}

func (f *pflashChip) readArray() {
	f.wcycle = 0
	f.cmd = 0
}
