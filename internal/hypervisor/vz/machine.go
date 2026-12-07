//go:build darwin && cgo

package vz

import (
	"context"
	"fmt"
	"net"
	"time"

	"rodent.software/paca/internal/hypervisor"
)

// NewMachine returns a Virtualization.framework machine for spec.
func NewMachine(spec hypervisor.Spec) (hypervisor.Machine, error) {
	shares := make([]Share, 0, len(spec.Shares))
	for _, share := range spec.Shares {
		shares = append(shares, Share{
			HostPath: share.HostPath,
			Tag:      share.Tag,
			ReadOnly: share.ReadOnly,
		})
	}
	machine, err := New(Config{
		DiskPath:      spec.DiskPath,
		NVRAMPath:     spec.NVRAMPath,
		HardwareModel: spec.HardwareModel,
		ECID:          spec.ECID,
		CPUCount:      uint(spec.CPUCount),
		MemoryBytes:   spec.MemoryBytes,
		Network:       spec.Network,
		MACAddress:    spec.MACAddress,
		Shares:        shares,
		KernelPath:    spec.KernelPath,
		InitramfsPath: spec.InitramfsPath,
		KernelCmdline: spec.KernelCmdline,
		SerialLog:     spec.SerialLog,
	})
	if err != nil {
		return nil, err
	}
	return &machineAdapter{VM: machine}, nil
}

type machineAdapter struct {
	*VM
}

var _ hypervisor.GuestNetworkAcceptor = (*machineAdapter)(nil)

func (m *machineAdapter) AgentConn(ctx context.Context, port uint32, timeout time.Duration) (net.Conn, error) {
	deadline := time.Now().Add(timeout)
	var last error
	for time.Now().Before(deadline) {
		conn, err := m.Connect(ctx, port)
		if err == nil {
			return conn, nil
		}
		last = err
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
	if last == nil {
		last = fmt.Errorf("timed out")
	}
	return nil, fmt.Errorf("guest agent did not answer on vsock port %d: %w", port, last)
}

func (m *machineAdapter) State() string { return m.VM.State().String() }

// ListenGuest exposes guest-initiated vsock connections to the runtime.
func (m *machineAdapter) ListenGuest(ctx context.Context, port uint32) (net.Listener, error) {
	return m.VM.ListenGuest(ctx, port)
}

func (m *machineAdapter) Close() error {
	m.VM.Close()
	return nil
}
