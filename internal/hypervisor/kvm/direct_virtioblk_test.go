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
	testBlkDescBase  = 0x10000
	testBlkAvailBase = 0x11000
	testBlkUsedBase  = 0x12000
	testBlkBufBase   = 0x20000
)

func writeBlkDesc(mem []byte, index int, addr uint64, length uint32, flags uint16, next uint16) {
	raw := mem[testBlkDescBase+index*16 : testBlkDescBase+index*16+16]
	binary.LittleEndian.PutUint64(raw[0:8], addr)
	binary.LittleEndian.PutUint32(raw[8:12], length)
	binary.LittleEndian.PutUint16(raw[12:14], flags)
	binary.LittleEndian.PutUint16(raw[14:16], next)
}

func waitBlkUsed(t *testing.T, d *virtioBlockDevice, want uint16) {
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

func TestVirtioBlockAsyncRequestLifecycle(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "disk.img")
	if err := os.WriteFile(path, make([]byte, 4096), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	mem := make([]byte, 1<<20)
	d, err := newVirtioBlockDevice(mem, 0, file, -1, 0, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	d.mu.Lock()
	d.queue = blkQueue{
		num:   4,
		desc:  testBlkDescBase,
		avail: testBlkAvailBase,
		used:  testBlkUsedBase,
		ready: true,
	}
	d.mu.Unlock()

	const sector = 1
	header := mem[testBlkBufBase+0x3000 : testBlkBufBase+0x3020]
	payload := mem[testBlkBufBase : testBlkBufBase+512]
	status := mem[testBlkBufBase+0x1000 : testBlkBufBase+0x1001]
	d.mu.Lock()
	for i := range payload {
		payload[i] = byte(i)
	}
	status[0] = 0xff
	binary.LittleEndian.PutUint32(header[0:4], virtioBlkTypeOut)
	binary.LittleEndian.PutUint64(header[8:16], sector)
	writeBlkDesc(mem, 0, testBlkBufBase+0x3000, 16, virtioDescNext, 1)
	writeBlkDesc(mem, 1, testBlkBufBase, 512, virtioDescNext, 2)
	writeBlkDesc(mem, 2, testBlkBufBase+0x1000, 1, virtioDescWrite, 0)
	binary.LittleEndian.PutUint16(mem[testBlkAvailBase+2:], 1)
	binary.LittleEndian.PutUint16(mem[testBlkAvailBase+4:], 0)
	d.notifyLocked()
	d.mu.Unlock()
	waitBlkUsed(t, d, 1)
	if status[0] != virtioBlkStatusOK {
		t.Fatalf("write status = %d", status[0])
	}
	onDisk, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 512; i++ {
		if onDisk[512+i] != byte(i) {
			t.Fatalf("disk byte %d = %#x, want %#x", i, onDisk[512+i], byte(i))
		}
	}

	// Read the same sector through a fresh descriptor chain and verify the
	// completion length includes the status byte.
	readBuf := mem[testBlkBufBase+0x2000 : testBlkBufBase+0x2200]
	d.mu.Lock()
	for i := range readBuf {
		readBuf[i] = 0xaa
	}
	status[0] = 0xff
	binary.LittleEndian.PutUint32(header[0:4], virtioBlkTypeIn)
	binary.LittleEndian.PutUint64(header[8:16], sector)
	writeBlkDesc(mem, 0, testBlkBufBase+0x3000, 16, virtioDescNext, 1)
	writeBlkDesc(mem, 1, testBlkBufBase+0x2000, 512, virtioDescWrite|virtioDescNext, 2)
	writeBlkDesc(mem, 2, testBlkBufBase+0x1000, 1, virtioDescWrite, 0)
	binary.LittleEndian.PutUint16(mem[testBlkAvailBase+2:], 2)
	binary.LittleEndian.PutUint16(mem[testBlkAvailBase+6:], 0)
	d.notifyLocked()
	d.mu.Unlock()
	waitBlkUsed(t, d, 2)
	if status[0] != virtioBlkStatusOK {
		t.Fatalf("read status = %d", status[0])
	}
	for i := 0; i < 512; i++ {
		if readBuf[i] != byte(i) {
			t.Fatalf("read byte %d = %#x, want %#x", i, readBuf[i], byte(i))
		}
	}
	usedEntry := mem[testBlkUsedBase+4+8 : testBlkUsedBase+4+16]
	if got := binary.LittleEndian.Uint32(usedEntry[4:8]); got != 513 {
		t.Fatalf("read completion len = %d, want 513", got)
	}

	// Flush has only header and status descriptors.
	d.mu.Lock()
	status[0] = 0xff
	binary.LittleEndian.PutUint32(header[0:4], virtioBlkTypeFlush)
	writeBlkDesc(mem, 0, testBlkBufBase+0x3000, 16, virtioDescNext, 1)
	writeBlkDesc(mem, 1, testBlkBufBase+0x1000, 1, virtioDescWrite, 0)
	binary.LittleEndian.PutUint16(mem[testBlkAvailBase+2:], 3)
	binary.LittleEndian.PutUint16(mem[testBlkAvailBase+6:], 0)
	d.notifyLocked()
	d.mu.Unlock()
	waitBlkUsed(t, d, 3)
	if status[0] != virtioBlkStatusOK {
		t.Fatalf("flush status = %d", status[0])
	}
}
