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
	config := Config{
		CPUCount:    uint(spec.CPUCount),
		MemoryBytes: spec.MemoryBytes,
		Network:     spec.Network,
		Shares:      shares,
		SerialLog:   spec.SerialLog,
	}
	if spec.Linux != nil {
		config.KernelPath = spec.Linux.KernelPath
		config.InitramfsPath = spec.Linux.InitramfsPath
		config.KernelCmdline = spec.Linux.KernelCmdline
		config.DiskPath = spec.Linux.ScratchDiskPath
	}
	if spec.VZ != nil {
		if spec.VZ.DiskPath != "" {
			config.DiskPath = spec.VZ.DiskPath
		}
		config.NVRAMPath = spec.VZ.NVRAMPath
		config.HardwareModel = spec.VZ.HardwareModel
		config.ECID = spec.VZ.ECID
		config.MACAddress = spec.VZ.MACAddress
		config.NetworkFD = spec.VZ.NetworkFD
		if spec.VZ.Provisioning != nil {
			config.Provisioning = &Provisioning{
				FullName: spec.VZ.Provisioning.FullName,
				Username: spec.VZ.Provisioning.Username,
				Password: spec.VZ.Provisioning.Password,
			}
		}
	}
	machine, err := New(config)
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
		case <-time.After(50 * time.Millisecond):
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
