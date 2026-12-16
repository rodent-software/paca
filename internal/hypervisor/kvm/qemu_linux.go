//go:build linux && amd64

package kvm

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"rodent.software/paca/internal/hypervisor"
)

const (
	qemuWindowsSerialName = "serial.log"
	qemuWindowsLogName    = "qemu.log"
	qemuWindowsQMPName    = "qmp.sock"
	qemuWindowsTPMSocket  = "swtpm.sock"
)

// newQEMUWindowsMachine boots a prepared Windows disk guest with the
// host-provided QEMU compatibility backend under KVM. Linux rootfs guests stay
// on the in-process direct VMM.
func newQEMUWindowsMachine(spec hypervisor.Spec) (hypervisor.Machine, error) {
	if spec.Directory == "" {
		return nil, errors.New("kvm: run directory is required")
	}
	if spec.KVM == nil || spec.KVM.Windows == nil {
		return nil, errors.New("kvm: Windows guest configuration is required")
	}
	if len(spec.Shares) > 0 {
		return nil, errors.New("kvm: --share is not supported for Windows guests on Linux KVM yet")
	}
	if spec.Network == "" {
		spec.Network = "none"
	}
	if spec.Network != "none" && spec.Network != "nat" {
		return nil, fmt.Errorf("kvm: network %q is not supported for Windows guests; use none or nat", spec.Network)
	}
	if spec.CPUCount <= 0 {
		spec.CPUCount = 2
	}
	if spec.MemoryBytes == 0 {
		spec.MemoryBytes = 4 << 30
	}
	if spec.MemoryBytes < 512<<20 {
		return nil, fmt.Errorf("kvm: Windows guest memory %d bytes is below 512 MiB", spec.MemoryBytes)
	}
	cfg := *spec.KVM.Windows
	if cfg.DiskPath == "" || cfg.DiskFormat == "" || cfg.EFIVarsPath == "" || cfg.FirmwareCodePath == "" || cfg.QEMUPath == "" {
		return nil, errors.New("kvm: Windows guest needs disk, disk format, EFI vars, firmware code and qemu path")
	}
	if cfg.DiskFormat != "qcow2" && cfg.DiskFormat != "raw" {
		return nil, fmt.Errorf("kvm: Windows disk format %q is not supported", cfg.DiskFormat)
	}
	if cfg.VTPM {
		if cfg.SwtpmPath == "" || cfg.TPMStateDir == "" {
			return nil, errors.New("kvm: Windows vTPM needs swtpm and a TPM state directory")
		}
	}
	if spec.KVM.GuestCID == 0 {
		if env := os.Getenv("PACA_GUEST_CID"); env != "" {
			if value, err := strconv.ParseUint(env, 10, 32); err == nil && value >= 3 && value <= maxGuestCID {
				spec.KVM.GuestCID = uint32(value)
			}
		}
		if spec.KVM.GuestCID == 0 {
			spec.KVM.GuestCID = randomGuestCID()
		}
	}
	return &qemuWindowsMachine{
		spec:     spec,
		cfg:      cfg,
		serial:   serialPath(spec),
		qmpPath:  filepath.Join(spec.Directory, qemuWindowsQMPName),
		logPath:  filepath.Join(spec.Directory, qemuWindowsLogName),
		doneCh:   make(chan struct{}),
		stopDone: make(chan struct{}),
	}, nil
}

func serialPath(spec hypervisor.Spec) string {
	if spec.SerialLog != "" {
		return spec.SerialLog
	}
	return filepath.Join(spec.Directory, qemuWindowsSerialName)
}

func qemuTPMSocket(cfg hypervisor.KVMWindowsConfig) string {
	return filepath.Join(cfg.TPMStateDir, qemuWindowsTPMSocket)
}

// qemuWindowsArgs builds the QEMU command line. It is kept separate so tests
// can assert the firmware, vTPM, networking and vsock wiring without starting
// a VM.
func qemuWindowsArgs(spec hypervisor.Spec) []string {
	cfg := *spec.KVM.Windows
	serial := serialPath(spec)
	qmp := filepath.Join(spec.Directory, qemuWindowsQMPName)
	args := []string{
		"-name", "paca",
		"-accel", "kvm",
		"-machine", "q35",
		"-cpu", "host",
		"-smp", strconv.Itoa(spec.CPUCount),
		"-m", strconv.FormatUint(spec.MemoryBytes>>20, 10),
		"-nodefaults",
		"-no-user-config",
		"-display", "none",
		"-serial", "file:" + serial,
		"-monitor", "none",
		"-qmp", "unix:" + qmp + ",server=on,wait=off",
		"-drive", "if=pflash,format=raw,readonly=on,unit=0,file=" + cfg.FirmwareCodePath,
		"-drive", "if=pflash,format=raw,unit=1,file=" + cfg.EFIVarsPath,
		"-drive", "file=" + cfg.DiskPath + ",format=" + cfg.DiskFormat + ",if=none,id=disk0",
		"-device", "virtio-blk-pci,drive=disk0,bootindex=1",
		"-device", fmt.Sprintf("vhost-vsock-pci,guest-cid=%d", spec.KVM.GuestCID),
	}
	if cfg.SecureBoot {
		// OVMF Secure Boot needs SMM and the secure pflash property.
		for i := range args {
			if i+1 < len(args) && args[i] == "-machine" && args[i+1] == "q35" {
				args[i+1] = "q35,smm=on"
				break
			}
		}
		args = append(args, "-global", "driver=cfi.pflash01,property=secure,value=on")
	}
	if cfg.VTPM {
		sock := qemuTPMSocket(cfg)
		args = append(args,
			"-chardev", "socket,id=chrtpm,path="+sock,
			"-tpmdev", "emulator,id=tpm0,chardev=chrtpm",
			"-device", "tpm-tis,tpmdev=tpm0",
		)
	}
	if spec.Network == "nat" {
		args = append(args,
			"-netdev", "user,id=net0,net=192.168.127.0/24,host=192.168.127.254,dhcpstart=192.168.127.2",
			"-device", "virtio-net-pci,netdev=net0",
		)
	}
	args = append(args, "-rtc", "base=localtime")
	return args
}

type qemuWindowsMachine struct {
	spec hypervisor.Spec
	cfg  hypervisor.KVMWindowsConfig

	serial  string
	qmpPath string
	logPath string

	mu            sync.Mutex
	started       bool
	stopped       bool
	cmd           *exec.Cmd
	swtpmCmd      *exec.Cmd
	swtpmSock     string
	logFile       *os.File
	stopInitiated bool

	doneCh   chan struct{}
	stopDone chan struct{}
	resultMu sync.Mutex
	runErr   error
}

func (m *qemuWindowsMachine) Start(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.started {
		return errors.New("kvm: machine already started")
	}
	for name, path := range map[string]string{
		"disk":     m.cfg.DiskPath,
		"EFI vars": m.cfg.EFIVarsPath,
		"firmware": m.cfg.FirmwareCodePath,
	} {
		if _, err := os.Stat(path); err != nil {
			return fmt.Errorf("kvm: %s: %w", name, err)
		}
	}
	if err := os.MkdirAll(m.spec.Directory, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(m.serial), 0o755); err != nil {
		return err
	}
	_ = os.Remove(m.qmpPath)
	logFile, err := os.OpenFile(m.logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("kvm: create qemu log: %w", err)
	}
	m.logFile = logFile
	cleanup := true
	defer func() {
		if cleanup {
			if m.swtpmCmd != nil && m.swtpmCmd.Process != nil {
				_ = m.swtpmCmd.Process.Kill()
				_, _ = m.swtpmCmd.Process.Wait()
				m.swtpmCmd = nil
			}
			if m.logFile != nil {
				_ = m.logFile.Close()
				m.logFile = nil
			}
		}
	}()

	if m.cfg.VTPM {
		if err := m.startSwtpmLocked(logFile); err != nil {
			return err
		}
	}
	cmd := exec.Command(m.cfg.QEMUPath, qemuWindowsArgs(m.spec)...)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.Stdin = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	m.cmd = cmd
	if err := cmd.Start(); err != nil {
		m.cmd = nil
		return fmt.Errorf("kvm: start qemu: %w", err)
	}
	go func() {
		err := cmd.Wait()
		m.resultMu.Lock()
		m.runErr = err
		m.resultMu.Unlock()
		close(m.doneCh)
	}()

	// Wait for QMP to come up, or fail fast if QEMU rejects the command line.
	deadline := time.NewTimer(15 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := os.Stat(m.qmpPath); err == nil {
			m.started = true
			cleanup = false
			return nil
		}
		select {
		case <-ctx.Done():
			m.killStartupLocked()
			return ctx.Err()
		case <-m.doneCh:
			m.cmd = nil
			return fmt.Errorf("kvm: qemu exited before start%s", m.logTailLocked())
		case <-deadline.C:
			m.killStartupLocked()
			return fmt.Errorf("kvm: qemu did not create its QMP socket within 15s%s", m.logTailLocked())
		case <-ticker.C:
		}
	}
}

func (m *qemuWindowsMachine) killStartupLocked() {
	if m.cmd != nil && m.cmd.Process != nil {
		_ = m.cmd.Process.Kill()
		<-m.doneCh
		m.cmd = nil
	}
}

func (m *qemuWindowsMachine) startSwtpmLocked(logFile *os.File) error {
	if err := os.MkdirAll(m.cfg.TPMStateDir, 0o755); err != nil {
		return err
	}
	sock := qemuTPMSocket(m.cfg)
	_ = os.Remove(sock)
	cmd := exec.Command(m.cfg.SwtpmPath,
		"socket",
		"--tpm2",
		"--tpmstate", "dir="+m.cfg.TPMStateDir,
		"--ctrl", "type=unixio,path="+sock,
		"--flags", "not-need-init",
		"--log", "level=1",
	)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.Stdin = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("kvm: start swtpm: %w", err)
	}
	m.swtpmCmd = cmd
	m.swtpmSock = sock
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(sock); err == nil {
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	return fmt.Errorf("kvm: swtpm did not create its control socket%s", m.logTailLocked())
}

func (m *qemuWindowsMachine) AgentConn(ctx context.Context, port uint32, timeout time.Duration) (net.Conn, error) {
	if port == 0 {
		port = defaultPort
	}
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	m.mu.Lock()
	started := m.started
	doneCh := m.doneCh
	m.mu.Unlock()
	if !started {
		return nil, errors.New("kvm: machine is not started")
	}
	deadline := time.Now().Add(timeout)
	var last error
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-doneCh:
			return nil, m.vmExitedError(port, last)
		default:
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			if last == nil {
				last = errors.New("timed out")
			}
			return nil, fmt.Errorf("kvm: guest agent on vsock port %d: %w%s", port, last, m.logTail())
		}
		attempt := 300 * time.Millisecond
		if remaining < attempt {
			attempt = remaining
		}
		attemptCtx, cancel := context.WithTimeout(ctx, attempt)
		conn, err := dialHostVSock(attemptCtx, m.spec.KVM.GuestCID, port)
		cancel()
		if err == nil {
			return conn, nil
		}
		last = err
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-doneCh:
			return nil, m.vmExitedError(port, last)
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func (m *qemuWindowsMachine) vmExitedError(port uint32, last error) error {
	m.resultMu.Lock()
	runErr := m.runErr
	m.resultMu.Unlock()
	if last != nil {
		return fmt.Errorf("kvm: VM exited while waiting for vsock port %d: %v%s", port, last, m.logTail())
	}
	if runErr != nil {
		return fmt.Errorf("kvm: VM exited while waiting for vsock port %d: %v%s", port, runErr, m.logTail())
	}
	return fmt.Errorf("kvm: VM exited while waiting for vsock port %d%s", port, m.logTail())
}

func (m *qemuWindowsMachine) State() string {
	m.mu.Lock()
	started, stopped, doneCh := m.started, m.stopped, m.doneCh
	m.mu.Unlock()
	if !started || stopped {
		return "stopped"
	}
	select {
	case <-doneCh:
		return "stopped"
	default:
		return "running"
	}
}

func (m *qemuWindowsMachine) Stop(ctx context.Context) error {
	m.mu.Lock()
	if !m.started {
		m.stopped = true
		m.mu.Unlock()
		return nil
	}
	m.stopped = true
	if !m.stopInitiated {
		m.stopInitiated = true
		go m.shutdown()
	}
	stopDone := m.stopDone
	m.mu.Unlock()
	select {
	case <-stopDone:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (m *qemuWindowsMachine) Close() error {
	return m.Stop(context.Background())
}

func (m *qemuWindowsMachine) shutdown() {
	_ = qmpQuit(m.qmpPath)
	select {
	case <-m.doneCh:
	case <-time.After(10 * time.Second):
		if m.cmd != nil && m.cmd.Process != nil {
			_ = m.cmd.Process.Signal(syscall.SIGTERM)
		}
		select {
		case <-m.doneCh:
		case <-time.After(3 * time.Second):
			if m.cmd != nil && m.cmd.Process != nil {
				_ = m.cmd.Process.Kill()
			}
			<-m.doneCh
		}
	}
	m.mu.Lock()
	if m.swtpmCmd != nil && m.swtpmCmd.Process != nil {
		_ = m.swtpmCmd.Process.Signal(syscall.SIGTERM)
		done := make(chan struct{})
		go func(cmd *exec.Cmd) {
			_, _ = cmd.Process.Wait()
			close(done)
		}(m.swtpmCmd)
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			_ = m.swtpmCmd.Process.Kill()
			<-done
		}
		m.swtpmCmd = nil
	}
	if m.logFile != nil {
		_ = m.logFile.Close()
		m.logFile = nil
	}
	m.mu.Unlock()
	close(m.stopDone)
}

func (m *qemuWindowsMachine) logTail() string {
	parts := []string{}
	if tail := readTail(m.logPath, 4000); tail != "" {
		parts = append(parts, "qemu.log: "+tail)
	}
	if tail := readTail(m.serial, 2000); tail != "" {
		parts = append(parts, "serial.log: "+tail)
	}
	if len(parts) == 0 {
		return ""
	}
	return "; " + strings.Join(parts, "; ")
}

func (m *qemuWindowsMachine) logTailLocked() string {
	return m.logTail()
}

func readTail(path string, max int) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	if len(data) > max {
		data = data[len(data)-max:]
	}
	return strings.TrimSpace(string(data))
}

func qmpQuit(path string) error {
	conn, err := net.DialTimeout("unix", path, 2*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	reader := bufio.NewReader(conn)
	if _, err := reader.ReadBytes('\n'); err != nil {
		return err
	}
	if _, err := io.WriteString(conn, `{"execute":"qmp_capabilities"}`+"\n"); err != nil {
		return err
	}
	if _, err := reader.ReadBytes('\n'); err != nil {
		return err
	}
	_, err = io.WriteString(conn, `{"execute":"quit"}`+"\n")
	return err
}

// dialHostVSock connects a host process to the guest agent through the
// virtio-vsock device exposed by the kernel vhost-vsock transport.
func dialHostVSock(ctx context.Context, cid, port uint32) (net.Conn, error) {
	fd, err := unix.Socket(unix.AF_VSOCK, unix.SOCK_STREAM|unix.SOCK_CLOEXEC|unix.SOCK_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("vsock socket: %w", err)
	}
	closeOnError := true
	defer func() {
		if closeOnError {
			_ = unix.Close(fd)
		}
	}()
	err = unix.Connect(fd, &unix.SockaddrVM{CID: cid, Port: port})
	if err != nil && !errors.Is(err, unix.EINPROGRESS) && !errors.Is(err, unix.EAGAIN) {
		return nil, fmt.Errorf("vsock connect %d:%d: %w", cid, port, err)
	}
	if err != nil {
		fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLOUT}}
		for {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			n, pollErr := unix.Poll(fds, 50)
			if pollErr != nil {
				if errors.Is(pollErr, unix.EINTR) {
					continue
				}
				return nil, fmt.Errorf("vsock poll: %w", pollErr)
			}
			if n == 0 {
				continue
			}
			if fds[0].Revents&unix.POLLOUT != 0 {
				soErr, err := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_ERROR)
				if err != nil {
					return nil, err
				}
				if soErr != 0 {
					return nil, fmt.Errorf("vsock connect %d:%d: %w", cid, port, unix.Errno(soErr))
				}
				break
			}
			if fds[0].Revents&(unix.POLLERR|unix.POLLHUP|unix.POLLNVAL) != 0 {
				soErr, _ := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_ERROR)
				if soErr != 0 {
					return nil, fmt.Errorf("vsock connect %d:%d: %w", cid, port, unix.Errno(soErr))
				}
				return nil, errors.New("vsock connect failed")
			}
		}
	}
	if err := unix.SetNonblock(fd, false); err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), "paca-host-vsock")
	if file == nil {
		return nil, errors.New("vsock connection descriptor")
	}
	closeOnError = false
	return &hostVSockConn{file: file, cid: cid, port: port}, nil
}

type hostVSockConn struct {
	file *os.File
	cid  uint32
	port uint32
}

func (c *hostVSockConn) Read(b []byte) (int, error)  { return c.file.Read(b) }
func (c *hostVSockConn) Write(b []byte) (int, error) { return c.file.Write(b) }
func (c *hostVSockConn) Close() error                { return c.file.Close() }
func (c *hostVSockConn) LocalAddr() net.Addr {
	return hostVSockAddr{cid: unix.VMADDR_CID_HOST, port: 0}
}
func (c *hostVSockConn) RemoteAddr() net.Addr {
	return hostVSockAddr{cid: c.cid, port: c.port}
}
func (c *hostVSockConn) SetDeadline(t time.Time) error {
	if err := c.SetReadDeadline(t); err != nil {
		return err
	}
	return c.SetWriteDeadline(t)
}
func (c *hostVSockConn) SetReadDeadline(t time.Time) error {
	return setHostVSockTimeout(c.file, unix.SO_RCVTIMEO, t)
}
func (c *hostVSockConn) SetWriteDeadline(t time.Time) error {
	return setHostVSockTimeout(c.file, unix.SO_SNDTIMEO, t)
}

func setHostVSockTimeout(file *os.File, option int, deadline time.Time) error {
	tv := unix.Timeval{}
	if !deadline.IsZero() {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			remaining = time.Microsecond
		}
		tv = unix.NsecToTimeval(remaining.Nanoseconds())
	}
	return unix.SetsockoptTimeval(int(file.Fd()), unix.SOL_SOCKET, option, &tv)
}

type hostVSockAddr struct {
	cid  uint32
	port uint32
}

func (a hostVSockAddr) Network() string { return "vsock" }
func (a hostVSockAddr) String() string {
	return fmt.Sprintf("vsock://%d:%d", a.cid, a.port)
}
