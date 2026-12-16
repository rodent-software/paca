//go:build linux && amd64

package main

import (
	"encoding/binary"
	"testing"
)

func vsockLE16(v uint16) []byte {
	b := make([]byte, 2)
	binary.LittleEndian.PutUint16(b, v)
	return b
}

func setupVsockQueue(t *testing.T, d *virtioVsockPCIDevice, qi uint16, size uint16, desc, avail, used uint64) {
	t.Helper()
	d.commonWrite(22, vsockLE16(qi))
	d.commonWrite(24, vsockLE16(size))
	d.commonWrite(32, le64Bytes(desc))
	d.commonWrite(40, le64Bytes(avail))
	d.commonWrite(48, le64Bytes(used))
	d.commonWrite(28, vsockLE16(1))
	if !d.queues[qi].ready {
		t.Fatalf("queue %d not ready after enable", qi)
	}
}

func vsockWriteDesc(t *testing.T, mem []byte, table uint64, idx uint16, addr uint64, length uint32, flags, next uint16) {
	t.Helper()
	writeDesc(mem, table, idx, addr, length, flags, next)
}

func TestVirtioVsockPCIConfig(t *testing.T) {
	pci := newPCIConfig()
	d, err := newVirtioVsockPCIDevice(pci, make([]byte, 0x200000), 0, 3, 1024)
	if err != nil {
		t.Fatal(err)
	}
	dev := pci.device(0, 5, 0)
	if dev == nil {
		t.Fatal("vsock device not attached")
	}
	if got := binary.LittleEndian.Uint16(dev.cfg[0x00:]); got != 0x1af4 {
		t.Fatalf("vendor = %#x", got)
	}
	if got := binary.LittleEndian.Uint16(dev.cfg[0x02:]); got != 0x1053 {
		t.Fatalf("device = %#x", got)
	}
	// Device config exposes guest_cid little-endian and ignores writes.
	var cfg [8]byte
	d.handleMMIO(virtioDeviceOffset, cfg[:], false)
	if got := binary.LittleEndian.Uint64(cfg[:]); got != 3 {
		t.Fatalf("guest_cid = %d, want 3", got)
	}
	d.handleMMIO(virtioDeviceOffset, []byte{9}, true)
	d.handleMMIO(virtioDeviceOffset, cfg[:], false)
	if got := binary.LittleEndian.Uint64(cfg[:]); got != 3 {
		t.Fatalf("guest_cid after write = %d, want 3", got)
	}
	// Features: version 1 in word 1; no optional ring features.
	d.commonWrite(0, []byte{0, 0, 0, 0})
	var feat [4]byte
	d.handleMMIO(4, feat[:], false)
	if binary.LittleEndian.Uint32(feat[:]) != 0 {
		t.Fatalf("word 0 features = %#x", feat)
	}
	d.commonWrite(0, []byte{1, 0, 0, 0})
	d.handleMMIO(4, feat[:], false)
	if binary.LittleEndian.Uint32(feat[:]) != 1 {
		t.Fatalf("word 1 features = %#x, want VERSION_1", feat)
	}
	// num_queues is 3 and queue 0 defaults to 256 entries.
	var common [64]byte
	d.handleMMIO(0, common[:], false)
	if got := binary.LittleEndian.Uint16(common[18:20]); got != 3 {
		t.Fatalf("num_queues = %d, want 3", got)
	}
	if got := binary.LittleEndian.Uint16(common[24:26]); got != 256 {
		t.Fatalf("queue 0 size = %d, want 256", got)
	}
	if got := binary.LittleEndian.Uint16(common[26:28]); got != 0xffff {
		t.Fatalf("queue 0 msix vector = %#x, want NO_VECTOR", got)
	}
	if d.port != 1024 {
		t.Fatalf("port = %d", d.port)
	}
}

func TestVirtioVsockPingPongQueue(t *testing.T) {
	const memSize = 0x200000
	mem := make([]byte, memSize)
	d, err := newVirtioVsockPCIDevice(newPCIConfig(), mem, 0, 3, 1024)
	if err != nil {
		t.Fatal(err)
	}
	// Negotiate VERSION_1 and bring the device to DRIVER_OK.
	d.commonWrite(8, []byte{0, 0, 0, 0})
	d.commonWrite(12, []byte{0, 0, 0, 0})
	d.commonWrite(8, []byte{1, 0, 0, 0})
	d.commonWrite(12, []byte{1, 0, 0, 0}) // VIRTIO_F_VERSION_1
	d.commonWrite(20, []byte{0x0f})       // ACK|DRIVER|FEATURES_OK|DRIVER_OK

	const (
		rxDesc   = 0x10000
		rxAvail  = 0x12000
		rxUsed   = 0x13000
		txDesc   = 0x20000
		txAvail  = 0x22000
		txUsed   = 0x23000
		evDesc   = 0x30000
		evAvail  = 0x32000
		evUsed   = 0x33000
		rxBuf0   = 0x40000
		rxBuf1   = 0x50000
		txHdr0   = 0x60000
		txData0  = 0x61000
		txHdr1   = 0x62000
		txData1  = 0x63000
		rxBufCap = 4096
	)
	for qi, regs := range [][3]uint64{
		{rxDesc, rxAvail, rxUsed},
		{txDesc, txAvail, txUsed},
		{evDesc, evAvail, evUsed},
	} {
		setupVsockQueue(t, d, uint16(qi), 8, regs[0], regs[1], regs[2])
	}

	// Guest advertises two RX buffers before any TX traffic.
	vsockWriteDesc(t, mem, rxDesc, 0, rxBuf0, rxBufCap, virtioDescWrite, 0)
	vsockWriteDesc(t, mem, rxDesc, 1, rxBuf1, rxBufCap, virtioDescWrite, 0)
	binary.LittleEndian.PutUint16(mem[rxAvail+2:], 2)
	binary.LittleEndian.PutUint16(mem[rxAvail+4:], 0)
	binary.LittleEndian.PutUint16(mem[rxAvail+6:], 1)
	d.handleMMIO(virtioNotifyOffset+0, []byte{0, 0}, true)
	if len(d.rxSlots) != 2 {
		t.Fatalf("rx slots = %d, want 2", len(d.rxSlots))
	}

	sendTx := func(availIdx uint16, head uint16, headerAddr, dataAddr uint64, hdr vsockHeader, payload []byte) {
		t.Helper()
		raw := encodeVsockPacket(hdr, payload)
		copy(mem[headerAddr:], raw[:virtioVsockHeader])
		copy(mem[dataAddr:], raw[virtioVsockHeader:])
		next := head + 1
		vsockWriteDesc(t, mem, txDesc, head, headerAddr, virtioVsockHeader, virtioDescNext, next)
		vsockWriteDesc(t, mem, txDesc, next, dataAddr, uint32(len(payload)), 0, 0)
		ringSlot := (availIdx - 1) % 8
		binary.LittleEndian.PutUint16(mem[txAvail+4+uint64(ringSlot)*2:], head)
		binary.LittleEndian.PutUint16(mem[txAvail+2:], availIdx)
		d.handleMMIO(virtioNotifyOffset+4, []byte{0, 0}, true)
	}

	guestPort := uint32(0x40000001)
	payload := []byte("PACA-VSOCK-PING\n")
	request := vsockHeader{
		SrcCID: 3, DstCID: 2, SrcPort: guestPort, DstPort: 1024,
		Type: vsockOpRequest, Op: vsockOpRequest, BufAlloc: 256 * 1024,
	}
	sendTx(1, 0, txHdr0, txData0, request, nil)

	if d.accepted != 1 {
		t.Fatalf("accepted = %d, want 1", d.accepted)
	}
	if got := binary.LittleEndian.Uint16(mem[txUsed+2:]); got != 1 {
		t.Fatalf("tx used idx = %d, want 1", got)
	}
	if got := binary.LittleEndian.Uint16(mem[rxUsed+2:]); got != 1 {
		t.Fatalf("rx used idx after response = %d, want 1", got)
	}
	if got := binary.LittleEndian.Uint32(mem[rxUsed+4:]); got != 0 {
		t.Fatalf("rx used id = %d, want 0", got)
	}
	replyLen := binary.LittleEndian.Uint32(mem[rxUsed+8:])
	reply, ok := decodeVsockHeader(mem[rxBuf0 : rxBuf0+replyLen])
	if !ok {
		t.Fatalf("short response packet (%d bytes)", replyLen)
	}
	if reply.Op != vsockOpResponse || reply.SrcCID != 2 || reply.DstCID != 3 ||
		reply.SrcPort != 1024 || reply.DstPort != guestPort || reply.Len != 0 {
		t.Fatalf("response header = %+v", reply)
	}

	// Stream payload on the established connection is echoed back into the
	// second RX buffer.
	rw := vsockHeader{
		SrcCID: 3, DstCID: 2, SrcPort: guestPort, DstPort: 1024,
		Len: uint32(len(payload)), Type: vsockOpRequest, Op: vsockOpRW, BufAlloc: 256 * 1024,
	}
	sendTx(2, 2, txHdr1, txData1, rw, payload)
	if d.echoes != 1 {
		t.Fatalf("echoes = %d, want 1", d.echoes)
	}
	if got := binary.LittleEndian.Uint16(mem[rxUsed+2:]); got != 2 {
		t.Fatalf("rx used idx after echo = %d, want 2", got)
	}
	if got := binary.LittleEndian.Uint32(mem[rxUsed+12:]); got != 1 {
		t.Fatalf("second rx used id = %d, want 1", got)
	}
	echoLen := binary.LittleEndian.Uint32(mem[rxUsed+16:])
	if echoLen != uint32(virtioVsockHeader+len(payload)) {
		t.Fatalf("echo length = %d, want %d", echoLen, virtioVsockHeader+len(payload))
	}
	echoHdr, ok := decodeVsockHeader(mem[rxBuf1 : rxBuf1+echoLen])
	if !ok || echoHdr.Op != vsockOpRW || echoHdr.SrcCID != 2 || echoHdr.DstCID != 3 ||
		echoHdr.SrcPort != 1024 || echoHdr.DstPort != guestPort || echoHdr.Len != uint32(len(payload)) {
		t.Fatalf("echo header = %+v ok=%v", echoHdr, ok)
	}
	if got := string(mem[rxBuf1+virtioVsockHeader : rxBuf1+echoLen]); got != string(payload) {
		t.Fatalf("echo payload = %q, want %q", got, payload)
	}
	if d.packetsRx != 2 || d.packetsTx != 2 {
		t.Fatalf("packets tx/rx = %d/%d", d.packetsTx, d.packetsRx)
	}
	// Queue interrupts set the ISR bit once and clear it on read.
	var isr [1]byte
	d.handleMMIO(virtioISROffset, isr[:], false)
	if isr[0]&1 == 0 {
		t.Fatalf("ISR = %#x, want queue interrupt", isr[0])
	}
	if d.interruptStatus != 0 {
		t.Fatalf("interrupt status not cleared: %#x", d.interruptStatus)
	}
}

func TestVirtioVsockPendingWithoutRX(t *testing.T) {
	mem := make([]byte, 0x200000)
	d, err := newVirtioVsockPCIDevice(newPCIConfig(), mem, 0, 3, 1024)
	if err != nil {
		t.Fatal(err)
	}
	d.commonWrite(20, []byte{0x0f})
	const txDesc, txAvail, txUsed = 0x20000, 0x22000, 0x23000
	setupVsockQueue(t, d, 1, 8, txDesc, txAvail, txUsed)
	header := vsockHeader{SrcCID: 3, DstCID: 2, SrcPort: 0x40000001, DstPort: 1024, Type: vsockOpRequest, Op: vsockOpRequest, BufAlloc: 256 * 1024}
	raw := encodeVsockPacket(header, nil)
	copy(mem[0x60000:], raw)
	vsockWriteDesc(t, mem, txDesc, 0, 0x60000, uint32(len(raw)), 0, 0)
	binary.LittleEndian.PutUint16(mem[txAvail+2:], 1)
	binary.LittleEndian.PutUint16(mem[txAvail+4:], 0)
	d.handleMMIO(virtioNotifyOffset+4, []byte{0, 0}, true)
	if d.accepted != 1 || len(d.pending) != 1 || len(d.rxSlots) != 0 {
		t.Fatalf("after request: accepted=%d pending=%d rxSlots=%d", d.accepted, len(d.pending), len(d.rxSlots))
	}
	// Adding an RX buffer flushes the pending response.
	const rxDesc, rxAvail, rxUsed = 0x10000, 0x12000, 0x13000
	setupVsockQueue(t, d, 0, 8, rxDesc, rxAvail, rxUsed)
	vsockWriteDesc(t, mem, rxDesc, 0, 0x40000, 4096, virtioDescWrite, 0)
	binary.LittleEndian.PutUint16(mem[rxAvail+2:], 1)
	binary.LittleEndian.PutUint16(mem[rxAvail+4:], 0)
	d.handleMMIO(virtioNotifyOffset+0, []byte{0, 0}, true)
	if len(d.pending) != 0 || d.packetsRx != 1 {
		t.Fatalf("after RX notify: pending=%d packetsRx=%d", len(d.pending), d.packetsRx)
	}
	if got := binary.LittleEndian.Uint16(mem[rxUsed+2:]); got != 1 {
		t.Fatalf("rx used idx = %d, want 1", got)
	}
}

func TestVirtioVsockResetPreservesCID(t *testing.T) {
	mem := make([]byte, 0x200000)
	d, err := newVirtioVsockPCIDevice(newPCIConfig(), mem, 0, 7, 1024)
	if err != nil {
		t.Fatal(err)
	}
	d.commonWrite(20, []byte{0x0f})
	setupVsockQueue(t, d, 0, 8, 0x10000, 0x12000, 0x13000)
	d.commonWrite(20, []byte{0})
	if d.deviceStatus != 0 || len(d.queues) != 3 {
		t.Fatalf("status=%#x queues=%d", d.deviceStatus, len(d.queues))
	}
	for i, q := range d.queues {
		if q.ready || q.num != virtioVsockQueueMax {
			t.Fatalf("queue %d after reset = %+v", i, q)
		}
	}
	var cfg [8]byte
	d.handleMMIO(virtioDeviceOffset, cfg[:], false)
	if got := binary.LittleEndian.Uint64(cfg[:]); got != 7 {
		t.Fatalf("guest_cid after reset = %d, want 7", got)
	}
}

func TestVirtioVsockLegacyIntxAssertClear(t *testing.T) {
	mem := make([]byte, 0x200000)
	d, err := newVirtioVsockPCIDevice(newPCIConfig(), mem, 0, 3, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if d.legacyIRQ != 17 {
		t.Fatalf("legacy IRQ = %d, want 17", d.legacyIRQ)
	}
	d.dev.configWrite(0x42, []byte{0, 0}) // disable MSI-X
	d.signalQueue(1)
	if !d.legacyAsserted || d.legacySignals != 1 {
		t.Fatalf("legacy IRQ not asserted: asserted=%v signals=%d", d.legacyAsserted, d.legacySignals)
	}
	var isr [4]byte
	d.handleMMIO(virtioISROffset, isr[:], false)
	if d.legacyAsserted {
		t.Fatal("ISR read did not clear legacy IRQ")
	}
}
