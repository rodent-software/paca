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

// Spec describes one machine to boot. Common fields are shared by every
// backend; backend-specific configuration lives in the relevant nested struct.
type Spec struct {
	Directory   string
	CPUCount    int
	MemoryBytes uint64
	Network     string // "none" or "nat"
	Shares      []Share
	SerialLog   string

	// Linux configures a Linux kernel/initramfs guest (KVM, VZ Linux, HCS Linux).
	Linux *LinuxConfig
	// KVM configures direct-KVM-specific options.
	KVM *KVMConfig
	// VZ configures a macOS guest on Virtualization.framework.
	VZ *VZConfig
	// HCS configures a Windows or Linux guest on Hyper-V/HCS.
	HCS *HCSConfig
}

// LinuxConfig describes a Linux kernel/initramfs boot.
type LinuxConfig struct {
	KernelPath      string
	InitramfsPath   string
	KernelCmdline   string
	ScratchDiskPath string
}

// KVMConfig holds direct-KVM backend options.
type KVMConfig struct {
	GuestCID uint32
}

// VZConfig holds Virtualization.framework disk guest options.
type VZConfig struct {
	DiskPath      string
	NVRAMPath     string
	HardwareModel string
	ECID          string
	MACAddress    string
	// NetworkFD is the guest end of a connected datagram socketpair used by
	// the filehandle network attachment. It is only read when spec.Network is
	// "filehandle".
	NetworkFD int
	// Provisioning configures a freshly installed macOS guest's first boot.
	Provisioning *GuestProvisioning
}

// GuestProvisioning describes first-boot guest account setup for a freshly
// installed macOS image.
type GuestProvisioning struct {
	FullName string
	Username string
	Password string
}

// HCSConfig holds Hyper-V/HCS guest options.
type HCSConfig struct {
	DiskPath         string
	EndpointID       string
	MACAddress       string
	RestoreStatePath string
	EnableTPM        bool
	GuestStatePath   string
	RuntimeStatePath string
	// ISOPaths attaches ISO media to the primary SCSI controller as
	// optical drives (HCS attachment Type "Iso").
	ISOPaths []string
	// BootFromISO selects the first ISO attachment as the UEFI boot device.
	BootFromISO bool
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
// guest-initiated virtio-vsock connection directly.
type GuestNetworkAcceptor interface {
	ListenGuest(ctx context.Context, port uint32) (net.Listener, error)
}
