//go:build linux && (amd64 || arm64)

package kvm

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"sync"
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

func newTestBlockDevice(t *testing.T, readOnly bool) (*virtioBlockDevice, []byte) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "disk.img")
	if err := os.WriteFile(path, make([]byte, 8192), 0o600); err != nil {
		t.Fatal(err)
	}
	flags := os.O_RDWR
	if readOnly {
		flags = os.O_RDONLY
	}
	file, err := os.OpenFile(path, flags, 0)
	if err != nil {
		t.Fatal(err)
	}
	mem := make([]byte, 1<<20)
	d, err := newVirtioBlockDevice(mem, 0, file, -1, 0, 0, readOnly)
	if err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	d.mu.Lock()
	d.queue = blkQueue{
		num:   8,
		desc:  testBlkDescBase,
		avail: testBlkAvailBase,
		used:  testBlkUsedBase,
		ready: false,
	}
	d.mu.Unlock()
	return d, mem
}

func TestVirtioBlockConfigAndErrors(t *testing.T) {
	d, mem := newTestBlockDevice(t, false)
	read32 := func(off uint64) uint32 {
		raw := make([]byte, 4)
		d.handleMMIO(off, raw, false)
		return getUintLE(raw)
	}
	if got := read32(0x008); got != virtioIDBlock {
		t.Fatalf("device id = %#x", got)
	}
	if got := read32(0x010); got != 1<<virtioBlkFeatureFlush {
		t.Fatalf("block features = %#x", got)
	}
	cfg := make([]byte, 8)
	d.handleMMIO(0x100, cfg, false)
	if got := binary.LittleEndian.Uint64(cfg); got != 16 {
		t.Fatalf("capacity sectors = %d, want 16", got)
	}
	// Invalid queue size is ignored.
	d.mu.Lock()
	d.queue.num = 8
	d.mu.Unlock()
	var raw [4]byte
	putUintLE(raw[:], 0x030)
	d.handleMMIO(0x030, raw[:], true)
	putUintLE(raw[:], 3)
	d.handleMMIO(0x038, raw[:], true)
	if d.queue.num != 8 {
		t.Fatalf("invalid queue size changed num to %d", d.queue.num)
	}

	// Build a readable-only chain (malformed) followed by an unsupported
	// request and an out-of-range read. All must complete without wedging.
	statusUnsupp := mem[testBlkBufBase+0x1100 : testBlkBufBase+0x1101]
	statusRange := mem[testBlkBufBase+0x1200 : testBlkBufBase+0x1201]
	headerUnsupp := mem[testBlkBufBase+0x3100 : testBlkBufBase+0x3120]
	headerRange := mem[testBlkBufBase+0x3200 : testBlkBufBase+0x3220]
	writeDesc := func(index int, addr uint64, length uint32, flags, next uint16) {
		r := mem[testBlkDescBase+index*16 : testBlkDescBase+index*16+16]
		binary.LittleEndian.PutUint64(r[0:8], addr)
		binary.LittleEndian.PutUint32(r[8:12], length)
		binary.LittleEndian.PutUint16(r[12:14], flags)
		binary.LittleEndian.PutUint16(r[14:16], next)
	}
	// Head 0: malformed chain without a writable status descriptor.
	writeDesc(0, testBlkBufBase+0x3000, 16, 0, 0)
	// Head 1: unsupported request type.
	statusUnsupp[0] = 0xff
	binary.LittleEndian.PutUint32(headerUnsupp[0:4], 99)
	binary.LittleEndian.PutUint64(headerUnsupp[8:16], 0)
	writeDesc(1, testBlkBufBase+0x3100, 16, virtioDescNext, 2)
	writeDesc(2, testBlkBufBase+0x1100, 1, virtioDescWrite, 0)
	// Head 3: read at sector 100 (past the 16-sector disk).
	statusRange[0] = 0xff
	binary.LittleEndian.PutUint32(headerRange[0:4], virtioBlkTypeIn)
	binary.LittleEndian.PutUint64(headerRange[8:16], 100)
	writeDesc(3, testBlkBufBase+0x3200, 16, virtioDescNext, 4)
	writeDesc(4, testBlkBufBase, 512, virtioDescWrite|virtioDescNext, 5)
	writeDesc(5, testBlkBufBase+0x1200, 1, virtioDescWrite, 0)
	for i, head := range []uint16{0, 1, 3} {
		binary.LittleEndian.PutUint16(mem[testBlkAvailBase+4+i*2:], head)
	}
	binary.LittleEndian.PutUint16(mem[testBlkAvailBase+2:], 3)
	d.mu.Lock()
	d.queue.ready = true
	d.notifyLocked()
	d.mu.Unlock()
	waitBlkUsed(t, d, 3)
	used := func(i int) (uint16, uint32) {
		r := mem[testBlkUsedBase+4+i*8 : testBlkUsedBase+4+i*8+8]
		return binary.LittleEndian.Uint16(r[0:2]), binary.LittleEndian.Uint32(r[4:8])
	}
	if head, written := used(0); head != 0 || written != 0 {
		t.Fatalf("malformed block used = head %d written %d", head, written)
	}
	if head, written := used(1); head != 1 || written != 1 || statusUnsupp[0] != virtioBlkStatusUnsupp {
		t.Fatalf("unsupported block used = head %d written %d status %d", head, written, statusUnsupp[0])
	}
	if head, written := used(2); head != 3 || written != 1 {
		t.Fatalf("out-of-range block used = head %d written %d", head, written)
	}
	if statusRange[0] != virtioBlkStatusIOErr {
		t.Fatalf("out-of-range read status = %d", statusRange[0])
	}
}

func TestVirtioBlockReadOnlyAndRepeatedClose(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "disk.img")
	if err := os.WriteFile(path, make([]byte, 4096), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_RDONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	mem := make([]byte, 1<<20)
	d, err := newVirtioBlockDevice(mem, 0, file, -1, 0, 0, true)
	if err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	// Flush feature must be absent on a read-only disk.
	raw := make([]byte, 4)
	d.handleMMIO(0x010, raw, false)
	if got := getUintLE(raw); got != 0 {
		t.Fatalf("read-only block features = %#x", got)
	}
	d.mu.Lock()
	d.queue = blkQueue{num: 4, desc: testBlkDescBase, avail: testBlkAvailBase, used: testBlkUsedBase, ready: false}
	d.mu.Unlock()
	// A write request fails with IO error.
	status := mem[testBlkBufBase+0x1000 : testBlkBufBase+0x1001]
	status[0] = 0xff
	header := mem[testBlkBufBase+0x3000 : testBlkBufBase+0x3020]
	binary.LittleEndian.PutUint32(header[0:4], virtioBlkTypeOut)
	binary.LittleEndian.PutUint64(header[8:16], 0)
	writeDesc := func(index int, addr uint64, length uint32, flags, next uint16) {
		r := mem[testBlkDescBase+index*16 : testBlkDescBase+index*16+16]
		binary.LittleEndian.PutUint64(r[0:8], addr)
		binary.LittleEndian.PutUint32(r[8:12], length)
		binary.LittleEndian.PutUint16(r[12:14], flags)
		binary.LittleEndian.PutUint16(r[14:16], next)
	}
	writeDesc(0, testBlkBufBase+0x3000, 16, virtioDescNext, 1)
	writeDesc(1, testBlkBufBase, 512, virtioDescNext, 2)
	writeDesc(2, testBlkBufBase+0x1000, 1, virtioDescWrite, 0)
	binary.LittleEndian.PutUint16(mem[testBlkAvailBase+2:], 1)
	binary.LittleEndian.PutUint16(mem[testBlkAvailBase+4:], 0)
	d.mu.Lock()
	d.queue.ready = true
	d.notifyLocked()
	d.mu.Unlock()
	waitBlkUsed(t, d, 1)
	if status[0] != virtioBlkStatusIOErr {
		t.Fatalf("read-only write status = %d", status[0])
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := d.Close(); err != nil {
				t.Errorf("Close: %v", err)
			}
		}()
	}
	wg.Wait()
}
