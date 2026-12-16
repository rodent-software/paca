//go:build linux && amd64

// Command spikeinit is the tiny PID 1 guest used by the direct-KVM PCI spike.
// It mounts devtmpfs, loads virtio_blk and virtio-vsock, exercises a block disk
// and an AF_VSOCK echo to the host, and prints success markers to /dev/kmsg
// (which Linux's serial console prints) before parking. It is not part of the
// product initramfs.
package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"time"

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
	logf("PACA-SPIKE-OK")
	park()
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
