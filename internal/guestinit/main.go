//go:build linux

// Command paca-init is the product guest init. It runs as PID 1 from Paca's
// initramfs, loads the virtio-vsock and share modules, mounts the shared Paca
// rootfs over virtio-fs or virtio-9p, chroots into it, and execs the rootfs's
// paca-agent.
package guestinit

import (
	"bufio"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const (
	defaultPort = 1024
	shareMount  = "/mnt"
)

// plan9ShareSockets keeps Plan9 share connections alive for the lifetime of
// the guest; each mounted 9p transport refers to its socket file descriptor.
var plan9ShareSockets []*os.File

func Main() {
	log.SetFlags(0)
	log.SetPrefix("paca-init: ")

	mountPseudoFilesystems()
	syncClockFromCmdline()
	netEnabled := cmdlineString("paca.net", "0") == "1"
	loadModules(netEnabled)
	if err := setLoopbackUp(); err != nil {
		log.Printf("loopback: %v", err)
	}
	if netEnabled {
		if cmdlineString("paca.net_transport", "vsock") == "hcn" {
			if err := configureHCSNetwork(cmdlineString("paca.net_ip", "192.168.42.2/24"),
				cmdlineString("paca.net_gateway", "192.168.42.1")); err != nil {
				log.Fatalf("guest network: %v", err)
			}
		} else if err := startGuestNetwork(cmdlineInt("paca.net_port", 1025),
			cmdlineString("paca.net_ip", "192.168.127.2/24"),
			cmdlineString("paca.net_gateway", "192.168.127.1"),
			cmdlineString("paca.net_listen", "0") == "1"); err != nil {
			log.Fatalf("guest network: %v", err)
		}
	}

	port := cmdlineInt("paca.vsock_port", defaultPort)
	tag := cmdlineString("paca.share_tag", "")
	overlay := cmdlineString("paca.overlay", "1") != "0"
	scratch := cmdlineString("paca.scratch", "0") == "1"
	archiveLayers := splitLayers(cmdlineString("paca.rootfs_layers", ""))
	if cmdlineString("paca.agent", "") != "1" {
		log.Fatalf("paca.agent=1 is required")
	}

	agentPath := "/paca-agent"
	switch {
	case len(archiveLayers) > 0:
		if tag == "" {
			log.Fatalf("paca.share_tag is required with paca.rootfs_layers")
		}
		share, err := mountShare(tag, true, false)
		if err != nil {
			log.Fatalf("mount transport share %q: %v", tag, err)
		}
		root, err := prepareArchivedRootfs(share, archiveLayers, scratch)
		if err != nil {
			log.Fatalf("prepare archived rootfs: %v", err)
		}
		if err := mountArchivedShares(share, root); err != nil {
			log.Fatalf("mount guest shares: %v", err)
		}
		if err := bindPseudoFilesystems(root); err != nil {
			log.Fatalf("bind pseudo filesystems: %v", err)
		}
		if err := unix.Chroot(root); err != nil {
			log.Fatalf("chroot %s: %v", root, err)
		}
		if err := unix.Chdir("/"); err != nil {
			log.Fatalf("chdir /: %v", err)
		}
		agentPath = "/usr/local/bin/paca-agent"
	case tag != "":
		root, err := mountShare(tag, overlay, true)
		if err != nil {
			log.Fatalf("mount share %q: %v", tag, err)
		}
		if overlay {
			root, err = mountOverlay(root, scratch)
			if err != nil {
				log.Fatalf("overlay rootfs: %v", err)
			}
		} else {
			if err := bindPseudoFilesystems(root); err != nil {
				log.Fatalf("bind pseudo filesystems: %v", err)
			}
		}
		if err := unix.Chroot(root); err != nil {
			log.Fatalf("chroot %s: %v", root, err)
		}
		if err := unix.Chdir("/"); err != nil {
			log.Fatalf("chdir /: %v", err)
		}
		agentPath = "/usr/local/bin/paca-agent"
	}
	if netEnabled {
		if err := writeResolvConf(cmdlineString("paca.net_dns", "192.168.127.1")); err != nil {
			log.Printf("resolv.conf: %v", err)
		}
	}
	if os.Getenv("PATH") == "" {
		_ = os.Setenv("PATH", "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin")
	}
	if os.Getenv("HOME") == "" {
		_ = os.Setenv("HOME", "/root")
	}

	args := []string{"paca-agent", "-port", strconv.Itoa(port)}
	log.Printf("exec %s", agentPath)
	if err := unix.Exec(agentPath, args, os.Environ()); err != nil {
		log.Fatalf("exec %s: %v", agentPath, err)
	}
}

// setLoopbackUp brings up lo before the agent starts. Container images assume
// a configured loopback interface; without it 127.0.0.1 is unreachable.
func setLoopbackUp() error {
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	ifreq, err := unix.NewIfreq("lo")
	if err != nil {
		return err
	}
	if err := unix.IoctlIfreq(fd, unix.SIOCGIFFLAGS, ifreq); err != nil {
		return err
	}
	ifreq.SetUint16(ifreq.Uint16() | unix.IFF_UP)
	return unix.IoctlIfreq(fd, unix.SIOCSIFFLAGS, ifreq)
}

func startGuestNetwork(port int, address, gateway string, listen bool) error {
	args := []string{
		"-port", strconv.Itoa(port),
		"-ip", address,
		"-gateway", gateway,
	}
	if listen {
		args = append(args, "-listen")
	}
	cmd := exec.Command("/paca-net", args...)
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	return cmd.Start()
}

func writeResolvConf(dns string) error {
	if err := os.MkdirAll("/etc", 0o755); err != nil {
		return err
	}
	return os.WriteFile("/etc/resolv.conf", []byte(resolvConfContent(dns)), 0o644)
}

func resolvConfContent(dns string) string {
	var content strings.Builder
	for _, server := range strings.Split(dns, ",") {
		server = strings.TrimSpace(server)
		if server != "" {
			content.WriteString("nameserver " + server + "\n")
		}
	}
	return content.String()
}

func mountPseudoFilesystems() {
	for _, mount := range []struct {
		source, target, fstype string
	}{
		{"proc", "/proc", "proc"},
		{"sysfs", "/sys", "sysfs"},
		{"devtmpfs", "/dev", "devtmpfs"},
	} {
		_ = os.MkdirAll(mount.target, 0o755)
		if err := unix.Mount(mount.source, mount.target, mount.fstype, 0, ""); err != nil && !errors.Is(err, unix.EBUSY) {
			log.Printf("mount %s: %v", mount.target, err)
		}
	}
}

// loadModules uses the manifest the initramfs build writes. Uncompressed
// modules are loaded in dependency order; a built-in module reports EEXIST and
// is harmless. The TAP module is only loaded when user-mode networking is
// requested, so the default boot does not pay for it.
func loadModules(withNetwork bool) {
	file, err := os.Open("/etc/paca-modules")
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("modules: %v", err)
		}
		return
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		path := strings.TrimSpace(scanner.Text())
		if path == "" {
			continue
		}
		if !withNetwork && strings.HasSuffix(path, "/tun.ko") {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			log.Printf("module %s: %v", path, err)
			continue
		}
		if err := unix.InitModule(data, ""); err != nil && !errors.Is(err, unix.EEXIST) {
			log.Printf("module %s: %v", path, err)
		}
	}
}

func splitLayers(value string) []string {
	var layers []string
	for _, field := range strings.Split(value, ",") {
		if field = strings.TrimSpace(field); field != "" {
			layers = append(layers, field)
		}
	}
	return layers
}

func mountShare(tag string, readOnly, requireEnv bool) (string, error) {
	if err := os.MkdirAll(shareMount, 0o755); err != nil {
		return "", err
	}
	if port := cmdlineInt("paca.share_port", 0); port > 0 {
		return mountPlan9Share(tag, port, readOnly, requireEnv)
	}
	if cmdlineString("paca.share_transport", "virtiofs") == "9p" {
		return mountVirtio9PShare(tag, readOnly, requireEnv)
	}
	flags := uintptr(0)
	if readOnly {
		flags = unix.MS_RDONLY
	}
	var last error
	for i := 0; i < 50; i++ {
		last = unix.Mount(tag, shareMount, "virtiofs", flags, "")
		if last == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if last != nil {
		return "", last
	}
	if requireEnv {
		if err := requireFileInRoot(shareMount, "usr/bin/env"); err != nil {
			return "", fmt.Errorf("%s has no usable /usr/bin/env: %w", shareMount, err)
		}
	}
	return shareMount, nil
}

// mountVirtio9PShare mounts a virtio-9p share whose mount tag is the device's
// configured tag. The kernel virtio transport matches the mount source against
// the device tag; no fd or vsock connection is needed.
const virtio9PMountOptions = "trans=virtio,version=9p2000.L,msize=262144"

func mountVirtio9PShare(tag string, readOnly, requireEnv bool) (string, error) {
	flags := uintptr(0)
	if readOnly {
		flags = unix.MS_RDONLY
	}
	options := virtio9PMountOptions
	var last error
	for i := 0; i < 50; i++ {
		last = unix.Mount(tag, shareMount, "9p", flags, options)
		if last == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if last != nil {
		return "", last
	}
	if requireEnv {
		if err := requireFileInRoot(shareMount, "usr/bin/env"); err != nil {
			return "", fmt.Errorf("%s has no usable /usr/bin/env: %w", shareMount, err)
		}
	}
	return shareMount, nil
}

// mountPlan9Share mounts a host directory exported by HCS Plan9 over an
// AF_VSOCK connection to the Hyper-V host (CID 2). HCS exposes each Plan9
// share on its own vsock port; the guest connects and hands the socket to the
// kernel's 9p fd transport.
func mountPlan9Share(aname string, port int, readOnly, requireEnv bool) (string, error) {
	return mountPlan9ShareAt(aname, port, readOnly, shareMount, requireEnv)
}

func mountPlan9ShareAt(aname string, port int, readOnly bool, target string, requireEnv bool) (string, error) {
	flags := uintptr(0)
	if readOnly {
		flags = unix.MS_RDONLY
	}
	var last error
	for i := 0; i < 50; i++ {
		socket, err := dialPlan9Share(uint32(port))
		if err == nil {
			err = unix.Mount(aname, target, "9p", flags, plan9MountOptions(int(socket.Fd()), aname))
			if err == nil {
				if requireEnv {
					if checkErr := requireFileInRoot(target, "usr/bin/env"); checkErr != nil {
						_ = unix.Unmount(target, 0)
						_ = socket.Close()
						return "", fmt.Errorf("%s has no usable /usr/bin/env: %w", target, checkErr)
					}
				}
				plan9ShareSockets = append(plan9ShareSockets, socket)
				return target, nil
			}
			_ = socket.Close()
		}
		last = err
		time.Sleep(100 * time.Millisecond)
	}
	return "", fmt.Errorf("mount plan9 share %q on port %d at %s: %w", aname, port, target, last)
}

func plan9MountOptions(fd int, aname string) string {
	return fmt.Sprintf("trans=fd,rfdno=%d,wfdno=%d,msize=65536,aname=%s", fd, fd, aname)
}

func dialPlan9Share(port uint32) (*os.File, error) {
	fd, err := unix.Socket(unix.AF_VSOCK, unix.SOCK_STREAM|unix.SOCK_CLOEXEC|unix.SOCK_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	fail := func(e error) (*os.File, error) {
		_ = unix.Close(fd)
		return nil, e
	}
	err = unix.Connect(fd, &unix.SockaddrVM{CID: 2, Port: port})
	if err == unix.EINPROGRESS {
		poll := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLOUT}}
		n, pollErr := unix.Poll(poll, 3000)
		if pollErr != nil {
			return fail(pollErr)
		}
		if n == 0 {
			return fail(errors.New("plan9 vsock dial timed out"))
		}
		code, sockErr := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_ERROR)
		if sockErr != nil {
			return fail(sockErr)
		}
		if code != 0 {
			return fail(unix.Errno(code))
		}
	} else if err != nil {
		return fail(err)
	}
	if err := unix.SetNonblock(fd, false); err != nil {
		return fail(err)
	}
	return os.NewFile(uintptr(fd), "plan9-share"), nil
}

// requireFileInRoot checks that name resolves to an executable regular file
// inside root. openat2 with RESOLVE_IN_ROOT keeps absolute symlinks such as
// Alpine's /usr/bin/env -> /bin/busybox inside the mounted image instead of
// resolving them against the initramfs.
func requireFileInRoot(root, name string) error {
	dirfd, err := unix.Open(root, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(dirfd)
	fd, err := unix.Openat2(dirfd, name, &unix.OpenHow{
		Flags:   unix.O_PATH | unix.O_CLOEXEC,
		Resolve: unix.RESOLVE_IN_ROOT,
	})
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	var info unix.Stat_t
	if err := unix.Fstat(fd, &info); err != nil {
		return err
	}
	if info.Mode&unix.S_IFMT != unix.S_IFREG {
		return fmt.Errorf("%s is not a regular file", name)
	}
	if info.Mode&0o111 == 0 {
		return fmt.Errorf("%s is not executable", name)
	}
	return nil
}

// mountOverlay builds the writable root the guest sees. The lower layer is the
// read-only Paca image; the upper layer is tmpfs and disappears with the VM.
func mountOverlay(lower string, scratch bool) (string, error) {
	const base = "/paca-overlay"
	upper := filepath.Join(base, "upper")
	work := filepath.Join(base, "work")
	merged := filepath.Join(base, "merged")
	if err := os.MkdirAll(base, 0o755); err != nil {
		return "", err
	}
	if scratch {
		if err := mountScratchDisk(base); err != nil {
			return "", err
		}
	} else if err := unix.Mount("tmpfs", base, "tmpfs", 0, "size=50%,mode=0755"); err != nil {
		return "", fmt.Errorf("tmpfs: %w", err)
	}
	// Create these after the tmpfs mount: directories created before it are
	// hidden by the new filesystem.
	for _, dir := range []string{upper, work, merged} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", err
		}
	}
	options := fmt.Sprintf("lowerdir=%s,upperdir=%s,workdir=%s", lower, upper, work)
	if err := unix.Mount("overlay", merged, "overlay", 0, options); err != nil {
		return "", fmt.Errorf("overlayfs: %w", err)
	}
	if err := bindPseudoFilesystems(merged); err != nil {
		return "", err
	}
	return merged, nil
}

// mountScratchDisk mounts the per-run sparse ext4 disk that backs the overlay
// upper layer. KVM exposes the disk as virtio-blk (/dev/vda); HCS attaches it
// over Hyper-V SCSI (/dev/sda). The device is created by devtmpfs after the
// driver loads, so wait briefly for it. A fresh HCS dynamic VHDX is unformatted,
// so format it with the initramfs mke2fs when no ext4 superblock is present.
func mountScratchDisk(target string) error {
	var device string
	deadline := time.Now().Add(10 * time.Second)
	candidates := []string{"/dev/vda", "/dev/sda"}
	for {
		for _, candidate := range candidates {
			if _, err := os.Stat(candidate); err == nil {
				device = candidate
				break
			}
		}
		if device != "" {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("scratch disk %s did not appear", strings.Join(candidates, " or "))
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !hasExt4Superblock(device) {
		cmd := exec.Command("/sbin/mke2fs", "-t", "ext4", "-F", "-q", "-O", "^has_journal", "-E", "lazy_itable_init=1", device)
		cmd.Stdout = os.Stderr
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("format scratch disk %s: %w", device, err)
		}
	}
	if err := unix.Mount(device, target, "ext4", unix.MS_NOATIME, ""); err != nil {
		return fmt.Errorf("mount scratch disk %s: %w", device, err)
	}
	return nil
}

func hasExt4Superblock(device string) bool {
	file, err := os.Open(device)
	if err != nil {
		return false
	}
	defer file.Close()
	// The ext4 superblock starts at byte 1024; its s_magic field at offset 56
	// is 0xEF53.
	var magic [2]byte
	if _, err := file.ReadAt(magic[:], 1024+56); err != nil {
		return false
	}
	return magic[0] == 0x53 && magic[1] == 0xEF
}

// bindPseudoFilesystems makes /dev, /proc and /sys available under a chroot.
// The initramfs already backs these; a second devtmpfs mount is rejected with
// EBUSY, so bind the existing mounts.
func bindPseudoFilesystems(root string) error {
	for _, name := range []string{"dev", "proc", "sys"} {
		target := filepath.Join(root, name)
		if err := os.MkdirAll(target, 0o755); err != nil {
			return err
		}
		if err := unix.Mount("/"+name, target, "", unix.MS_BIND|unix.MS_REC, ""); err != nil {
			return fmt.Errorf("bind %s: %w", name, err)
		}
	}
	return nil
}

func cmdline() string {
	data, err := os.ReadFile("/proc/cmdline")
	if err != nil {
		return ""
	}
	return string(data)
}

func cmdlineString(key, fallback string) string {
	return cmdlineStringFrom(cmdline(), key, fallback)
}

func cmdlineStringFrom(data, key, fallback string) string {
	prefix := key + "="
	for _, field := range strings.Fields(data) {
		if strings.HasPrefix(field, prefix) {
			return strings.TrimPrefix(field, prefix)
		}
	}
	return fallback
}

func cmdlineInt(key string, fallback int) int {
	return cmdlineIntFrom(cmdline(), key, fallback)
}

func cmdlineIntFrom(data, key string, fallback int) int {
	value := cmdlineStringFrom(data, key, "")
	if value == "" {
		return fallback
	}
	number, err := strconv.Atoi(value)
	if err != nil || number <= 0 {
		return fallback
	}
	return number
}

// syncClockFromCmdline sets the wall clock from the host UTC time passed in
// paca.time. The RTC can be local time on the host (notably Windows), and the
// kernel reads it as UTC, so guests otherwise inherit a timezone-sized skew
// that breaks TLS and apt date validation.
func syncClockFromCmdline() {
	value := cmdlineString("paca.time", "")
	if value == "" {
		return
	}
	seconds, ok := parseHostTime(value)
	if !ok {
		log.Printf("clock: invalid paca.time %q", value)
		return
	}
	timespec := unix.Timespec{Sec: seconds}
	if err := unix.ClockSettime(unix.CLOCK_REALTIME, &timespec); err != nil {
		log.Printf("clock: settime: %v", err)
	}
}

func parseHostTime(value string) (int64, bool) {
	seconds, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	if err != nil || seconds <= 0 {
		return 0, false
	}
	return seconds, true
}
