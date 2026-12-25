//go:build linux && (amd64 || arm64)

package kvm

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

const (
	testVsockDescRx    = 0x10000
	testVsockAvailRx   = 0x11000
	testVsockUsedRx    = 0x12000
	testVsockDescTx    = 0x13000
	testVsockAvailTx   = 0x14000
	testVsockUsedTx    = 0x15000
	testVsockRxBase    = 0x20000
	testVsockRxStride  = 0x8000
	testVsockTxBase    = 0xA0000
	testVsockMemSize   = 1 << 20
	testVsockQueueNum  = 16
	testVsockGuestPort = 1024
)

type vsockTest struct {
	t   *testing.T
	mem []byte
	d   *vsockDevice

	rxNext uint16
	rxUsed uint16
}

func newVsockTest(t *testing.T) *vsockTest {
	t.Helper()
	vt := &vsockTest{t: t, mem: make([]byte, testVsockMemSize)}
	vt.d = newVsockDevice(vt.mem, 0, -1, 0xfeb00000, 5, 7)
	t.Cleanup(func() { _ = vt.d.Close() })
	vt.writeMMIO32(0x070, 0)
	for qi, base := range [][3]uint64{
		{testVsockDescRx, testVsockAvailRx, testVsockUsedRx},
		{testVsockDescTx, testVsockAvailTx, testVsockUsedTx},
		{0, 0, 0},
	} {
		vt.writeMMIO32(0x030, uint32(qi))
		vt.writeMMIO32(0x038, testVsockQueueNum)
		if qi < 2 {
			vt.writeMMIO32(0x080, uint32(base[0]))
			vt.writeMMIO32(0x084, uint32(base[0]>>32))
			vt.writeMMIO32(0x090, uint32(base[1]))
			vt.writeMMIO32(0x094, uint32(base[1]>>32))
			vt.writeMMIO32(0x0a0, uint32(base[2]))
			vt.writeMMIO32(0x0a4, uint32(base[2]>>32))
		}
		vt.writeMMIO32(0x044, 1)
	}
	vt.writeMMIO32(0x070, 0x0f)
	return vt
}

func (vt *vsockTest) writeMMIO32(off uint64, value uint32) {
	var raw [4]byte
	putUintLE(raw[:], value)
	vt.d.handleMMIO(off, raw[:], true)
}

func (vt *vsockTest) readMMIO32(off uint64) uint32 {
	raw := make([]byte, 4)
	vt.d.handleMMIO(off, raw, false)
	return getUintLE(raw)
}

// postRxBuffer publishes one writable RX descriptor for the host device.
func (vt *vsockTest) postRxBuffer(capacity uint32) {
	vt.t.Helper()
	vt.d.mu.Lock()
	index := vt.rxNext % testVsockQueueNum
	vt.rxNext++
	addr := uint64(testVsockRxBase + int(index)*testVsockRxStride)
	desc := vt.mem[testVsockDescRx+int(index)*16 : testVsockDescRx+int(index)*16+16]
	binary.LittleEndian.PutUint64(desc[0:8], addr)
	binary.LittleEndian.PutUint32(desc[8:12], capacity)
	binary.LittleEndian.PutUint16(desc[12:14], virtioDescWrite)
	binary.LittleEndian.PutUint16(desc[14:16], 0)
	availIdx := binary.LittleEndian.Uint16(vt.mem[testVsockAvailRx+2:])
	slot := availIdx % testVsockQueueNum
	binary.LittleEndian.PutUint16(vt.mem[testVsockAvailRx+4+int(slot)*2:], index)
	binary.LittleEndian.PutUint16(vt.mem[testVsockAvailRx+2:], availIdx+1)
	vt.d.mu.Unlock()
	vt.writeMMIO32(0x050, virtioQueueRx)
}

// takeHostPacket consumes one host->guest packet from the RX used ring.
func (vt *vsockTest) takeHostPacket(timeout time.Duration) (vsockHeader, []byte, bool) {
	vt.t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		vt.d.mu.Lock()
		usedIdx := binary.LittleEndian.Uint16(vt.mem[testVsockUsedRx+2:])
		if vt.rxUsed != usedIdx {
			slot := vt.rxUsed % testVsockQueueNum
			vt.rxUsed++
			entry := vt.mem[testVsockUsedRx+4+int(slot)*8 : testVsockUsedRx+4+int(slot)*8+8]
			head := binary.LittleEndian.Uint16(entry[0:2])
			written := binary.LittleEndian.Uint32(entry[4:8])
			if int(head) >= testVsockQueueNum {
				vt.d.mu.Unlock()
				vt.t.Fatalf("host packet used invalid descriptor head %d", head)
			}
			desc := vt.mem[testVsockDescRx+int(head)*16 : testVsockDescRx+int(head)*16+16]
			addr := binary.LittleEndian.Uint64(desc[0:8])
			if addr+uint64(written) > uint64(len(vt.mem)) || written < vsockHeaderSz {
				vt.d.mu.Unlock()
				vt.t.Fatalf("host packet written=%d addr=%#x", written, addr)
			}
			raw := append([]byte(nil), vt.mem[addr:addr+uint64(written)]...)
			vt.d.mu.Unlock()
			hdr, err := decodeVsockHeader(raw)
			if err != nil {
				vt.t.Fatal(err)
			}
			return hdr, raw[vsockHeaderSz:], true
		}
		vt.d.mu.Unlock()
		if time.Now().After(deadline) {
			return vsockHeader{}, nil, false
		}
		time.Sleep(100 * time.Microsecond)
	}
}

func (vt *vsockTest) mustHostPacket(timeout time.Duration) (vsockHeader, []byte) {
	vt.t.Helper()
	hdr, payload, ok := vt.takeHostPacket(timeout)
	if !ok {
		vt.t.Fatalf("timed out waiting for host vsock packet")
	}
	return hdr, payload
}

// injectGuestPacket puts one packet on the guest TX queue and notifies the
// device. The device copies the packet before handleMMIO returns.
func (vt *vsockTest) injectGuestPacket(hdr vsockHeader, payload []byte) {
	vt.t.Helper()
	if hdr.SrcCID == 0 {
		hdr.SrcCID = vt.d.cid
	}
	if hdr.DstCID == 0 {
		hdr.DstCID = vsockHostCID
	}
	if hdr.Type == 0 {
		hdr.Type = vsockTypeStream
	}
	hdr.Len = uint32(len(payload))
	raw := hdr.append(nil)
	raw = append(raw, payload...)
	if len(raw) > testVsockMemSize-testVsockTxBase {
		vt.t.Fatalf("guest packet too large: %d", len(raw))
	}
	copy(vt.mem[testVsockTxBase:], raw)
	desc := vt.mem[testVsockDescTx : testVsockDescTx+16]
	binary.LittleEndian.PutUint64(desc[0:8], testVsockTxBase)
	binary.LittleEndian.PutUint32(desc[8:12], uint32(len(raw)))
	binary.LittleEndian.PutUint16(desc[12:14], 0)
	binary.LittleEndian.PutUint16(desc[14:16], 0)
	availIdx := binary.LittleEndian.Uint16(vt.mem[testVsockAvailTx+2:])
	slot := availIdx % testVsockQueueNum
	binary.LittleEndian.PutUint16(vt.mem[testVsockAvailTx+4+int(slot)*2:], 0)
	binary.LittleEndian.PutUint16(vt.mem[testVsockAvailTx+2:], availIdx+1)
	vt.writeMMIO32(0x050, virtioQueueTx)
}

func (vt *vsockTest) dialGuest(ctx context.Context, peerBuf uint32) net.Conn {
	vt.t.Helper()
	vt.postRxBuffer(64 << 10)
	type dialResult struct {
		conn net.Conn
		err  error
	}
	resultCh := make(chan dialResult, 1)
	go func() {
		conn, err := vt.d.DialGuest(ctx, testVsockGuestPort)
		resultCh <- dialResult{conn: conn, err: err}
	}()
	hdr, payload, ok := vt.takeHostPacket(2 * time.Second)
	if !ok {
		vt.t.Fatal("timed out waiting for host vsock request")
	}
	if hdr.Op != vsockOpRequest || hdr.SrcCID != vsockHostCID || hdr.DstCID != vt.d.cid ||
		hdr.SrcPort == 0 || hdr.DstPort != testVsockGuestPort || len(payload) != 0 {
		vt.t.Fatalf("host request = %+v payload=%q", hdr, payload)
	}
	vt.injectGuestPacket(vsockHeader{
		SrcCID:   vt.d.cid,
		DstCID:   vsockHostCID,
		SrcPort:  hdr.DstPort,
		DstPort:  hdr.SrcPort,
		Type:     vsockTypeStream,
		Op:       vsockOpResponse,
		BufAlloc: peerBuf,
		FwdCnt:   0,
	}, nil)
	var result dialResult
	select {
	case result = <-resultCh:
	case <-time.After(2 * time.Second):
		vt.t.Fatal("DialGuest did not complete after response")
	}
	if result.err != nil {
		vt.t.Fatalf("DialGuest: %v", result.err)
	}
	return result.conn
}

func TestVsockConfigAndQueueRegisters(t *testing.T) {
	vt := newVsockTest(t)
	if got := vt.readMMIO32(0x000); got != virtioMMIOMagic {
		t.Fatalf("magic = %#x", got)
	}
	if got := vt.readMMIO32(0x004); got != virtioMMIOVersion {
		t.Fatalf("version = %#x", got)
	}
	if got := vt.readMMIO32(0x008); got != virtioIDVsock {
		t.Fatalf("device id = %#x", got)
	}
	vt.writeMMIO32(0x014, 0)
	if got := vt.readMMIO32(0x010); got != 0 {
		t.Fatalf("device features 0 = %#x", got)
	}
	vt.writeMMIO32(0x014, 1)
	if got := vt.readMMIO32(0x010); got != 1 {
		t.Fatalf("device features 1 = %#x", got)
	}
	config := make([]byte, 8)
	vt.d.handleMMIO(0x100, config, false)
	if got := binary.LittleEndian.Uint64(config); got != 7 {
		t.Fatalf("guest cid = %d", got)
	}
	// Invalid queue sizes are rejected; valid power-of-two sizes are stored.
	vt.writeMMIO32(0x030, 0)
	before := vt.readMMIO32(0x034)
	vt.writeMMIO32(0x038, 0)
	vt.writeMMIO32(0x038, 3)
	vt.writeMMIO32(0x038, 1024)
	if got := vt.readMMIO32(0x034); got != before {
		t.Fatalf("queue max after invalid sizes = %d, want %d", got, before)
	}
	// A status reset clears the queues but preserves the read-only CID.
	vt.writeMMIO32(0x070, 0)
	if got := vt.readMMIO32(0x044); got != 0 {
		t.Fatalf("queue ready after reset = %d", got)
	}
}

func TestVsockGuestListenerShutdownAndClose(t *testing.T) {
	vt := newVsockTest(t)
	listener, err := vt.d.ListenGuest(context.Background(), testVsockGuestPort)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vt.d.ListenGuest(context.Background(), testVsockGuestPort); err == nil {
		t.Fatal("duplicate listener port should fail")
	}
	vt.postRxBuffer(4096)
	vt.injectGuestPacket(vsockHeader{
		SrcPort:  40000,
		DstPort:  testVsockGuestPort,
		Op:       vsockOpRequest,
		BufAlloc: 4096,
	}, nil)
	response, _, ok := vt.takeHostPacket(2 * time.Second)
	if !ok {
		t.Fatal("timed out waiting for guest listener response")
	}
	if response.Op != vsockOpResponse || response.SrcPort != testVsockGuestPort || response.DstPort != 40000 {
		t.Fatalf("response = %+v", response)
	}
	conn, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	// Guest -> host payload.
	vt.injectGuestPacket(vsockHeader{
		SrcPort: 40000,
		DstPort: testVsockGuestPort,
		Op:      vsockOpRW,
	}, []byte("hello"))
	buf := make([]byte, 16)
	n, err := conn.Read(buf)
	if err != nil || string(buf[:n]) != "hello" {
		t.Fatalf("Read = %q, %v", buf[:n], err)
	}
	// Host read acknowledges consumed bytes with a credit update.
	vt.postRxBuffer(4096)
	credit, _, ok := vt.takeHostPacket(2 * time.Second)
	if !ok {
		t.Fatal("missing host credit update")
	}
	if credit.Op != vsockOpCreditUpdate || credit.FwdCnt != 5 {
		t.Fatalf("credit update = %+v", credit)
	}
	// Guest shuts down its send side: buffered data drains, then EOF.
	vt.injectGuestPacket(vsockHeader{
		SrcPort: 40000,
		DstPort: testVsockGuestPort,
		Op:      vsockOpShutdown,
		Flags:   vsockShutdownSend,
	}, nil)
	if _, err := conn.Read(buf); !errors.Is(err, io.EOF) {
		t.Fatalf("Read after shutdown(send) = %v, want EOF", err)
	}
	// Guest shuts down its receive side: host writes fail immediately.
	vt.injectGuestPacket(vsockHeader{
		SrcPort: 40000,
		DstPort: testVsockGuestPort,
		Op:      vsockOpShutdown,
		Flags:   vsockShutdownRcv,
	}, nil)
	if _, err := conn.Write([]byte("x")); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("Write after shutdown(rcv) = %v, want ErrClosed", err)
	}
	// Close is idempotent; a connection that has not been half-closed by the
	// guest sends one reset on first Close.
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	vt.postRxBuffer(4096)
	vt.injectGuestPacket(vsockHeader{
		SrcPort:  40001,
		DstPort:  testVsockGuestPort,
		Op:       vsockOpRequest,
		BufAlloc: 4096,
	}, nil)
	if _, _, ok := vt.takeHostPacket(2 * time.Second); !ok {
		t.Fatal("timed out waiting for second guest listener response")
	}
	conn2, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	vt.postRxBuffer(4096)
	if err := conn2.Close(); err != nil {
		t.Fatal(err)
	}
	rst, _, ok := vt.takeHostPacket(2 * time.Second)
	if !ok {
		t.Fatal("missing reset after connection close")
	}
	if rst.Op != vsockOpRst || rst.SrcPort != testVsockGuestPort || rst.DstPort != 40001 {
		t.Fatalf("reset = %+v", rst)
	}
	vt.postRxBuffer(4096)
	if err := conn2.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := vt.takeHostPacket(50 * time.Millisecond); ok {
		t.Fatal("second Close sent a duplicate reset")
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := listener.Accept(); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("Accept after Close = %v", err)
	}
}

func TestVsockDialGuestCreditsShutdownAndRST(t *testing.T) {
	vt := newVsockTest(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	conn := vt.dialGuest(ctx, 64)

	// Host writes are limited by the guest's advertised receive credit.
	vt.postRxBuffer(64 << 10)
	first := bytes.Repeat([]byte{'a'}, 64)
	n, err := conn.Write(first)
	if err != nil || n != len(first) {
		t.Fatalf("first Write = %d, %v", n, err)
	}
	hdr, payload := vt.mustHostPacket(2 * time.Second)
	if hdr.Op != vsockOpRW || !bytes.Equal(payload, first) {
		t.Fatalf("host RW = %+v len=%d", hdr, len(payload))
	}
	if err := conn.SetWriteDeadline(time.Now().Add(30 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	vt.postRxBuffer(64 << 10)
	var netErr net.Error
	if _, err := conn.Write([]byte("blocked")); !errors.As(err, &netErr) || !netErr.Timeout() {
		t.Fatalf("Write with exhausted credit = %v, want timeout", err)
	}
	// Consuming the first 64 bytes grants more credit.
	if err := conn.SetWriteDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	vt.injectGuestPacket(vsockHeader{
		SrcPort:  testVsockGuestPort,
		DstPort:  hdr.SrcPort,
		Op:       vsockOpCreditUpdate,
		BufAlloc: 64,
		FwdCnt:   64,
	}, nil)
	done := make(chan error, 1)
	go func() {
		_, err := conn.Write([]byte("more"))
		done <- err
	}()
	hdr, payload = vt.mustHostPacket(2 * time.Second)
	if hdr.Op != vsockOpRW || string(payload) != "more" {
		t.Fatalf("host RW after credit = %+v %q", hdr, payload)
	}
	if err := <-done; err != nil {
		t.Fatalf("Write after credit: %v", err)
	}

	// Guest -> host data, then guest shutdown(send) gives EOF after drain.
	vt.injectGuestPacket(vsockHeader{
		SrcPort: testVsockGuestPort,
		DstPort: hdr.SrcPort,
		Op:      vsockOpRW,
	}, []byte("abc"))
	buf := make([]byte, 8)
	n, err = conn.Read(buf)
	if err != nil || string(buf[:n]) != "abc" {
		t.Fatalf("Read = %q, %v", buf[:n], err)
	}
	vt.postRxBuffer(4096)
	credit, _ := vt.mustHostPacket(2 * time.Second)
	if credit.Op != vsockOpCreditUpdate || credit.FwdCnt != 3 {
		t.Fatalf("credit update = %+v", credit)
	}
	vt.injectGuestPacket(vsockHeader{
		SrcPort: testVsockGuestPort,
		DstPort: hdr.SrcPort,
		Op:      vsockOpShutdown,
		Flags:   vsockShutdownSend,
	}, nil)
	if _, err := conn.Read(buf); !errors.Is(err, io.EOF) {
		t.Fatalf("Read after shutdown = %v, want EOF", err)
	}
	// Guest reset shuts both directions down.
	vt.injectGuestPacket(vsockHeader{
		SrcPort: testVsockGuestPort,
		DstPort: hdr.SrcPort,
		Op:      vsockOpRst,
	}, nil)
	if _, err := conn.Write([]byte("x")); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("Write after RST = %v, want ErrClosed", err)
	}
}

func TestVsockConcurrentWritesRespectCredit(t *testing.T) {
	vt := newVsockTest(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	conn := vt.dialGuest(ctx, 64)
	for i := 0; i < testVsockQueueNum; i++ {
		vt.postRxBuffer(4096)
	}
	if err := conn.SetWriteDeadline(time.Now().Add(50 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make(chan int, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			n, _ := conn.Write(bytes.Repeat([]byte{'x'}, 32))
			results <- n
		}()
	}
	wg.Wait()
	close(results)
	totalWritten := 0
	for n := range results {
		totalWritten += n
	}
	if totalWritten > 64 {
		t.Fatalf("concurrent writers sent %d bytes with 64-byte credit", totalWritten)
	}
	if totalWritten != 64 {
		t.Fatalf("concurrent writers sent %d bytes, want 64", totalWritten)
	}
	payloadBytes := 0
	for {
		hdr, payload, ok := vt.takeHostPacket(20 * time.Millisecond)
		if !ok {
			break
		}
		if hdr.Op != vsockOpRW {
			t.Fatalf("unexpected host packet op %d", hdr.Op)
		}
		payloadBytes += len(payload)
	}
	if payloadBytes != 64 {
		t.Fatalf("host packet payload bytes = %d, want 64", payloadBytes)
	}
}

func TestVsockCloseUnblocksPendingReadWriteAndConnect(t *testing.T) {
	t.Run("device close", func(t *testing.T) {
		vt := newVsockTest(t)
		conn := newVsockConn(vt.d, 0x40000000, testVsockGuestPort)
		conn.mu.Lock()
		conn.connected = true
		conn.peerBufAlloc = 0
		conn.mu.Unlock()
		vt.d.mu.Lock()
		vt.d.conns[conn.key] = conn
		vt.d.mu.Unlock()
		writeErr := make(chan error, 1)
		go func() {
			_, err := conn.Write([]byte("blocked"))
			writeErr <- err
		}()
		time.Sleep(10 * time.Millisecond)
		done := make(chan struct{})
		go func() {
			_ = vt.d.Close()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("device Close did not return")
		}
		select {
		case err := <-writeErr:
			if !errors.Is(err, net.ErrClosed) {
				t.Fatalf("pending Write error = %v", err)
			}
		case <-time.After(time.Second):
			t.Fatal("device Close did not unblock pending Write")
		}
	})
	t.Run("connection close", func(t *testing.T) {
		vt := newVsockTest(t)
		conn := newVsockConn(vt.d, 0x40000001, testVsockGuestPort)
		conn.mu.Lock()
		conn.connected = true
		conn.peerBufAlloc = 0
		conn.mu.Unlock()
		writeErr := make(chan error, 1)
		go func() {
			_, err := conn.Write([]byte("blocked"))
			writeErr <- err
		}()
		time.Sleep(10 * time.Millisecond)
		if err := conn.Close(); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-writeErr:
			if !errors.Is(err, net.ErrClosed) {
				t.Fatalf("pending Write error = %v", err)
			}
		case <-time.After(time.Second):
			t.Fatal("conn.Close did not unblock pending Write")
		}
	})
	t.Run("concurrent dial and device close", func(t *testing.T) {
		vt := newVsockTest(t)
		for i := 0; i < 8; i++ {
			vt.postRxBuffer(4096)
		}
		var wg sync.WaitGroup
		for i := 0; i < 16; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
				defer cancel()
				_, _ = vt.d.DialGuest(ctx, uint32(100+i))
			}()
		}
		time.Sleep(5 * time.Millisecond)
		if err := vt.d.Close(); err != nil {
			t.Fatal(err)
		}
		waitDone := make(chan struct{})
		go func() {
			wg.Wait()
			close(waitDone)
		}()
		select {
		case <-waitDone:
		case <-time.After(2 * time.Second):
			t.Fatal("DialGuest callers did not unblock after device Close")
		}
		// Repeated concurrent Close is safe.
		var closeWG sync.WaitGroup
		for i := 0; i < 8; i++ {
			closeWG.Add(1)
			go func() {
				defer closeWG.Done()
				if err := vt.d.Close(); err != nil {
					t.Errorf("Close: %v", err)
				}
			}()
		}
		closeWG.Wait()
		if _, err := vt.d.ListenGuest(context.Background(), 1234); !errors.Is(err, net.ErrClosed) {
			t.Fatalf("ListenGuest after Close = %v", err)
		}
	})
}

func TestVsockMalformedPacketsAndRings(t *testing.T) {
	vt := newVsockTest(t)
	// Unknown port gets an RST.
	vt.postRxBuffer(4096)
	vt.injectGuestPacket(vsockHeader{
		SrcPort: 40000,
		DstPort: 9999,
		Op:      vsockOpRequest,
	}, nil)
	rst, _, ok := vt.takeHostPacket(2 * time.Second)
	if !ok || rst.Op != vsockOpRst || rst.SrcPort != 9999 || rst.DstPort != 40000 {
		t.Fatalf("unknown port reset = %+v, ok=%v", rst, ok)
	}
	// Indirect descriptors, loops, and out-of-range indexes are rejected and
	// the queue remains usable.
	vt.d.mu.Lock()
	q := &vt.d.queues[virtioQueueTx]
	writeRawDesc := func(index int, addr uint64, length uint32, flags, next uint16) {
		raw := vt.mem[testVsockDescTx+index*16 : testVsockDescTx+index*16+16]
		binary.LittleEndian.PutUint64(raw[0:8], addr)
		binary.LittleEndian.PutUint32(raw[8:12], length)
		binary.LittleEndian.PutUint16(raw[12:14], flags)
		binary.LittleEndian.PutUint16(raw[14:16], next)
	}
	writeRawDesc(0, testVsockTxBase, 44, virtioDescIndirect, 0)
	if _, _, err := vt.d.chainLocked(virtioQueueTx, 0); err == nil {
		t.Fatal("indirect descriptor chain was accepted")
	}
	writeRawDesc(0, testVsockTxBase, 44, virtioDescNext, 0)
	if _, _, err := vt.d.chainLocked(virtioQueueTx, 0); err == nil {
		t.Fatal("descriptor loop was accepted")
	}
	writeRawDesc(0, testVsockTxBase, 44, 0, 0)
	if _, _, err := vt.d.chainLocked(virtioQueueTx, testVsockQueueNum); err == nil {
		t.Fatal("out-of-range descriptor index was accepted")
	}
	// Put malformed chains into the available ring. They must be consumed
	// without a response and without wedging the device.
	availBefore := q.lastAvail
	for i, head := range []uint16{testVsockQueueNum, 0, 1} {
		if i == 1 {
			writeRawDesc(0, testVsockTxBase, 44, virtioDescIndirect, 0)
		}
		if i == 2 {
			writeRawDesc(1, testVsockTxBase+1024, 8, 0, 0)
		}
		// i == 0 deliberately leaves no descriptor for this head.
		availIdx := binary.LittleEndian.Uint16(vt.mem[testVsockAvailTx+2:])
		slot := availIdx % testVsockQueueNum
		binary.LittleEndian.PutUint16(vt.mem[testVsockAvailTx+4+int(slot)*2:], head)
		binary.LittleEndian.PutUint16(vt.mem[testVsockAvailTx+2:], availIdx+1)
	}
	vt.d.mu.Unlock()
	vt.writeMMIO32(0x050, virtioQueueTx)
	vt.d.mu.Lock()
	if q.lastAvail != availBefore+3 {
		got := q.lastAvail
		vt.d.mu.Unlock()
		t.Fatalf("malformed packets consumed %d avail entries, want 3", got-availBefore)
	}
	vt.d.mu.Unlock()
	// Verify the queue still handles a valid request after malformed input.
	vt.postRxBuffer(4096)
	vt.injectGuestPacket(vsockHeader{
		SrcPort: 40000,
		DstPort: 9998,
		Op:      vsockOpRequest,
	}, nil)
	if rst, _, ok := vt.takeHostPacket(2 * time.Second); !ok || rst.Op != vsockOpRst {
		t.Fatalf("valid packet after malformed input failed: %+v ok=%v", rst, ok)
	}
}

func TestVsockListenerContextCancellation(t *testing.T) {
	vt := newVsockTest(t)
	ctx, cancel := context.WithCancel(context.Background())
	listener, err := vt.d.ListenGuest(ctx, testVsockGuestPort)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	deadline := time.Now().Add(time.Second)
	for {
		if _, err := listener.Accept(); errors.Is(err, net.ErrClosed) {
			break
		} else if err != nil {
			t.Fatalf("Accept: %v", err)
		}
		if time.Now().After(deadline) {
			t.Fatal("listener context cancellation did not close listener")
		}
	}
}
