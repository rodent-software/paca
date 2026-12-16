//go:build linux && amd64

package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

func TestQemuPacketConnFraming(t *testing.T) {
	var hostFrames [][]byte
	c := newQemuPacketConn(func(frame []byte) {
		hostFrames = append(hostFrames, append([]byte(nil), frame...))
	})
	defer c.Close()

	hostFrame := []byte{1, 2, 3, 4, 5, 6}
	var wrote bytes.Buffer
	_ = binary.Write(&wrote, binary.BigEndian, uint32(len(hostFrame)))
	wrote.Write(hostFrame)
	if n, err := c.Write(wrote.Bytes()); err != nil || n != wrote.Len() {
		t.Fatalf("Write = %d, %v", n, err)
	}
	if len(hostFrames) != 1 || !bytes.Equal(hostFrames[0], hostFrame) {
		t.Fatalf("host frames = %v", hostFrames)
	}

	// Split a guest frame across two Writes to exercise stream reassembly.
	guestFrame := []byte{0xaa, 0xbb, 0xcc, 0xdd}
	var guestStream bytes.Buffer
	_ = binary.Write(&guestStream, binary.BigEndian, uint32(len(guestFrame)))
	guestStream.Write(guestFrame)
	raw := guestStream.Bytes()
	if _, err := c.Write(raw[:2]); err != nil {
		t.Fatal(err)
	}
	if len(hostFrames) != 1 {
		t.Fatalf("partial write produced host frame: %v", hostFrames)
	}
	if _, err := c.Write(raw[2:]); err != nil {
		t.Fatal(err)
	}
	if len(hostFrames) != 2 || !bytes.Equal(hostFrames[1], guestFrame) {
		t.Fatalf("reassembled host frames = %v", hostFrames)
	}

	c.queueGuestFrame([]byte{0xde, 0xad, 0xbe, 0xef})
	buf := make([]byte, 3)
	if _, err := io.ReadFull(c, buf); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(buf, []byte{0, 0, 0}) {
		t.Fatalf("read prefix = % x", buf)
	}
	rest := make([]byte, 5)
	if _, err := io.ReadFull(c, rest); err != nil {
		t.Fatal(err)
	}
	if rest[0] != 4 || !bytes.Equal(rest[1:], []byte{0xde, 0xad, 0xbe, 0xef}) {
		t.Fatalf("read frame = % x", rest)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Read(buf); !errors.Is(err, io.EOF) {
		t.Fatalf("Read after Close = %v, want EOF", err)
	}
	if _, err := c.Write([]byte{0, 0, 0, 0}); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("Write after Close = %v, want net.ErrClosed", err)
	}
}

func TestVirtioNetPumpHostRx(t *testing.T) {
	mem := make([]byte, 0x200000)
	d, err := newVirtioNetPCIDevice(newPCIConfig(), mem, 0)
	if err != nil {
		t.Fatal(err)
	}
	var wakes atomic.Int64
	d.onWake = func() { wakes.Add(1) }
	d.driverFeatures[0] = 1 << virtioNetFeatureMrgRxBuf
	d.commonWrite(20, []byte{0x0f})
	const rxDesc, rxAvail, rxUsed, rxBuf = 0x10000, 0x12000, 0x13000, 0x40000
	setupNetQueue(t, d, 0, 8, rxDesc, rxAvail, rxUsed)
	writeDesc(mem, rxDesc, 0, rxBuf, 4096, virtioDescWrite, 0)
	binary.LittleEndian.PutUint16(mem[rxAvail+2:], 1)
	binary.LittleEndian.PutUint16(mem[rxAvail+4:], 0)
	d.handleMMIO(virtioNotifyOffset, []byte{0, 0}, true)

	frame := make([]byte, 14+len("PACA-NET-PONG\n"))
	copy(frame[0:6], virtioNetGuestMAC[:])
	copy(frame[6:12], []byte{0x5a, 0x94, 0xef, 0xe4, 0x0c, 0xdd})
	binary.BigEndian.PutUint16(frame[12:14], 0x0800)
	copy(frame[14:], "PACA-NET-PONG\n")
	d.queueHostFrame(frame)
	if wakes.Load() != 1 {
		t.Fatalf("wakes = %d, want 1", wakes.Load())
	}
	d.pumpHostRx()
	if d.framesRx != 1 {
		t.Fatalf("framesRx = %d, want 1", d.framesRx)
	}
	if got := binary.LittleEndian.Uint16(mem[rxUsed+2:]); got != 1 {
		t.Fatalf("rx used idx = %d, want 1", got)
	}
	usedLen := binary.LittleEndian.Uint32(mem[rxUsed+8:])
	if got, want := usedLen, uint32(virtioNetHeaderMrgRxBufLen+len(frame)); got != want {
		t.Fatalf("rx used len = %d, want %d", got, want)
	}
	hdr := mem[rxBuf : rxBuf+virtioNetHeaderMrgRxBufLen]
	if binary.LittleEndian.Uint16(hdr[10:12]) != 1 {
		t.Fatalf("num_buffers = %d", binary.LittleEndian.Uint16(hdr[10:12]))
	}
	if !bytes.Equal(mem[rxBuf+virtioNetHeaderMrgRxBufLen:rxBuf+usedLen], frame) {
		t.Fatalf("rx frame mismatch")
	}
}

func TestTCPEchoServer(t *testing.T) {
	s, err := startTCPEcho(0)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	conn, err := net.DialTimeout("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(s.port)), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("PACA-NET-TCP-PING\n")); err != nil {
		t.Fatal(err)
	}
	reply := make([]byte, len("PACA-NET-TCP-PONG\n"))
	if _, err := io.ReadFull(conn, reply); err != nil {
		t.Fatal(err)
	}
	if string(reply) != "PACA-NET-TCP-PONG\n" {
		t.Fatalf("reply = %q", reply)
	}
	deadline := time.Now().Add(2 * time.Second)
	for s.conns.Load() != 1 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if got := s.conns.Load(); got != 1 {
		t.Fatalf("conns = %d, want 1", got)
	}
}
