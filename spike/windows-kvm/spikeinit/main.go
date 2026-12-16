//go:build linux && amd64

// Command spikeinit is the tiny PID 1 guest used by the direct-KVM PCI spike.
// It mounts devtmpfs, loads virtio_blk, virtio-vsock and virtio-net, exercises
// a block disk, an AF_VSOCK echo and an AF_PACKET EtherType echo to the host,
// and prints success markers to /dev/kmsg (which Linux's serial console prints)
// before parking. It is not part of the product initramfs.
package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"time"

	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
)

func mountAll() error {
	for _, m := range []struct{ src, target, fs string }{
		{"proc", "/proc", "proc"},
		{"sysfs", "/sys", "sysfs"},
		{"devtmpfs", "/dev", "devtmpfs"},
	} {
		if err := os.MkdirAll(m.target, 0o755); err != nil {
			return err
		}
		if err := unix.Mount(m.src, m.target, m.fs, 0, ""); err != nil {
			return fmt.Errorf("mount %s: %w", m.fs, err)
		}
	}
	return nil
}

func openConsole() *os.File {
	for _, path := range []string{"/dev/ttyS0", "/dev/console"} {
		if f, err := os.OpenFile(path, os.O_WRONLY, 0); err == nil {
			return f
		}
	}
	return os.Stderr
}

func park() {
	for {
		time.Sleep(time.Hour)
	}
}

func waitFor(path string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		if _, err := os.Stat(path); err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s did not appear", path)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func main() {
	if err := mountAll(); err != nil {
		// No devtmpfs means no console yet; nothing else to do.
		park()
	}
	console := openConsole()
	defer console.Close()
	kmsg, _ := os.OpenFile("/dev/kmsg", os.O_WRONLY, 0)
	if kmsg != nil {
		defer kmsg.Close()
	}
	logf := func(format string, args ...any) {
		msg := fmt.Sprintf("spike-init: "+format+"\n", args...)
		if kmsg != nil {
			_, _ = kmsg.WriteString(msg)
		}
		_, _ = console.WriteString(msg)
		_, _ = os.Stdout.WriteString(msg)
	}
	loadModule := func(path string) bool {
		module, err := os.ReadFile(path)
		if err != nil {
			logf("read module %s: %v", path, err)
			return false
		}
		if err := unix.InitModule(module, ""); err != nil && !errors.Is(err, unix.EEXIST) {
			logf("load module %s: %v", path, err)
			return false
		}
		return true
	}
	for _, path := range []string{
		"/virtio_blk.ko",
		"/vsock.ko",
		"/vmw_vsock_virtio_transport_common.ko",
		"/vmw_vsock_virtio_transport.ko",
		"/failover.ko",
		"/net_failover.ko",
		"/virtio_net.ko",
		"/af_packet.ko",
	} {
		if !loadModule(path) {
			park()
		}
	}
	if err := waitFor("/dev/vda", 5*time.Second); err != nil {
		logf("fatal: %v", err)
		park()
	}
	dev, err := os.OpenFile("/dev/vda", os.O_RDWR, 0)
	if err != nil {
		logf("open /dev/vda: %v", err)
		park()
	}
	defer dev.Close()
	buf := make([]byte, 512)
	if _, err := dev.ReadAt(buf, 0); err != nil {
		logf("read sector 0: %v", err)
		park()
	}
	if !bytes.HasPrefix(buf, []byte("PACA-DIRECT-VIRTIO-BLK-MAGIC")) {
		logf("sector 0 magic mismatch: %q", buf[:40])
		park()
	}
	if _, err := dev.ReadAt(buf, 1024); err != nil {
		logf("read sector 2: %v", err)
		park()
	}
	if !bytes.HasPrefix(buf, []byte("PACA-SECTOR2-OK")) {
		logf("sector 2 mismatch: %q", buf[:40])
		park()
	}
	logf("PACA-PCI-VIRTIO-BLK-READ-OK")
	if _, err := dev.WriteAt([]byte("PACA-GUEST-WRITE-OK\n"), 512); err != nil {
		logf("write sector 1: %v", err)
		park()
	}
	if err := dev.Sync(); err != nil {
		logf("sync /dev/vda: %v", err)
		park()
	}
	if _, err := dev.ReadAt(buf, 512); err != nil {
		logf("read back sector 1: %v", err)
		park()
	}
	if !bytes.HasPrefix(buf, []byte("PACA-GUEST-WRITE-OK\n")) {
		logf("write verify mismatch: %q", buf[:32])
		park()
	}
	logf("PACA-PCI-VIRTIO-BLK-WRITE-OK")

	if err := checkVsockEcho(); err != nil {
		logf("virtio-vsock: %v", err)
		park()
	}
	logf("PACA-PCI-VIRTIO-VSOCK-OK")
	if err := checkNetEcho(); err != nil {
		logf("virtio-net: %v", err)
		park()
	}
	logf("PACA-PCI-VIRTIO-NET-OK")
	logf("PACA-SPIKE-OK")
	logf("PACA-POWEROFF-REQUEST")
	unix.Sync()
	if err := unix.Reboot(unix.LINUX_REBOOT_CMD_POWER_OFF); err != nil {
		logf("poweroff: %v", err)
		park()
	}
	for {
		time.Sleep(time.Second)
	}
}

func checkVsockEcho() error {
	payload := []byte("PACA-VSOCK-PING\n")
	var fd int
	var err error
	for attempt := 0; attempt < 20; attempt++ {
		fd, err = unix.Socket(unix.AF_VSOCK, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
		if err != nil {
			return fmt.Errorf("socket: %w", err)
		}
		timeout := unix.Timeval{Sec: 10}
		if err := unix.SetsockoptTimeval(fd, unix.SOL_SOCKET, unix.SO_RCVTIMEO, &timeout); err != nil {
			unix.Close(fd)
			return fmt.Errorf("SO_RCVTIMEO: %w", err)
		}
		if err := unix.SetsockoptTimeval(fd, unix.SOL_SOCKET, unix.SO_SNDTIMEO, &timeout); err != nil {
			unix.Close(fd)
			return fmt.Errorf("SO_SNDTIMEO: %w", err)
		}
		if err = unix.Connect(fd, &unix.SockaddrVM{CID: unix.VMADDR_CID_HOST, Port: 1024}); err == nil {
			break
		}
		unix.Close(fd)
		fd = -1
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil {
		return fmt.Errorf("connect host:1024: %w", err)
	}
	defer unix.Close(fd)
	n, err := unix.Write(fd, payload)
	if err != nil {
		return fmt.Errorf("write: %w", err)
	}
	if n != len(payload) {
		return fmt.Errorf("write returned %d, want %d", n, len(payload))
	}
	read := make([]byte, 0, len(payload))
	buf := make([]byte, len(payload))
	for len(read) < len(payload) {
		n, err = unix.Read(fd, buf)
		if err != nil {
			return fmt.Errorf("read: %w", err)
		}
		if n == 0 {
			return errors.New("read returned EOF")
		}
		read = append(read, buf[:n]...)
	}
	if !bytes.Equal(read, payload) {
		return fmt.Errorf("echo = %q, want %q", read, payload)
	}
	return nil
}

func htons(v uint16) uint16 {
	return v<<8 | v>>8
}

func checkNetEcho() error {
	if err := waitFor("/sys/class/net/eth0", 5*time.Second); err != nil {
		return err
	}
	rawMAC, err := os.ReadFile("/sys/class/net/eth0/address")
	if err != nil {
		return fmt.Errorf("read MAC: %w", err)
	}
	wantMAC := "52:54:00:12:34:56"
	if got := strings.TrimSpace(string(rawMAC)); got != wantMAC {
		return fmt.Errorf("MAC = %q, want %q", got, wantMAC)
	}
	link, err := netlink.LinkByName("eth0")
	if err != nil {
		return fmt.Errorf("link by name: %w", err)
	}
	if err := netlink.LinkSetUp(link); err != nil {
		return fmt.Errorf("link up: %w", err)
	}
	iface, err := net.InterfaceByName("eth0")
	if err != nil {
		return fmt.Errorf("interface by name: %w", err)
	}
	if len(iface.HardwareAddr) != 6 {
		return fmt.Errorf("interface MAC length %d", len(iface.HardwareAddr))
	}
	etherType := uint16(0x88b5)
	fd, err := unix.Socket(unix.AF_PACKET, unix.SOCK_RAW|unix.SOCK_CLOEXEC, int(htons(etherType)))
	if err != nil {
		return fmt.Errorf("AF_PACKET socket: %w", err)
	}
	defer unix.Close(fd)
	timeout := unix.Timeval{Sec: 10}
	if err := unix.SetsockoptTimeval(fd, unix.SOL_SOCKET, unix.SO_RCVTIMEO, &timeout); err != nil {
		return fmt.Errorf("SO_RCVTIMEO: %w", err)
	}
	if err := unix.Bind(fd, &unix.SockaddrLinklayer{Protocol: htons(etherType), Ifindex: iface.Index}); err != nil {
		return fmt.Errorf("bind AF_PACKET: %w", err)
	}
	hostMAC := [6]byte{0x52, 0x54, 0x00, 0xaa, 0xbb, 0xcc}
	payload := []byte("PACA-NET-PING\n")
	frame := make([]byte, 14+len(payload))
	copy(frame[0:6], hostMAC[:])
	copy(frame[6:12], iface.HardwareAddr)
	binary.BigEndian.PutUint16(frame[12:14], etherType)
	copy(frame[14:], payload)
	var destAddr [8]byte
	copy(destAddr[:], hostMAC[:])
	dest := &unix.SockaddrLinklayer{Protocol: htons(etherType), Ifindex: iface.Index, Halen: 6, Addr: destAddr}
	if err := unix.Sendto(fd, frame, 0, dest); err != nil {
		return fmt.Errorf("send frame: %w", err)
	}
	buf := make([]byte, 2048)
	for {
		n, _, err := unix.Recvfrom(fd, buf, 0)
		if err != nil {
			return fmt.Errorf("receive frame: %w", err)
		}
		if n < 14 || binary.BigEndian.Uint16(buf[12:14]) != etherType {
			continue
		}
		if !bytes.Equal(buf[6:12], hostMAC[:]) {
			continue
		}
		if bytes.Equal(buf[14:n], []byte("PACA-NET-PONG\n")) {
			return nil
		}
	}
}
