//go:build linux && amd64

package main

import (
	"encoding/binary"
	"testing"
)

func setupNetQueue(t *testing.T, d *virtioNetPCIDevice, qi uint16, size uint16, desc, avail, used uint64) {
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

func TestVirtioNetPCIConfig(t *testing.T) {
	pci := newPCIConfig()
	d, err := newVirtioNetPCIDevice(pci, make([]byte, 0x200000), 0)
	if err != nil {
		t.Fatal(err)
	}
	dev := pci.device(0, 6, 0)
	if dev == nil {
		t.Fatal("net device not attached")
	}
	if got := binary.LittleEndian.Uint16(dev.cfg[0x00:]); got != 0x1af4 {
		t.Fatalf("vendor = %#x", got)
	}
	if got := binary.LittleEndian.Uint16(dev.cfg[0x02:]); got != 0x1041 {
		t.Fatalf("device = %#x", got)
	}
	if dev.cfg[0x0b] != 0x02 {
		t.Fatalf("class = %#x", dev.cfg[0x0b])
	}
	var cfg [16]byte
	d.handleMMIO(virtioDeviceOffset, cfg[:], false)
	if string(cfg[0:6]) != string(virtioNetGuestMAC[:]) {
		t.Fatalf("MAC = %x, want %x", cfg[0:6], virtioNetGuestMAC)
	}
	if got := binary.LittleEndian.Uint16(cfg[6:8]); got != 1 {
		t.Fatalf("status = %#x, want link up", got)
	}
	if got := binary.LittleEndian.Uint16(cfg[10:12]); got != 1500 {
		t.Fatalf("mtu = %d", got)
	}
	d.commonWrite(0, []byte{0, 0, 0, 0})
	var feat [4]byte
	d.handleMMIO(4, feat[:], false)
	want := uint32(1<<5 | 1<<15 | 1<<16 | 1<<17)
	if got := binary.LittleEndian.Uint32(feat[:]); got != want {
		t.Fatalf("word 0 features = %#x, want %#x", got, want)
	}
	d.commonWrite(0, []byte{1, 0, 0, 0})
	d.handleMMIO(4, feat[:], false)
	if got := binary.LittleEndian.Uint32(feat[:]); got != 1 {
		t.Fatalf("word 1 features = %#x, want VERSION_1", got)
	}
	var common [64]byte
	d.handleMMIO(0, common[:], false)
	if got := binary.LittleEndian.Uint16(common[18:20]); got != 3 {
		t.Fatalf("num_queues = %d, want 3", got)
	}
	if d.queues[0].num != virtioNetQueueMax {
		t.Fatalf("queue 0 size = %d", d.queues[0].num)
	}
}

func TestVirtioNetPingPongQueue(t *testing.T) {
	mem := make([]byte, 0x200000)
	d, err := newVirtioNetPCIDevice(newPCIConfig(), mem, 0)
	if err != nil {
		t.Fatal(err)
	}
	// Negotiate MAC|MRG_RXBUF|STATUS|CTRL_VQ and VERSION_1.
	d.commonWrite(8, []byte{0, 0, 0, 0})
	d.commonWrite(12, []byte{0x20, 0x80, 0x03, 0x00}) // bits 5,15,16,17
	d.commonWrite(8, []byte{1, 0, 0, 0})
	d.commonWrite(12, []byte{1, 0, 0, 0})
	d.commonWrite(20, []byte{0x0f})

	const (
		rxDesc  = 0x10000
		rxAvail = 0x12000
		rxUsed  = 0x13000
		txDesc  = 0x20000
		txAvail = 0x22000
		txUsed  = 0x23000
		ctDesc  = 0x30000
		ctAvail = 0x32000
		ctUsed  = 0x33000
		rxBuf   = 0x40000
		txBuf   = 0x50000
		ctHdr   = 0x60000
		ctAck   = 0x61000
	)
	for qi, regs := range [][3]uint64{
		{rxDesc, rxAvail, rxUsed},
		{txDesc, txAvail, txUsed},
		{ctDesc, ctAvail, ctUsed},
	} {
		setupNetQueue(t, d, uint16(qi), 8, regs[0], regs[1], regs[2])
	}
	// One 4 KiB RX buffer.
	writeDesc(mem, rxDesc, 0, rxBuf, 4096, virtioDescWrite, 0)
	binary.LittleEndian.PutUint16(mem[rxAvail+2:], 1)
	binary.LittleEndian.PutUint16(mem[rxAvail+4:], 0)
	d.handleMMIO(virtioNotifyOffset+0, []byte{0, 0}, true)
	if len(d.rxSlots) != 1 {
		t.Fatalf("rx slots = %d, want 1", len(d.rxSlots))
	}

	payload := "PACA-NET-PING\n"
	frame := make([]byte, 14+len(payload))
	copy(frame[0:6], virtioNetHostMAC[:])
	copy(frame[6:12], virtioNetGuestMAC[:])
	binary.BigEndian.PutUint16(frame[12:14], virtioNetEtherType)
	copy(frame[14:], payload)
	txPacket := make([]byte, virtioNetHeaderMrgRxBufLen+len(frame))
	copy(txPacket[virtioNetHeaderMrgRxBufLen:], frame)
	copy(mem[txBuf:], txPacket)
	writeDesc(mem, txDesc, 0, txBuf, uint32(len(txPacket)), 0, 0)
	binary.LittleEndian.PutUint16(mem[txAvail+2:], 1)
	binary.LittleEndian.PutUint16(mem[txAvail+4:], 0)
	d.handleMMIO(virtioNotifyOffset+4, []byte{0, 0}, true)

	if d.framesTx != 1 || d.framesRx != 1 {
		t.Fatalf("frames tx/rx = %d/%d, want 1/1", d.framesTx, d.framesRx)
	}
	if got := binary.LittleEndian.Uint16(mem[rxUsed+2:]); got != 1 {
		t.Fatalf("rx used idx = %d, want 1", got)
	}
	rxLen := binary.LittleEndian.Uint32(mem[rxUsed+8:])
	if rxLen != uint32(virtioNetHeaderMrgRxBufLen+len(frame)) {
		t.Fatalf("rx used len = %d, want %d", rxLen, virtioNetHeaderMrgRxBufLen+len(frame))
	}
	hdr := mem[rxBuf : rxBuf+virtioNetHeaderMrgRxBufLen]
	if hdr[0] != 0 || hdr[1] != 0 || binary.LittleEndian.Uint16(hdr[10:12]) != 1 {
		t.Fatalf("rx virtio_net_hdr = % x", hdr)
	}
	reply := mem[rxBuf+virtioNetHeaderMrgRxBufLen : rxBuf+rxLen]
	if string(reply[0:6]) != string(virtioNetGuestMAC[:]) {
		t.Fatalf("reply dst = %x", reply[0:6])
	}
	if string(reply[6:12]) != string(virtioNetHostMAC[:]) {
		t.Fatalf("reply src = %x", reply[6:12])
	}
	if got := binary.BigEndian.Uint16(reply[12:14]); got != virtioNetEtherType {
		t.Fatalf("reply ethertype = %#x", got)
	}
	if got := string(reply[14 : 14+len("PACA-NET-PONG\n")]); got != "PACA-NET-PONG\n" {
		t.Fatalf("reply payload = %q", got)
	}

	// Control queue acknowledges a command into the trailing writable byte.
	mem[ctHdr] = 0 // VIRTIO_NET_CTRL_RX
	mem[ctHdr+1] = 0
	mem[ctAck] = 0xff
	writeDesc(mem, ctDesc, 0, ctHdr, 2, virtioDescNext, 1)
	writeDesc(mem, ctDesc, 1, ctAck, 1, virtioDescWrite, 0)
	binary.LittleEndian.PutUint16(mem[ctAvail+2:], 1)
	binary.LittleEndian.PutUint16(mem[ctAvail+4:], 0)
	d.handleMMIO(virtioNotifyOffset+8, []byte{0, 0}, true)
	if d.ctrlCommands != 1 {
		t.Fatalf("ctrl commands = %d, want 1", d.ctrlCommands)
	}
	if mem[ctAck] != 0 {
		t.Fatalf("control ack = %d, want VIRTIO_NET_OK", mem[ctAck])
	}
	if got := binary.LittleEndian.Uint16(mem[ctUsed+2:]); got != 1 {
		t.Fatalf("ctrl used idx = %d, want 1", got)
	}
}

func TestVirtioNetPendingWithoutRX(t *testing.T) {
	mem := make([]byte, 0x200000)
	d, err := newVirtioNetPCIDevice(newPCIConfig(), mem, 0)
	if err != nil {
		t.Fatal(err)
	}
	d.driverFeatures[0] = 1<<virtioNetFeatureMrgRxBuf | 1<<virtioNetFeatureCtrlVq
	d.commonWrite(20, []byte{0x0f})
	const txDesc, txAvail, txUsed = 0x20000, 0x22000, 0x23000
	setupNetQueue(t, d, 1, 8, txDesc, txAvail, txUsed)
	frame := make([]byte, 14+len("PING"))
	copy(frame[0:6], virtioNetHostMAC[:])
	copy(frame[6:12], virtioNetGuestMAC[:])
	binary.BigEndian.PutUint16(frame[12:14], virtioNetEtherType)
	copy(frame[14:], "PING")
	pkt := make([]byte, virtioNetHeaderMrgRxBufLen+len(frame))
	copy(pkt[virtioNetHeaderMrgRxBufLen:], frame)
	copy(mem[0x50000:], pkt)
	writeDesc(mem, txDesc, 0, 0x50000, uint32(len(pkt)), 0, 0)
	binary.LittleEndian.PutUint16(mem[txAvail+2:], 1)
	binary.LittleEndian.PutUint16(mem[txAvail+4:], 0)
	d.handleMMIO(virtioNotifyOffset+4, []byte{0, 0}, true)
	if d.framesTx != 1 || len(d.pending) != 1 || len(d.rxSlots) != 0 {
		t.Fatalf("after TX: framesTx=%d pending=%d rxSlots=%d", d.framesTx, len(d.pending), len(d.rxSlots))
	}
	const rxDesc, rxAvail, rxUsed = 0x10000, 0x12000, 0x13000
	setupNetQueue(t, d, 0, 8, rxDesc, rxAvail, rxUsed)
	writeDesc(mem, rxDesc, 0, 0x40000, 4096, virtioDescWrite, 0)
	binary.LittleEndian.PutUint16(mem[rxAvail+2:], 1)
	binary.LittleEndian.PutUint16(mem[rxAvail+4:], 0)
	d.handleMMIO(virtioNotifyOffset+0, []byte{0, 0}, true)
	if len(d.pending) != 0 || d.framesRx != 1 {
		t.Fatalf("after RX notify: pending=%d framesRx=%d", len(d.pending), d.framesRx)
	}
	if got := binary.LittleEndian.Uint16(mem[rxUsed+2:]); got != 1 {
		t.Fatalf("rx used idx = %d", got)
	}
}

func TestVirtioNetLegacyIntxAssertClear(t *testing.T) {
	mem := make([]byte, 0x200000)
	d, err := newVirtioNetPCIDevice(newPCIConfig(), mem, 0)
	if err != nil {
		t.Fatal(err)
	}
	// Disable MSI-X (clear bit 15 of the PCI MSI-X message control).
	d.dev.configWrite(0x42, []byte{0, 0})
	if d.msixMessageControl()&(1<<15) != 0 {
		t.Fatal("MSI-X still enabled")
	}
	d.signalQueue(0)
	if !d.legacyAsserted || d.legacySignals != 1 {
		t.Fatalf("legacy IRQ not asserted: asserted=%v signals=%d", d.legacyAsserted, d.legacySignals)
	}
	// A second queue completion while asserted must not assert again.
	d.signalQueue(1)
	if d.legacySignals != 1 {
		t.Fatalf("legacy IRQ asserted %d times, want 1", d.legacySignals)
	}
	// Reading the ISR clears the legacy line.
	var isr [4]byte
	d.handleMMIO(virtioISROffset, isr[:], false)
	if d.legacyAsserted {
		t.Fatal("ISR read did not clear legacy IRQ")
	}
	d.signalQueue(0)
	if !d.legacyAsserted || d.legacySignals != 2 {
		t.Fatalf("legacy IRQ not reasserted: asserted=%v signals=%d", d.legacyAsserted, d.legacySignals)
	}
}
