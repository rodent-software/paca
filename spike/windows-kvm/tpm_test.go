//go:build linux && amd64

package main

import (
	"encoding/binary"
	"io"
	"net"
	"path/filepath"
	"testing"
)

func testMMIORead(t *testing.T, d *tpmTISDevice, off uint64, n int) []byte {
	t.Helper()
	buf := make([]byte, n)
	d.MMIORead(off, buf)
	return buf
}

func testMMIOWrite(d *tpmTISDevice, off uint64, data ...byte) {
	d.MMIOWrite(off, data)
}

func testTISWait(t *testing.T, d *tpmTISDevice, mask uint32, want bool) {
	t.Helper()
	// The spike TIS performs command execution synchronously on GO, so state
	// is immediately observable; just read a 32-bit STS.
	raw := testMMIORead(t, d, 0x18, 4)
	sts := binary.LittleEndian.Uint32(raw)
	if got := sts&mask != 0; got != want {
		t.Fatalf("STS = %#x, bit mask %#x want %v", sts, mask, want)
	}
}

func TestTPMTISCommandFlow(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "swtpm.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	// Fake swtpm data channel: read a TPM command and reply with a success
	// GetCapability-like response (tag, size, rc=0, two trailing bytes).
	const wantCmd = "startup"
	gotCmd := make(chan []byte, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			hdr := make([]byte, 10)
			if _, err := io.ReadFull(conn, hdr); err != nil {
				return
			}
			size := int(binary.BigEndian.Uint32(hdr[2:6]))
			payload := make([]byte, size-10)
			if _, err := io.ReadFull(conn, payload); err != nil {
				return
			}
			cmd := append(hdr, payload...)
			if len(cmd) >= 10 && binary.BigEndian.Uint32(cmd[6:10]) == 0x144 {
				gotCmd <- append([]byte(nil), cmd...)
			}
			resp := make([]byte, 12)
			resp[0], resp[1] = 0x80, 0x01
			binary.BigEndian.PutUint32(resp[2:6], uint32(len(resp)))
			binary.BigEndian.PutUint32(resp[6:10], 0)
			resp[10], resp[11] = 0xaa, 0xbb
			if _, err := conn.Write(resp); err != nil {
				return
			}
		}
	}()

	d, err := newTPMTISDevice(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	// ACCESS at locality 0 is valid/active; request use and ready.
	if raw := testMMIORead(t, d, 0x00, 1); raw[0]&tpmAccessValid == 0 {
		t.Fatalf("ACCESS = %#x, missing valid", raw[0])
	}
	testMMIOWrite(d, 0x00, tpmAccessRequestUse)
	if raw := testMMIORead(t, d, 0x00, 1); raw[0]&tpmAccessActiveLocality == 0 {
		t.Fatalf("ACCESS = %#x, not active after request", raw[0])
	}
	testMMIOWrite(d, 0x18, tpmSTSCommandReady)
	testTISWait(t, d, tpmSTSCommandReady, true)

	// TPM2_Startup(CLEAR) command, 12 bytes.
	startup := []byte{0x80, 0x01, 0x00, 0x00, 0x00, 0x0c, 0x00, 0x00, 0x01, 0x44, 0x00, 0x00}
	for _, b := range startup {
		testMMIOWrite(d, 0x24, b)
	}
	testTISWait(t, d, tpmSTSDataExpect, false)
	testMMIOWrite(d, 0x18, tpmSTSGo)
	testTISWait(t, d, tpmSTSDataAvail, true)
	hdr := testMMIORead(t, d, 0x24, 10)
	if hdr[0] != 0x80 || hdr[1] != 0x01 {
		t.Fatalf("response header = % x", hdr)
	}
	if size := binary.BigEndian.Uint32(hdr[2:6]); size != 12 {
		t.Fatalf("response size = %d", size)
	}
	tail := testMMIORead(t, d, 0x24, 2)
	if tail[0] != 0xaa || tail[1] != 0xbb {
		t.Fatalf("response tail = % x", tail)
	}
	// Finish and reset for next command.
	testMMIOWrite(d, 0x18, tpmSTSCommandReady)
	if cmd := <-gotCmd; len(cmd) != len(startup) || cmd[9] != 0x44 {
		t.Fatalf("swtpm command = % x", cmd)
	}
	if d.requests != 1 {
		t.Fatalf("requests = %d, want 1", d.requests)
	}
}

func TestTPMTISNoSocket(t *testing.T) {
	if _, err := newTPMTISDevice(filepath.Join(t.TempDir(), "missing.sock")); err == nil {
		t.Fatal("expected connect error")
	}
}
