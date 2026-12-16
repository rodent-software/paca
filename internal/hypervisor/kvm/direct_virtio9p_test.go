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

func TestVirtio9PQueueHelpersAndMalformedRequests(t *testing.T) {
	dir := t.TempDir()
	mem := make([]byte, 1<<20)
	d, err := newVirtio9PDevice(mem, 0, -1, 0, 0, "paca-test", dir, false)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	writeDesc := func(index int, addr uint64, length uint32, flags, next uint16) {
		raw := mem[testP9DescBase+index*16 : testP9DescBase+index*16+16]
		binary.LittleEndian.PutUint64(raw[0:8], addr)
		binary.LittleEndian.PutUint32(raw[8:12], length)
		binary.LittleEndian.PutUint16(raw[12:14], flags)
		binary.LittleEndian.PutUint16(raw[14:16], next)
	}

	// Direct chain validation errors.
	d.mu.Lock()
	d.queue = p9Queue{num: 8, desc: testP9DescBase, avail: testP9AvailBase, used: testP9UsedBase}
	writeDesc(0, testP9ReqBase, 16, virtioDescIndirect, 0)
	if _, err := d.chainLocked(0); err == nil {
		t.Fatal("indirect 9P descriptor was accepted")
	}
	writeDesc(0, testP9ReqBase, 16, virtioDescNext, 1)
	writeDesc(1, testP9ReqBase, 16, virtioDescNext, 0)
	if _, err := d.chainLocked(0); err == nil {
		t.Fatal("9P descriptor loop was accepted")
	}
	if _, err := d.chainLocked(uint16(9)); err == nil {
		t.Fatal("out-of-range 9P descriptor index was accepted")
	}
	d.queue.desc = 0xffff00
	writeDesc(0, testP9ReqBase, 16, 0, 0)
	if _, err := d.chainLocked(0); err == nil {
		t.Fatal("descriptor table outside RAM was accepted")
	}
	d.queue.desc = testP9DescBase
	d.mu.Unlock()

	// Build one valid Tversion request and five queue heads: a readable-only
	// chain, an indirect chain, a loop, a valid request, and a too-small reply
	// buffer. All malformed entries must complete with written=0.
	verPayload := append(p9Put32(nil, 64<<10), p9TestStr("9P2000.L")...)
	req := p9Message(p9Tversion, p9NoTag, verPayload)
	copy(mem[testP9ReqBase:], req)
	writeDesc(0, testP9ReqBase, uint32(len(req)), 0, 0)
	writeDesc(1, testP9ReqBase, uint32(len(req)), virtioDescIndirect, 0)
	writeDesc(2, testP9ReqBase, uint32(len(req)), virtioDescNext, 3)
	writeDesc(3, testP9ReqBase, uint32(len(req)), virtioDescNext, 2)
	// Valid chain: indices 4 (request) -> 5 (response).
	writeDesc(4, testP9ReqBase, uint32(len(req)), virtioDescNext, 5)
	writeDesc(5, testP9RespBase, 1024, virtioDescWrite, 0)
	// Valid request with only a 4-byte reply descriptor (indices 6 -> 7).
	writeDesc(6, testP9ReqBase, uint32(len(req)), virtioDescNext, 7)
	writeDesc(7, testP9RespBase+2048, 4, virtioDescWrite, 0)
	heads := []uint16{0, 1, 2, 4, 6}
	for i, head := range heads {
		binary.LittleEndian.PutUint16(mem[testP9AvailBase+4+i*2:], head)
	}
	binary.LittleEndian.PutUint16(mem[testP9AvailBase+2:], uint16(len(heads)))
	d.mu.Lock()
	d.queue.ready = true
	d.queue.lastAvail = 0
	d.queue.usedIdx = 0
	d.notifyLocked()
	d.mu.Unlock()
	waitP9Used(t, d, uint16(len(heads)))

	usedByHead := map[uint16]uint32{}
	for i := 0; i < len(heads); i++ {
		raw := mem[testP9UsedBase+4+i*8 : testP9UsedBase+4+i*8+8]
		head := binary.LittleEndian.Uint16(raw[0:2])
		written := binary.LittleEndian.Uint32(raw[4:8])
		usedByHead[head] = written
	}
	for _, head := range heads {
		written, ok := usedByHead[head]
		if !ok {
			t.Fatalf("missing used entry for head %d", head)
		}
		if head == 4 {
			if written < 7 || mem[testP9RespBase+4] != p9Rversion {
				t.Fatalf("valid response written=%d type=%d", written, mem[testP9RespBase+4])
			}
		} else if written != 0 {
			t.Fatalf("malformed/short reply head %d written = %d, want 0", head, written)
		}
	}

	// Concurrent repeated Close is safe and idempotent.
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

func TestVirtio9PConfigAndReset(t *testing.T) {
	dir := t.TempDir()
	mem := make([]byte, 1<<20)
	d, err := newVirtio9PDevice(mem, 0, -1, 0, 0, "paca-test", dir, false)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	// Device ID and mount tag config space.
	read32 := func(off uint64) uint32 {
		raw := make([]byte, 4)
		d.handleMMIO(off, raw, false)
		return getUintLE(raw)
	}
	if got := read32(0x000); got != virtioMMIOMagic {
		t.Fatalf("magic = %#x", got)
	}
	if got := read32(0x008); got != virtioID9P {
		t.Fatalf("device id = %#x", got)
	}
	if got := read32(0x010); got != 1<<virtio9PFeatureTag {
		t.Fatalf("tag feature = %#x", got)
	}
	cfg := make([]byte, 64)
	d.handleMMIO(virtio9PConfigSpace, cfg, false)
	n := binary.LittleEndian.Uint16(cfg[:2])
	if got := string(cfg[2 : 2+n]); got != "paca-test" {
		t.Fatalf("mount tag = %q", got)
	}
	// Invalid queue sizes do not change the configured size.
	d.mu.Lock()
	d.queue.num = 8
	d.mu.Unlock()
	write32 := func(off uint64, v uint32) {
		var raw [4]byte
		putUintLE(raw[:], v)
		d.handleMMIO(off, raw[:], true)
	}
	write32(0x030, 0)
	write32(0x038, 3)
	if got := read32(0x034); got == 3 {
		t.Fatal("invalid 9P queue size was accepted")
	}
	write32(0x038, 8)
	write32(0x044, 1)
	before := d.queueEpoch
	write32(0x070, 0) // device status reset
	d.mu.Lock()
	epoch, queue := d.queueEpoch, d.queue
	d.mu.Unlock()
	if epoch != before+1 || queue.ready || queue.num != 0 {
		t.Fatalf("after reset epoch=%d (was %d) queue=%+v", epoch, before, queue)
	}
}

func TestVirtio9PConcurrentRequests(t *testing.T) {
	dir := t.TempDir()
	mem := make([]byte, 1<<20)
	d, err := newVirtio9PDevice(mem, 0, -1, 0, 0, "paca-test", dir, false)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	const n = 8
	for i := 0; i < n; i++ {
		tag := uint16(100 + i)
		verPayload := append(p9Put32(nil, 64<<10), p9TestStr("9P2000.L")...)
		req := p9Message(p9Tversion, tag, verPayload)
		reqAddr := uint64(testP9ReqBase + i*256)
		respAddr := uint64(testP9RespBase + i*1024)
		copy(mem[reqAddr:], req)
		writeP9Desc(mem, i*2, reqAddr, uint32(len(req)), virtioDescNext, uint16(i*2+1))
		writeP9Desc(mem, i*2+1, respAddr, 1024, virtioDescWrite, 0)
		binary.LittleEndian.PutUint16(mem[testP9AvailBase+4+i*2:], uint16(i*2))
	}
	binary.LittleEndian.PutUint16(mem[testP9AvailBase+2:], n)
	d.mu.Lock()
	d.queue = p9Queue{
		num:   16,
		desc:  testP9DescBase,
		avail: testP9AvailBase,
		used:  testP9UsedBase,
		ready: true,
	}
	d.notifyLocked()
	d.mu.Unlock()
	waitP9Used(t, d, n)
	seen := map[uint16]bool{}
	for i := 0; i < n; i++ {
		raw := mem[testP9UsedBase+4+i*8 : testP9UsedBase+4+i*8+8]
		head := int(binary.LittleEndian.Uint16(raw[0:2]))
		written := int(binary.LittleEndian.Uint32(raw[4:8]))
		if head%2 != 0 || head/2 >= n {
			t.Fatalf("used[%d] head = %d", i, head)
		}
		idx := head / 2
		respAddr := testP9RespBase + idx*1024
		if written < 7 || mem[respAddr+4] != p9Rversion {
			t.Fatalf("response %d written=%d type=%d", idx, written, mem[respAddr+4])
		}
		tag := binary.LittleEndian.Uint16(mem[respAddr+5 : respAddr+7])
		if int(tag) != 100+idx || seen[tag] {
			t.Fatalf("response tag = %d for request %d (seen=%v)", tag, idx, seen[tag])
		}
		seen[tag] = true
	}
	if len(seen) != n {
		t.Fatalf("responses received = %d, want %d", len(seen), n)
	}
}
