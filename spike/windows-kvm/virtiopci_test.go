//go:build linux && amd64

package main

import (
	"encoding/binary"
	"os"
	"testing"
)

func makeTempDisk(t *testing.T, data []byte) *os.File {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "disk-*.img")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt(data, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

func testVirtioBlk(t *testing.T, diskData []byte) (*virtioPCIDevice, []byte, *os.File) {
	t.Helper()
	disk := makeTempDisk(t, diskData)
	mem := make([]byte, 0x40000)
	pci := newPCIConfig()
	d, err := newVirtioBlockPCIDevice(pci, mem, 0, disk)
	if err != nil {
		t.Fatal(err)
	}
	return d, mem, disk
}

func setupVirtioQueue(t *testing.T, d *virtioPCIDevice) {
	t.Helper()
	d.commonWrite(20, []byte{0x0f}) // ACK|DRIVER|FEATURES_OK|DRIVER_OK
	d.commonWrite(22, []byte{0, 0}) // queue 0
	d.commonWrite(24, []byte{8, 0})
	d.commonWrite(32, le64Bytes(0x10000))
	d.commonWrite(40, le64Bytes(0x12000))
	d.commonWrite(48, le64Bytes(0x14000))
	d.commonWrite(28, []byte{1, 0}) // enable
	if !d.queueReady {
		t.Fatal("queue not ready after enable")
	}
}

func le64Bytes(v uint64) []byte {
	b := make([]byte, 8)
	binary.LittleEndian.PutUint64(b, v)
	return b
}

func writeDesc(mem []byte, table uint64, idx uint16, addr uint64, length uint32, flags, next uint16) {
	raw := mem[table+uint64(idx)*16:]
	binary.LittleEndian.PutUint64(raw[0:8], addr)
	binary.LittleEndian.PutUint32(raw[8:12], length)
	binary.LittleEndian.PutUint16(raw[12:14], flags)
	binary.LittleEndian.PutUint16(raw[14:16], next)
}

func TestVirtioBlkPCIReadWriteQueue(t *testing.T) {
	diskData := make([]byte, 4096)
	copy(diskData[0:], "PACA-TEST-SECTOR0")
	d, mem, disk := testVirtioBlk(t, diskData)
	setupVirtioQueue(t, d)
	const (
		descTable = 0x10000
		availRing = 0x12000
		usedRing  = 0x14000
		header    = 0x20000
		dataBuf   = 0x21000
		statusBuf = 0x22000
	)
	// IN request: header -> 512-byte writable data -> status byte.
	binary.LittleEndian.PutUint32(mem[header:], virtioBlkRequestIn)
	binary.LittleEndian.PutUint64(mem[header+8:], 0)
	writeDesc(mem, descTable, 0, header, 16, virtioDescNext, 1)
	writeDesc(mem, descTable, 1, dataBuf, 512, virtioDescNext|virtioDescWrite, 2)
	writeDesc(mem, descTable, 2, statusBuf, 1, virtioDescWrite, 0)
	binary.LittleEndian.PutUint16(mem[availRing+2:], 1)
	binary.LittleEndian.PutUint16(mem[availRing+4:], 0)
	if _, err := os.Stat("/dev/null"); err != nil {
		t.Fatal(err)
	}
	d.handleMMIO(virtioNotifyOffset, []byte{0}, true)
	if got := mem[statusBuf]; got != virtioBlkStatusOK {
		t.Fatalf("IN status = %d, want OK", got)
	}
	if got := string(mem[dataBuf : dataBuf+len("PACA-TEST-SECTOR0")]); got != "PACA-TEST-SECTOR0" {
		t.Fatalf("IN data = %q", got)
	}
	if got := binary.LittleEndian.Uint16(mem[usedRing+2:]); got != 1 {
		t.Fatalf("used idx = %d, want 1", got)
	}
	if got := binary.LittleEndian.Uint32(mem[usedRing+4:]); got != 0 {
		t.Fatalf("used id = %d, want 0", got)
	}
	if got := binary.LittleEndian.Uint32(mem[usedRing+8:]); got != 513 {
		t.Fatalf("used len = %d, want 513", got)
	}
	if d.interruptStatus != 1 {
		t.Fatalf("interrupt status = %#x, want 1", d.interruptStatus)
	}
	var isr [1]byte
	d.handleMMIO(virtioISROffset, isr[:], false)
	if isr[0] != 1 || d.interruptStatus != 0 {
		t.Fatalf("ISR read = %#x status=%#x", isr[0], d.interruptStatus)
	}

	// OUT request writes sector 1 from guest memory.
	const outHeader = 0x23000
	const outData = 0x24000
	const outStatus = 0x25000
	binary.LittleEndian.PutUint32(mem[outHeader:], virtioBlkRequestOut)
	binary.LittleEndian.PutUint64(mem[outHeader+8:], 1)
	copy(mem[outData:], "PACA-OUT-DATA")
	writeDesc(mem, descTable, 3, outHeader, 16, virtioDescNext, 4)
	writeDesc(mem, descTable, 4, outData, uint32(len("PACA-OUT-DATA")), virtioDescNext, 5)
	writeDesc(mem, descTable, 5, outStatus, 1, virtioDescWrite, 0)
	binary.LittleEndian.PutUint16(mem[availRing+6:], 3)
	binary.LittleEndian.PutUint16(mem[availRing+2:], 2)
	d.handleMMIO(virtioNotifyOffset, []byte{0}, true)
	if got := mem[outStatus]; got != virtioBlkStatusOK {
		t.Fatalf("OUT status = %d, want OK", got)
	}
	check := make([]byte, len("PACA-OUT-DATA"))
	if _, err := disk.ReadAt(check, 512); err != nil {
		t.Fatal(err)
	}
	if string(check) != "PACA-OUT-DATA" {
		t.Fatalf("disk sector 1 = %q", check)
	}
	if got := binary.LittleEndian.Uint32(mem[usedRing+12:]); got != 3 {
		t.Fatalf("second used id = %d, want 3", got)
	}
}

func TestVirtioBlkUnsupportedRequest(t *testing.T) {
	d, mem, _ := testVirtioBlk(t, make([]byte, 512))
	setupVirtioQueue(t, d)
	const (
		descTable = 0x10000
		availRing = 0x12000
		header    = 0x20000
		statusBuf = 0x22000
	)
	binary.LittleEndian.PutUint32(mem[header:], 99) // unsupported request type
	writeDesc(mem, descTable, 0, header, 16, virtioDescNext, 1)
	writeDesc(mem, descTable, 1, statusBuf, 1, virtioDescWrite, 0)
	binary.LittleEndian.PutUint16(mem[availRing+2:], 1)
	binary.LittleEndian.PutUint16(mem[availRing+4:], 0)
	d.handleMMIO(virtioNotifyOffset, []byte{0}, true)
	if got := mem[statusBuf]; got != virtioBlkStatusUnsupp {
		t.Fatalf("unsupported status = %d, want %d", got, virtioBlkStatusUnsupp)
	}
}

func TestVirtioPCICapabilitiesAndBAR(t *testing.T) {
	disk := makeTempDisk(t, make([]byte, 4096))
	pci := newPCIConfig()
	if _, err := newVirtioBlockPCIDevice(pci, make([]byte, 0x100000), 0, disk); err != nil {
		t.Fatal(err)
	}
	dev := pci.device(0, 4, 0)
	if dev == nil {
		t.Fatal("virtio device not attached")
	}
	vendor := uint16(dev.readConfig(0)) | uint16(dev.readConfig(1))<<8
	device := uint16(dev.readConfig(2)) | uint16(dev.readConfig(3))<<8
	if vendor != 0x1af4 || device != 0x1042 {
		t.Fatalf("vendor:device = %04x:%04x", vendor, device)
	}
	// Walk the capability list and collect vendor cap types.
	caps := 0
	types := map[byte]bool{}
	for off := int(dev.readConfig(0x34)); off != 0; off = int(dev.readConfig(off + 1)) {
		id := dev.readConfig(off)
		caps++
		if caps > 16 {
			t.Fatal("capability loop")
		}
		if id == 0x09 {
			types[dev.readConfig(off+3)] = true
			if dev.readConfig(off+4) != 4 {
				t.Fatalf("vendor capability %d not on BAR4", dev.readConfig(off+3))
			}
		}
	}
	if !types[1] || !types[2] || !types[3] || !types[4] {
		t.Fatalf("vendor capability types = %v", types)
	}
	// BAR4 is a 32-bit memory BAR of 0x8000 bytes.
	dev.configWrite(0x20, []byte{0xff, 0xff, 0xff, 0xff})
	mask := uint32(dev.readConfig(0x20)) | uint32(dev.readConfig(0x21))<<8 |
		uint32(dev.readConfig(0x22))<<16 | uint32(dev.readConfig(0x23))<<24
	if mask != 0xffff8000 {
		t.Fatalf("BAR4 size mask = %#x, want 0xffff8000", mask)
	}
	dev.configWrite(0x20, []byte{0x00, 0x00, 0x00, 0x80})
	base := uint32(dev.readConfig(0x20)) | uint32(dev.readConfig(0x21))<<8 |
		uint32(dev.readConfig(0x22))<<16 | uint32(dev.readConfig(0x23))<<24
	if base != 0x80000000 {
		t.Fatalf("BAR4 base = %#x, want 0x80000000", base)
	}
	// Before enabling memory decoding, BAR MMIO is not claimed by the device
	// (it returns all ones for reads).
	if dev.memoryEnabled() {
		t.Fatal("memory decode unexpectedly enabled")
	}
	dev.configWrite(0x04, []byte{0x06, 0x00})
	if !dev.memoryEnabled() {
		t.Fatal("memory decode not enabled")
	}
	var data [4]byte
	if !pci.mmioAccess(0x80001000, data[:], true) {
		t.Fatal("BAR4 notify write was not dispatched")
	}
}

func TestVirtioPCIMsixTableMMIO(t *testing.T) {
	d, _, _ := testVirtioBlk(t, make([]byte, 512))
	// Program vector 0's MSI address and data through the table in BAR4.
	write := func(off uint64, data []byte) {
		d.handleMMIO(off, data, true)
	}
	write(virtioPCIMsixOffset+0, []byte{0x00, 0x10, 0xe0, 0xfe})
	write(virtioPCIMsixOffset+8, []byte{0x41, 0x00, 0x00, 0x00})
	var got [4]byte
	d.handleMMIO(virtioPCIMsixOffset+8, got[:], false)
	if got != [4]byte{0x41, 0x00, 0x00, 0x00} {
		t.Fatalf("MSI-X table data = % x", got)
	}
	if d.msixTable[0].addressLo != 0xfee01000 || d.msixTable[0].data != 0x41 {
		t.Fatalf("MSI-X entry = %+v", d.msixTable[0])
	}
	// Mask vector 0, then signal: it must set the pending bit rather than
	// issuing an ioctl.
	write(virtioPCIMsixOffset+12, []byte{1, 0, 0, 0})
	d.dev.configWrite(0x42, []byte{0x01, 0x80}) // enable MSI-X, 2 vectors
	d.queueMsixVector = 0
	d.signalInterrupt()
	if d.msixPending&1 == 0 {
		t.Fatal("masked vector did not set PBA pending bit")
	}
	var pba [4]byte
	d.handleMMIO(virtioPCIPbaOffset, pba[:], false)
	if pba[0]&1 == 0 {
		t.Fatalf("PBA = % x, want bit 0", pba)
	}
}

func TestVirtioBlkConfigCapacity(t *testing.T) {
	data := make([]byte, 4096)
	d, _, _ := testVirtioBlk(t, data)
	var cfg [8]byte
	d.handleMMIO(virtioDeviceOffset, cfg[:], false)
	if got := binary.LittleEndian.Uint64(cfg[:]); got != 8 {
		t.Fatalf("capacity sectors = %d, want 8", got)
	}
}
