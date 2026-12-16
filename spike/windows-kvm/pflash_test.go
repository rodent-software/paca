//go:build linux && amd64

package main

import (
	"bytes"
	"testing"
)

func TestPFlashProgramAndReadArray(t *testing.T) {
	flash := newPFlash(bytes.Repeat([]byte{0xff}, 0x20000))
	// Clear status / read array.
	flash.write(0x10, []byte{0x50})
	if got := flash.readByte(0x10); got != 0xff {
		t.Fatalf("read after clear = %#x, want 0xff", got)
	}
	// Read status register.
	flash.write(0x10, []byte{0x70})
	if got := flash.readByte(0x10); got != 0 {
		t.Fatalf("status after clear = %#x, want 0", got)
	}
	// Single-byte program: command 0x10 at target, then data byte.
	flash.write(0x64, []byte{0x10})
	flash.write(0x64, []byte{0xaa})
	flash.write(0x10, []byte{0x70})
	if got := flash.readByte(0x10); got != 0x80 {
		t.Fatalf("status after program = %#x, want 0x80", got)
	}
	flash.write(0x10, []byte{0xff})
	if got := flash.readByte(0x64); got != 0xaa {
		t.Fatalf("read back = %#x, want 0xaa", got)
	}
	var buf [2]byte
	flash.readInto(0x63, buf[:])
	if buf != [2]byte{0xff, 0xaa} {
		t.Fatalf("readInto = % x", buf)
	}
}

func TestPFlashSectorErase(t *testing.T) {
	flash := newPFlash(bytes.Repeat([]byte{0}, 0x20000))
	flash.write(0x1234, []byte{0x20})
	flash.write(0, []byte{0xff}) // read array
	if got := flash.readByte(0x1234); got != 0xff {
		t.Fatalf("erased byte = %#x, want 0xff", got)
	}
	if got := flash.readByte(0x1000); got != 0xff {
		t.Fatalf("erased sector start = %#x, want 0xff", got)
	}
	if got := flash.readByte(0x12000); got != 0 {
		t.Fatalf("byte outside erased sector = %#x, want 0", got)
	}
}

func TestPFlashDirtyTracking(t *testing.T) {
	flash := newPFlash(bytes.Repeat([]byte{0xff}, 0x20000))
	if flash.dirty {
		t.Fatal("new flash should not be dirty")
	}
	flash.write(0x70, []byte{0x50}) // clear status/read array
	if flash.dirty {
		t.Fatal("read-array/clear should not mark flash dirty")
	}
	flash.write(0x64, []byte{0x10})
	flash.write(0x64, []byte{0xaa})
	if !flash.dirty {
		t.Fatal("program should mark flash dirty")
	}
	flash = newPFlash(bytes.Repeat([]byte{0}, 0x20000))
	flash.write(0x1234, []byte{0x20})
	if !flash.dirty {
		t.Fatal("sector erase should mark flash dirty")
	}
}
