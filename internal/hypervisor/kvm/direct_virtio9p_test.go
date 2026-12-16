//go:build linux && (amd64 || arm64)

package kvm

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const (
	testP9DescBase  = 0x10000
	testP9AvailBase = 0x11000
	testP9UsedBase  = 0x12000
	testP9ReqBase   = 0x20000
	testP9RespBase  = 0x24000
)

func writeP9Desc(mem []byte, index int, addr uint64, length uint32, flags uint16, next uint16) {
	raw := mem[testP9DescBase+index*16 : testP9DescBase+index*16+16]
	binary.LittleEndian.PutUint64(raw[0:8], addr)
	binary.LittleEndian.PutUint32(raw[8:12], length)
	binary.LittleEndian.PutUint16(raw[12:14], flags)
	binary.LittleEndian.PutUint16(raw[14:16], next)
}

func waitP9Used(t *testing.T, d *virtio9PDevice, want uint16) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		d.mu.Lock()
		got := d.queue.usedIdx
		d.mu.Unlock()
		if got == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("used index = %d, want %d", got, want)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestVirtio9PRequestResponse(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hello"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	mem := make([]byte, 1<<20)
	d, err := newVirtio9PDevice(mem, 0, -1, 0, 0, "paca-test", dir, false)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	// Build the queue in guest memory before publishing it to the worker;
	// the worker starts as soon as the queue is marked ready.
	verPayload := append(p9Put32(nil, 64<<10), p9TestStr("9P2000.L")...)
	req := p9Message(p9Tversion, p9NoTag, verPayload)
	copy(mem[testP9ReqBase:], req)
	writeP9Desc(mem, 0, testP9ReqBase, uint32(len(req)), virtioDescNext, 1)
	writeP9Desc(mem, 1, testP9RespBase, 1024, virtioDescWrite, 0)
	binary.LittleEndian.PutUint16(mem[testP9AvailBase+2:], 1)
	binary.LittleEndian.PutUint16(mem[testP9AvailBase+4:], 0)
	d.mu.Lock()
	d.queue = p9Queue{
		num:   4,
		desc:  testP9DescBase,
		avail: testP9AvailBase,
		used:  testP9UsedBase,
		ready: true,
	}
	d.notifyLocked()
	d.mu.Unlock()
	waitP9Used(t, d, 1)
	usedEntry := mem[testP9UsedBase+4 : testP9UsedBase+12]
	if got := binary.LittleEndian.Uint32(usedEntry[4:8]); got != uint32(7+4+2+8) {
		t.Fatalf("response length = %d", got)
	}
	resp := mem[testP9RespBase : testP9RespBase+int(binary.LittleEndian.Uint32(usedEntry[4:8]))]
	if resp[4] != p9Rversion {
		t.Fatalf("response type = %d", resp[4])
	}
	if got := binary.LittleEndian.Uint16(resp[5:7]); got != p9NoTag {
		t.Fatalf("response tag = %d", got)
	}
	if got := binary.LittleEndian.Uint32(resp[7:11]); got != 64<<10 {
		t.Fatalf("response msize = %d", got)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	// Close is idempotent.
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
}
