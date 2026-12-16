//go:build linux && amd64

// Command spikeinit is the tiny PID 1 guest used by the direct-KVM PCI spike.
// It mounts devtmpfs, loads virtio_blk, virtio-vsock and virtio-net, exercises
// a block disk, an AF_VSOCK echo and a TCP connection through the gVisor
// netstack NAT, prints success markers to /dev/kmsg (which Linux's serial
// console prints), and requests ACPI S5 poweroff. It is not part of the product
// initramfs.
package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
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
	if v, _ := cmdlineValue("paca.tpm"); v == "1" {
		if err := checkTPM(); err != nil {
			logf("TPM: %v", err)
			park()
		}
		logf("PACA-TPM-OK")
	}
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

func cmdlineValue(key string) (string, error) {
	raw, err := os.ReadFile("/proc/cmdline")
	if err != nil {
		return "", fmt.Errorf("read /proc/cmdline: %w", err)
	}
	for _, field := range strings.Fields(string(raw)) {
		if v, ok := strings.CutPrefix(field, key+"="); ok {
			return v, nil
		}
	}
	return "", fmt.Errorf("%s not found in /proc/cmdline", key)
}

func checkNetEcho() error {
	if err := waitFor("/sys/class/net/eth0", 5*time.Second); err != nil {
		return err
	}
	rawMAC, err := os.ReadFile("/sys/class/net/eth0/address")
	if err != nil {
		return fmt.Errorf("read MAC: %w", err)
	}
	wantMAC := "5a:94:ef:e4:0c:ee"
	if got := strings.TrimSpace(string(rawMAC)); got != wantMAC {
		return fmt.Errorf("MAC = %q, want %q", got, wantMAC)
	}
	portStr, err := cmdlineValue("paca.net_test_port")
	if err != nil {
		return err
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 || port > 65535 {
		return fmt.Errorf("invalid paca.net_test_port %q", portStr)
	}
	link, err := netlink.LinkByName("eth0")
	if err != nil {
		return fmt.Errorf("link by name: %w", err)
	}
	if err := netlink.LinkSetUp(link); err != nil {
		return fmt.Errorf("link up: %w", err)
	}
	addr := &netlink.Addr{IPNet: &net.IPNet{IP: net.ParseIP("192.168.127.2"), Mask: net.CIDRMask(24, 32)}}
	if err := netlink.AddrAdd(link, addr); err != nil && !errors.Is(err, unix.EEXIST) {
		return fmt.Errorf("add address: %w", err)
	}
	route := &netlink.Route{
		LinkIndex: link.Attrs().Index,
		Dst:       &net.IPNet{IP: net.IPv4zero, Mask: net.CIDRMask(0, 32)},
		Gw:        net.ParseIP("192.168.127.1"),
	}
	if err := netlink.RouteAdd(route); err != nil && !errors.Is(err, unix.EEXIST) {
		return fmt.Errorf("add default route: %w", err)
	}
	target := net.JoinHostPort("192.168.127.254", strconv.Itoa(port))
	conn, err := net.DialTimeout("tcp4", target, 5*time.Second)
	if err != nil {
		return fmt.Errorf("dial %s: %w", target, err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return fmt.Errorf("set deadline: %w", err)
	}
	if _, err := conn.Write([]byte("PACA-NET-TCP-PING\n")); err != nil {
		return fmt.Errorf("write TCP probe: %w", err)
	}
	reply := make([]byte, len("PACA-NET-TCP-PONG\n"))
	if _, err := io.ReadFull(conn, reply); err != nil {
		return fmt.Errorf("read TCP reply: %w", err)
	}
	if string(reply) != "PACA-NET-TCP-PONG\n" {
		return fmt.Errorf("TCP reply = %q", reply)
	}
	return nil
}
