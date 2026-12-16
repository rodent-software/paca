// Package hypervisor defines the small, backend-neutral machine contract.
//
// Hypervisor code owns boot, firmware, disks, networking and stop. Guest
// process semantics (exec, copy, users, shares) belong to the agent.
package hypervisor

import (
	"context"
	"net"
	"time"
)

// Share is one host directory exported to the guest.
type Share struct {
	HostPath string
	Tag      string
	ReadOnly bool
}

// Spec describes one machine to boot.
type Spec struct {
	Directory        string
	DiskPath         string
	NVRAMPath        string
	HardwareModel    string
	ECID             string
	MACAddress       string
	EndpointID       string
	CPUCount         int
	MemoryBytes      uint64
	Network          string // "none" or "nat"
	Shares           []Share
	SerialLog        string
	RestoreStatePath string
	// EnableTPM enables the HCS vTPM with prepared guest/runtime state files.
	EnableTPM        bool
	GuestStatePath   string
	RuntimeStatePath string

	// KVM fields. VZ ignores them.
	KernelPath      string
	InitramfsPath   string
	KernelCmdline   string
	ScratchDiskPath string
	VMMPath         string
	VirtioFSDPath   string
	GuestCID        uint32
}

// Machine is one booted (or bootable) guest.
type Machine interface {
	Start(ctx context.Context) error
	AgentConn(ctx context.Context, port uint32, timeout time.Duration) (net.Conn, error)
	State() string
	Stop(ctx context.Context) error
	Close() error
}

// GuestNetworkAcceptor is implemented by backends that can accept a
// guest-initiated virtio-vsock connection directly instead of through a VMM
// side-channel socket. VZ, the direct KVM backend and Cloud Hypervisor fallback
// can all use it; the Cloud Hypervisor fallback still exposes a unix socket.
type GuestNetworkAcceptor interface {
	ListenGuest(ctx context.Context, port uint32) (net.Listener, error)
}
