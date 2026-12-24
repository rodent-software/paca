//go:build windows

// Package hcs boots Windows guests through the Host Compute System API.
package hcs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Microsoft/go-winio/pkg/guid"

	"rodent.software/paca/internal/hvsocket"
	"rodent.software/paca/internal/hypervisor"
)

// NewMachine returns an HCS machine for a Windows VHDX disk or a Linux guest
// booted with a direct kernel and initramfs.
func NewMachine(spec hypervisor.Spec) (hypervisor.Machine, error) {
	if spec.Directory == "" {
		return nil, errors.New("hcs: run directory is required")
	}
	hcsConfig := spec.HCS
	if hcsConfig == nil {
		hcsConfig = &hypervisor.HCSConfig{}
	}
	spec.HCS = hcsConfig
	linux := spec.Linux != nil
	if linux {
		if hcsConfig.DiskPath != "" {
			return nil, errors.New("hcs: Linux guests use a kernel and initramfs, not a disk")
		}
		if hcsConfig.EnableTPM {
			return nil, errors.New("hcs: vTPM is not supported for Linux guests")
		}
	} else if hcsConfig.DiskPath == "" {
		return nil, errors.New("hcs: disk path is required")
	}
	switch spec.Network {
	case "", "none":
		spec.Network = "none"
	case "nat":
		if hcsConfig.EndpointID == "" || hcsConfig.MACAddress == "" {
			return nil, errors.New("hcs: nat network requires an endpoint ID and MAC address")
		}
	default:
		return nil, fmt.Errorf("hcs: network %q is not supported; use none or nat", spec.Network)
	}
	if linux && len(spec.Shares) == 0 {
		return nil, errors.New("hcs: Linux guests need at least one Plan9 share")
	}
	for _, share := range spec.Shares {
		if share.Tag != "" && (share.Tag == "." || share.Tag == ".." || strings.ContainsAny(share.Tag, "/\\:\x00")) {
			return nil, fmt.Errorf("hcs: invalid Plan9 share name %q", share.Tag)
		}
	}
	if spec.CPUCount <= 0 {
		spec.CPUCount = defaultCPUCount
	}
	if spec.MemoryBytes == 0 {
		spec.MemoryBytes = uint64(defaultMemoryMiB) << 20
	}
	if spec.MemoryBytes&((1<<20)-1) != 0 {
		return nil, errors.New("hcs: memory must be a whole number of MiB")
	}
	base := filepath.Base(spec.Directory)
	if base == "" || base == "." || base == string(filepath.Separator) {
		base = "run"
	}
	id := "paca-" + sanitizeID(base) + "-" + fmt.Sprintf("%d-%d", os.Getpid(), time.Now().UnixNano())
	if linux {
		// HCS Linux compute systems require a GUID ID; the guest RuntimeId is
		// this GUID and the host addresses AF_VSOCK through it.
		generated, err := guid.NewV4()
		if err != nil {
			return nil, fmt.Errorf("hcs: generate Linux compute system id: %w", err)
		}
		id = generated.String()
	}
	return &machine{
		spec:  spec,
		id:    id,
		owner: defaultOwner,
		state: "created",
		linux: linux,
	}, nil
}

func sanitizeID(value string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(value) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "run"
	}
	if len(out) > 32 {
		out = out[:32]
	}
	return out
}

type machine struct {
	spec  hypervisor.Spec
	id    string
	owner string
	linux bool

	mu        sync.Mutex
	system    *hcsSystemHandle
	runtimeID string
	state     string
	started   bool
	stopped   bool
	startedAt time.Time

	serial *serialCapture
}

func (m *machine) Start(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.started {
		return errors.New("hcs: machine already started")
	}
	var linuxCfg hypervisor.LinuxConfig
	if m.spec.Linux != nil {
		linuxCfg = *m.spec.Linux
	}
	hcsCfg := hypervisor.HCSConfig{}
	if m.spec.HCS != nil {
		hcsCfg = *m.spec.HCS
	}
	if m.linux {
		if _, err := os.Stat(linuxCfg.KernelPath); err != nil {
			return fmt.Errorf("hcs: Linux kernel: %w", err)
		}
		if linuxCfg.InitramfsPath != "" {
			if _, err := os.Stat(linuxCfg.InitramfsPath); err != nil {
				return fmt.Errorf("hcs: Linux initramfs: %w", err)
			}
		}
		for _, share := range m.spec.Shares {
			info, err := os.Stat(share.HostPath)
			if err != nil {
				return fmt.Errorf("hcs: Plan9 share %s: %w", share.HostPath, err)
			}
			if !info.IsDir() {
				return fmt.Errorf("hcs: Plan9 share %s is not a directory", share.HostPath)
			}
		}
		if linuxCfg.ScratchDiskPath != "" {
			info, err := os.Stat(linuxCfg.ScratchDiskPath)
			if err != nil {
				return fmt.Errorf("hcs: scratch disk: %w", err)
			}
			if info.IsDir() {
				return fmt.Errorf("hcs: scratch disk %s is a directory", linuxCfg.ScratchDiskPath)
			}
		}
	} else {
		if _, err := os.Stat(hcsCfg.DiskPath); err != nil {
			return fmt.Errorf("hcs: disk: %w", err)
		}
		for _, media := range hcsCfg.ISOPaths {
			info, err := os.Stat(media)
			if err != nil {
				return fmt.Errorf("hcs: ISO media: %w", err)
			}
			if info.IsDir() {
				return fmt.Errorf("hcs: ISO media %s is a directory", media)
			}
		}
	}
	if err := os.MkdirAll(m.spec.Directory, 0o755); err != nil {
		return err
	}
	serialPipe := ""
	if m.linux {
		serialPipe = `\\.\pipe\paca-linux-serial-` + m.id
	}
	opts := Options{
		ID:               m.id,
		Owner:            m.owner,
		DiskPath:         hcsCfg.DiskPath,
		MemoryMiB:        m.spec.MemoryBytes >> 20,
		CPUs:             uint32(m.spec.CPUCount),
		EndpointID:       hcsCfg.EndpointID,
		MACAddress:       hcsCfg.MACAddress,
		Shares:           m.spec.Shares,
		RestoreStatePath: hcsCfg.RestoreStatePath,
		EnableTPM:        hcsCfg.EnableTPM,
		GuestStatePath:   hcsCfg.GuestStatePath,
		RuntimeStatePath: hcsCfg.RuntimeStatePath,
		Linux:            m.linux,
		KernelPath:       linuxCfg.KernelPath,
		InitramfsPath:    linuxCfg.InitramfsPath,
		KernelCmdline:    linuxCfg.KernelCmdline,
		SerialPipe:       serialPipe,
		ScratchDiskPath:  linuxCfg.ScratchDiskPath,
		ISOPaths:         hcsCfg.ISOPaths,
		BootFromISO:      hcsCfg.BootFromISO,
	}
	opts.setDefaults()
	if err := opts.validate(); err != nil {
		return fmt.Errorf("hcs: %w", err)
	}
	if opts.EnableTPM {
		for _, path := range []string{opts.GuestStatePath, opts.RuntimeStatePath} {
			info, err := os.Stat(path)
			if err != nil {
				return fmt.Errorf("hcs: vTPM state file %s: %w", path, err)
			}
			if info.IsDir() {
				return fmt.Errorf("hcs: vTPM state file %s is a directory", path)
			}
			if err := hcsGrantVmAccess(m.id, path); err != nil {
				return fmt.Errorf("hcs: grant vTPM state access %s: %w", path, err)
			}
		}
	}
	cfgJSON, err := json.Marshal(buildConfig(opts))
	if err != nil {
		return fmt.Errorf("hcs: encode document: %w", err)
	}
	system, err := hcsCreate(m.id, string(cfgJSON))
	if err != nil {
		return fmt.Errorf("hcs: create: %w", err)
	}
	m.system = system
	cleanup := true
	defer func() {
		if cleanup {
			_ = system.terminate(30 * time.Second)
			_ = system.close()
			m.system = nil
			m.started = false
			m.stopped = true
			m.state = "stopped"
		}
	}()
	// The scratch VHDX is created by the host before the compute system exists, so
	// its default ACL does not include the VM worker account. Grant the guest
	// access the same way the vTPM state files are granted; without it HCS start
	// fails to open the attachment with 0x80070005.
	if m.linux && linuxCfg.ScratchDiskPath != "" {
		if err := hcsGrantVmAccess(m.id, linuxCfg.ScratchDiskPath); err != nil {
			return fmt.Errorf("hcs: grant scratch disk access %s: %w", linuxCfg.ScratchDiskPath, err)
		}
	}
	if !m.linux {
		accessPaths := append([]string{hcsCfg.DiskPath}, hcsCfg.ISOPaths...)
		for _, path := range accessPaths {
			if err := hcsGrantVmAccess(m.id, path); err != nil {
				return fmt.Errorf("hcs: grant guest access %s: %w", path, err)
			}
		}
	}

	startTimeout := 60 * time.Second
	if deadline, ok := ctx.Deadline(); ok {
		if remaining := time.Until(deadline); remaining > 0 && remaining < startTimeout {
			startTimeout = remaining
		}
	}
	if err := system.start(startTimeout); err != nil {
		return fmt.Errorf("hcs: start: %w", err)
	}
	runtimeID, err := waitForRuntimeID(system, 15*time.Second)
	if err != nil {
		return fmt.Errorf("hcs: %w", err)
	}
	m.runtimeID = runtimeID
	m.state = "running"
	m.started = true
	m.startedAt = time.Now()
	if m.linux && m.spec.SerialLog != "" {
		m.serial = startSerialCapture(serialPipe, m.spec.SerialLog)
	}
	cleanup = false
	return nil
}

func waitForRuntimeID(sys *hcsSystemHandle, timeout time.Duration) (string, error) {
	deadline := time.Now().Add(timeout)
	var lastErr error
	for time.Now().Before(deadline) {
		props, err := sys.properties()
		if err != nil {
			lastErr = err
		} else if props.RuntimeID != "" {
			return strings.ToLower(props.RuntimeID), nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	if lastErr != nil {
		return "", fmt.Errorf("read RuntimeId: %w", lastErr)
	}
	return "", errors.New("HCS properties did not include RuntimeId")
}

func (m *machine) AgentConn(ctx context.Context, port uint32, timeout time.Duration) (net.Conn, error) {
	m.mu.Lock()
	runtimeID := m.runtimeID
	startedAt := m.startedAt
	linux := m.linux
	m.mu.Unlock()
	if runtimeID == "" {
		return nil, errors.New("hcs: machine has no runtime ID")
	}
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	deadline := time.Now().Add(timeout)
	if linux && !startedAt.IsZero() {
		// Early hv_sock dials before the guest agent has bound its AF_VSOCK
		// listener stall for ~30 s and do not recover cleanly with short
		// retries. Wait for the agent's serial console "listening" line when
		// available, with a bounded fallback when serial capture is absent.
		if err := m.waitLinuxAgentListen(ctx, startedAt, 2*time.Second); err != nil {
			return nil, err
		}
	}
	if !linux {
		dialCtx, cancel := context.WithDeadline(ctx, deadline)
		defer cancel()
		conn, err := hvsocket.Dial(dialCtx, runtimeID)
		if err != nil {
			return nil, fmt.Errorf("guest agent did not answer within %s: %w", timeout, err)
		}
		return conn, nil
	}
	var lastErr error
	for {
		if err := ctx.Err(); err != nil {
			if lastErr != nil {
				return nil, fmt.Errorf("guest agent did not answer: %w", lastErr)
			}
			return nil, err
		}
		attemptCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		portValue := port
		if portValue == 0 {
			portValue = 1024
		}
		conn, err := hvsocket.DialVsock(attemptCtx, runtimeID, portValue)
		cancel()
		if err == nil {
			return conn, nil
		}
		lastErr = err
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("guest agent did not answer within %s: %w", timeout, lastErr)
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("guest agent did not answer: %w", lastErr)
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func (m *machine) waitLinuxAgentListen(ctx context.Context, startedAt time.Time, fallback time.Duration) error {
	deadline := startedAt.Add(fallback)
	if m.spec.SerialLog == "" {
		if wait := time.Until(deadline); wait > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(wait):
			}
		}
		return nil
	}
	for {
		if data, err := os.ReadFile(m.spec.SerialLog); err == nil && strings.Contains(string(data), "paca-agent: listening on") {
			return nil
		}
		if !time.Now().Before(deadline) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// ListenGuest accepts the guest paca-net connection over AF_VSOCK on a
// numeric host port. It is only available for Linux HCS guests.
func (m *machine) ListenGuest(ctx context.Context, port uint32) (net.Listener, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	started := m.started
	linux := m.linux
	runtimeID := m.runtimeID
	m.mu.Unlock()
	if !linux {
		return nil, errors.New("hcs: guest network is only supported for Linux guests")
	}
	if !started {
		return nil, errors.New("hcs: machine is not running")
	}
	if runtimeID == "" {
		return nil, errors.New("hcs: machine has no runtime ID")
	}
	listenerCtx, cancel := context.WithCancel(ctx)
	return &guestVsockListener{ctx: listenerCtx, cancel: cancel, runtimeID: runtimeID, port: port, done: make(chan struct{})}, nil
}

type guestVsockListener struct {
	ctx       context.Context
	cancel    context.CancelFunc
	runtimeID string
	port      uint32
	done      chan struct{}
	once      sync.Once
}

// Accept dials the guest's AF_VSOCK listener. The Linux guest registers the
// paca-net listener inside the VM, so the host initiates the connection using
// the compute-system RuntimeId, same as the agent channel.
func (l *guestVsockListener) Accept() (net.Conn, error) {
	conn, err := hvsocket.DialVsockRetry(l.ctx, l.runtimeID, l.port)
	if err != nil {
		if l.ctx.Err() != nil {
			return nil, net.ErrClosed
		}
		return nil, err
	}
	return conn, nil
}

func (l *guestVsockListener) Close() error {
	l.once.Do(func() {
		close(l.done)
		l.cancel()
	})
	return nil
}

func (l *guestVsockListener) Addr() net.Addr { return guestVsockAddr(l.port) }

type guestVsockAddr uint32

func (a guestVsockAddr) Network() string { return "vsock" }
func (a guestVsockAddr) String() string  { return fmt.Sprintf("vsock://%d", uint32(a)) }

func (m *machine) State() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state
}

// Pause pauses the running HCS compute system. HCS requires a paused guest
// before HcsSaveComputeSystem can save it.
func (m *machine) Pause(ctx context.Context, timeout time.Duration) error {
	m.mu.Lock()
	system := m.system
	m.mu.Unlock()
	if system == nil || m.stopped {
		return errors.New("hcs: machine is not running")
	}
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	return system.pause(timeout)
}

// Resume resumes a paused HCS compute system.
func (m *machine) Resume(ctx context.Context, timeout time.Duration) error {
	m.mu.Lock()
	system := m.system
	m.mu.Unlock()
	if system == nil || m.stopped {
		return errors.New("hcs: machine is not running")
	}
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	return system.resume(timeout)
}

// SaveState saves memory and device state to statePath using HCS ToFile
// save semantics. The machine must be paused first.
func (m *machine) SaveState(ctx context.Context, statePath string, timeout time.Duration) error {
	m.mu.Lock()
	system := m.system
	m.mu.Unlock()
	if system == nil || m.stopped {
		return errors.New("hcs: machine is not running")
	}
	if statePath == "" {
		return errors.New("hcs: save state path is empty")
	}
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	if deadline, ok := ctx.Deadline(); ok {
		if remaining := time.Until(deadline); remaining > 0 && remaining < timeout {
			timeout = remaining
		}
	}
	return system.save(statePath, timeout)
}

func (m *machine) Stop(ctx context.Context) error {
	m.mu.Lock()
	if m.stopped || m.system == nil {
		m.stopped = true
		m.state = "stopped"
		m.mu.Unlock()
		return nil
	}
	system := m.system
	id := m.id
	serial := m.serial
	m.serial = nil
	m.system = nil
	m.stopped = true
	m.state = "stopped"
	m.mu.Unlock()
	if serial != nil {
		serial.Close()
	}

	timeout := 30 * time.Second
	if deadline, ok := ctx.Deadline(); ok {
		if remaining := time.Until(deadline); remaining > 0 && remaining < timeout {
			timeout = remaining
		}
	}
	termErr := system.terminate(timeout)
	closeErr := system.close()
	goneErr := waitForSystemGone(id, timeout)
	if termErr != nil {
		return termErr
	}
	if closeErr != nil {
		return closeErr
	}
	return goneErr
}

func waitForSystemGone(id string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		systems, err := Enumerate()
		if err != nil {
			return err
		}
		found := false
		for _, item := range systems {
			if item.ID == id {
				found = true
				break
			}
		}
		if !found {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("HCS compute system %s still present after %s", id, timeout)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func (m *machine) Close() error {
	m.mu.Lock()
	system := m.system
	serial := m.serial
	m.serial = nil
	m.system = nil
	if !m.stopped {
		m.stopped = true
		m.state = "stopped"
	}
	m.mu.Unlock()
	if serial != nil {
		serial.Close()
	}
	if system == nil {
		return nil
	}
	return system.close()
}

var _ hypervisor.Machine = (*machine)(nil)
