//go:build linux && amd64

package main

import (
	"encoding/binary"
	"testing"
)

func TestPCIQ35HostBridge(t *testing.T) {
	p := newPCIConfig()
	// Program the legacy config address for 00:00.0 offset 2 and read the DID.
	copy(p.addrBytes[:], []byte{0x00, 0x00, 0x00, 0x80})
	p.addr = binary.LittleEndian.Uint32(p.addrBytes[:])
	var did [2]byte
	p.ioRead(0xcfc+2, did[:])
	if got := binary.LittleEndian.Uint16(did[:]); got != 0x29c0 {
		t.Fatalf("host bridge DID = %#x, want 0x29c0 (Q35)", got)
	}
	// ECAM access to the same register.
	var ecam [2]byte
	p.ecamAccess(2, ecam[:], false)
	if ecam != did {
		t.Fatalf("ECAM DID = % x, want % x", ecam, did)
	}
	// LPC PMBASE default.
	var pm [4]byte
	p.ecamAccess(0x1f<<15+0x40, pm[:], false)
	if got := binary.LittleEndian.Uint32(pm[:]); got != 0x600 {
		t.Fatalf("LPC PMBASE = %#x, want 0x600", got)
	}
}
