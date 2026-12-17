//go:build linux && (amd64 || arm64)

package kvm

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestPL011MMIO(t *testing.T) {
	var out bytes.Buffer
	sink := newSerialSink(&out, nil)
	uart := newPL011Device(0x09000000, sink)
	if uart.inRange(0x08ffffc0, 4) || !uart.inRange(0x09000000, 4) || uart.inRange(0x09000ffc, 8) {
		t.Fatal("PL011 range check is wrong")
	}
	read := make([]byte, 4)
	uart.handleMMIO(0x18, read, false)
	if got := binary.LittleEndian.Uint32(read); got != 0x90 {
		t.Fatalf("UARTFR = %#x, want 0x90", got)
	}
	write := make([]byte, 4)
	binary.LittleEndian.PutUint32(write, 'A')
	uart.handleMMIO(0x00, write, true)
	binary.LittleEndian.PutUint32(write, 0x301)
	uart.handleMMIO(0x30, write, true)
	uart.handleMMIO(0x30, read, false)
	if got := binary.LittleEndian.Uint32(read); got != 0x301 {
		t.Fatalf("UARTCR = %#x, want 0x301", got)
	}
	if err := sink.Flush(); err != nil {
		t.Fatal(err)
	}
	if out.String() != "A" {
		t.Fatalf("serial output = %q", out.String())
	}
}

func TestPL011PrimeCellIDs(t *testing.T) {
	var out bytes.Buffer
	uart := newPL011Device(0x09000000, newSerialSink(&out, nil))
	read := make([]byte, 4)
	read32 := func(offset uint64) uint32 {
		t.Helper()
		uart.handleMMIO(offset, read, false)
		return binary.LittleEndian.Uint32(read)
	}
	periph := uint32(0)
	for i := uint64(0); i < 4; i++ {
		periph |= (read32(0xfe0+4*i) & 0xff) << (8 * i)
	}
	if periph&0x000fffff != 0x00041011 {
		t.Fatalf("UARTPeriphID = %#08x, want PL011 ID 0x00041011", periph)
	}
	cell := uint32(0)
	for i := uint64(0); i < 4; i++ {
		cell |= (read32(0xff0+4*i) & 0xff) << (8 * i)
	}
	if cell != 0xb105f00d {
		t.Fatalf("UARTPCellID = %#08x, want AMBA CID 0xb105f00d", cell)
	}
	if got := read32(0x30); got != 0x300 {
		t.Fatalf("UARTCR = %#x, want reset value 0x300", got)
	}
}

func TestDeviceGuestMemoryBase(t *testing.T) {
	const base = uint64(0x40000000)
	mem := make([]byte, 0x2000)
	vs := newVsockDevice(mem, base, -1, 0, 0, 3)
	raw, ok := vs.guestReadable(base+0x100, 4)
	if !ok {
		t.Fatal("vsock guestReadable rejected valid GPA")
	}
	copy(raw, []byte{1, 2, 3, 4})
	if !bytes.Equal(mem[0x100:0x104], []byte{1, 2, 3, 4}) {
		t.Fatal("vsock guestReadable did not translate GPA")
	}
	if _, ok := vs.guestReadable(base-1, 1); ok {
		t.Fatal("vsock guestReadable accepted address below RAM base")
	}
	if _, ok := vs.guestReadable(base+0x1fff, 2); ok {
		t.Fatal("vsock guestReadable accepted range past RAM")
	}
}
