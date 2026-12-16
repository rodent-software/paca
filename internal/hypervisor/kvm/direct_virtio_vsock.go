//go:build linux && (amd64 || arm64)

package kvm

// A small modern virtio-mmio + virtio-vsock device. It is deliberately
// single-device and uses guest physical addresses directly from the RAM
// mapping: enough to boot Linux's virtio_vsock driver and carry Paca's agent
// protocol without any PCI/ACPI setup.

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

const (
	virtioMMIOMagic      = 0x74726976 // "virt"
	virtioMMIOVersion    = 2          // modern
	virtioVendorID       = 0
	virtioIDVsock        = 19
	virtioMMIORegionSize = 0x1000

	virtioQueueRx    = 0
	virtioQueueTx    = 1
	virtioQueueEvent = 2
	virtioNumQueues  = 3
	virtioQueueMax   = 256

	// Linux's virtio_vsock driver expects a queue size no larger than this
	// for its packet buffers; RX descriptors are usually much larger than a
	// header but we cap payloads to stay well inside them.
	vsockMaxPacket = 64 * 1024

	vsockTypeStream = 1

	vsockOpInvalid       = 0
	vsockOpRequest       = 1
	vsockOpResponse      = 2
	vsockOpRst           = 3
	vsockOpShutdown      = 4
	vsockOpRW            = 5
	vsockOpCreditUpdate  = 6
	vsockOpCreditRequest = 7

	vsockShutdownRcv  = 1
	vsockShutdownSend = 2

	vsockHostCID  = 2
	vsockHeaderSz = 44
)

const (
	virtioMMIODone         = 0
	virtioDescNext         = 1
	virtioDescWrite        = 2
	virtioDescIndirect     = 4
	virtioStatusReset      = 0
	virtioStatusDRIVEROK   = 4
	virtioStatusFEATURESOK = 8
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

func decodeVsockHeader(raw []byte) (vsockHeader, error) {
	if len(raw) < vsockHeaderSz {
		return vsockHeader{}, fmt.Errorf("short vsock header: %d", len(raw))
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
	}, nil
}

func (h vsockHeader) append(dst []byte) []byte {
	var raw [vsockHeaderSz]byte
	binary.LittleEndian.PutUint64(raw[0:8], h.SrcCID)
	binary.LittleEndian.PutUint64(raw[8:16], h.DstCID)
	binary.LittleEndian.PutUint32(raw[16:20], h.SrcPort)
	binary.LittleEndian.PutUint32(raw[20:24], h.DstPort)
	binary.LittleEndian.PutUint32(raw[24:28], h.Len)
	binary.LittleEndian.PutUint16(raw[28:30], h.Type)
	binary.LittleEndian.PutUint16(raw[30:32], h.Op)
	binary.LittleEndian.PutUint32(raw[32:36], h.Flags)
	binary.LittleEndian.PutUint32(raw[36:40], h.BufAlloc)
	binary.LittleEndian.PutUint32(raw[40:44], h.FwdCnt)
	return append(dst, raw[:]...)
}

type vsockQueue struct {
	num       uint16
	desc      uint64
	avail     uint64
	used      uint64
	ready     bool
	lastAvail uint16
	usedIdx   uint16
}

type vsockDevice struct {
	mem     []byte
	memBase uint64
	vmFd    int

	base uint64
	irq  uint32
	cid  uint64

	mu sync.Mutex

	deviceFeaturesSel uint32
	driverFeatures    [2]uint32
	driverFeaturesSel uint32
	queueSel          uint32
	queues            [virtioNumQueues]vsockQueue
	status            uint32
	interruptStatus   uint32
	irqLevel          bool
	config            [8]byte
	conns             map[vsockKey]*vsockConn
	listeners         map[uint32]*guestListener
	nextHostPort      uint32
	rxWait            chan struct{}
	closed            bool
	closeOnce         sync.Once
	closeCh           chan struct{}
}

type vsockDescRef struct {
	addr  uint64
	len   uint32
	flags uint16
}

type rxSlot struct {
	head     uint16
	descs    []vsockDescRef
	capacity uint32
}

func newVsockDevice(mem []byte, memBase uint64, vmFd int, base uint64, irq uint32, cid uint64) *vsockDevice {
	d := &vsockDevice{
		mem:          mem,
		memBase:      memBase,
		vmFd:         vmFd,
		base:         base,
		irq:          irq,
		cid:          cid,
		conns:        make(map[vsockKey]*vsockConn),
		listeners:    make(map[uint32]*guestListener),
		nextHostPort: 0x80000000,
		closeCh:      make(chan struct{}),
	}
	binary.LittleEndian.PutUint64(d.config[:], cid)
	return d
}

func (d *vsockDevice) inRange(addr, size uint64) bool {
	return addr >= d.base && addr+size <= d.base+virtioMMIORegionSize && addr+size >= addr
}

func (d *vsockDevice) handleMMIO(offset uint64, data []byte, write bool) {
	var dispatch []vsockPacket
	d.mu.Lock()
	if offset < 0x100 {
		d.handleRegisterLocked(offset, data, write, &dispatch)
	} else {
		d.handleConfigLocked(offset-0x100, data, write)
	}
	d.mu.Unlock()
	for _, pkt := range dispatch {
		d.dispatchPacket(pkt)
	}
}

func (d *vsockDevice) handleConfigLocked(offset uint64, data []byte, write bool) {
	if write {
		// guest_cid is read-only for the guest.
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

func (d *vsockDevice) handleRegisterLocked(offset uint64, data []byte, write bool, dispatch *[]vsockPacket) {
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
			value = virtioIDVsock
		case 0x00c:
			value = virtioVendorID
		case 0x010:
			switch d.deviceFeaturesSel {
			case 0:
				value = 0 // no VIRTIO_VSOCK_F_SEQPACKET
			case 1:
				value = 1 // VIRTIO_F_VERSION_1 (bit 32)
			}
		case 0x020:
			if d.driverFeaturesSel < 2 {
				value = d.driverFeatures[d.driverFeaturesSel]
			}
		case 0x034:
			if d.queueSel < virtioNumQueues && d.queues[d.queueSel].num <= virtioQueueMax {
				value = virtioQueueMax
			}
		case 0x044:
			if d.queueSel < virtioNumQueues && d.queues[d.queueSel].ready {
				value = 1
			}
		case 0x060:
			value = d.interruptStatus
		case 0x070:
			value = d.status
		case 0x0fc:
			value = 0
		case 0x080:
			if d.queueSel < virtioNumQueues {
				value = uint32(d.queues[d.queueSel].desc)
			}
		case 0x084:
			if d.queueSel < virtioNumQueues {
				value = uint32(d.queues[d.queueSel].desc >> 32)
			}
		case 0x090:
			if d.queueSel < virtioNumQueues {
				value = uint32(d.queues[d.queueSel].avail)
			}
		case 0x094:
			if d.queueSel < virtioNumQueues {
				value = uint32(d.queues[d.queueSel].avail >> 32)
			}
		case 0x0a0:
			if d.queueSel < virtioNumQueues {
				value = uint32(d.queues[d.queueSel].used)
			}
		case 0x0a4:
			if d.queueSel < virtioNumQueues {
				value = uint32(d.queues[d.queueSel].used >> 32)
			}
		default:
			value = 0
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
		if d.queueSel < virtioNumQueues {
			q := &d.queues[d.queueSel]
			if value == 0 || value > virtioQueueMax || value&(value-1) != 0 {
				// Reject invalid queue sizes by leaving num unchanged.
			} else {
				q.num = uint16(value)
				q.ready = false
			}
		}
	case 0x044:
		if d.queueSel < virtioNumQueues {
			d.queues[d.queueSel].ready = value != 0
		}
	case 0x050:
		*dispatch = append(*dispatch, d.processNotifyLocked(value)...)
	case 0x064:
		d.interruptStatus &^= value
		if d.interruptStatus == 0 {
			d.setIRQLocked(false)
		}
	case 0x070:
		if value == 0 {
			d.resetLocked()
		} else {
			d.status = value
		}
	case 0x080:
		if d.queueSel < virtioNumQueues {
			q := &d.queues[d.queueSel]
			q.desc = (q.desc & 0xffffffff00000000) | uint64(value)
		}
	case 0x084:
		if d.queueSel < virtioNumQueues {
			q := &d.queues[d.queueSel]
			q.desc = (q.desc & 0xffffffff) | uint64(value)<<32
		}
	case 0x090:
		if d.queueSel < virtioNumQueues {
			q := &d.queues[d.queueSel]
			q.avail = (q.avail & 0xffffffff00000000) | uint64(value)
		}
	case 0x094:
		if d.queueSel < virtioNumQueues {
			q := &d.queues[d.queueSel]
			q.avail = (q.avail & 0xffffffff) | uint64(value)<<32
		}
	case 0x0a0:
		if d.queueSel < virtioNumQueues {
			q := &d.queues[d.queueSel]
			q.used = (q.used & 0xffffffff00000000) | uint64(value)
		}
	case 0x0a4:
		if d.queueSel < virtioNumQueues {
			q := &d.queues[d.queueSel]
			q.used = (q.used & 0xffffffff) | uint64(value)<<32
		}
	}
}

func (d *vsockDevice) resetLocked() {
	d.status = 0
	d.interruptStatus = 0
	d.setIRQLocked(false)
	d.deviceFeaturesSel = 0
	d.driverFeaturesSel = 0
	d.driverFeatures = [2]uint32{}
	d.queueSel = 0
	for i := range d.queues {
		d.queues[i] = vsockQueue{}
	}
}

func (d *vsockDevice) setIRQLocked(assert bool) {
	updateDeviceIRQLocked(d.vmFd, d.irq, &d.irqLevel, assert)
}

func getUintLE(b []byte) uint32 {
	var v uint32
	for i := len(b) - 1; i >= 0; i-- {
		if i >= 4 {
			continue
		}
		v = v<<8 | uint32(b[i])
	}
	return v
}

func putUintLE(b []byte, v uint32) {
	for i := range b {
		b[i] = byte(v >> (8 * uint(i)))
	}
}

func (d *vsockDevice) guestReadable(addr uint64, length uint32) ([]byte, bool) {
	if addr < d.memBase {
		return nil, false
	}
	off := addr - d.memBase
	if off > uint64(len(d.mem)) || uint64(length) > uint64(len(d.mem))-off {
		return nil, false
	}
	return d.mem[off : off+uint64(length)], true
}

func (d *vsockDevice) chainLocked(qi int, head uint16) ([]vsockDescRef, []uint16, error) {
	q := &d.queues[qi]
	if q.num == 0 || !q.ready || q.desc == 0 {
		return nil, nil, errors.New("virtqueue not ready")
	}
	var descs []vsockDescRef
	var indices []uint16
	index := head
	seen := make(map[uint16]bool)
	for {
		if index >= q.num {
			return nil, nil, fmt.Errorf("descriptor index %d out of range %d", index, q.num)
		}
		if seen[index] {
			return nil, nil, errors.New("descriptor loop")
		}
		seen[index] = true
		base := q.desc + uint64(index)*16
		raw, ok := d.guestReadable(base, 16)
		if !ok {
			return nil, nil, errors.New("descriptor outside guest RAM")
		}
		addr := binary.LittleEndian.Uint64(raw[0:8])
		length := binary.LittleEndian.Uint32(raw[8:12])
		flags := binary.LittleEndian.Uint16(raw[12:14])
		next := binary.LittleEndian.Uint16(raw[14:16])
		if flags&virtioDescIndirect != 0 {
			return nil, nil, errors.New("indirect descriptors are not supported")
		}
		descs = append(descs, vsockDescRef{addr: addr, len: length, flags: flags})
		indices = append(indices, index)
		if flags&virtioDescNext == 0 {
			break
		}
		index = next
		if len(descs) > int(q.num) {
			return nil, nil, errors.New("descriptor chain too long")
		}
	}
	return descs, indices, nil
}

func (d *vsockDevice) popAvailLocked(qi int) (uint16, bool, error) {
	q := &d.queues[qi]
	if q.num == 0 || !q.ready || q.avail == 0 || q.used == 0 {
		return 0, false, nil
	}
	raw, ok := d.guestReadable(q.avail, 4)
	if !ok {
		return 0, false, errors.New("avail ring outside guest RAM")
	}
	availIdx := binary.LittleEndian.Uint16(raw[2:4])
	if availIdx == q.lastAvail {
		return 0, false, nil
	}
	slot := q.lastAvail % q.num
	entry, ok := d.guestReadable(q.avail+4+uint64(slot)*2, 2)
	if !ok {
		return 0, false, errors.New("avail ring entry outside guest RAM")
	}
	head := binary.LittleEndian.Uint16(entry)
	q.lastAvail++
	return head, true, nil
}

func (d *vsockDevice) addUsedLocked(qi int, head uint16, written uint32) {
	q := &d.queues[qi]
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
	idxRaw, ok := d.guestReadable(q.used+2, 2)
	if ok {
		binary.LittleEndian.PutUint16(idxRaw, q.usedIdx)
	}
	d.interruptStatus |= 1
	d.setIRQLocked(true)
}

type vsockPacket struct {
	hdr     vsockHeader
	payload []byte
}

func (d *vsockDevice) processNotifyLocked(qi uint32) []vsockPacket {
	if qi >= virtioNumQueues {
		return nil
	}
	switch qi {
	case virtioQueueTx:
		var packets []vsockPacket
		for {
			head, ok, err := d.popAvailLocked(int(qi))
			if err != nil || !ok {
				break
			}
			descs, _, err := d.chainLocked(int(qi), head)
			if err != nil {
				d.addUsedLocked(int(qi), head, 0)
				continue
			}
			var data []byte
			for _, desc := range descs {
				raw, ok := d.guestReadable(desc.addr, desc.len)
				if !ok {
					data = nil
					break
				}
				data = append(data, raw...)
			}
			if len(data) < vsockHeaderSz {
				d.addUsedLocked(int(qi), head, 0)
				continue
			}
			hdr, err := decodeVsockHeader(data)
			if err != nil {
				d.addUsedLocked(int(qi), head, 0)
				continue
			}
			payloadLen := int(hdr.Len)
			if payloadLen < 0 || vsockHeaderSz+payloadLen > len(data) {
				d.addUsedLocked(int(qi), head, 0)
				continue
			}
			payload := append([]byte(nil), data[vsockHeaderSz:vsockHeaderSz+payloadLen]...)
			packets = append(packets, vsockPacket{hdr: hdr, payload: payload})
			d.addUsedLocked(int(qi), head, 0)
		}
		return packets
	case virtioQueueRx:
		// The guest has added RX buffers; wake host senders.
		d.signalRxLocked()
	case virtioQueueEvent:
		// Event buffers are not needed by this minimal host.
	}
	return nil
}

func (d *vsockDevice) signalRxLocked() {
	if d.rxWait != nil {
		close(d.rxWait)
		d.rxWait = nil
	}
}

func (d *vsockDevice) popRxLocked() (*rxSlot, bool, error) {
	head, ok, err := d.popAvailLocked(virtioQueueRx)
	if err != nil || !ok {
		return nil, ok, err
	}
	descs, _, err := d.chainLocked(virtioQueueRx, head)
	if err != nil {
		d.addUsedLocked(virtioQueueRx, head, 0)
		return nil, false, err
	}
	var slot rxSlot
	slot.head = head
	var capacity uint64
	for _, desc := range descs {
		if desc.flags&virtioDescWrite == 0 || desc.len == 0 {
			continue
		}
		slot.descs = append(slot.descs, desc)
		capacity += uint64(desc.len)
	}
	if capacity > uint64(^uint32(0)) {
		capacity = uint64(^uint32(0))
	}
	slot.capacity = uint32(capacity)
	return &slot, true, nil
}

func (d *vsockDevice) writeSlotLocked(slot *rxSlot, packet []byte) bool {
	remaining := packet
	for _, desc := range slot.descs {
		if len(remaining) == 0 {
			break
		}
		n := len(remaining)
		if uint64(n) > uint64(desc.len) {
			n = int(desc.len)
		}
		raw, ok := d.guestReadable(desc.addr, uint32(n))
		if !ok {
			return false
		}
		copy(raw, remaining[:n])
		remaining = remaining[n:]
	}
	return len(remaining) == 0
}

func (d *vsockDevice) waitRxSlot(ctx context.Context, done <-chan struct{}) (*rxSlot, error) {
	for {
		d.mu.Lock()
		if d.closed {
			d.mu.Unlock()
			return nil, net.ErrClosed
		}
		slot, ok, err := d.popRxLocked()
		if err != nil {
			d.mu.Unlock()
			return nil, err
		}
		if ok {
			d.mu.Unlock()
			if slot.capacity < vsockHeaderSz {
				d.mu.Lock()
				d.addUsedLocked(virtioQueueRx, slot.head, 0)
				d.mu.Unlock()
				continue
			}
			return slot, nil
		}
		if d.rxWait == nil {
			d.rxWait = make(chan struct{})
		}
		wait := d.rxWait
		d.mu.Unlock()
		select {
		case <-wait:
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-d.closeCh:
			return nil, net.ErrClosed
		case <-done:
			return nil, net.ErrClosed
		}
	}
}

func (d *vsockDevice) completeRx(slot *rxSlot, hdr vsockHeader, payload []byte) error {
	packet := make([]byte, 0, vsockHeaderSz+len(payload))
	packet = hdr.append(packet)
	packet = append(packet, payload...)
	if len(packet) > int(slot.capacity) {
		return fmt.Errorf("virtio-vsock packet %d exceeds RX buffer %d", len(packet), slot.capacity)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return net.ErrClosed
	}
	if !d.writeSlotLocked(slot, packet) {
		d.addUsedLocked(virtioQueueRx, slot.head, 0)
		return errors.New("RX descriptor outside guest RAM")
	}
	d.addUsedLocked(virtioQueueRx, slot.head, uint32(len(packet)))
	return nil
}

func (d *vsockDevice) discardRxSlot(slot *rxSlot) {
	d.mu.Lock()
	d.addUsedLocked(virtioQueueRx, slot.head, 0)
	d.mu.Unlock()
}

func (d *vsockDevice) sendControl(ctx context.Context, hdr vsockHeader, payload []byte) error {
	want := int(hdr.Len) + vsockHeaderSz
	for {
		slot, err := d.waitRxSlot(ctx, nil)
		if err != nil {
			return err
		}
		if int(slot.capacity) < want {
			d.discardRxSlot(slot)
			// Wait for another buffer; controls are small and normally fit.
			continue
		}
		return d.completeRx(slot, hdr, payload)
	}
}

type vsockKey struct {
	localPort  uint32
	remotePort uint32
}

type vsockAddr struct {
	cid  uint64
	port uint32
}

func (a vsockAddr) Network() string { return "vsock" }
func (a vsockAddr) String() string {
	return fmt.Sprintf("vsock://%d:%d", a.cid, a.port)
}

type vsockConn struct {
	dev           *vsockDevice
	key           vsockKey
	localPort     uint32
	remotePort    uint32
	guestCID      uint64
	localBufAlloc uint32

	writeMu sync.Mutex

	mu              sync.Mutex
	recvBuf         bytes.Buffer
	recvWait        chan struct{}
	writeWait       chan struct{}
	closeCh         chan struct{}
	closed          bool
	remoteClosed    bool
	localSendClosed bool

	connected   bool
	connectCh   chan struct{}
	connectOnce sync.Once
	connectErr  error

	peerBufAlloc uint32
	peerFwdCnt   uint32
	txCnt        uint32
	fwdCnt       uint32

	readDeadline  time.Time
	writeDeadline time.Time
}

func newVsockConn(d *vsockDevice, localPort, remotePort uint32) *vsockConn {
	return &vsockConn{
		dev:           d,
		key:           vsockKey{localPort: localPort, remotePort: remotePort},
		localPort:     localPort,
		remotePort:    remotePort,
		guestCID:      d.cid,
		localBufAlloc: 256 * 1024,
		connectCh:     make(chan struct{}),
		closeCh:       make(chan struct{}),
	}
}

func (c *vsockConn) markClosedLocked() {
	if c.closed {
		return
	}
	c.closed = true
	if c.closeCh != nil {
		close(c.closeCh)
	}
}

func (c *vsockConn) closeConnectLocked(err error) {
	c.connectErr = err
	c.connectOnce.Do(func() { close(c.connectCh) })
}

func (c *vsockConn) waitChLocked(which *chan struct{}) chan struct{} {
	if *which == nil {
		*which = make(chan struct{})
	}
	return *which
}

func (c *vsockConn) signalRecvLocked() {
	if c.recvWait != nil {
		close(c.recvWait)
		c.recvWait = nil
	}
}

func (c *vsockConn) signalWriteLocked() {
	if c.writeWait != nil {
		close(c.writeWait)
		c.writeWait = nil
	}
}

func (d *vsockDevice) DialGuest(ctx context.Context, guestPort uint32) (net.Conn, error) {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return nil, net.ErrClosed
	}
	var hostPort uint32
	for {
		d.nextHostPort++
		if d.nextHostPort < 0x40000000 {
			d.nextHostPort = 0x40000000
		}
		hostPort = d.nextHostPort
		if _, exists := d.conns[vsockKey{localPort: hostPort, remotePort: guestPort}]; !exists {
			break
		}
	}
	c := newVsockConn(d, hostPort, guestPort)
	d.conns[c.key] = c
	d.mu.Unlock()

	err := d.sendControl(ctx, vsockHeader{
		SrcCID:   vsockHostCID,
		DstCID:   d.cid,
		SrcPort:  hostPort,
		DstPort:  guestPort,
		Type:     vsockTypeStream,
		Op:       vsockOpRequest,
		BufAlloc: c.localBufAlloc,
	}, nil)
	if err != nil {
		d.removeConn(c)
		return nil, fmt.Errorf("send vsock request: %w", err)
	}

	select {
	case <-c.connectCh:
	case <-ctx.Done():
		d.removeConn(c)
		return nil, ctx.Err()
	case <-d.closeCh:
		d.removeConn(c)
		return nil, net.ErrClosed
	}
	c.mu.Lock()
	connectErr := c.connectErr
	connected := c.connected
	closed := c.closed
	c.mu.Unlock()
	if connectErr != nil {
		d.removeConn(c)
		return nil, connectErr
	}
	if closed {
		d.removeConn(c)
		return nil, net.ErrClosed
	}
	if !connected {
		d.removeConn(c)
		return nil, errors.New("vsock connection not established")
	}
	return c, nil
}

func (d *vsockDevice) removeConn(c *vsockConn) {
	d.mu.Lock()
	if d.conns[c.key] == c {
		delete(d.conns, c.key)
	}
	d.mu.Unlock()
	c.mu.Lock()
	alreadyClosed := c.closed
	remoteClosed := c.remoteClosed
	c.markClosedLocked()
	c.signalRecvLocked()
	c.signalWriteLocked()
	c.closeConnectLocked(net.ErrClosed)
	c.mu.Unlock()
	if !alreadyClosed && !remoteClosed && !d.isClosed() {
		go d.sendConnReset(c.localPort, c.remotePort, c.guestCID)
	}
}

func (d *vsockDevice) isClosed() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.closed
}

func (d *vsockDevice) sendConnReset(localPort, remotePort uint32, guestCID uint64) {
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	_ = d.sendControl(ctx, vsockHeader{
		SrcCID:  vsockHostCID,
		DstCID:  guestCID,
		SrcPort: localPort,
		DstPort: remotePort,
		Type:    vsockTypeStream,
		Op:      vsockOpRst,
	}, nil)
}

func (d *vsockDevice) dispatchPacket(pkt vsockPacket) {
	hdr := pkt.hdr
	if hdr.DstCID != vsockHostCID && hdr.DstCID != 0xffffffff && hdr.DstCID != 0xffffffffffffffff {
		return
	}
	key := vsockKey{localPort: hdr.DstPort, remotePort: hdr.SrcPort}
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return
	}
	c := d.conns[key]
	if c == nil {
		if hdr.Op != vsockOpRequest {
			d.mu.Unlock()
			return
		}
		listener := d.listeners[hdr.DstPort]
		if listener == nil {
			d.mu.Unlock()
			go d.sendRst(hdr)
			return
		}
		conn := newVsockConn(d, hdr.DstPort, hdr.SrcPort)
		conn.mu.Lock()
		conn.connected = true
		conn.peerBufAlloc = hdr.BufAlloc
		conn.peerFwdCnt = hdr.FwdCnt
		conn.closeConnectLocked(nil)
		conn.mu.Unlock()
		d.conns[conn.key] = conn
		d.mu.Unlock()
		go d.acceptGuestRequest(listener, conn, hdr)
		return
	}
	d.mu.Unlock()
	c.handlePacket(pkt)
}

func (d *vsockDevice) acceptGuestRequest(l *guestListener, c *vsockConn, req vsockHeader) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := d.sendControl(ctx, vsockHeader{
		SrcCID:   vsockHostCID,
		DstCID:   req.SrcCID,
		SrcPort:  req.DstPort,
		DstPort:  req.SrcPort,
		Type:     req.Type,
		Op:       vsockOpResponse,
		BufAlloc: c.localBufAlloc,
		FwdCnt:   c.fwdCnt,
	}, nil)
	if err != nil {
		d.removeConn(c)
		return
	}
	select {
	case <-l.closed:
		d.removeConn(c)
		return
	default:
	}
	select {
	case l.ch <- c:
	case <-l.closed:
		d.removeConn(c)
	}
}

func (d *vsockDevice) sendRst(hdr vsockHeader) {
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_ = d.sendControl(ctx, vsockHeader{
		SrcCID:  vsockHostCID,
		DstCID:  hdr.SrcCID,
		SrcPort: hdr.DstPort,
		DstPort: hdr.SrcPort,
		Type:    hdr.Type,
		Op:      vsockOpRst,
	}, nil)
}

func (c *vsockConn) handlePacket(pkt vsockPacket) {
	hdr := pkt.hdr
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.peerBufAlloc = hdr.BufAlloc
	c.peerFwdCnt = hdr.FwdCnt
	c.signalWriteLocked()
	switch hdr.Op {
	case vsockOpResponse:
		if !c.connected {
			c.connected = true
			c.closeConnectLocked(nil)
		}
		c.signalRecvLocked()
	case vsockOpRst:
		c.remoteClosed = true
		c.localSendClosed = true
		if !c.connected {
			c.closeConnectLocked(errors.New("vsock connection reset by guest"))
		}
		c.signalRecvLocked()
		c.signalWriteLocked()
	case vsockOpShutdown:
		if hdr.Flags&vsockShutdownSend != 0 {
			c.remoteClosed = true
			c.signalRecvLocked()
		}
		if hdr.Flags&vsockShutdownRcv != 0 {
			c.localSendClosed = true
			c.signalWriteLocked()
		}
	case vsockOpRW:
		if len(pkt.payload) > 0 {
			_, _ = c.recvBuf.Write(pkt.payload)
			c.signalRecvLocked()
		}
	case vsockOpCreditUpdate:
		// Credits were already updated above.
	case vsockOpCreditRequest:
		go c.sendCreditUpdate()
	}
	c.mu.Unlock()
}

func (c *vsockConn) headerLocked(op uint16, flags uint32, length uint32) vsockHeader {
	return vsockHeader{
		SrcCID:   vsockHostCID,
		DstCID:   c.guestCID,
		SrcPort:  c.localPort,
		DstPort:  c.remotePort,
		Len:      length,
		Type:     vsockTypeStream,
		Op:       op,
		Flags:    flags,
		BufAlloc: c.localBufAlloc,
		FwdCnt:   c.fwdCnt,
	}
}

func (c *vsockConn) sendCreditUpdate() {
	c.mu.Lock()
	if c.closed || !c.connected {
		c.mu.Unlock()
		return
	}
	hdr := c.headerLocked(vsockOpCreditUpdate, 0, 0)
	c.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	_ = c.dev.sendControl(ctx, hdr, nil)
}

func (c *vsockConn) Read(p []byte) (int, error) {
	for {
		c.mu.Lock()
		if len(p) == 0 {
			c.mu.Unlock()
			return 0, nil
		}
		if c.recvBuf.Len() > 0 {
			n, _ := c.recvBuf.Read(p)
			c.fwdCnt += uint32(n)
			c.mu.Unlock()
			if n > 0 {
				go c.sendCreditUpdate()
			}
			return n, nil
		}
		if c.closed {
			c.mu.Unlock()
			return 0, net.ErrClosed
		}
		if c.remoteClosed {
			c.mu.Unlock()
			return 0, io.EOF
		}
		wait := c.waitChLocked(&c.recvWait)
		deadline := c.readDeadline
		c.mu.Unlock()
		if deadline.IsZero() {
			select {
			case <-wait:
			case <-c.dev.closeCh:
				return 0, net.ErrClosed
			case <-c.closeCh:
				return 0, net.ErrClosed
			}
		} else {
			remaining := time.Until(deadline)
			if remaining <= 0 {
				return 0, timeoutError{}
			}
			timer := time.NewTimer(remaining)
			select {
			case <-wait:
				timer.Stop()
			case <-timer.C:
				return 0, timeoutError{}
			case <-c.dev.closeCh:
				timer.Stop()
				return 0, net.ErrClosed
			case <-c.closeCh:
				timer.Stop()
				return 0, net.ErrClosed
			}
		}
	}
}

func (c *vsockConn) Write(p []byte) (int, error) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	total := 0
	for len(p) > 0 {
		chunk, err := c.writeChunk(p)
		if err != nil {
			return total, err
		}
		total += chunk
		p = p[chunk:]
	}
	return total, nil
}

func (c *vsockConn) writeChunk(p []byte) (int, error) {
	for {
		c.mu.Lock()
		if c.closed || c.localSendClosed {
			c.mu.Unlock()
			return 0, net.ErrClosed
		}
		if !c.connected {
			c.mu.Unlock()
			return 0, errors.New("vsock connection not established")
		}
		allowed := int64(c.peerBufAlloc) - (int64(c.txCnt) - int64(c.peerFwdCnt))
		if allowed > 0 {
			writeDeadline := c.writeDeadline
			c.mu.Unlock()
			ctx := context.Background()
			var cancel context.CancelFunc
			if !writeDeadline.IsZero() {
				ctx, cancel = context.WithDeadline(ctx, writeDeadline)
			} else {
				ctx, cancel = context.WithTimeout(ctx, 30*time.Second)
			}
			slot, err := c.dev.waitRxSlot(ctx, c.closeCh)
			cancel()
			if err != nil {
				return 0, err
			}
			c.mu.Lock()
			if c.closed || c.localSendClosed {
				c.mu.Unlock()
				c.dev.discardRxSlot(slot)
				return 0, net.ErrClosed
			}
			if !c.connected {
				c.mu.Unlock()
				c.dev.discardRxSlot(slot)
				return 0, errors.New("vsock connection not established")
			}
			// Recheck peer credit after waiting for an RX buffer; a guest
			// shutdown or credit update may have arrived in the meantime.
			allowed = int64(c.peerBufAlloc) - (int64(c.txCnt) - int64(c.peerFwdCnt))
			if allowed <= 0 {
				c.mu.Unlock()
				c.dev.discardRxSlot(slot)
				continue
			}
			limit := int(slot.capacity) - vsockHeaderSz
			if limit > vsockMaxPacket-vsockHeaderSz {
				limit = vsockMaxPacket - vsockHeaderSz
			}
			if limit > len(p) {
				limit = len(p)
			}
			if int64(limit) > allowed {
				limit = int(allowed)
			}
			if limit <= 0 {
				c.mu.Unlock()
				c.dev.discardRxSlot(slot)
				continue
			}
			hdr := c.headerLocked(vsockOpRW, 0, uint32(limit))
			c.txCnt += uint32(limit)
			c.mu.Unlock()
			if err := c.dev.completeRx(slot, hdr, p[:limit]); err != nil {
				c.mu.Lock()
				c.txCnt -= uint32(limit)
				c.mu.Unlock()
				return 0, err
			}
			return limit, nil
		}
		wait := c.waitChLocked(&c.writeWait)
		deadline := c.writeDeadline
		c.mu.Unlock()
		if deadline.IsZero() {
			select {
			case <-wait:
			case <-c.dev.closeCh:
				return 0, net.ErrClosed
			case <-c.closeCh:
				return 0, net.ErrClosed
			}
		} else {
			remaining := time.Until(deadline)
			if remaining <= 0 {
				return 0, timeoutError{}
			}
			timer := time.NewTimer(remaining)
			select {
			case <-wait:
				timer.Stop()
			case <-timer.C:
				return 0, timeoutError{}
			case <-c.dev.closeCh:
				timer.Stop()
				return 0, net.ErrClosed
			case <-c.closeCh:
				timer.Stop()
				return 0, net.ErrClosed
			}
		}
	}
}

func (c *vsockConn) Close() error {
	c.dev.removeConn(c)
	return nil
}

func (c *vsockConn) LocalAddr() net.Addr {
	return vsockAddr{cid: vsockHostCID, port: c.localPort}
}

func (c *vsockConn) RemoteAddr() net.Addr {
	return vsockAddr{cid: c.guestCID, port: c.remotePort}
}

func (c *vsockConn) SetDeadline(t time.Time) error {
	c.mu.Lock()
	c.readDeadline = t
	c.writeDeadline = t
	c.signalRecvLocked()
	c.signalWriteLocked()
	c.mu.Unlock()
	return nil
}

func (c *vsockConn) SetReadDeadline(t time.Time) error {
	c.mu.Lock()
	c.readDeadline = t
	c.signalRecvLocked()
	c.mu.Unlock()
	return nil
}

func (c *vsockConn) SetWriteDeadline(t time.Time) error {
	c.mu.Lock()
	c.writeDeadline = t
	c.signalWriteLocked()
	c.mu.Unlock()
	return nil
}

type timeoutError struct{}

func (timeoutError) Error() string   { return "i/o timeout" }
func (timeoutError) Timeout() bool   { return true }
func (timeoutError) Temporary() bool { return true }

type guestListener struct {
	dev       *vsockDevice
	port      uint32
	ch        chan net.Conn
	closed    chan struct{}
	closeOnce sync.Once
}

func (d *vsockDevice) ListenGuest(ctx context.Context, port uint32) (net.Listener, error) {
	if port == 0 {
		return nil, errors.New("vsock listener port must be non-zero")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return nil, net.ErrClosed
	}
	if _, exists := d.listeners[port]; exists {
		return nil, fmt.Errorf("vsock listener port %d already in use", port)
	}
	l := &guestListener{
		dev:    d,
		port:   port,
		ch:     make(chan net.Conn, 16),
		closed: make(chan struct{}),
	}
	d.listeners[port] = l
	if ctx != nil {
		go func() {
			select {
			case <-ctx.Done():
				_ = l.Close()
			case <-l.closed:
			}
		}()
	}
	return l, nil
}

func (l *guestListener) Accept() (net.Conn, error) {
	select {
	case <-l.closed:
		return nil, net.ErrClosed
	default:
	}
	select {
	case c := <-l.ch:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *guestListener) Close() error {
	l.closeOnce.Do(func() {
		close(l.closed)
		l.dev.mu.Lock()
		if l.dev.listeners[l.port] == l {
			delete(l.dev.listeners, l.port)
		}
		l.dev.mu.Unlock()
	})
	return nil
}

func (l *guestListener) Addr() net.Addr {
	return vsockAddr{cid: vsockHostCID, port: l.port}
}

func (d *vsockDevice) Close() error {
	d.closeOnce.Do(func() {
		d.mu.Lock()
		d.closed = true
		d.signalRxLocked()
		conns := make([]*vsockConn, 0, len(d.conns))
		for _, c := range d.conns {
			conns = append(conns, c)
		}
		d.conns = make(map[vsockKey]*vsockConn)
		listeners := make([]*guestListener, 0, len(d.listeners))
		for _, l := range d.listeners {
			listeners = append(listeners, l)
		}
		d.listeners = make(map[uint32]*guestListener)
		d.mu.Unlock()
		close(d.closeCh)
		for _, l := range listeners {
			l.closeOnce.Do(func() { close(l.closed) })
		}
		for _, c := range conns {
			c.mu.Lock()
			c.markClosedLocked()
			c.signalRecvLocked()
			c.signalWriteLocked()
			c.closeConnectLocked(net.ErrClosed)
			c.mu.Unlock()
		}
	})
	return nil
}
