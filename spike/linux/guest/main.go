//go:build linux

// Command paca-linux-init is the guest half of the S0 Linux microVM spike.
//
// It runs as PID 1 from an initramfs. It mounts the pseudo-filesystems, mounts
// a virtio-fs share at /mnt when the kernel command line names one, and
// listens on AF_VSOCK. Each accepted connection gets a shell whose stdio is the
// vsock connection; when a share is present the shell is chrooted into it, so
// the guest sees the OCI rootfs at /.
//
// This is deliberately smaller than the runtime agent. It exists to answer one
// question per engine: how long from hypervisor start to a working command,
// and how fast is the shared rootfs. It is not the product agent.
package main

import (
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	defaultVsockPort = 1024
	shareMount       = "/mnt"
	shareTagDefault  = ""
	readyBanner      = "PACA_GUEST_READY\n"
)

func main() {
	log.SetFlags(0)
	log.SetPrefix("paca-init: ")

	mountPseudoFilesystems()

	port := uint32(cmdlineInt("paca.vsock_port", defaultVsockPort))
	tag := cmdlineString("paca.share_tag", shareTagDefault)

	root := ""
	if tag != "" {
		var err error
		root, err = mountShare(tag)
		if err != nil {
			log.Printf("share %q: %v (continuing without it)", tag, err)
		} else {
			log.Printf("share %q mounted at %s", tag, shareMount)
		}
	}

	if cmdlineString("paca.agent", "") == "1" {
		args := []string{"paca-agent", "-port", strconv.Itoa(int(port))}
		agentPath := "/paca-agent"
		if root != "" {
			// The agent runs from the OCI rootfs, so --user and the command
			// see the image's /etc/passwd and /bin/sh, not the initramfs.
			if err := unix.Chroot(root); err != nil {
				log.Fatalf("chroot %s: %v", root, err)
			}
			if err := unix.Chdir("/"); err != nil {
				log.Fatalf("chdir /: %v", err)
			}
			agentPath = "/usr/local/bin/paca-agent"
		}
		log.Printf("exec agent: %s %v", agentPath, args)
		if err := unix.Exec(agentPath, args, os.Environ()); err != nil {
			log.Fatalf("exec %s: %v", agentPath, err)
		}
	}

	listener, err := listenVsock(port, 15*time.Second)
	if err != nil {
		log.Fatalf("vsock listen on port %d: %v", port, err)
	}
	log.Printf("listening on vsock port %d, root=%q", port, root)

	// PID 1 must not die when a shell closes its connection. SIGCHLD is left
	// at its default so cmd.Wait can still reap the shell.
	signal.Ignore(syscall.SIGPIPE)

	for {
		conn, err := accept(listener)
		if err != nil {
			if errors.Is(err, unix.EINTR) || errors.Is(err, unix.EAGAIN) {
				continue
			}
			log.Printf("accept: %v", err)
			time.Sleep(50 * time.Millisecond)
			continue
		}
		go serve(conn, root)
	}
}

// mountPseudoFilesystems makes /proc, /sys and /dev usable. The kernel may
// already have mounted devtmpfs (CONFIG_DEVTMPFS_MOUNT), so errors are ignored.
func mountPseudoFilesystems() {
	for _, m := range []struct {
		source, target, fstype string
	}{
		{"proc", "/proc", "proc"},
		{"sysfs", "/sys", "sysfs"},
		{"devtmpfs", "/dev", "devtmpfs"},
	} {
		_ = os.MkdirAll(m.target, 0o755)
		if err := unix.Mount(m.source, m.target, m.fstype, 0, ""); err != nil && !errors.Is(err, unix.EBUSY) {
			log.Printf("mount %s: %v", m.target, err)
		}
	}
}

// mountShare mounts the virtio-fs tag and returns the directory to chroot
// into, or "" when it cannot be used as a root filesystem.
func mountShare(tag string) (string, error) {
	if err := os.MkdirAll(shareMount, 0o755); err != nil {
		return "", err
	}
	if err := unix.Mount(tag, shareMount, "virtiofs", 0, ""); err != nil {
		return "", err
	}
	if _, err := os.Stat(shareMount + "/bin/sh"); err != nil {
		return "", fmt.Errorf("%s has no /bin/sh; not using it as root", shareMount)
	}

	// A chroot hides the initramfs mounts. Bind the pseudo-filesystems into
	// the shared root so /dev/null, /proc and /sys still work for the shell.
	for _, name := range []string{"dev", "proc", "sys"} {
		target := filepath.Join(shareMount, name)
		if err := os.MkdirAll(target, 0o755); err != nil {
			log.Printf("bind %s: %v", target, err)
			continue
		}
		if err := unix.Mount("/"+name, target, "", unix.MS_BIND|unix.MS_REC, ""); err != nil {
			log.Printf("bind %s: %v", target, err)
		}
	}
	return shareMount, nil
}

// listenVsock retries until the guest vsock module has created the protocol
// family. Module loading happens in /init before this program runs, but the
// first probe can still race the module.
func listenVsock(port uint32, timeout time.Duration) (int, error) {
	deadline := time.Now().Add(timeout)
	var last error
	for {
		fd, err := unix.Socket(unix.AF_VSOCK, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
		if err == nil {
			sa := &unix.SockaddrVM{CID: unix.VMADDR_CID_ANY, Port: port}
			if err = unix.Bind(fd, sa); err == nil {
				if err = unix.Listen(fd, 16); err == nil {
					return fd, nil
				}
			}
			_ = unix.Close(fd)
		}
		last = err
		if time.Now().After(deadline) {
			return -1, last
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func accept(listener int) (*os.File, error) {
	fd, _, err := unix.Accept4(listener, unix.SOCK_CLOEXEC)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), "vsock"), nil
}

// serve runs one shell for one connection. The shell stays alive until the
// host closes the connection, so a harness can send many commands and only
// pays for one guest boot.
func serve(conn *os.File, root string) {
	defer conn.Close()

	// The harness waits for this before it sends a command. It is emitted
	// after the guest has accepted the vsock connection, so its arrival is
	// the guest-ready timestamp.
	if _, err := io.WriteString(conn, readyBanner); err != nil {
		return
	}

	shellPath := "/bin/sh"
	args := []string{}
	if _, err := os.Stat(shellPath); err != nil {
		// A very small initramfs may not have the busybox symlinks yet.
		shellPath = "/bin/busybox"
		args = []string{"sh"}
	}

	cmd := exec.Command(shellPath, args...)
	cmd.Stdin = conn
	cmd.Stdout = conn
	cmd.Stderr = conn
	cmd.Env = []string{
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		"HOME=/root",
		"TERM=dumb",
		"PACA_GUEST=1",
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if root != "" {
		cmd.SysProcAttr.Chroot = root
		cmd.Dir = "/"
	}

	if err := cmd.Start(); err != nil {
		fmt.Fprintf(conn, "paca-init: start shell: %v\n", err)
		return
	}
	_ = cmd.Wait()
}

func cmdline() string {
	b, err := os.ReadFile("/proc/cmdline")
	if err != nil {
		return ""
	}
	return string(b)
}

func cmdlineString(key, fallback string) string {
	prefix := key + "="
	for _, field := range strings.Fields(cmdline()) {
		if strings.HasPrefix(field, prefix) {
			return strings.TrimPrefix(field, prefix)
		}
	}
	return fallback
}

func cmdlineInt(key string, fallback int) int {
	s := cmdlineString(key, "")
	if s == "" {
		return fallback
	}
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}
