//go:build linux && amd64

package main

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/containers/gvisor-tap-vsock/pkg/types"
	"github.com/containers/gvisor-tap-vsock/pkg/virtualnetwork"
	log "github.com/sirupsen/logrus"
)

// qemuPacketConn adapts the gVisor tap switch's QEMU stream protocol
// (4-byte big-endian length followed by an Ethernet frame) to the spike's
// virtio-net device. One goroutine runs VirtualNetwork.AcceptQemu on it.
type qemuPacketConn struct {
	guestFrames chan []byte
	done        chan struct{}
	closeOnce   sync.Once
	onHostFrame func([]byte)

	readBuf  []byte
	writeBuf []byte
}

func newQemuPacketConn(onHostFrame func([]byte)) *qemuPacketConn {
	return &qemuPacketConn{
		guestFrames: make(chan []byte, 256),
		done:        make(chan struct{}),
		onHostFrame: onHostFrame,
	}
}

func (c *qemuPacketConn) queueGuestFrame(frame []byte) {
	cp := append([]byte(nil), frame...)
	select {
	case c.guestFrames <- cp:
	case <-c.done:
	}
}

func (c *qemuPacketConn) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for len(c.readBuf) == 0 {
		select {
		case frame := <-c.guestFrames:
			if len(frame) > 0x7fffffff {
				return 0, errors.New("guest frame too large")
			}
			c.readBuf = make([]byte, 4+len(frame))
			binary.BigEndian.PutUint32(c.readBuf[0:4], uint32(len(frame)))
			copy(c.readBuf[4:], frame)
		case <-c.done:
			return 0, io.EOF
		}
	}
	n := copy(p, c.readBuf)
	c.readBuf = c.readBuf[n:]
	return n, nil
}

func (c *qemuPacketConn) Write(p []byte) (int, error) {
	select {
	case <-c.done:
		return 0, net.ErrClosed
	default:
	}
	c.writeBuf = append(c.writeBuf, p...)
	for len(c.writeBuf) >= 4 {
		size := int(binary.BigEndian.Uint32(c.writeBuf[0:4]))
		if size < 0 || size > 1<<20 {
			c.writeBuf = nil
			return 0, fmt.Errorf("netstack frame too large: %d", size)
		}
		if len(c.writeBuf) < 4+size {
			break
		}
		frame := append([]byte(nil), c.writeBuf[4:4+size]...)
		c.writeBuf = c.writeBuf[4+size:]
		if c.onHostFrame != nil {
			c.onHostFrame(frame)
		}
	}
	return len(p), nil
}

func (c *qemuPacketConn) Close() error {
	c.closeOnce.Do(func() { close(c.done) })
	return nil
}

func (c *qemuPacketConn) LocalAddr() net.Addr              { return dummyAddr("netstack-local") }
func (c *qemuPacketConn) RemoteAddr() net.Addr             { return dummyAddr("netstack-guest") }
func (c *qemuPacketConn) SetDeadline(time.Time) error      { return nil }
func (c *qemuPacketConn) SetReadDeadline(time.Time) error  { return nil }
func (c *qemuPacketConn) SetWriteDeadline(time.Time) error { return nil }

type dummyAddr string

func (a dummyAddr) Network() string { return "virtio-net" }
func (a dummyAddr) String() string  { return string(a) }

type netBridge struct {
	cancel context.CancelFunc
	conn   *qemuPacketConn
	wg     sync.WaitGroup
}

func newNetBridge(dev *virtioNetPCIDevice, wake func()) (*netBridge, error) {
	log.SetLevel(log.PanicLevel)
	configuration := &types.Configuration{
		MTU:               1500,
		Subnet:            "192.168.127.0/24",
		GatewayIP:         "192.168.127.1",
		GatewayMacAddress: "5a:94:ef:e4:0c:dd",
		GatewayVirtualIPs: []string{"192.168.127.254"},
		NAT:               map[string]string{"192.168.127.254": "127.0.0.1"},
		DHCPStaticLeases:  map[string]string{"192.168.127.2": "5a:94:ef:e4:0c:ee"},
	}
	network, err := virtualnetwork.New(configuration)
	if err != nil {
		return nil, fmt.Errorf("gVisor virtual network: %w", err)
	}
	conn := newQemuPacketConn(dev.queueHostFrame)
	dev.onTx = conn.queueGuestFrame
	dev.onWake = wake
	ctx, cancel := context.WithCancel(context.Background())
	b := &netBridge{cancel: cancel, conn: conn}
	b.wg.Add(1)
	go func() {
		defer b.wg.Done()
		_ = network.AcceptQemu(ctx, conn)
	}()
	return b, nil
}

func (b *netBridge) Close() {
	if b == nil {
		return
	}
	b.cancel()
	_ = b.conn.Close()
	b.wg.Wait()
}

type tcpEchoServer struct {
	listener net.Listener
	port     int
	conns    atomic.Int64
	once     sync.Once
}

func startTCPEcho(port int) (*tcpEchoServer, error) {
	if port < 0 || port > 65535 {
		return nil, fmt.Errorf("invalid port %d", port)
	}
	ln, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return nil, err
	}
	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		_ = ln.Close()
		return nil, errors.New("listener is not TCP")
	}
	s := &tcpEchoServer{listener: ln, port: tcpAddr.Port}
	go s.accept()
	return s, nil
}

func (s *tcpEchoServer) accept() {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		go s.handle(conn)
	}
}

func (s *tcpEchoServer) handle(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	buf := make([]byte, 64)
	n, err := conn.Read(buf)
	if err != nil {
		return
	}
	if string(buf[:n]) == "PACA-NET-TCP-PING\n" {
		_, _ = conn.Write([]byte("PACA-NET-TCP-PONG\n"))
	}
	s.conns.Add(1)
}

func (s *tcpEchoServer) Close() {
	if s == nil {
		return
	}
	s.once.Do(func() { _ = s.listener.Close() })
}
