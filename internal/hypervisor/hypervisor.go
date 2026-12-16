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

// KVMConfig holds KVM backend options. Linux rootfs guests use the in-process
// direct KVM VMM; Windows disk guests on Linux use the host-provided QEMU
// compatibility backend described by Windows.
type KVMConfig struct {
	GuestCID uint32
	Windows  *KVMWindowsConfig
}

// KVMWindowsConfig describes a Windows disk guest booted through the KVM
// backend. The per-run disk is a qcow2 overlay (or raw image) and the EFI
// variable store is a writable per-run copy of the image or firmware template.
type KVMWindowsConfig struct {
	DiskPath         string
	DiskFormat       string // qcow2 or raw
	EFIVarsPath      string
	FirmwareCodePath string
	SecureBoot       bool
	VTPM             bool
	TPMStateDir      string
	QEMUPath         string
	SwtpmPath        string
}

// VZConfig holds Virtualization.framework disk guest options.
type VZConfig struct {
	DiskPath          string
	NVRAMPath         string
	GuestOS           string // darwin (default) or windows
	HardwareModel     string
	ECID              string
	MachineIdentifier string // base64 VZGenericMachineIdentifier (Windows)
	MACAddress        string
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
