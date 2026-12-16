//go:build linux && (amd64 || arm64)

// Package kvm boots Linux guests directly on /dev/kvm with a small in-process
// VMM. The same virtio-mmio device model is used on amd64 (virtio-mmio on the
// kernel command line plus an MP table) and arm64 (device-tree discovery plus
// PSCI and GICv3).
package kvm

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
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

// NewMachine returns a direct-KVM machine for spec.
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
	if spec.CPUCount > maxDirectCPUs {
		return nil, fmt.Errorf("kvm: %d vCPUs exceeds the direct-KVM limit of %d", spec.CPUCount, maxDirectCPUs)
	}
	if spec.MemoryBytes == 0 {
		spec.MemoryBytes = 512 << 20
	}
	if spec.MemoryBytes > maxGuestMemory {
		return nil, fmt.Errorf("kvm: guest memory %d bytes exceeds the %d GiB direct-KVM limit", spec.MemoryBytes, maxGuestMemory>>30)
	}
	if spec.GuestCID == 0 {
		// Each `paca run` is a separate host process, so a process-local
		// counter would give every concurrent guest CID 3. Pick a random CID
		// instead, or honor PACA_GUEST_CID for deterministic tests.
		if env := os.Getenv("PACA_GUEST_CID"); env != "" {
			if value, err := strconv.ParseUint(env, 10, 32); err == nil && value >= 3 && value <= maxGuestCID {
				spec.GuestCID = uint32(value)
			}
		}
		if spec.GuestCID == 0 {
			spec.GuestCID = randomGuestCID()
		}
	}
	if _, _, _, _, err := directDeviceLayout(len(spec.Shares), spec.ScratchDiskPath != ""); err != nil {
		return nil, err
	}
	for _, share := range spec.Shares {
		if share.Tag == "" || share.HostPath == "" {
			return nil, errors.New("kvm: share needs a tag and host path")
		}
	}
	return &machine{spec: spec}, nil
}

func directDeviceLayout(shareCount int, hasDisk bool) (fsBases []uint64, fsIRQs []uint32, diskBase uint64, diskIRQ uint32, err error) {
	nextIRQ := uint32(directFSIRQBase)
	for i := 0; i < shareCount; i++ {
		if nextIRQ > directMaxIRQ {
			return nil, nil, 0, 0, fmt.Errorf("kvm: too many virtio-fs shares for the %d-IRQ device layout", directMaxIRQ-directFSIRQBase+1)
		}
		fsBases = append(fsBases, directFSBase+uint64(i)*0x1000)
		fsIRQs = append(fsIRQs, nextIRQ)
		nextIRQ++
	}
	if hasDisk {
		if nextIRQ > directMaxIRQ {
			return nil, nil, 0, 0, fmt.Errorf("kvm: too many shares to attach the scratch disk (IRQ limit %d)", directMaxIRQ)
		}
		diskBase = directFSBase + uint64(shareCount)*0x1000
		diskIRQ = nextIRQ
	}
	return fsBases, fsIRQs, diskBase, diskIRQ, nil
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

	mu       sync.Mutex
	started  bool
	stopped  bool
	vsock    *vsockDevice
	stopCh   chan struct{}
	stopOnce sync.Once
	readyCh  chan *vsockDevice
	doneCh   chan struct{}

	resultMu sync.Mutex
	runErr   error
	childErr error
	result   bootResult

	serialFile *os.File
	children   []*child
	sockets    []string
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
	m.serial = m.spec.SerialLog
	if m.serial == "" {
		m.serial = filepath.Join(m.spec.Directory, "serial.log")
	}
	serialFile, err := os.Create(m.serial)
	if err != nil {
		return fmt.Errorf("kvm: create serial log: %w", err)
	}
	m.serialFile = serialFile
	cleanup := true
	defer func() {
		if cleanup {
			m.stopChildrenLocked()
			m.removeSocketsLocked()
			if m.serialFile != nil {
				_ = m.serialFile.Close()
				m.serialFile = nil
			}
		}
	}()

	fsConfigs, err := m.startSharesLocked()
	if err != nil {
		return err
	}
	fsBases, fsIRQs, diskBase, diskIRQ, err := directDeviceLayout(len(fsConfigs), m.spec.ScratchDiskPath != "")
	if err != nil {
		return err
	}
	for i := range fsConfigs {
		fsConfigs[i].Base = fsBases[i]
		fsConfigs[i].IRQ = fsIRQs[i]
	}

	cmdline := appendDeviceBootArgs(m.spec.KernelCmdline, fsConfigs, diskBase, diskIRQ)

	m.readyCh = make(chan *vsockDevice, 1)
	m.doneCh = make(chan struct{})
	m.stopCh = make(chan struct{})
	for _, c := range m.children {
		go m.watchChild(c)
	}
	cfg := bootConfig{
		KernelPath:   m.spec.KernelPath,
		InitrdPath:   m.spec.InitramfsPath,
		Cmdline:      cmdline,
		MemoryBytes:  m.spec.MemoryBytes,
		CPUs:         m.spec.CPUCount,
		Serial:       serialFile,
		StopCh:       m.stopCh,
		Ready:        m.readyCh,
		VsockEnabled: true,
		VsockCID:     uint64(m.spec.GuestCID),
		VsockBase:    directVsockBase,
		VsockIRQ:     directVsockIRQ,
		FSConfigs:    fsConfigs,
		DiskPath:     m.spec.ScratchDiskPath,
		DiskBase:     diskBase,
		DiskIRQ:      diskIRQ,
	}
	go func() {
		res, err := runBareKVM(cfg)
		m.resultMu.Lock()
		m.result = res
		m.runErr = err
		m.resultMu.Unlock()
		close(m.doneCh)
	}()

	select {
	case dev := <-m.readyCh:
		m.vsock = dev
		m.started = true
		cleanup = false
		return nil
	case <-m.doneCh:
		m.resultMu.Lock()
		runErr := m.runErr
		childErr := m.childErr
		result := m.result
		m.resultMu.Unlock()
		if runErr != nil {
			return fmt.Errorf("kvm: VM exited before start: %w%s", runErr, m.serialTail())
		}
		if childErr != nil {
			return fmt.Errorf("kvm: VM exited before start: %w%s", childErr, m.serialTail())
		}
		return fmt.Errorf("kvm: VM exited before start (%s)%s", result.ExitReason, m.serialTail())
	case <-ctx.Done():
		m.stopOnce.Do(func() { close(m.stopCh) })
		<-m.doneCh
		return ctx.Err()
	}
}

func (m *machine) startSharesLocked() ([]fsConfig, error) {
	if len(m.spec.Shares) == 0 {
		return nil, nil
	}
	binary := m.spec.VirtioFSDPath
	if binary == "" {
		binary = "virtiofsd"
	}
	resolved, err := resolveVirtioFSD(binary)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(m.spec.Shares))
	var configs []fsConfig
	for _, share := range m.spec.Shares {
		if share.Tag == "" || share.HostPath == "" {
			return nil, errors.New("kvm: share needs a tag and host path")
		}
		if seen[share.Tag] {
			return nil, fmt.Errorf("kvm: duplicate share tag %q", share.Tag)
		}
		seen[share.Tag] = true
		socket := filepath.Join(m.spec.Directory, "virtiofsd-"+sanitize(share.Tag)+".sock")
		_ = os.Remove(socket)
		logPath := filepath.Join(m.spec.Directory, "virtiofsd-"+sanitize(share.Tag)+".log")
		child, err := startVirtioFSD(resolved, share, socket, logPath)
		if err != nil {
			return nil, err
		}
		m.children = append(m.children, child)
		m.sockets = append(m.sockets, socket)
		configs = append(configs, fsConfig{
			SharedDir:  share.HostPath,
			Tag:        share.Tag,
			ReadOnly:   share.ReadOnly,
			SocketPath: socket,
		})
	}
	return configs, nil
}

func (m *machine) AgentConn(ctx context.Context, port uint32, timeout time.Duration) (net.Conn, error) {
	if port == 0 {
		port = defaultPort
	}
	m.mu.Lock()
	dev := m.vsock
	started := m.started
	doneCh := m.doneCh
	m.mu.Unlock()
	if !started || dev == nil {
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
			return nil, fmt.Errorf("kvm: guest agent on vsock port %d: %w%s", port, last, m.serialTail())
		}
		attempt := 300 * time.Millisecond
		if remaining < attempt {
			attempt = remaining
		}
		attemptCtx, cancel := context.WithTimeout(ctx, attempt)
		conn, err := dev.DialGuest(attemptCtx, port)
		cancel()
		if err == nil {
			return conn, nil
		}
		last = err
		if errors.Is(err, net.ErrClosed) {
			select {
			case <-doneCh:
				return nil, m.vmExitedError(port, last)
			default:
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-doneCh:
			return nil, m.vmExitedError(port, last)
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func (m *machine) watchChild(c *child) {
	<-c.done
	m.mu.Lock()
	stopped := m.stopped
	m.mu.Unlock()
	if stopped {
		return
	}
	detail := "exited unexpectedly"
	if c.err != nil {
		detail = c.err.Error()
	}
	err := fmt.Errorf("kvm: %s %s", c.name, detail)
	m.resultMu.Lock()
	if m.childErr == nil {
		m.childErr = err
	}
	m.resultMu.Unlock()
	m.stopOnce.Do(func() { close(m.stopCh) })
}

func (m *machine) vmExitedError(port uint32, last error) error {
	m.resultMu.Lock()
	runErr := m.runErr
	childErr := m.childErr
	result := m.result
	m.resultMu.Unlock()
	if runErr != nil {
		return fmt.Errorf("kvm: VM exited while waiting for vsock port %d: %w%s", port, runErr, m.serialTail())
	}
	if childErr != nil {
		return fmt.Errorf("kvm: VM stopped while waiting for vsock port %d: %w%s", port, childErr, m.serialTail())
	}
	if last != nil {
		return fmt.Errorf("kvm: VM exited while waiting for vsock port %d (%s): %v%s", port, result.ExitReason, last, m.serialTail())
	}
	return fmt.Errorf("kvm: VM exited while waiting for vsock port %d (%s)%s", port, result.ExitReason, m.serialTail())
}

func (m *machine) ListenGuest(ctx context.Context, port uint32) (net.Listener, error) {
	m.mu.Lock()
	dev := m.vsock
	started := m.started
	m.mu.Unlock()
	if !started || dev == nil {
		return nil, errors.New("kvm: machine is not started")
	}
	return dev.ListenGuest(ctx, port)
}

func (m *machine) State() string {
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

func (m *machine) Stop(ctx context.Context) error {
	m.mu.Lock()
	stopCh := m.stopCh
	doneCh := m.doneCh
	started := m.started
	m.stopped = true
	m.mu.Unlock()
	if !started && stopCh == nil {
		return nil
	}
	m.stopOnce.Do(func() {
		if stopCh != nil {
			close(stopCh)
		}
	})
	if doneCh != nil {
		select {
		case <-doneCh:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	m.mu.Lock()
	m.stopChildrenLocked()
	m.removeSocketsLocked()
	if m.serialFile != nil {
		_ = m.serialFile.Close()
		m.serialFile = nil
	}
	m.mu.Unlock()
	return nil
}

func (m *machine) Close() error {
	return m.Stop(context.Background())
}

func (m *machine) stopChildrenLocked() {
	for _, c := range m.children {
		c.stop()
	}
	m.children = nil
}

func (m *machine) removeSocketsLocked() {
	for _, socket := range m.sockets {
		_ = os.Remove(socket)
	}
	m.sockets = nil
}

func (m *machine) serialTail() string {
	path := m.serial
	if path == "" {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	if len(data) > 4000 {
		data = data[len(data)-4000:]
	}
	if len(data) == 0 {
		return ""
	}
	return "; serial.log: " + strings.TrimSpace(string(data))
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
