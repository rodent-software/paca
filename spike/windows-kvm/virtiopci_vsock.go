//go:build linux && amd64

package main

import (
	"encoding/binary"
	"fmt"
	"unsafe"
)

// A minimal modern virtio-vsock-pci endpoint for the UEFI/PCI spike. It
// exposes the three queues Linux's vmw_vsock_virtio_transport driver expects
// (RX, TX, event), a host listener on one port, and echoes stream payloads
// back to the guest. It is intentionally small: the production vsock device
// has the full connection state machine, retries and credit accounting.
const (
	virtioPCIDeviceVsock = 0x1053
	virtioPCISubsystem   = 0x1100
	virtioVsockNumQueues = 3
	virtioVsockQueueMax  = 256
	virtioVsockMsixVects = 8

	virtioVsockQueueRx    = 0
	virtioVsockQueueTx    = 1
	virtioVsockQueueEvent = 2

	virtioVsockHostCID = 2
	virtioVsockHeader  = 44
	virtioVsockType    = 1

	vsockOpInvalid       = 0
	vsockOpRequest       = 1
	vsockOpResponse      = 2
	vsockOpRst           = 3
	vsockOpShutdown      = 4
	vsockOpRW            = 5
	vsockOpCreditUpdate  = 6
	vsockOpCreditRequest = 7

	virtioVsockBufAlloc = 256 * 1024
)

type vsockHeader struct {
	SrcCID   uint64
	DstCID   uint64
	SrcPort  uint32
	DstPort  uint32
	Len      uint32
	Type     uint16
	Op       uint16
	Flags    uint32
	BufAlloc uint32
	FwdCnt   uint32
}

func decodeVsockHeader(raw []byte) (vsockHeader, bool) {
	if len(raw) < virtioVsockHeader {
		return vsockHeader{}, false
	}
	return vsockHeader{
		SrcCID:   binary.LittleEndian.Uint64(raw[0:8]),
		DstCID:   binary.LittleEndian.Uint64(raw[8:16]),
		SrcPort:  binary.LittleEndian.Uint32(raw[16:20]),
		DstPort:  binary.LittleEndian.Uint32(raw[20:24]),
		Len:      binary.LittleEndian.Uint32(raw[24:28]),
		Type:     binary.LittleEndian.Uint16(raw[28:30]),
		Op:       binary.LittleEndian.Uint16(raw[30:32]),
		Flags:    binary.LittleEndian.Uint32(raw[32:36]),
		BufAlloc: binary.LittleEndian.Uint32(raw[36:40]),
		FwdCnt:   binary.LittleEndian.Uint32(raw[40:44]),
	}, true
}

func encodeVsockPacket(hdr vsockHeader, payload []byte) []byte {
	raw := make([]byte, virtioVsockHeader+len(payload))
	binary.LittleEndian.PutUint64(raw[0:8], hdr.SrcCID)
	binary.LittleEndian.PutUint64(raw[8:16], hdr.DstCID)
	binary.LittleEndian.PutUint32(raw[16:20], hdr.SrcPort)
	binary.LittleEndian.PutUint32(raw[20:24], hdr.DstPort)
	binary.LittleEndian.PutUint32(raw[24:28], uint32(len(payload)))
	binary.LittleEndian.PutUint16(raw[28:30], hdr.Type)
	binary.LittleEndian.PutUint16(raw[30:32], hdr.Op)
	binary.LittleEndian.PutUint32(raw[32:36], hdr.Flags)
	binary.LittleEndian.PutUint32(raw[36:40], hdr.BufAlloc)
	binary.LittleEndian.PutUint32(raw[40:44], hdr.FwdCnt)
	copy(raw[44:], payload)
	return raw
}

type virtioVsockQueue struct {
	num        uint16
	desc       uint64
	avail      uint64
	used       uint64
	ready      bool
	msixVector uint16
	lastAvail  uint16
	usedIdx    uint16
}

type virtioVsockDesc struct {
	addr  uint64
	len   uint32
	flags uint16
}

type virtioVsockRxSlot struct {
	head     uint16
	descs    []virtioVsockDesc
	capacity uint32
}

type virtioVsockPCIDevice struct {
	dev            *pciDevice
	memory         []byte
	vmFd           uintptr
	cid            uint64
	port           uint32
	legacyIRQ      uint32
	legacyAsserted bool
	legacySignals  int
	legacyErrors   int
	config         [8]byte

	deviceFeatureSel uint32
	driverFeatureSel uint32
	driverFeatures   [2]uint32
	deviceStatus     uint8
	configGeneration uint8
	msixConfig       uint16
	queueSelect      uint16
	queues           [virtioVsockNumQueues]virtioVsockQueue
	interruptStatus  uint8

	rxSlots []virtioVsockRxSlot
	pending [][]byte

	msixTable     [virtioVsockMsixVects]msixTableEntry
	msixPending   uint32
	msixWrites    int
	signalCalls   int
	signalErrors  int
	lastSignalErr string

	accepted  int
	echoes    int
	packetsTx int
	packetsRx int
}

func newVirtioVsockPCIDevice(pci *pciConfig, memory []byte, vmFd uintptr, cid uint64, port uint32) (*virtioVsockPCIDevice, error) {
	if cid < 3 || cid > 0xfffffffe {
		return nil, fmt.Errorf("virtio-vsock: guest CID %d out of range", cid)
	}
	if port == 0 || port > 0xffffffff {
		return nil, fmt.Errorf("virtio-vsock: invalid host port %d", port)
	}
	dev := pci.addDevice(0, 5, 0)
	d := &virtioVsockPCIDevice{
		dev:        dev,
		memory:     memory,
		vmFd:       vmFd,
		cid:        cid,
		port:       port,
		msixConfig: 0xffff,
		legacyIRQ:  17,
	}
	binary.LittleEndian.PutUint64(d.config[:], cid)
	for i := range d.queues {
		d.queues[i].num = virtioVsockQueueMax
		d.queues[i].msixVector = 0xffff
	}
	initVirtioVsockPCIConfig(dev)
	dev.addBAR(4, virtioPCIBarSize, false, false)
	dev.mmio = d.handleMMIO
	return d, nil
}

func initVirtioVsockPCIConfig(dev *pciDevice) {
	cfg := &dev.cfg
	putLE16(cfg[0x00:], virtioPCIVendor)
	putLE16(cfg[0x02:], virtioPCIDeviceVsock)
	putLE16(cfg[0x04:], 0)
	putLE16(cfg[0x06:], 0x0010)
	cfg[0x08] = 1 // revision
	cfg[0x09] = 0
	cfg[0x0a] = 0
	cfg[0x0b] = 0x0c // serial bus controller
	cfg[0x0e] = 0x00
	putLE16(cfg[0x2c:], virtioPCIVendor)
	putLE16(cfg[0x2e:], virtioPCISubsystem)
	cfg[0x34] = 0x40
	cfg[0x3d] = 0x01

	cfg[0x40] = 0x11 // MSI-X
	cfg[0x41] = 0x50
	putLE16(cfg[0x42:], uint16(virtioVsockMsixVects-1))
	putLE32(cfg[0x44:], uint32(virtioPCIMsixOffset)|4)
	putLE32(cfg[0x48:], uint32(virtioPCIPbaOffset)|4)

	addVirtioCap := func(off int, cfgType byte, regionOff, regionLen uint32, notifyMultiplier bool) {
		cfg[off] = 0x09
		cfg[off+2] = 16
		if notifyMultiplier {
			cfg[off+2] = 20
		}
		cfg[off+3] = cfgType
		cfg[off+4] = 4 // BAR4
		putLE32(cfg[off+8:], regionOff)
		putLE32(cfg[off+12:], regionLen)
		if notifyMultiplier {
			putLE32(cfg[off+16:], 4)
		}
	}
	addVirtioCap(0x50, 1, virtioCommonOffset, 0x1000, false)
	addVirtioCap(0x60, 2, virtioNotifyOffset, 0x1000, true)
	addVirtioCap(0x80, 3, virtioISROffset, 0x1000, false)
	addVirtioCap(0x90, 4, virtioDeviceOffset, 0x1000, false)
	cfg[0x51] = 0x60
	cfg[0x61] = 0x80
	cfg[0x81] = 0x90
	cfg[0x91] = 0x00
}

func (d *virtioVsockPCIDevice) deviceFeatures(sel uint32) uint32 {
	switch sel {
	case 0:
		return 0 // no SEQPACKET, no indirect/event-index features
	case 1:
		return 1 << 0 // VIRTIO_F_VERSION_1 (feature bit 32)
	default:
		return 0
	}
}

func (d *virtioVsockPCIDevice) commonSnapshot() [64]byte {
	var buf [64]byte
	putLE32(buf[0:], d.deviceFeatureSel)
	putLE32(buf[4:], d.deviceFeatures(d.deviceFeatureSel))
	putLE32(buf[8:], d.driverFeatureSel)
	if d.driverFeatureSel < 2 {
		putLE32(buf[12:], d.driverFeatures[d.driverFeatureSel])
	}
	putLE16(buf[16:], d.msixConfig)
	putLE16(buf[18:], virtioVsockNumQueues)
	buf[20] = d.deviceStatus
	buf[21] = d.configGeneration
	putLE16(buf[22:], d.queueSelect)
	if d.queueSelect < virtioVsockNumQueues {
		q := &d.queues[d.queueSelect]
		putLE16(buf[24:], q.num)
		putLE16(buf[26:], q.msixVector)
		if q.ready {
			putLE16(buf[28:], 1)
		}
		putLE16(buf[30:], d.queueSelect) // notify_off, with multiplier 4
		putLE64(buf[32:], q.desc)
		putLE64(buf[40:], q.avail)
		putLE64(buf[48:], q.used)
	}
	return buf
}

func (d *virtioVsockPCIDevice) commonWrite(off int, data []byte) {
	if off < 0 || off >= 64 || len(data) == 0 {
		return
	}
	old := d.commonSnapshot()
	buf := old
	copy(buf[off:], data)
	copy(buf[4:8], old[4:8])
	copy(buf[18:20], old[18:20])
	buf[21] = old[21]
	copy(buf[30:32], old[30:32])
	n := len(data)
	if overlaps(off, n, 0, 4) {
		d.deviceFeatureSel = binary.LittleEndian.Uint32(buf[0:4])
	}
	if overlaps(off, n, 8, 12) {
		d.driverFeatureSel = binary.LittleEndian.Uint32(buf[8:12])
	}
	if overlaps(off, n, 12, 16) && d.driverFeatureSel < 2 {
		d.driverFeatures[d.driverFeatureSel] = binary.LittleEndian.Uint32(buf[12:16])
	}
	if overlaps(off, n, 16, 18) {
		d.msixConfig = binary.LittleEndian.Uint16(buf[16:18])
	}
	if overlaps(off, n, 20, 21) {
		if buf[20] == 0 {
			d.reset()
			return
		}
		d.deviceStatus = buf[20]
	}
	if overlaps(off, n, 22, 24) {
		d.queueSelect = binary.LittleEndian.Uint16(buf[22:24])
	}
	if d.queueSelect < virtioVsockNumQueues {
		q := &d.queues[d.queueSelect]
		if overlaps(off, n, 24, 26) {
			size := binary.LittleEndian.Uint16(buf[24:26])
			if size > 0 && size <= virtioVsockQueueMax && size&(size-1) == 0 {
				q.num = size
				q.ready = false
			}
		}
		if overlaps(off, n, 26, 28) {
			q.msixVector = binary.LittleEndian.Uint16(buf[26:28])
		}
		if overlaps(off, n, 28, 30) {
			enable := binary.LittleEndian.Uint16(buf[28:30])
			if enable != 0 && !q.ready {
				q.ready = true
				q.lastAvail = 0
				q.usedIdx = 0
			} else if enable == 0 && q.ready {
				q.ready = false
				q.lastAvail = 0
				q.usedIdx = 0
			}
		}
		if overlaps(off, n, 32, 40) {
			q.desc = binary.LittleEndian.Uint64(buf[32:40])
		}
		if overlaps(off, n, 40, 48) {
			q.avail = binary.LittleEndian.Uint64(buf[40:48])
		}
		if overlaps(off, n, 48, 56) {
			q.used = binary.LittleEndian.Uint64(buf[48:56])
		}
	}
}

func (d *virtioVsockPCIDevice) reset() {
	d.clearLegacyIRQ()
	d.deviceStatus = 0
	d.deviceFeatureSel = 0
	d.driverFeatureSel = 0
	d.driverFeatures = [2]uint32{}
	d.msixConfig = 0xffff
	d.queueSelect = 0
	for i := range d.queues {
		d.queues[i] = virtioVsockQueue{num: virtioVsockQueueMax, msixVector: 0xffff}
	}
	d.interruptStatus = 0
	d.rxSlots = nil
	d.pending = nil
}

func (d *virtioVsockPCIDevice) handleMMIO(offset uint64, data []byte, write bool) {
	if len(data) == 0 {
		return
	}
	switch {
	case offset < 0x1000:
		if write {
			d.commonWrite(int(offset), data)
		} else {
			buf := d.commonSnapshot()
			for i := range data {
				pos := int(offset) + i
				if pos < len(buf) {
					data[i] = buf[pos]
				} else {
					data[i] = 0
				}
			}
		}
	case offset < 0x2000:
		if write {
			qi := int(offset-virtioNotifyOffset) / 4
			d.processQueue(qi)
		} else {
			for i := range data {
				data[i] = 0
			}
		}
	case offset < 0x3000:
		if !write {
			for i := range data {
				data[i] = 0
			}
			data[0] = d.interruptStatus
			d.interruptStatus = 0
			d.clearLegacyIRQ()
		}
	case offset < 0x4000:
		if !write {
			var cfg [8]byte
			pos := int(offset) - virtioDeviceOffset
			for i := range data {
				if pos+i >= 0 && pos+i < len(cfg) {
					data[i] = d.config[pos+i]
				} else {
					data[i] = 0
				}
			}
		}
	case offset < 0x5000:
		d.handleMsixTable(offset-virtioPCIMsixOffset, data, write)
	case offset < 0x6000:
		if !write {
			var pba [4]byte
			putLE32(pba[:], d.msixPending)
			pos := int(offset) - virtioPCIPbaOffset
			for i := range data {
				if pos+i >= 0 && pos+i < len(pba) {
					data[i] = pba[pos+i]
				} else {
					data[i] = 0
				}
			}
		}
	}
}

func (d *virtioVsockPCIDevice) handleMsixTable(rel uint64, data []byte, write bool) {
	vec := int(rel / 16)
	field := int(rel % 16)
	if vec < 0 || vec >= virtioVsockMsixVects {
		if !write {
			for i := range data {
				data[i] = 0
			}
		}
		return
	}
	entry := &d.msixTable[vec]
	if write {
		d.msixWrites++
	}
	var raw [16]byte
	if !write {
		putLE32(raw[0:], entry.addressLo)
		putLE32(raw[4:], entry.addressHi)
		putLE32(raw[8:], entry.data)
		putLE32(raw[12:], entry.vector)
		for i := range data {
			if field+i < len(raw) {
				data[i] = raw[field+i]
			} else {
				data[i] = 0
			}
		}
		return
	}
	if field+len(data) > 16 {
		return
	}
	putLE32(raw[0:], entry.addressLo)
	putLE32(raw[4:], entry.addressHi)
	putLE32(raw[8:], entry.data)
	putLE32(raw[12:], entry.vector)
	copy(raw[field:], data)
	entry.addressLo = binary.LittleEndian.Uint32(raw[0:])
	entry.addressHi = binary.LittleEndian.Uint32(raw[4:])
	entry.data = binary.LittleEndian.Uint32(raw[8:])
	entry.vector = binary.LittleEndian.Uint32(raw[12:])
	if entry.vector&1 == 0 && d.msixPending&(1<<uint(vec)) != 0 {
		d.msixPending &^= 1 << uint(vec)
		d.signalVector(vec)
	}
}

func (d *virtioVsockPCIDevice) msixMessageControl() uint16 {
	return binary.LittleEndian.Uint16(d.dev.cfg[0x42:0x44])
}

func (d *virtioVsockPCIDevice) assertLegacyIRQ() {
	if d.legacyAsserted {
		return
	}
	d.legacyAsserted = true
	d.legacySignals++
	if err := setIRQLine(d.vmFd, d.legacyIRQ, 1); err != nil {
		d.legacyErrors++
		d.lastSignalErr = err.Error()
	}
}

func (d *virtioVsockPCIDevice) clearLegacyIRQ() {
	if !d.legacyAsserted {
		return
	}
	d.legacyAsserted = false
	if err := setIRQLine(d.vmFd, d.legacyIRQ, 0); err != nil {
		d.legacyErrors++
		d.lastSignalErr = err.Error()
	}
}

func (d *virtioVsockPCIDevice) signalVector(vec int) {
	ctrl := d.msixMessageControl()
	entry := d.msixTable[vec]
	if ctrl&(1<<14) != 0 || entry.vector&1 != 0 || entry.data == 0 {
		d.msixPending |= 1 << uint(vec)
		return
	}
	msi := kvmMSI{addressLo: entry.addressLo, addressHi: entry.addressHi, data: entry.data}
	d.signalCalls++
	if _, err := ioctlPtr(d.vmFd, kvmSignalMSI, unsafe.Pointer(&msi)); err != nil {
		d.signalErrors++
		d.lastSignalErr = err.Error()
		d.interruptStatus |= 0x80
	}
}

func (d *virtioVsockPCIDevice) signalQueue(qi int) {
	d.interruptStatus |= 1
	if d.msixMessageControl()&(1<<15) == 0 {
		d.assertLegacyIRQ()
		return
	}
	vec := int(d.queues[qi].msixVector)
	if vec == 0xffff || vec < 0 || vec >= virtioVsockMsixVects {
		vec = 0
	}
	d.signalVector(vec)
}

func (d *virtioVsockPCIDevice) guestSlice(addr uint64, length uint32) ([]byte, bool) {
	if addr > uint64(len(d.memory)) || uint64(length) > uint64(len(d.memory))-addr {
		return nil, false
	}
	if addr < 0x100000 && addr+uint64(length) > 0xa0000 {
		return nil, false
	}
	return d.memory[addr : addr+uint64(length)], true
}

func (d *virtioVsockPCIDevice) descriptorChain(qi int, head uint16) ([]virtioVsockDesc, bool) {
	q := &d.queues[qi]
	if !q.ready || q.num == 0 || q.desc == 0 {
		return nil, false
	}
	var chain []virtioVsockDesc
	index := head
	var seen [virtioVsockQueueMax]bool
	for len(chain) < int(q.num) {
		if int(index) >= int(q.num) || seen[index] {
			return nil, false
		}
		seen[index] = true
		raw, ok := d.guestSlice(q.desc+uint64(index)*16, 16)
		if !ok {
			return nil, false
		}
		desc := virtioVsockDesc{
			addr:  binary.LittleEndian.Uint64(raw[0:8]),
			len:   binary.LittleEndian.Uint32(raw[8:12]),
			flags: binary.LittleEndian.Uint16(raw[12:14]),
		}
		if desc.flags&virtioDescIndirect != 0 {
			return nil, false
		}
		chain = append(chain, desc)
		if desc.flags&virtioDescNext == 0 {
			return chain, true
		}
		index = binary.LittleEndian.Uint16(raw[14:16])
	}
	return nil, false
}

func (d *virtioVsockPCIDevice) popAvail(qi int) (uint16, bool) {
	q := &d.queues[qi]
	if !q.ready || q.num == 0 || q.avail == 0 || q.used == 0 {
		return 0, false
	}
	hdr, ok := d.guestSlice(q.avail, 4)
	if !ok {
		return 0, false
	}
	idx := binary.LittleEndian.Uint16(hdr[2:4])
	if idx == q.lastAvail {
		return 0, false
	}
	slot := q.lastAvail % q.num
	entry, ok := d.guestSlice(q.avail+4+uint64(slot)*2, 2)
	if !ok {
		return 0, false
	}
	head := binary.LittleEndian.Uint16(entry)
	q.lastAvail++
	return head, true
}

func (d *virtioVsockPCIDevice) addUsed(qi int, head uint16, written uint32) bool {
	q := &d.queues[qi]
	if !q.ready || q.num == 0 || q.used == 0 {
		return false
	}
	slot := q.usedIdx % q.num
	raw, ok := d.guestSlice(q.used+4+uint64(slot)*8, 8)
	if !ok {
		return false
	}
	binary.LittleEndian.PutUint32(raw[0:4], uint32(head))
	binary.LittleEndian.PutUint32(raw[4:8], written)
	q.usedIdx++
	if idx, ok := d.guestSlice(q.used+2, 2); ok {
		binary.LittleEndian.PutUint16(idx, q.usedIdx)
	}
	return true
}

func (d *virtioVsockPCIDevice) processQueue(qi int) {
	if qi < 0 || qi >= virtioVsockNumQueues {
		return
	}
	switch qi {
	case virtioVsockQueueRx:
		d.processRxQueue()
	case virtioVsockQueueTx:
		d.processTxQueue()
	case virtioVsockQueueEvent:
		// The spike never sends transport events, so event buffers stay queued.
	}
}

func (d *virtioVsockPCIDevice) processRxQueue() {
	for {
		head, ok := d.popAvail(virtioVsockQueueRx)
		if !ok {
			break
		}
		chain, ok := d.descriptorChain(virtioVsockQueueRx, head)
		if !ok {
			d.addUsed(virtioVsockQueueRx, head, 0)
			continue
		}
		var descs []virtioVsockDesc
		var capacity uint64
		for _, desc := range chain {
			if desc.flags&virtioDescWrite == 0 || desc.len == 0 {
				continue
			}
			descs = append(descs, desc)
			capacity += uint64(desc.len)
		}
		if capacity > uint64(^uint32(0)) {
			capacity = uint64(^uint32(0))
		}
		if capacity < virtioVsockHeader || len(descs) == 0 {
			d.addUsed(virtioVsockQueueRx, head, 0)
			continue
		}
		d.rxSlots = append(d.rxSlots, virtioVsockRxSlot{head: head, descs: descs, capacity: uint32(capacity)})
	}
	if d.flushPending() {
		d.signalQueue(virtioVsockQueueRx)
	}
}

func (d *virtioVsockPCIDevice) processTxQueue() {
	completed := false
	for {
		head, ok := d.popAvail(virtioVsockQueueTx)
		if !ok {
			break
		}
		chain, ok := d.descriptorChain(virtioVsockQueueTx, head)
		if !ok {
			d.addUsed(virtioVsockQueueTx, head, 0)
			completed = true
			continue
		}
		readable := true
		for _, desc := range chain {
			if desc.flags&virtioDescWrite != 0 {
				readable = false
				break
			}
		}
		if !readable {
			d.addUsed(virtioVsockQueueTx, head, 0)
			completed = true
			continue
		}
		var data []byte
		for _, desc := range chain {
			raw, ok := d.guestSlice(desc.addr, desc.len)
			if !ok {
				data = nil
				break
			}
			if len(data)+len(raw) > 1<<20 {
				data = nil
				break
			}
			data = append(data, raw...)
		}
		if len(data) >= virtioVsockHeader {
			d.handleTxPacket(data)
		}
		d.addUsed(virtioVsockQueueTx, head, 0)
		completed = true
	}
	if completed {
		d.signalQueue(virtioVsockQueueTx)
	}
	if d.flushPending() {
		d.signalQueue(virtioVsockQueueRx)
	}
}

func (d *virtioVsockPCIDevice) handleTxPacket(data []byte) {
	hdr, ok := decodeVsockHeader(data)
	if !ok {
		return
	}
	if hdr.DstCID != virtioVsockHostCID && hdr.DstCID != 0xffffffff && hdr.DstCID != 0xffffffffffffffff {
		return
	}
	if hdr.Len > uint32(len(data)-virtioVsockHeader) {
		return
	}
	payload := data[virtioVsockHeader : virtioVsockHeader+int(hdr.Len)]
	d.packetsTx++
	switch hdr.Op {
	case vsockOpRequest:
		if hdr.DstPort != d.port {
			return
		}
		d.accepted++
		resp := vsockHeader{
			SrcCID:   virtioVsockHostCID,
			DstCID:   hdr.SrcCID,
			SrcPort:  hdr.DstPort,
			DstPort:  hdr.SrcPort,
			Type:     hdr.Type,
			Op:       vsockOpResponse,
			BufAlloc: virtioVsockBufAlloc,
		}
		d.pending = append(d.pending, encodeVsockPacket(resp, nil))
	case vsockOpRW:
		if hdr.DstPort != d.port {
			return
		}
		d.echoes++
		resp := vsockHeader{
			SrcCID:   virtioVsockHostCID,
			DstCID:   hdr.SrcCID,
			SrcPort:  hdr.DstPort,
			DstPort:  hdr.SrcPort,
			Type:     hdr.Type,
			Op:       vsockOpRW,
			BufAlloc: virtioVsockBufAlloc,
			FwdCnt:   uint32(len(payload)),
		}
		reply := append([]byte(nil), payload...)
		d.pending = append(d.pending, encodeVsockPacket(resp, reply))
	case vsockOpRst, vsockOpShutdown:
		// The guest is closing the test connection; no host state to tear down.
	case vsockOpResponse, vsockOpCreditUpdate, vsockOpCreditRequest:
		// No host-initiated streams or credit pressure in this spike.
	}
}

func (d *virtioVsockPCIDevice) writeRxSlot(slot *virtioVsockRxSlot, packet []byte) bool {
	remaining := packet
	for _, desc := range slot.descs {
		if len(remaining) == 0 {
			break
		}
		n := len(remaining)
		if uint64(n) > uint64(desc.len) {
			n = int(desc.len)
		}
		raw, ok := d.guestSlice(desc.addr, uint32(n))
		if !ok {
			return false
		}
		copy(raw, remaining[:n])
		remaining = remaining[n:]
	}
	return len(remaining) == 0
}

func (d *virtioVsockPCIDevice) flushPending() bool {
	completed := false
	for len(d.pending) > 0 && len(d.rxSlots) > 0 {
		packet := d.pending[0]
		fit := -1
		for i := 0; i < len(d.rxSlots); i++ {
			if uint32(len(packet)) <= d.rxSlots[i].capacity {
				fit = i
				break
			}
			slot := d.rxSlots[i]
			d.rxSlots = append(d.rxSlots[:i], d.rxSlots[i+1:]...)
			d.addUsed(virtioVsockQueueRx, slot.head, 0)
			completed = true
			i--
		}
		if fit < 0 {
			break
		}
		slot := d.rxSlots[fit]
		d.rxSlots = append(d.rxSlots[:fit], d.rxSlots[fit+1:]...)
		if !d.writeRxSlot(&slot, packet) {
			d.addUsed(virtioVsockQueueRx, slot.head, 0)
			completed = true
			continue
		}
		d.addUsed(virtioVsockQueueRx, slot.head, uint32(len(packet)))
		d.pending = d.pending[1:]
		d.packetsRx++
		completed = true
	}
	return completed
}

func (d *virtioVsockPCIDevice) debugState() string {
	return fmt.Sprintf("cid=%d port=%d status=%#x queues=%d/%d/%d ready=%v/%v/%v rxSlots=%d pending=%d acc=%d echo=%d tx=%d rx=%d msix=%#x signals=%d errors=%d lastErr=%q",
		d.cid, d.port, d.deviceStatus,
		d.queues[0].num, d.queues[1].num, d.queues[2].num,
		d.queues[0].ready, d.queues[1].ready, d.queues[2].ready,
		len(d.rxSlots), len(d.pending), d.accepted, d.echoes, d.packetsTx, d.packetsRx,
		d.msixMessageControl(), d.signalCalls, d.signalErrors, d.lastSignalErr)
}
