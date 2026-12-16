//go:build linux && amd64

package main

import (
	"encoding/binary"
	"fmt"
	"sync"
	"unsafe"
)

// A minimal modern virtio-net-pci endpoint for the UEFI/PCI spike. It exposes
// RX/TX/control queues and a fixed MAC. In the spike it bridges frames to the
// gVisor netstack (netbridge.go); without a backend it keeps a small EtherType
// 0x88b5 PONG responder for unit tests. It does not implement offloads,
// multicast/control filtering, or multi-queue.
const (
	virtioPCIDeviceNet = 0x1041
	virtioNetNumQueues = 3
	virtioNetQueueMax  = 256
	virtioNetMsixVects = 8

	virtioNetQueueRx   = 0
	virtioNetQueueTx   = 1
	virtioNetQueueCtrl = 2

	virtioNetFeatureMac        = 5
	virtioNetFeatureMrgRxBuf   = 15
	virtioNetFeatureStatus     = 16
	virtioNetFeatureCtrlVq     = 17
	virtioNetHeaderLegacyLen   = 10
	virtioNetHeaderMrgRxBufLen = 12
	virtioNetEtherType         = 0x88b5
	virtioNetStatusLinkUp      = 1
)

var (
	virtioNetGuestMAC = [6]byte{0x5a, 0x94, 0xef, 0xe4, 0x0c, 0xee}
	virtioNetHostMAC  = [6]byte{0x52, 0x54, 0x00, 0xaa, 0xbb, 0xcc}
)

type virtioNetQueue struct {
	num        uint16
	desc       uint64
	avail      uint64
	used       uint64
	ready      bool
	msixVector uint16
	lastAvail  uint16
	usedIdx    uint16
}

type virtioNetDesc struct {
	addr  uint64
	len   uint32
	flags uint16
}

type virtioNetRxSlot struct {
	head     uint16
	descs    []virtioNetDesc
	capacity uint32
}

type virtioNetPCIDevice struct {
	dev            *pciDevice
	memory         []byte
	vmFd           uintptr
	legacyIRQ      uint32
	legacyAsserted bool
	legacySignals  int
	legacyErrors   int
	config         [16]byte

	deviceFeatureSel uint32
	driverFeatureSel uint32
	driverFeatures   [2]uint32
	deviceStatus     uint8
	configGeneration uint8
	msixConfig       uint16
	queueSelect      uint16
	queues           [virtioNetNumQueues]virtioNetQueue
	interruptStatus  uint8

	rxSlots []virtioNetRxSlot
	pending [][]byte

	msixTable     [virtioNetMsixVects]msixTableEntry
	msixPending   uint32
	msixWrites    int
	signalCalls   int
	signalErrors  int
	lastSignalErr string

	framesTx     int
	framesRx     int
	ctrlCommands int

	// onTx, when set, hands guest TX Ethernet frames to the host network
	// bridge instead of the built-in EtherType PONG responder.
	onTx func([]byte)

	// Host->guest frames arrive from the netstack goroutine and are queued
	// here; the vCPU thread drains them in pumpHostRx before entering KVM_RUN.
	hostRxMu sync.Mutex
	hostRx   [][]byte
	onWake   func()
}

func newVirtioNetPCIDevice(pci *pciConfig, memory []byte, vmFd uintptr) (*virtioNetPCIDevice, error) {
	dev := pci.addDevice(0, 6, 0)
	d := &virtioNetPCIDevice{
		dev:        dev,
		memory:     memory,
		vmFd:       vmFd,
		msixConfig: 0xffff,
		legacyIRQ:  18,
	}
	copy(d.config[0:6], virtioNetGuestMAC[:])
	putLE16(d.config[6:8], virtioNetStatusLinkUp)
	putLE16(d.config[8:10], 1)     // max_virtqueue_pairs
	putLE16(d.config[10:12], 1500) // mtu
	for i := range d.queues {
		d.queues[i].num = virtioNetQueueMax
		d.queues[i].msixVector = 0xffff
	}
	initVirtioNetPCIConfig(dev)
	dev.addBAR(4, virtioPCIBarSize, false, false)
	dev.mmio = d.handleMMIO
	return d, nil
}

func initVirtioNetPCIConfig(dev *pciDevice) {
	cfg := &dev.cfg
	putLE16(cfg[0x00:], virtioPCIVendor)
	putLE16(cfg[0x02:], virtioPCIDeviceNet)
	putLE16(cfg[0x04:], 0)
	putLE16(cfg[0x06:], 0x0010)
	cfg[0x08] = 1
	cfg[0x09] = 0
	cfg[0x0a] = 0
	cfg[0x0b] = 0x02 // network controller
	cfg[0x0e] = 0x00
	putLE16(cfg[0x2c:], virtioPCIVendor)
	putLE16(cfg[0x2e:], virtioPCISubsystem)
	cfg[0x34] = 0x40
	cfg[0x3d] = 0x01

	cfg[0x40] = 0x11
	cfg[0x41] = 0x50
	putLE16(cfg[0x42:], uint16(virtioNetMsixVects-1))
	putLE32(cfg[0x44:], uint32(virtioPCIMsixOffset)|4)
	putLE32(cfg[0x48:], uint32(virtioPCIPbaOffset)|4)

	addVirtioCap := func(off int, cfgType byte, regionOff, regionLen uint32, notifyMultiplier bool) {
		cfg[off] = 0x09
		cfg[off+2] = 16
		if notifyMultiplier {
			cfg[off+2] = 20
		}
		cfg[off+3] = cfgType
		cfg[off+4] = 4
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

func (d *virtioNetPCIDevice) deviceFeatures(sel uint32) uint32 {
	switch sel {
	case 0:
		return 1<<virtioNetFeatureMac |
			1<<virtioNetFeatureMrgRxBuf |
			1<<virtioNetFeatureStatus |
			1<<virtioNetFeatureCtrlVq
	case 1:
		return 1 << 0 // VIRTIO_F_VERSION_1
	default:
		return 0
	}
}

func (d *virtioNetPCIDevice) commonSnapshot() [64]byte {
	var buf [64]byte
	putLE32(buf[0:], d.deviceFeatureSel)
	putLE32(buf[4:], d.deviceFeatures(d.deviceFeatureSel))
	putLE32(buf[8:], d.driverFeatureSel)
	if d.driverFeatureSel < 2 {
		putLE32(buf[12:], d.driverFeatures[d.driverFeatureSel])
	}
	putLE16(buf[16:], d.msixConfig)
	putLE16(buf[18:], virtioNetNumQueues)
	buf[20] = d.deviceStatus
	buf[21] = d.configGeneration
	putLE16(buf[22:], d.queueSelect)
	if d.queueSelect < virtioNetNumQueues {
		q := &d.queues[d.queueSelect]
		putLE16(buf[24:], q.num)
		putLE16(buf[26:], q.msixVector)
		if q.ready {
			putLE16(buf[28:], 1)
		}
		putLE16(buf[30:], d.queueSelect)
		putLE64(buf[32:], q.desc)
		putLE64(buf[40:], q.avail)
		putLE64(buf[48:], q.used)
	}
	return buf
}

func (d *virtioNetPCIDevice) commonWrite(off int, data []byte) {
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
	if d.queueSelect < virtioNetNumQueues {
		q := &d.queues[d.queueSelect]
		if overlaps(off, n, 24, 26) {
			size := binary.LittleEndian.Uint16(buf[24:26])
			if size > 0 && size <= virtioNetQueueMax && size&(size-1) == 0 {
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

func (d *virtioNetPCIDevice) reset() {
	d.clearLegacyIRQ()
	d.deviceStatus = 0
	d.deviceFeatureSel = 0
	d.driverFeatureSel = 0
	d.driverFeatures = [2]uint32{}
	d.msixConfig = 0xffff
	d.queueSelect = 0
	for i := range d.queues {
		d.queues[i] = virtioNetQueue{num: virtioNetQueueMax, msixVector: 0xffff}
	}
	d.interruptStatus = 0
	d.rxSlots = nil
	d.pending = nil
}

func (d *virtioNetPCIDevice) handleMMIO(offset uint64, data []byte, write bool) {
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
			pos := int(offset) - virtioDeviceOffset
			for i := range data {
				if pos+i >= 0 && pos+i < len(d.config) {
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

func (d *virtioNetPCIDevice) handleMsixTable(rel uint64, data []byte, write bool) {
	vec := int(rel / 16)
	field := int(rel % 16)
	if vec < 0 || vec >= virtioNetMsixVects {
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

func (d *virtioNetPCIDevice) msixMessageControl() uint16 {
	return binary.LittleEndian.Uint16(d.dev.cfg[0x42:0x44])
}

func (d *virtioNetPCIDevice) assertLegacyIRQ() {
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

func (d *virtioNetPCIDevice) clearLegacyIRQ() {
	if !d.legacyAsserted {
		return
	}
	d.legacyAsserted = false
	if err := setIRQLine(d.vmFd, d.legacyIRQ, 0); err != nil {
		d.legacyErrors++
		d.lastSignalErr = err.Error()
	}
}

func (d *virtioNetPCIDevice) signalVector(vec int) {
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

func (d *virtioNetPCIDevice) signalQueue(qi int) {
	d.interruptStatus |= 1
	if d.msixMessageControl()&(1<<15) == 0 {
		d.assertLegacyIRQ()
		return
	}
	vec := int(d.queues[qi].msixVector)
	if vec == 0xffff || vec < 0 || vec >= virtioNetMsixVects {
		vec = 0
	}
	d.signalVector(vec)
}

func (d *virtioNetPCIDevice) guestSlice(addr uint64, length uint32) ([]byte, bool) {
	if addr > uint64(len(d.memory)) || uint64(length) > uint64(len(d.memory))-addr {
		return nil, false
	}
	if addr < 0x100000 && addr+uint64(length) > 0xa0000 {
		return nil, false
	}
	return d.memory[addr : addr+uint64(length)], true
}

func (d *virtioNetPCIDevice) descriptorChain(qi int, head uint16) ([]virtioNetDesc, bool) {
	q := &d.queues[qi]
	if !q.ready || q.num == 0 || q.desc == 0 {
		return nil, false
	}
	var chain []virtioNetDesc
	index := head
	var seen [virtioNetQueueMax]bool
	for len(chain) < int(q.num) {
		if int(index) >= int(q.num) || seen[index] {
			return nil, false
		}
		seen[index] = true
		raw, ok := d.guestSlice(q.desc+uint64(index)*16, 16)
		if !ok {
			return nil, false
		}
		desc := virtioNetDesc{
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

func (d *virtioNetPCIDevice) popAvail(qi int) (uint16, bool) {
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

func (d *virtioNetPCIDevice) addUsed(qi int, head uint16, written uint32) bool {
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

func (d *virtioNetPCIDevice) processQueue(qi int) {
	if qi < 0 || qi >= virtioNetNumQueues {
		return
	}
	switch qi {
	case virtioNetQueueRx:
		d.processRxQueue()
	case virtioNetQueueTx:
		d.processTxQueue()
	case virtioNetQueueCtrl:
		d.processCtrlQueue()
	}
}

func (d *virtioNetPCIDevice) processRxQueue() {
	for {
		head, ok := d.popAvail(virtioNetQueueRx)
		if !ok {
			break
		}
		chain, ok := d.descriptorChain(virtioNetQueueRx, head)
		if !ok {
			d.addUsed(virtioNetQueueRx, head, 0)
			continue
		}
		var descs []virtioNetDesc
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
		hdrLen := uint32(d.txHeaderLen())
		if capacity < uint64(hdrLen+14) || len(descs) == 0 {
			d.addUsed(virtioNetQueueRx, head, 0)
			continue
		}
		d.rxSlots = append(d.rxSlots, virtioNetRxSlot{head: head, descs: descs, capacity: uint32(capacity)})
	}
	if d.flushPending() {
		d.signalQueue(virtioNetQueueRx)
	}
}

func (d *virtioNetPCIDevice) processTxQueue() {
	completed := false
	for {
		head, ok := d.popAvail(virtioNetQueueTx)
		if !ok {
			break
		}
		chain, ok := d.descriptorChain(virtioNetQueueTx, head)
		if !ok {
			d.addUsed(virtioNetQueueTx, head, 0)
			completed = true
			continue
		}
		var data []byte
		readable := true
		for _, desc := range chain {
			if desc.flags&virtioDescWrite != 0 {
				readable = false
				break
			}
			raw, ok := d.guestSlice(desc.addr, desc.len)
			if !ok || len(data)+len(raw) > 1<<20 {
				readable = false
				break
			}
			data = append(data, raw...)
		}
		if readable {
			d.handleTxFrame(data)
		}
		d.addUsed(virtioNetQueueTx, head, 0)
		completed = true
	}
	if completed {
		d.signalQueue(virtioNetQueueTx)
	}
	if d.flushPending() {
		d.signalQueue(virtioNetQueueRx)
	}
}

func (d *virtioNetPCIDevice) processCtrlQueue() {
	completed := false
	for {
		head, ok := d.popAvail(virtioNetQueueCtrl)
		if !ok {
			break
		}
		chain, ok := d.descriptorChain(virtioNetQueueCtrl, head)
		if !ok {
			d.addUsed(virtioNetQueueCtrl, head, 0)
			completed = true
			continue
		}
		ack := false
		for i := len(chain) - 1; i >= 0; i-- {
			desc := chain[i]
			if desc.flags&virtioDescWrite != 0 && desc.len >= 1 {
				if raw, ok := d.guestSlice(desc.addr, 1); ok {
					raw[0] = 0 // VIRTIO_NET_OK
				}
				ack = true
				break
			}
		}
		if ack {
			d.ctrlCommands++
		}
		d.addUsed(virtioNetQueueCtrl, head, 1)
		completed = true
	}
	if completed {
		d.signalQueue(virtioNetQueueCtrl)
	}
}

func (d *virtioNetPCIDevice) txHeaderLen() int {
	if d.driverFeatures[0]&(1<<virtioNetFeatureMrgRxBuf) != 0 {
		return virtioNetHeaderMrgRxBufLen
	}
	return virtioNetHeaderLegacyLen
}

func (d *virtioNetPCIDevice) handleTxFrame(data []byte) {
	hdrLen := d.txHeaderLen()
	if len(data) < hdrLen+14 {
		return
	}
	frame := data[hdrLen:]
	d.framesTx++
	if d.onTx != nil {
		d.onTx(append([]byte(nil), frame...))
		return
	}
	if binary.BigEndian.Uint16(frame[12:14]) != virtioNetEtherType {
		return
	}
	var guestMAC [6]byte
	copy(guestMAC[:], frame[6:12])
	reply := make([]byte, 14+len("PACA-NET-PONG\n"))
	copy(reply[0:6], guestMAC[:])
	copy(reply[6:12], virtioNetHostMAC[:])
	binary.BigEndian.PutUint16(reply[12:14], virtioNetEtherType)
	copy(reply[14:], "PACA-NET-PONG\n")
	packet := make([]byte, hdrLen+len(reply))
	if hdrLen >= virtioNetHeaderMrgRxBufLen {
		binary.LittleEndian.PutUint16(packet[10:12], 1) // num_buffers
	}
	copy(packet[hdrLen:], reply)
	d.pending = append(d.pending, packet)
}

func (d *virtioNetPCIDevice) writeRxSlot(slot *virtioNetRxSlot, packet []byte) bool {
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

func (d *virtioNetPCIDevice) flushPending() bool {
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
			d.addUsed(virtioNetQueueRx, slot.head, 0)
			completed = true
			i--
		}
		if fit < 0 {
			break
		}
		slot := d.rxSlots[fit]
		d.rxSlots = append(d.rxSlots[:fit], d.rxSlots[fit+1:]...)
		if !d.writeRxSlot(&slot, packet) {
			d.addUsed(virtioNetQueueRx, slot.head, 0)
			completed = true
			continue
		}
		d.addUsed(virtioNetQueueRx, slot.head, uint32(len(packet)))
		d.pending = d.pending[1:]
		d.framesRx++
		completed = true
	}
	return completed
}

// queueHostFrame accepts one Ethernet frame from the host netstack goroutine.
// It only queues and wakes the vCPU thread, so guest memory is never touched
// from the netstack goroutine.
func (d *virtioNetPCIDevice) queueHostFrame(frame []byte) {
	cp := append([]byte(nil), frame...)
	d.hostRxMu.Lock()
	d.hostRx = append(d.hostRx, cp)
	wake := d.onWake
	d.hostRxMu.Unlock()
	if wake != nil {
		wake()
	}
}

// pumpHostRx runs on the vCPU thread. It drains host->guest frames and fills
// guest RX buffers, signalling the RX queue with MSI-X or legacy INTx.
func (d *virtioNetPCIDevice) pumpHostRx() {
	for {
		d.hostRxMu.Lock()
		if len(d.hostRx) == 0 {
			d.hostRxMu.Unlock()
			return
		}
		frame := d.hostRx[0]
		d.hostRx = d.hostRx[1:]
		d.hostRxMu.Unlock()
		d.enqueueHostFrame(frame)
	}
}

func (d *virtioNetPCIDevice) enqueueHostFrame(frame []byte) {
	hdrLen := d.txHeaderLen()
	packet := make([]byte, hdrLen+len(frame))
	if hdrLen >= virtioNetHeaderMrgRxBufLen {
		binary.LittleEndian.PutUint16(packet[10:12], 1)
	}
	copy(packet[hdrLen:], frame)
	d.pending = append(d.pending, packet)
	if d.flushPending() {
		d.signalQueue(virtioNetQueueRx)
	}
}

func (d *virtioNetPCIDevice) debugState() string {
	return fmt.Sprintf("status=%#x queues=%d/%d/%d ready=%v/%v/%v rxSlots=%d pending=%d tx=%d rx=%d ctrl=%d msix=%#x signals=%d errors=%d lastErr=%q",
		d.deviceStatus, d.queues[0].num, d.queues[1].num, d.queues[2].num,
		d.queues[0].ready, d.queues[1].ready, d.queues[2].ready,
		len(d.rxSlots), len(d.pending), d.framesTx, d.framesRx, d.ctrlCommands,
		d.msixMessageControl(), d.signalCalls, d.signalErrors, d.lastSignalErr)
}
