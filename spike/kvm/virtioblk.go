//go:build linux && amd64

package main

// Minimal modern virtio-mmio virtio-blk device backed by a raw host file.
// Enough for the guest's ext4 scratch disk used by `--rootfs disk`.

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"sync"
	"unsafe"
)

const (
	virtioIDBlock         = 2
	virtioBlkFeatureFlush = 9
	virtioBlkConfigSize   = 8 // capacity in 512-byte sectors; rest is zero

	virtioBlkTypeIn    = 0
	virtioBlkTypeOut   = 1
	virtioBlkTypeFlush = 4

	virtioBlkStatusOK     = 0
	virtioBlkStatusIOErr  = 1
	virtioBlkStatusUnsupp = 2
)

type blkQueue struct {
	num       uint16
	desc      uint64
	avail     uint64
	used      uint64
	ready     bool
	lastAvail uint16
	usedIdx   uint16
}

type virtioBlockDevice struct {
	mem      []byte
	file     *os.File
	size     uint64
	base     uint64
	irq      uint32
	vmFd     int
	readOnly bool

	mu                sync.Mutex
	deviceFeaturesSel uint32
	driverFeatures    [2]uint32
	driverFeaturesSel uint32
	queueSel          uint32
	queue             blkQueue
	status            uint32
	interruptStatus   uint32
	irqLevel          bool
	config            [virtioBlkConfigSize]byte
	closed            bool
}

func newVirtioBlockDevice(mem []byte, file *os.File, vmFd int, base uint64, irq uint32, readOnly bool) (*virtioBlockDevice, error) {
	if base == 0 {
		base = 0xfeb02000
	}
	if irq == 0 {
		irq = 7
	}
	info, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat disk: %w", err)
	}
	d := &virtioBlockDevice{
		mem:      mem,
		file:     file,
		size:     uint64(info.Size()),
		base:     base,
		irq:      irq,
		vmFd:     vmFd,
		readOnly: readOnly,
	}
	binary.LittleEndian.PutUint64(d.config[:], d.size/512)
	return d, nil
}

func (d *virtioBlockDevice) Close() error {
	d.mu.Lock()
	d.closed = true
	d.mu.Unlock()
	if d.file != nil {
		return d.file.Close()
	}
	return nil
}

func (d *virtioBlockDevice) inRange(addr, size uint64) bool {
	return addr >= d.base && addr+size <= d.base+virtioMMIORegionSize && addr+size >= addr
}

func (d *virtioBlockDevice) setIRQLocked(assert bool) {
	if d.vmFd < 0 {
		return
	}
	want := uint32(0)
	if assert {
		want = 1
	}
	if d.irqLevel == (want != 0) {
		return
	}
	level := kvmIRQLevel{Irq: d.irq, Level: want}
	if _, err := ioctlPtr(uintptr(d.vmFd), kvmIRQLine, unsafe.Pointer(&level)); err == nil {
		d.irqLevel = want != 0
	} else {
		if assert {
			vec := uint32(0x20 + d.irq)
			if _, err := ioctlPtr(uintptr(d.vmFd), kvmSetInterruptV, unsafe.Pointer(&vec)); err == nil {
				d.irqLevel = true
			}
		} else {
			d.irqLevel = false
		}
	}
}

func (d *virtioBlockDevice) handleMMIO(offset uint64, data []byte, write bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return
	}
	if offset < 0x100 {
		d.handleRegisterLocked(offset, data, write)
	} else {
		d.handleConfigLocked(offset-0x100, data, write)
	}
}

func (d *virtioBlockDevice) handleConfigLocked(offset uint64, data []byte, write bool) {
	if write {
		return
	}
	for i := range data {
		pos := offset + uint64(i)
		if pos < uint64(len(d.config)) {
			data[i] = d.config[pos]
		} else {
			data[i] = 0
		}
	}
}

func (d *virtioBlockDevice) handleRegisterLocked(offset uint64, data []byte, write bool) {
	if len(data) == 0 {
		return
	}
	if !write {
		var value uint32
		switch offset {
		case 0x000:
			value = virtioMMIOMagic
		case 0x004:
			value = virtioMMIOVersion
		case 0x008:
			value = virtioIDBlock
		case 0x00c:
			value = virtioVendorID
		case 0x010:
			switch d.deviceFeaturesSel {
			case 0:
				if !d.readOnly {
					value = 1 << virtioBlkFeatureFlush
				}
			case 1:
				value = 1 // VIRTIO_F_VERSION_1
			}
		case 0x020:
			if d.driverFeaturesSel < 2 {
				value = d.driverFeatures[d.driverFeaturesSel]
			}
		case 0x034:
			if d.queueSel == 0 {
				value = virtioFSQueueMax
			}
		case 0x044:
			if d.queueSel == 0 && d.queue.ready {
				value = 1
			}
		case 0x060:
			value = d.interruptStatus
		case 0x070:
			value = d.status
		case 0x0fc:
			value = 0
		case 0x080:
			if d.queueSel == 0 {
				value = uint32(d.queue.desc)
			}
		case 0x084:
			if d.queueSel == 0 {
				value = uint32(d.queue.desc >> 32)
			}
		case 0x090:
			if d.queueSel == 0 {
				value = uint32(d.queue.avail)
			}
		case 0x094:
			if d.queueSel == 0 {
				value = uint32(d.queue.avail >> 32)
			}
		case 0x0a0:
			if d.queueSel == 0 {
				value = uint32(d.queue.used)
			}
		case 0x0a4:
			if d.queueSel == 0 {
				value = uint32(d.queue.used >> 32)
			}
		}
		putUintLE(data, value)
		return
	}

	value := getUintLE(data)
	switch offset {
	case 0x014:
		d.deviceFeaturesSel = value
	case 0x020:
		if d.driverFeaturesSel < 2 {
			d.driverFeatures[d.driverFeaturesSel] = value
		}
	case 0x024:
		d.driverFeaturesSel = value
	case 0x030:
		d.queueSel = value
	case 0x038:
		if d.queueSel == 0 {
			if value == 0 || value > virtioFSQueueMax || value&(value-1) != 0 {
				return
			}
			d.queue.num = uint16(value)
			d.queue.ready = false
		}
	case 0x044:
		if d.queueSel == 0 {
			d.queue.ready = value != 0
		}
	case 0x050:
		if value == 0 && d.queue.ready {
			d.processQueueLocked()
		}
	case 0x064:
		d.interruptStatus &^= value
		if d.interruptStatus == 0 {
			d.setIRQLocked(false)
		}
	case 0x070:
		if value == 0 {
			d.status = 0
			d.interruptStatus = 0
			d.setIRQLocked(false)
			d.deviceFeaturesSel = 0
			d.driverFeaturesSel = 0
			d.driverFeatures = [2]uint32{}
			d.queueSel = 0
			d.queue = blkQueue{}
		} else {
			d.status = value
		}
	case 0x080:
		if d.queueSel == 0 {
			d.queue.desc = (d.queue.desc & 0xffffffff00000000) | uint64(value)
		}
	case 0x084:
		if d.queueSel == 0 {
			d.queue.desc = (d.queue.desc & 0xffffffff) | uint64(value)<<32
		}
	case 0x090:
		if d.queueSel == 0 {
			d.queue.avail = (d.queue.avail & 0xffffffff00000000) | uint64(value)
		}
	case 0x094:
		if d.queueSel == 0 {
			d.queue.avail = (d.queue.avail & 0xffffffff) | uint64(value)<<32
		}
	case 0x0a0:
		if d.queueSel == 0 {
			d.queue.used = (d.queue.used & 0xffffffff00000000) | uint64(value)
		}
	case 0x0a4:
		if d.queueSel == 0 {
			d.queue.used = (d.queue.used & 0xffffffff) | uint64(value)<<32
		}
	}
}

type blkDesc struct {
	addr  uint64
	len   uint32
	flags uint16
}

func (d *virtioBlockDevice) guestReadable(addr uint64, length uint32) ([]byte, bool) {
	if addr > uint64(len(d.mem)) || uint64(length) > uint64(len(d.mem))-addr {
		return nil, false
	}
	return d.mem[addr : addr+uint64(length)], true
}

func (d *virtioBlockDevice) chainLocked(head uint16) ([]blkDesc, error) {
	q := &d.queue
	if q.num == 0 || !q.ready || q.desc == 0 {
		return nil, errors.New("virtqueue not ready")
	}
	var descs []blkDesc
	index := head
	seen := make(map[uint16]bool)
	for {
		if index >= q.num {
			return nil, errors.New("descriptor out of range")
		}
		if seen[index] {
			return nil, errors.New("descriptor loop")
		}
		seen[index] = true
		raw, ok := d.guestReadable(q.desc+uint64(index)*16, 16)
		if !ok {
			return nil, errors.New("descriptor outside RAM")
		}
		addr := binary.LittleEndian.Uint64(raw[0:8])
		length := binary.LittleEndian.Uint32(raw[8:12])
		flags := binary.LittleEndian.Uint16(raw[12:14])
		next := binary.LittleEndian.Uint16(raw[14:16])
		if flags&virtioDescIndirect != 0 {
			return nil, errors.New("indirect descriptors unsupported")
		}
		descs = append(descs, blkDesc{addr: addr, len: length, flags: flags})
		if flags&virtioDescNext == 0 {
			break
		}
		index = next
	}
	return descs, nil
}

func (d *virtioBlockDevice) popAvailLocked() (uint16, bool) {
	q := &d.queue
	if q.num == 0 || !q.ready || q.avail == 0 || q.used == 0 {
		return 0, false
	}
	raw, ok := d.guestReadable(q.avail, 4)
	if !ok {
		return 0, false
	}
	availIdx := binary.LittleEndian.Uint16(raw[2:4])
	if availIdx == q.lastAvail {
		return 0, false
	}
	slot := q.lastAvail % q.num
	entry, ok := d.guestReadable(q.avail+4+uint64(slot)*2, 2)
	if !ok {
		return 0, false
	}
	head := binary.LittleEndian.Uint16(entry)
	q.lastAvail++
	return head, true
}

func (d *virtioBlockDevice) addUsedLocked(head uint16, written uint32) {
	q := &d.queue
	if q.num == 0 || q.used == 0 {
		return
	}
	base := q.used + 4 + uint64(q.usedIdx%q.num)*8
	raw, ok := d.guestReadable(base, 8)
	if !ok {
		return
	}
	binary.LittleEndian.PutUint32(raw[0:4], uint32(head))
	binary.LittleEndian.PutUint32(raw[4:8], written)
	q.usedIdx++
	if idx, ok := d.guestReadable(q.used+2, 2); ok {
		binary.LittleEndian.PutUint16(idx, q.usedIdx)
	}
	d.interruptStatus |= 1
	d.setIRQLocked(true)
}

func (d *virtioBlockDevice) processQueueLocked() {
	for {
		head, ok := d.popAvailLocked()
		if !ok {
			return
		}
		descs, err := d.chainLocked(head)
		if err != nil || len(descs) < 2 {
			d.addUsedLocked(head, 0)
			continue
		}
		// The last writable descriptor is the status byte; the first
		// readable descriptor is the 16-byte request header.
		statusIdx := -1
		for i := len(descs) - 1; i >= 1; i-- {
			if descs[i].flags&virtioDescWrite != 0 {
				statusIdx = i
				break
			}
		}
		if statusIdx < 0 || descs[statusIdx].len < 1 {
			d.addUsedLocked(head, 0)
			continue
		}
		headerRaw, ok := d.guestReadable(descs[0].addr, descs[0].len)
		if !ok || len(headerRaw) < 16 || descs[0].flags&virtioDescWrite != 0 {
			d.addUsedLocked(head, 0)
			continue
		}
		reqType := binary.LittleEndian.Uint32(headerRaw[0:4])
		sector := binary.LittleEndian.Uint64(headerRaw[8:16])
		var written uint32 = 1
		status := byte(virtioBlkStatusUnsupp)
		switch reqType {
		case virtioBlkTypeIn:
			status = d.doReadLocked(sector, descs[1:statusIdx])
			if status == virtioBlkStatusOK {
				for _, desc := range descs[1:statusIdx] {
					written += desc.len
				}
			}
		case virtioBlkTypeOut:
			status = d.doWriteLocked(sector, descs[1:statusIdx])
		case virtioBlkTypeFlush:
			if d.readOnly {
				status = virtioBlkStatusIOErr
			} else if err := d.file.Sync(); err != nil {
				status = virtioBlkStatusIOErr
			} else {
				status = virtioBlkStatusOK
			}
		}
		if statusRaw, ok := d.guestReadable(descs[statusIdx].addr, 1); ok {
			statusRaw[0] = status
		}
		if status != virtioBlkStatusOK {
			// A failed read has not filled all data buffers; don't claim
			// bytes we did not write.
			written = 1
		}
		d.addUsedLocked(head, written)
	}
}

func (d *virtioBlockDevice) doReadLocked(sector uint64, data []blkDesc) byte {
	offset := sector * 512
	for _, desc := range data {
		if desc.flags&virtioDescWrite == 0 {
			return virtioBlkStatusIOErr
		}
		if offset+uint64(desc.len) > d.size {
			return virtioBlkStatusIOErr
		}
		raw, ok := d.guestReadable(desc.addr, desc.len)
		if !ok {
			return virtioBlkStatusIOErr
		}
		n, err := d.file.ReadAt(raw, int64(offset))
		if err != nil && n != len(raw) {
			return virtioBlkStatusIOErr
		}
		if n != len(raw) {
			return virtioBlkStatusIOErr
		}
		offset += uint64(desc.len)
	}
	return virtioBlkStatusOK
}

func (d *virtioBlockDevice) doWriteLocked(sector uint64, data []blkDesc) byte {
	if d.readOnly {
		return virtioBlkStatusIOErr
	}
	offset := sector * 512
	for _, desc := range data {
		if desc.flags&virtioDescWrite != 0 {
			return virtioBlkStatusIOErr
		}
		if offset+uint64(desc.len) > d.size {
			return virtioBlkStatusIOErr
		}
		raw, ok := d.guestReadable(desc.addr, desc.len)
		if !ok {
			return virtioBlkStatusIOErr
		}
		n, err := d.file.WriteAt(raw, int64(offset))
		if err != nil || n != len(raw) {
			return virtioBlkStatusIOErr
		}
		offset += uint64(desc.len)
	}
	return virtioBlkStatusOK
}
