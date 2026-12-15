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

	"rodent.software/paca/internal/hvsocket"
	"rodent.software/paca/internal/hypervisor"
)

// NewMachine returns an HCS machine for a Windows VHDX disk.
func NewMachine(spec hypervisor.Spec) (hypervisor.Machine, error) {
	if spec.Directory == "" {
		return nil, errors.New("hcs: run directory is required")
	}
	if spec.DiskPath == "" {
		return nil, errors.New("hcs: disk path is required")
	}
	switch spec.Network {
	case "", "none":
		spec.Network = "none"
	case "nat":
		if spec.EndpointID == "" || spec.MACAddress == "" {
			return nil, errors.New("hcs: nat network requires an endpoint ID and MAC address")
		}
	default:
		return nil, fmt.Errorf("hcs: network %q is not supported; use none or nat", spec.Network)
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
	return &machine{
		spec:  spec,
		id:    id,
		owner: defaultOwner,
		state: "created",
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

	mu        sync.Mutex
	system    *hcsSystemHandle
	runtimeID string
	state     string
	started   bool
	stopped   bool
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
	if _, err := os.Stat(m.spec.DiskPath); err != nil {
		return fmt.Errorf("hcs: disk: %w", err)
	}
	if err := os.MkdirAll(m.spec.Directory, 0o755); err != nil {
		return err
	}
	opts := Options{
		ID:               m.id,
		Owner:            m.owner,
		DiskPath:         m.spec.DiskPath,
		MemoryMiB:        m.spec.MemoryBytes >> 20,
		CPUs:             uint32(m.spec.CPUCount),
		EndpointID:       m.spec.EndpointID,
		MACAddress:       m.spec.MACAddress,
		Shares:           m.spec.Shares,
		RestoreStatePath: m.spec.RestoreStatePath,
		EnableTPM:        m.spec.EnableTPM,
		GuestStatePath:   m.spec.GuestStatePath,
		RuntimeStatePath: m.spec.RuntimeStatePath,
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

func (m *machine) AgentConn(ctx context.Context, _ uint32, timeout time.Duration) (net.Conn, error) {
	m.mu.Lock()
	runtimeID := m.runtimeID
	m.mu.Unlock()
	if runtimeID == "" {
		return nil, errors.New("hcs: machine has no runtime ID")
	}
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	deadline := time.Now().Add(timeout)
	var lastErr error
	for {
		if err := ctx.Err(); err != nil {
			if lastErr != nil {
				return nil, fmt.Errorf("guest agent did not answer: %w", lastErr)
			}
			return nil, err
		}
		attemptCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		conn, err := hvsocket.Dial(attemptCtx, runtimeID)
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
	m.system = nil
	m.stopped = true
	m.state = "stopped"
	m.mu.Unlock()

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
	m.system = nil
	if !m.stopped {
		m.stopped = true
		m.state = "stopped"
	}
	m.mu.Unlock()
	if system == nil {
		return nil
	}
	return system.close()
}

var _ hypervisor.Machine = (*machine)(nil)
