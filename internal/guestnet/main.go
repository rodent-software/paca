//go:build linux

// Command paca-net is the guest-side half of Paca's user-mode network. It
// creates a TAP device, configures the fixed guest address, dials the host
// over virtio-vsock, and exchanges 2-byte little-endian Ethernet frames.
package guestnet

import (
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"strings"
	"time"

	"github.com/songgao/water"
	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
)

func Main() {
	var (
		port    = flag.Uint("port", 1025, "host vsock port")
		iface   = flag.String("iface", "tap0", "TAP interface name")
		address = flag.String("ip", "192.168.127.2/24", "guest address")
		gateway = flag.String("gateway", "192.168.127.1", "default gateway")
		mac     = flag.String("mac", "5a:94:ef:e4:0c:ee", "guest MAC address")
		mtu     = flag.Int("mtu", 1500, "interface MTU")
		listen  = flag.Bool("listen", false, "listen for the host instead of dialing it")
	)
	flag.Parse()
	log.SetPrefix("paca-net: ")
	log.SetFlags(0)
	if err := run(uint32(*port), *iface, *address, *gateway, *mac, *mtu, *listen); err != nil {
		log.Fatal(err)
	}
}

func run(port uint32, iface, address, gateway, mac string, mtu int, listenMode bool) error {
	tap, err := openTap(iface)
	if err != nil {
		return err
	}
	defer tap.Close()
	if err := configure(iface, address, gateway, mac, mtu); err != nil {
		return err
	}
	var conn net.Conn
	if listenMode {
		conn, err = listen(port, 30*time.Second)
	} else {
		conn, err = dial(port, 30*time.Second)
	}
	if err != nil {
		return err
	}
	defer conn.Close()
	if listenMode {
		log.Printf("host connected on vsock port %d on %s", port, iface)
	} else {
		log.Printf("connected to host vsock port %d on %s", port, iface)
	}

	errorsCh := make(chan error, 2)
	go func() { errorsCh <- tapToVsock(tap, conn, mtu) }()
	go func() { errorsCh <- vsockToTap(conn, tap, mtu) }()
	return <-errorsCh
}

func openTap(iface string) (*water.Interface, error) {
	deadline := time.Now().Add(10 * time.Second)
	for {
		tap, err := water.New(water.Config{
			DeviceType:             water.TAP,
			PlatformSpecificParams: water.PlatformSpecificParams{Name: iface},
		})
		if err == nil {
			return tap, nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("create TAP %s: %w", iface, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func configure(iface, address, gateway, mac string, mtu int) error {
	if !strings.Contains(address, "/") {
		address += "/24"
	}
	ip, network, err := net.ParseCIDR(address)
	if err != nil {
		return fmt.Errorf("guest address: %w", err)
	}
	hw, err := net.ParseMAC(mac)
	if err != nil {
		return fmt.Errorf("MAC address: %w", err)
	}
	link, err := netlink.LinkByName(iface)
	if err != nil {
		return fmt.Errorf("link %s: %w", iface, err)
	}
	if err := netlink.LinkSetMTU(link, mtu); err != nil {
		return fmt.Errorf("MTU: %w", err)
	}
	if err := netlink.LinkSetHardwareAddr(link, hw); err != nil {
		return fmt.Errorf("MAC: %w", err)
	}
	if err := netlink.LinkSetUp(link); err != nil {
		return fmt.Errorf("link up: %w", err)
	}
	addr := &netlink.Addr{IPNet: &net.IPNet{IP: ip, Mask: network.Mask}}
	if err := netlink.AddrAdd(link, addr); err != nil && !errors.Is(err, unix.EEXIST) {
		return fmt.Errorf("address: %w", err)
	}
	gw := net.ParseIP(gateway)
	if gw == nil {
		return fmt.Errorf("invalid gateway %q", gateway)
	}
	if err := netlink.RouteAdd(&netlink.Route{LinkIndex: link.Attrs().Index, Gw: gw}); err != nil && !errors.Is(err, unix.EEXIST) {
		return fmt.Errorf("default route: %w", err)
	}
	return nil
}

func dial(port uint32, timeout time.Duration) (net.Conn, error) {
	deadline := time.Now().Add(timeout)
	var last error
	for {
		fd, err := unix.Socket(unix.AF_VSOCK, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
		if err == nil {
			err = unix.Connect(fd, &unix.SockaddrVM{CID: 2, Port: port})
		}
		if err == nil {
			file := os.NewFile(uintptr(fd), "paca-net-vsock")
			if file != nil {
				return &vsockConn{File: file}, nil
			}
			_ = unix.Close(fd)
			err = errors.New("could not wrap vsock descriptor")
		} else if fd >= 0 {
			_ = unix.Close(fd)
		}
		last = err
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("connect to host vsock port %d: %w", port, last)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func listen(port uint32, timeout time.Duration) (net.Conn, error) {
	deadline := time.Now().Add(timeout)
	var fd int
	var last error
	for {
		fd, last = unix.Socket(unix.AF_VSOCK, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
		if last == nil {
			last = unix.Bind(fd, &unix.SockaddrVM{CID: unix.VMADDR_CID_ANY, Port: port})
			if last == nil {
				last = unix.Listen(fd, 4)
			}
			if last == nil {
				break
			}
			_ = unix.Close(fd)
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("listen on vsock port %d: %w", port, last)
		}
		time.Sleep(50 * time.Millisecond)
	}
	log.Printf("listening for host on vsock port %d", port)
	accepted, _, err := unix.Accept(fd)
	_ = unix.Close(fd)
	if err != nil {
		return nil, fmt.Errorf("accept vsock port %d: %w", port, err)
	}
	file := os.NewFile(uintptr(accepted), "paca-net-vsock")
	if file == nil {
		_ = unix.Close(accepted)
		return nil, errors.New("could not wrap vsock descriptor")
	}
	return &vsockConn{File: file}, nil
}

type vsockConn struct{ *os.File }

func (c *vsockConn) LocalAddr() net.Addr              { return vsockAddr{} }
func (c *vsockConn) RemoteAddr() net.Addr             { return vsockAddr{} }
func (c *vsockConn) SetDeadline(time.Time) error      { return nil }
func (c *vsockConn) SetReadDeadline(time.Time) error  { return nil }
func (c *vsockConn) SetWriteDeadline(time.Time) error { return nil }

type vsockAddr struct{}

func (vsockAddr) Network() string { return "vsock" }
func (vsockAddr) String() string  { return "vsock://2" }

func tapToVsock(tap *water.Interface, conn net.Conn, mtu int) error {
	frame := make([]byte, mtu+14)
	header := make([]byte, 2)
	for {
		n, err := tap.Read(frame)
		if err != nil {
			return fmt.Errorf("read TAP: %w", err)
		}
		if n <= 0 || n > 65535 {
			return fmt.Errorf("invalid TAP frame length %d", n)
		}
		binary.LittleEndian.PutUint16(header, uint16(n))
		if err := writeFull(conn, header); err != nil {
			return fmt.Errorf("write frame size: %w", err)
		}
		if err := writeFull(conn, frame[:n]); err != nil {
			return fmt.Errorf("write frame: %w", err)
		}
	}
}

func vsockToTap(conn net.Conn, tap *water.Interface, mtu int) error {
	header := make([]byte, 2)
	frame := make([]byte, mtu+14)
	for {
		if _, err := io.ReadFull(conn, header); err != nil {
			return fmt.Errorf("read frame size: %w", err)
		}
		size := int(binary.LittleEndian.Uint16(header))
		if size <= 0 || size > len(frame) {
			return fmt.Errorf("invalid host frame length %d", size)
		}
		if _, err := io.ReadFull(conn, frame[:size]); err != nil {
			return fmt.Errorf("read frame: %w", err)
		}
		if _, err := tap.Write(frame[:size]); err != nil {
			return fmt.Errorf("write TAP: %w", err)
		}
	}
}

func writeFull(conn net.Conn, data []byte) error {
	for len(data) > 0 {
		n, err := conn.Write(data)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}
