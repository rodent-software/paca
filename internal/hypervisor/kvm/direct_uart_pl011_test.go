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
