//go:build linux && !amd64 && !arm64

// Package kvm boots Linux guests with Cloud Hypervisor on /dev/kvm. This
// fallback implementation is used on Linux hosts without a direct VMM (not
// amd64 or arm64).
package kvm

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/binary"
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

	"rodent.software/paca/internal/hypervisor"
)

const (
	defaultPort = 1024
	maxGuestCID = 0xfffffffe
)

// NewMachine returns a Cloud Hypervisor machine for spec.
func NewMachine(spec hypervisor.Spec) (hypervisor.Machine, error) {
	if spec.Directory == "" {
		return nil, errors.New("kvm: run directory is required")
	}
	if spec.KernelPath == "" || spec.InitramfsPath == "" {
		return nil, errors.New("kvm: kernel and initramfs are required")
	}
	if spec.CPUCount <= 0 {
		spec.CPUCount = 2
	}
	if spec.MemoryBytes == 0 {
		spec.MemoryBytes = 512 << 20
	}
	if spec.GuestCID == 0 {
		// Each `paca run` is a separate host process, so a process-local
		// counter would give every concurrent guest CID 3. Pick a random CID
		// instead; vhost-vsock rejects a collision at CH start.
		if env := os.Getenv("PACA_GUEST_CID"); env != "" {
			if value, err := strconv.ParseUint(env, 10, 32); err == nil && value >= 3 && value <= maxGuestCID {
				spec.GuestCID = uint32(value)
			}
		}
		if spec.GuestCID == 0 {
			spec.GuestCID = randomGuestCID()
		}
	}
	return &machine{spec: spec}, nil
}

func randomGuestCID() uint32 {
	var raw [4]byte
	if _, err := rand.Read(raw[:]); err == nil {
		return binary.LittleEndian.Uint32(raw[:])%(maxGuestCID-3) + 3
	}
	return uint32(time.Now().UnixNano())%(maxGuestCID-3) + 3
}

type machine struct {
	spec   hypervisor.Spec
	serial string
	vsock  string

	mu       sync.Mutex
	started  bool
	stopped  bool
	vmm      *exec.Cmd
	vmmDone  chan struct{}
	vmmErr   error
	children []*child
}

type child struct {
	name string
	cmd  *exec.Cmd
	done chan struct{}
	err  error
	log  *os.File
}

func (m *machine) Start(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.started {
		return errors.New("kvm: machine already started")
	}
	if _, err := os.Stat(m.spec.KernelPath); err != nil {
		return fmt.Errorf("kvm: kernel: %w", err)
	}
	if _, err := os.Stat(m.spec.InitramfsPath); err != nil {
		return fmt.Errorf("kvm: initramfs: %w", err)
	}
	if err := os.MkdirAll(m.spec.Directory, 0o755); err != nil {
		return err
	}
	vmmPath := m.spec.VMMPath
	if vmmPath == "" {
		vmmPath = "cloud-hypervisor"
	}
	vmmPath, err := exec.LookPath(vmmPath)
	if err != nil {
		return fmt.Errorf("kvm: cloud-hypervisor not found: %w", err)
	}
	m.serial = m.spec.SerialLog
	if m.serial == "" {
		m.serial = filepath.Join(m.spec.Directory, "serial.log")
	}
	m.vsock = filepath.Join(m.spec.Directory, "ch.vsock")
	_ = os.Remove(m.vsock)

	fsArgs, children, err := m.startShares()
	if err != nil {
		return err
	}
	m.children = children
	cleanup := true
	defer func() {
		if cleanup {
			m.stopChildren()
		}
	}()

	memory := fmt.Sprintf("size=%dM", m.spec.MemoryBytes>>20)
	if len(m.spec.Shares) > 0 {
		memory += ",shared=on"
	}
	args := []string{
		"--kernel", m.spec.KernelPath,
		"--initramfs", m.spec.InitramfsPath,
		"--cmdline", m.spec.KernelCmdline,
		"--cpus", "boot=" + strconv.Itoa(m.spec.CPUCount),
		"--memory", memory,
		"--serial", "file=" + m.serial,
		"--console", "off",
		"--vsock", fmt.Sprintf("cid=%d,socket=%s", m.spec.GuestCID, m.vsock),
	}
	args = append(args, fsArgs...)
	if m.spec.ScratchDiskPath != "" {
		args = append(args, "--disk", "path="+m.spec.ScratchDiskPath+",readonly=off,image_type=raw")
	}

	logPath := filepath.Join(m.spec.Directory, "cloud-hypervisor.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		return err
	}
	cmd := exec.Command(vmmPath, args...)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	if err := cmd.Start(); err != nil {
		logFile.Close()
		return fmt.Errorf("kvm: start cloud-hypervisor: %w", err)
	}
	m.vmm = cmd
	m.vmmDone = make(chan struct{})
	go func() {
		m.vmmErr = cmd.Wait()
		close(m.vmmDone)
	}()
	m.children = append(m.children, &child{name: "cloud-hypervisor", cmd: cmd, done: m.vmmDone, log: logFile})
	m.started = true
	cleanup = false
	return nil
}

func (m *machine) startShares() ([]string, []*child, error) {
	if len(m.spec.Shares) == 0 {
		return nil, nil, nil
	}
	binary := m.spec.VirtioFSDPath
	if binary == "" {
		binary = "virtiofsd"
	}
	resolved, err := resolveVirtioFSD(binary)
	if err != nil {
		return nil, nil, err
	}
	var args []string
	var children []*child
	for _, share := range m.spec.Shares {
		if share.Tag == "" || share.HostPath == "" {
			return nil, children, errors.New("kvm: share needs a tag and host path")
		}
		socket := filepath.Join(m.spec.Directory, "virtiofsd-"+sanitize(share.Tag)+".sock")
		_ = os.Remove(socket)
		child, err := startVirtioFSD(resolved, share, socket, filepath.Join(m.spec.Directory, "virtiofsd-"+sanitize(share.Tag)+".log"))
		if err != nil {
			return nil, children, err
		}
		children = append(children, child)
		args = append(args, "--fs", "tag="+share.Tag+",socket="+socket)
	}
	return args, children, nil
}

func resolveVirtioFSD(name string) (string, error) {
	if path, err := exec.LookPath(name); err == nil {
		return path, nil
	}
	for _, path := range []string{"/usr/libexec/virtiofsd", "/usr/lib/qemu/virtiofsd"} {
		if _, err := os.Stat(path); err == nil {
			return path, nil
		}
	}
	return "", fmt.Errorf("kvm: virtiofsd not found (%s)", name)
}

func startVirtioFSD(binary string, share hypervisor.Share, socket, logPath string) (*child, error) {
	logFile, err := os.Create(logPath)
	if err != nil {
		return nil, err
	}
	args := []string{
		"--socket-path", socket,
		"--shared-dir", share.HostPath,
		"--cache=auto",
		"--sandbox=none",
		"--xattr",
	}
	if share.ReadOnly {
		args = append(args, "--readonly")
	}
	cmd := exec.Command(binary, args...)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	if err := cmd.Start(); err != nil {
		logFile.Close()
		return nil, fmt.Errorf("kvm: start virtiofsd: %w", err)
	}
	c := &child{name: "virtiofsd", cmd: cmd, done: make(chan struct{}), log: logFile}
	go func() {
		c.err = cmd.Wait()
		close(c.done)
	}()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(socket); err == nil {
			return c, nil
		}
		select {
		case <-c.done:
			c.stop()
			return nil, fmt.Errorf("kvm: virtiofsd exited: %v", c.err)
		default:
		}
		if time.Now().After(deadline) {
			c.stop()
			return nil, fmt.Errorf("kvm: virtiofsd socket %s did not appear", socket)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (m *machine) AgentConn(ctx context.Context, port uint32, timeout time.Duration) (net.Conn, error) {
	if port == 0 {
		port = defaultPort
	}
	deadline := time.Now().Add(timeout)
	var last error
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-m.vmmDone:
			return nil, fmt.Errorf("kvm: cloud-hypervisor exited: %v%s", m.vmmErr, m.logTail())
		default:
		}
		conn, err := dialVsock(m.vsock, port, 2*time.Second)
		if err == nil {
			return conn, nil
		}
		last = err
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("kvm: guest agent on vsock port %d: %w%s", port, last, m.logTail())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (m *machine) State() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.started || m.stopped {
		return "stopped"
	}
	select {
	case <-m.vmmDone:
		return "stopped"
	default:
		return "running"
	}
}

func (m *machine) Stop(context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopped {
		return nil
	}
	m.stopped = true
	if m.vmm != nil {
		stopProcess(m.vmm, m.vmmDone)
	}
	for _, c := range m.children {
		if c.cmd == m.vmm {
			continue
		}
		c.stop()
	}
	_ = os.Remove(m.vsock)
	for _, share := range m.spec.Shares {
		_ = os.Remove(filepath.Join(m.spec.Directory, "virtiofsd-"+sanitize(share.Tag)+".sock"))
	}
	return nil
}

func (m *machine) Close() error {
	return m.Stop(context.Background())
}

func (m *machine) stopChildren() {
	for _, c := range m.children {
		c.stop()
	}
}

func (c *child) stop() {
	if c == nil {
		return
	}
	stopProcess(c.cmd, c.done)
	if c.log != nil {
		_ = c.log.Close()
		c.log = nil
	}
}

func stopProcess(cmd *exec.Cmd, done <-chan struct{}) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	select {
	case <-done:
		return
	default:
	}
	_ = cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-done:
		return
	case <-time.After(2 * time.Second):
	}
	_ = cmd.Process.Kill()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
}

func (m *machine) logTail() string {
	data, err := os.ReadFile(filepath.Join(m.spec.Directory, "cloud-hypervisor.log"))
	if err != nil {
		return ""
	}
	if len(data) > 4000 {
		data = data[len(data)-4000:]
	}
	if len(data) == 0 {
		return ""
	}
	return "; cloud-hypervisor.log: " + strings.TrimSpace(string(data))
}

func sanitize(tag string) string {
	var b strings.Builder
	for _, r := range tag {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	if b.Len() == 0 {
		return "share"
	}
	return b.String()
}

func dialVsock(socket string, port uint32, timeout time.Duration) (net.Conn, error) {
	conn, err := net.DialTimeout("unix", socket, timeout)
	if err != nil {
		return nil, err
	}
	if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
		conn.Close()
		return nil, err
	}
	if _, err := fmt.Fprintf(conn, "CONNECT %d\n", port); err != nil {
		conn.Close()
		return nil, err
	}
	reader := bufio.NewReader(conn)
	line, err := reader.ReadString('\n')
	if err != nil {
		conn.Close()
		return nil, err
	}
	if !strings.HasPrefix(line, "OK ") {
		conn.Close()
		return nil, fmt.Errorf("vsock CONNECT: %s", strings.TrimSpace(line))
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		conn.Close()
		return nil, err
	}
	return &vsockConn{Conn: conn, reader: reader}, nil
}

// vsockConn preserves bytes the CONNECT handshake buffered after the OK line.
type vsockConn struct {
	net.Conn
	reader *bufio.Reader
}

func (c *vsockConn) Read(p []byte) (int, error) { return c.reader.Read(p) }

var _ io.Reader = (*vsockConn)(nil)
