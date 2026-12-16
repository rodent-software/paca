//go:build linux && (amd64 || arm64)

package kvm

// A modern virtio-mmio virtio-9p device backed by the in-process 9P2000.L
// server in direct_9p.go. One device is created per share; the guest mounts
// it with `trans=virtio,version=9p2000.L` using the device's mount tag.

import (
	"encoding/binary"
	"errors"
	"sync"

	"golang.org/x/sys/unix"
)

const (
	virtioID9P          = 9
	virtio9PQueueMax    = 128
	virtio9PFeatureTag  = 0
	virtio9PConfigSpace = 0x100
)

type p9Config struct {
	SharedDir string
	Tag       string
	ReadOnly  bool
	Base      uint64
	IRQ       uint32
}

type p9Queue struct {
	num       uint16
	desc      uint64
	avail     uint64
	used      uint64
	ready     bool
	lastAvail uint16
	usedIdx   uint16
}

type virtio9PDevice struct {
	mem     []byte
	memBase uint64
	vmFd    int
	base    uint64
	irq     uint32
	tag     string
	server  *p9Server

	mu                sync.Mutex
	deviceFeaturesSel uint32
	driverFeatures    [2]uint32
	driverFeaturesSel uint32
	queueSel          uint32
	queue             p9Queue
	status            uint32
	interruptStatus   uint32
	irqLevel          bool
	config            []byte
	closed            bool
	queueEpoch        uint64

	closeOnce sync.Once
	closeErr  error
	wg        sync.WaitGroup
	notifyCh  chan struct{}
	stopCh    chan struct{}
}

func newVirtio9PDevice(mem []byte, memBase uint64, vmFd int, base uint64, irq uint32, tag, sharedDir string, readOnly bool) (*virtio9PDevice, error) {
	if base == 0 {
		base = directFSBase
	}
	if irq == 0 {
		irq = directFSIRQBase
	}
	if tag == "" {
		return nil, errors.New("virtio-9p share needs a mount tag")
	}
	server, err := newP9Server(sharedDir, readOnly)
	if err != nil {
		return nil, err
	}
	config := make([]byte, 2+len(tag))
	binary.LittleEndian.PutUint16(config[0:2], uint16(len(tag)))
	copy(config[2:], tag)
	d := &virtio9PDevice{
		mem:      mem,
		memBase:  memBase,
		vmFd:     vmFd,
		base:     base,
		irq:      irq,
		tag:      tag,
		server:   server,
		config:   config,
		notifyCh: make(chan struct{}, 1),
		stopCh:   make(chan struct{}),
	}
	d.wg.Add(1)
	go d.worker()
	return d, nil
}

func (d *virtio9PDevice) Close() error {
	d.closeOnce.Do(func() {
		d.mu.Lock()
		d.closed = true
		d.mu.Unlock()
		close(d.stopCh)
		d.wg.Wait()
		if d.server != nil {
			d.closeErr = d.server.Close()
		}
	})
	return d.closeErr
}

func (d *virtio9PDevice) notifyLocked() {
	if d.closed {
		return
	}
	select {
	case d.notifyCh <- struct{}{}:
	default:
	}
}

func (d *virtio9PDevice) inRange(addr, size uint64) bool {
	return addr >= d.base && addr+size <= d.base+virtioMMIORegionSize && addr+size >= addr
}

func (d *virtio9PDevice) setIRQLocked(assert bool) {
	updateDeviceIRQLocked(d.vmFd, d.irq, &d.irqLevel, assert)
}

func (d *virtio9PDevice) handleMMIO(offset uint64, data []byte, write bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return
	}
	if offset < virtio9PConfigSpace {
		d.handleRegisterLocked(offset, data, write)
	} else {
		d.handleConfigLocked(offset-virtio9PConfigSpace, data, write)
	}
}

func (d *virtio9PDevice) handleConfigLocked(offset uint64, data []byte, write bool) {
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

func (d *virtio9PDevice) handleRegisterLocked(offset uint64, data []byte, write bool) {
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
			value = virtioID9P
		case 0x00c:
			value = virtioVendorID
		case 0x010:
			switch d.deviceFeaturesSel {
			case 0:
				value = 1 << virtio9PFeatureTag
			case 1:
				value = 1 // VIRTIO_F_VERSION_1
			}
		case 0x020:
			if d.driverFeaturesSel < 2 {
				value = d.driverFeatures[d.driverFeaturesSel]
			}
		case 0x034:
			if d.queueSel == 0 {
				value = virtio9PQueueMax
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
			if value == 0 || value > virtio9PQueueMax || value&(value-1) != 0 {
				return
			}
			d.queue.num = uint16(value)
			d.queue.ready = false
		}
	case 0x044:
		if d.queueSel == 0 {
			ready := value != 0
			if !ready && d.queue.ready {
				d.queueEpoch++
			}
			d.queue.ready = ready
		}
	case 0x050:
		if value == 0 && d.queue.ready {
			d.notifyLocked()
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
			d.queue = p9Queue{}
			d.queueEpoch++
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

type p9Desc struct {
	addr  uint64
	len   uint32
	flags uint16
}

type p9Request struct {
	head    uint16
	epoch   uint64
	req     []byte
	inDescs []p9Desc
}

func (d *virtio9PDevice) guestReadable(addr uint64, length uint32) ([]byte, bool) {
	if addr < d.memBase {
		return nil, false
	}
	off := addr - d.memBase
	if off > uint64(len(d.mem)) || uint64(length) > uint64(len(d.mem))-off {
		return nil, false
	}
	return d.mem[off : off+uint64(length)], true
}

func (d *virtio9PDevice) chainLocked(head uint16) ([]p9Desc, error) {
	q := &d.queue
	if q.num == 0 || !q.ready || q.desc == 0 {
		return nil, errors.New("virtqueue not ready")
	}
	var descs []p9Desc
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
		descs = append(descs, p9Desc{addr: addr, len: length, flags: flags})
		if flags&virtioDescNext == 0 {
			break
		}
		index = next
	}
	return descs, nil
}

func (d *virtio9PDevice) popAvailLocked() (uint16, bool) {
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

func (d *virtio9PDevice) addUsedLocked(head uint16, written uint32) {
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

func (d *virtio9PDevice) nextRequestLocked() (*p9Request, bool) {
	for {
		head, ok := d.popAvailLocked()
		if !ok {
			return nil, false
		}
		descs, err := d.chainLocked(head)
		if err != nil || len(descs) < 2 {
			d.addUsedLocked(head, 0)
			continue
		}
		var outDescs, inDescs []p9Desc
		for _, desc := range descs {
			if desc.flags&virtioDescWrite != 0 {
				inDescs = append(inDescs, desc)
			} else if len(inDescs) > 0 {
				// Device-readable descriptors must precede writable ones.
				outDescs = nil
				break
			} else {
				outDescs = append(outDescs, desc)
			}
		}
		if len(outDescs) == 0 || len(inDescs) == 0 {
			d.addUsedLocked(head, 0)
			continue
		}
		var reqLen uint64
		for _, desc := range outDescs {
			reqLen += uint64(desc.len)
		}
		if reqLen < 7 || reqLen > p9MaxMessage {
			d.addUsedLocked(head, 0)
			continue
		}
		req := make([]byte, 0, reqLen)
		valid := true
		for _, desc := range outDescs {
			raw, ok := d.guestReadable(desc.addr, desc.len)
			if !ok {
				valid = false
				break
			}
			req = append(req, raw...)
		}
		if !valid {
			d.addUsedLocked(head, 0)
			continue
		}
		if size := binary.LittleEndian.Uint32(req[:4]); int(size) > len(req) || size < 7 {
			d.addUsedLocked(head, 0)
			continue
		}
		return &p9Request{
			head:    head,
			epoch:   d.queueEpoch,
			req:     req,
			inDescs: append([]p9Desc(nil), inDescs...),
		}, true
	}
}

func (d *virtio9PDevice) replyLocked(req *p9Request, resp []byte) bool {
	if len(resp) > 0 {
		total := uint64(0)
		for _, desc := range req.inDescs {
			total += uint64(desc.len)
		}
		if uint64(len(resp)) > total {
			return false
		}
	}
	offset := uint64(0)
	left := resp
	for _, desc := range req.inDescs {
		if len(left) == 0 {
			break
		}
		chunk := uint64(desc.len)
		if chunk > uint64(len(left)) {
			chunk = uint64(len(left))
		}
		raw, ok := d.guestReadable(desc.addr, uint32(chunk))
		if !ok {
			return false
		}
		copy(raw, left[:chunk])
		left = left[chunk:]
		offset += chunk
	}
	d.addUsedLocked(req.head, uint32(offset))
	return true
}

func (d *virtio9PDevice) worker() {
	defer d.wg.Done()
	for {
		d.mu.Lock()
		if d.closed {
			d.mu.Unlock()
			return
		}
		req, ok := d.nextRequestLocked()
		if !ok {
			d.mu.Unlock()
			select {
			case <-d.notifyCh:
			case <-d.stopCh:
				return
			}
			continue
		}
		maxReply := 0
		for _, desc := range req.inDescs {
			maxReply += int(desc.len)
		}
		d.mu.Unlock()

		resp := d.server.Handle(req.req, maxReply)

		d.mu.Lock()
		if !d.closed && d.queueEpoch == req.epoch && d.queue.ready {
			if resp == nil {
				resp = p9RlerrorMsg(binary.LittleEndian.Uint16(req.req[5:7]), unix.EIO)
			}
			if !d.replyLocked(req, resp) {
				d.addUsedLocked(req.head, 0)
			}
		}
		d.mu.Unlock()
	}
}
