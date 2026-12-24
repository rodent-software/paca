//go:build darwin && cgo

// Package vz is Paca's own cgo bridge to Apple's Virtualization.framework.
//
// It deliberately has no third-party VZ binding: the Objective-C surface Paca
// needs lives in bridge.h and the Go API below is the only entry point the
// runtime uses.
package vz

/*
#cgo CFLAGS: -mmacosx-version-min=13 -x objective-c -fno-objc-arc
#cgo LDFLAGS: -framework Foundation -framework Virtualization
#include "bridge.h"
*/
import "C"

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"unsafe"
)

// State mirrors VZVirtualMachineState.
type State int

const (
	StateStopped State = iota
	StateRunning
	StatePaused
	StateError
	StateStarting
	StatePausing
	StateResuming
	StateStopping
	StateSaving
	StateRestoring
)

func (s State) String() string {
	switch s {
	case StateStopped:
		return "stopped"
	case StateRunning:
		return "running"
	case StatePaused:
		return "paused"
	case StateError:
		return "error"
	case StateStarting:
		return "starting"
	case StatePausing:
		return "pausing"
	case StateResuming:
		return "resuming"
	case StateStopping:
		return "stopping"
	case StateSaving:
		return "saving"
	case StateRestoring:
		return "restoring"
	default:
		return fmt.Sprintf("state(%d)", int(s))
	}
}

// Config is the macOS VM configuration Paca owns.
type Config struct {
	DiskPath      string
	NVRAMPath     string
	HardwareModel string // base64 data representation
	ECID          string // base64 machine identifier
	CPUCount      uint
	MemoryBytes   uint64
	Network       string // "none", "nat" or "filehandle"
	NetworkFD     int    // connected datagram socket end for "filehandle"
	MACAddress    string
	Shares        []Share

	// Linux guest fields. A non-empty KernelPath selects VZLinuxBootLoader
	// instead of VZMacOSBootLoader; DiskPath is then an optional scratch disk.
	KernelPath    string
	InitramfsPath string
	KernelCmdline string
	SerialLog     string

	// Provisioning configures the first boot of a freshly installed macOS
	// guest. It requires a host with the macOS 27 guest provisioning API.
	Provisioning *Provisioning
}

// Provisioning configures first-boot macOS guest setup.
type Provisioning struct {
	FullName string
	Username string
	Password string
}

// InstallMacOSOptions describe an IPSW installation into a raw disk.
type InstallMacOSOptions struct {
	RestoreImagePath string
	DiskPath         string
	NVRAMPath        string
	CPUCount         uint
	MemoryBytes      uint64
}

// InstallMacOSResult reports the identity and sizing chosen for the installed
// macOS guest.
type InstallMacOSResult struct {
	HardwareModel string
	ECID          string
	CPUCount      uint
	MemoryBytes   uint64
}

// Share is one host directory exported over virtiofs.
type Share struct {
	HostPath string `json:"host"`
	Tag      string `json:"tag"`
	ReadOnly bool   `json:"readOnly"`
}

// VM is one VZ virtual machine.
type VM struct {
	mu        sync.Mutex
	ptr       *C.PacaVZ
	provision *Provisioning
}

// New builds and validates a disk VM configuration.
func New(config Config) (*VM, error) {
	if config.KernelPath != "" {
		return NewLinux(config)
	}
	if config.DiskPath == "" || config.NVRAMPath == "" {
		return nil, errors.New("disk and NVRAM paths are required")
	}
	if config.Network == "" {
		config.Network = "none"
	}
	if config.Network != "none" && config.Network != "nat" && config.Network != "filehandle" {
		return nil, fmt.Errorf("network must be none, nat or filehandle, got %q", config.Network)
	}
	if config.Network == "filehandle" && config.NetworkFD < 0 {
		return nil, errors.New("filehandle network attachment needs a datagram socket descriptor")
	}
	disk := C.CString(config.DiskPath)
	nvram := C.CString(config.NVRAMPath)
	hardware := C.CString(config.HardwareModel)
	ecid := C.CString(config.ECID)
	network := C.CString(config.Network)
	mac := C.CString(config.MACAddress)
	if config.Shares == nil {
		config.Shares = []Share{}
	}
	shares, err := json.Marshal(config.Shares)
	if err != nil {
		return nil, err
	}
	sharesJSON := C.CString(string(shares))
	defer C.free(unsafe.Pointer(disk))
	defer C.free(unsafe.Pointer(nvram))
	defer C.free(unsafe.Pointer(hardware))
	defer C.free(unsafe.Pointer(ecid))
	defer C.free(unsafe.Pointer(network))
	defer C.free(unsafe.Pointer(mac))
	defer C.free(unsafe.Pointer(sharesJSON))

	enableGraphics := C.int(0)
	if config.Provisioning != nil {
		// First-boot macOS provisioning completes Setup Assistant; it needs a
		// display even though later boots and normal runs stay headless.
		enableGraphics = 1
	}
	var cErr *C.char
	ptr := C.paca_vz_create(disk, nvram, hardware, ecid,
		C.uint(config.CPUCount), C.ulonglong(config.MemoryBytes),
		network, C.int(config.NetworkFD), mac, sharesJSON, enableGraphics, &cErr)
	if ptr == nil {
		return nil, takeError(cErr)
	}
	vm := &VM{ptr: ptr}
	if config.Provisioning != nil {
		provisioning := *config.Provisioning
		vm.provision = &provisioning
	}
	return vm, nil
}

// NewLinux builds a Virtualization.framework VM booting a Linux kernel. It is
// the Linux-guest counterpart to New, which boots a macOS disk image.
func NewLinux(config Config) (*VM, error) {
	if config.KernelPath == "" {
		return nil, errors.New("kernel path is required for a Linux guest")
	}
	if config.Network == "" {
		config.Network = "none"
	}
	if config.Network != "none" && config.Network != "nat" {
		return nil, fmt.Errorf("network must be none or nat, got %q", config.Network)
	}
	if config.SerialLog != "" {
		file, err := os.OpenFile(config.SerialLog, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return nil, fmt.Errorf("serial log: %w", err)
		}
		file.Close()
	}
	kernel := C.CString(config.KernelPath)
	initramfs := C.CString(config.InitramfsPath)
	cmdline := C.CString(config.KernelCmdline)
	serial := C.CString(config.SerialLog)
	disk := C.CString(config.DiskPath)
	network := C.CString(config.Network)
	mac := C.CString(config.MACAddress)
	if config.Shares == nil {
		config.Shares = []Share{}
	}
	shares, err := json.Marshal(config.Shares)
	if err != nil {
		return nil, err
	}
	sharesJSON := C.CString(string(shares))
	defer C.free(unsafe.Pointer(kernel))
	defer C.free(unsafe.Pointer(initramfs))
	defer C.free(unsafe.Pointer(cmdline))
	defer C.free(unsafe.Pointer(serial))
	defer C.free(unsafe.Pointer(disk))
	defer C.free(unsafe.Pointer(network))
	defer C.free(unsafe.Pointer(mac))
	defer C.free(unsafe.Pointer(sharesJSON))

	var cErr *C.char
	ptr := C.paca_vz_create_linux(kernel, initramfs, cmdline, disk, serial,
		C.uint(config.CPUCount), C.ulonglong(config.MemoryBytes),
		network, mac, sharesJSON, &cErr)
	if ptr == nil {
		return nil, takeError(cErr)
	}
	return &VM{ptr: ptr}, nil
}

// InstallMacOS loads a local Apple restore image, creates the Mac platform
// identity and auxiliary storage, and installs macOS into diskPath synchronously.
// Context cancellation asks Virtualization.framework to cancel the install and
// waits for it to unwind before returning.
func InstallMacOS(ctx context.Context, options InstallMacOSOptions) (InstallMacOSResult, error) {
	if err := ctx.Err(); err != nil {
		return InstallMacOSResult{}, err
	}
	if options.RestoreImagePath == "" || options.DiskPath == "" || options.NVRAMPath == "" {
		return InstallMacOSResult{}, errors.New("restore image, disk and NVRAM paths are required")
	}
	restore := C.CString(options.RestoreImagePath)
	disk := C.CString(options.DiskPath)
	nvram := C.CString(options.NVRAMPath)
	defer C.free(unsafe.Pointer(restore))
	defer C.free(unsafe.Pointer(disk))
	defer C.free(unsafe.Pointer(nvram))

	type installOutcome struct {
		result InstallMacOSResult
		err    error
	}
	done := make(chan installOutcome, 1)
	go func() {
		var hardware, ecid *C.char
		var cpu C.uint
		var memory C.ulonglong
		var cErr *C.char
		if C.paca_vz_install_macos(restore, disk, nvram,
			C.uint(options.CPUCount), C.ulonglong(options.MemoryBytes),
			&hardware, &ecid, &cpu, &memory, &cErr) != 0 {
			done <- installOutcome{err: takeError(cErr)}
			return
		}
		result := InstallMacOSResult{
			CPUCount:    uint(cpu),
			MemoryBytes: uint64(memory),
		}
		if hardware != nil {
			result.HardwareModel = C.GoString(hardware)
			C.free(unsafe.Pointer(hardware))
		}
		if ecid != nil {
			result.ECID = C.GoString(ecid)
			C.free(unsafe.Pointer(ecid))
		}
		done <- installOutcome{result: result}
	}()

	select {
	case outcome := <-done:
		if outcome.err != nil {
			return InstallMacOSResult{}, outcome.err
		}
		if err := ctx.Err(); err != nil {
			return InstallMacOSResult{}, err
		}
		return outcome.result, nil
	case <-ctx.Done():
		C.paca_vz_cancel_macos_install()
		outcome := <-done
		if outcome.err != nil {
			return InstallMacOSResult{}, fmt.Errorf("%w (install: %v)", ctx.Err(), outcome.err)
		}
		return InstallMacOSResult{}, ctx.Err()
	}
}

// Start boots the VM. The underlying VZ operation is synchronous on the VZ
// queue; context cancellation only prevents starting a new call.
func (v *VM) Start(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	v.mu.Lock()
	ptr := v.ptr
	v.mu.Unlock()
	if ptr == nil {
		return errors.New("virtual machine is closed")
	}
	var cErr *C.char
	if v.provision != nil {
		fullName := C.CString(v.provision.FullName)
		username := C.CString(v.provision.Username)
		password := C.CString(v.provision.Password)
		defer C.free(unsafe.Pointer(fullName))
		defer C.free(unsafe.Pointer(username))
		defer C.free(unsafe.Pointer(password))
		if C.paca_vz_start_with_provisioning(ptr, fullName, username, password, &cErr) != 0 {
			return takeError(cErr)
		}
		return nil
	}
	if C.paca_vz_start(ptr, &cErr) != 0 {
		return takeError(cErr)
	}
	return nil
}

// Stop stops a running VM without asking the guest to shut down.
func (v *VM) Stop(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	v.mu.Lock()
	ptr := v.ptr
	v.mu.Unlock()
	if ptr == nil {
		return errors.New("virtual machine is closed")
	}
	var cErr *C.char
	if C.paca_vz_stop(ptr, &cErr) != 0 {
		return takeError(cErr)
	}
	return nil
}

// ValidateSaveRestore reports whether the VM configuration can be saved and
// restored by Virtualization.framework.
func (v *VM) ValidateSaveRestore(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	v.mu.Lock()
	ptr := v.ptr
	v.mu.Unlock()
	if ptr == nil {
		return errors.New("virtual machine is closed")
	}
	var cErr *C.char
	if C.paca_vz_validate_save_restore(ptr, &cErr) != 0 {
		return takeError(cErr)
	}
	return nil
}

// Pause pauses a running VM.
func (v *VM) Pause(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	v.mu.Lock()
	ptr := v.ptr
	v.mu.Unlock()
	if ptr == nil {
		return errors.New("virtual machine is closed")
	}
	var cErr *C.char
	if C.paca_vz_pause(ptr, &cErr) != 0 {
		return takeError(cErr)
	}
	return nil
}

// Resume resumes a paused VM.
func (v *VM) Resume(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	v.mu.Lock()
	ptr := v.ptr
	v.mu.Unlock()
	if ptr == nil {
		return errors.New("virtual machine is closed")
	}
	var cErr *C.char
	if C.paca_vz_resume(ptr, &cErr) != 0 {
		return takeError(cErr)
	}
	return nil
}

// SaveState writes a paused VM's memory and device state to path.
func (v *VM) SaveState(ctx context.Context, savePath string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if savePath == "" {
		return errors.New("save state path is required")
	}
	v.mu.Lock()
	ptr := v.ptr
	v.mu.Unlock()
	if ptr == nil {
		return errors.New("virtual machine is closed")
	}
	path := C.CString(savePath)
	defer C.free(unsafe.Pointer(path))
	var cErr *C.char
	if C.paca_vz_save_state(ptr, path, &cErr) != 0 {
		return takeError(cErr)
	}
	return nil
}

// RestoreState restores a stopped VM from path into the paused state.
func (v *VM) RestoreState(ctx context.Context, savePath string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if savePath == "" {
		return errors.New("snapshot state path is required")
	}
	v.mu.Lock()
	ptr := v.ptr
	v.mu.Unlock()
	if ptr == nil {
		return errors.New("virtual machine is closed")
	}
	path := C.CString(savePath)
	defer C.free(unsafe.Pointer(path))
	var cErr *C.char
	if C.paca_vz_restore_state(ptr, path, &cErr) != 0 {
		return takeError(cErr)
	}
	return nil
}

// Connect opens the guest's vsock port as a net.Conn.
func (v *VM) Connect(ctx context.Context, port uint32) (net.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	v.mu.Lock()
	ptr := v.ptr
	v.mu.Unlock()
	if ptr == nil {
		return nil, errors.New("virtual machine is closed")
	}
	var fd C.int
	var cErr *C.char
	if C.paca_vz_connect(ptr, C.uint(port), &fd, &cErr) != 0 {
		return nil, takeError(cErr)
	}
	return connFromFD(fd)
}

func connFromFD(fd C.int) (net.Conn, error) {
	file := os.NewFile(uintptr(fd), "paca-vsock")
	if file == nil {
		return nil, errors.New("vsock connection has no file descriptor")
	}
	conn, err := net.FileConn(file)
	file.Close()
	if err != nil {
		return nil, fmt.Errorf("vsock file descriptor: %w", err)
	}
	return conn, nil
}

// ListenGuest registers a listener for a guest-initiated virtio-vsock port.
// Apple's framework reports each connection to an Objective-C delegate; this
// wraps those connections in a net.Listener so the rest of Paca can use the
// same user-mode network code on KVM and VZ.
func (v *VM) ListenGuest(ctx context.Context, port uint32) (net.Listener, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	v.mu.Lock()
	ptr := v.ptr
	v.mu.Unlock()
	if ptr == nil {
		return nil, errors.New("virtual machine is closed")
	}
	var cErr *C.char
	if C.paca_vz_listen(ptr, C.uint(port), &cErr) != 0 {
		return nil, takeError(cErr)
	}
	return &guestListener{vm: v, port: port}, nil
}

type guestListener struct {
	vm     *VM
	port   uint32
	closed atomic.Bool
}

func (l *guestListener) Accept() (net.Conn, error) {
	for {
		if l.closed.Load() {
			return nil, net.ErrClosed
		}
		l.vm.mu.Lock()
		ptr := l.vm.ptr
		l.vm.mu.Unlock()
		if ptr == nil {
			return nil, net.ErrClosed
		}
		var fd C.int
		var cErr *C.char
		result := C.paca_vz_accept(ptr, &fd, 200, &cErr)
		switch result {
		case 0:
			return connFromFD(fd)
		case 1:
			continue
		default:
			if cErr != nil {
				return nil, takeError(cErr)
			}
			return nil, net.ErrClosed
		}
	}
}

func (l *guestListener) Close() error {
	if l.closed.Swap(true) {
		return nil
	}
	l.vm.mu.Lock()
	ptr := l.vm.ptr
	l.vm.mu.Unlock()
	if ptr != nil {
		C.paca_vz_close_listener(ptr)
	}
	return nil
}

func (l *guestListener) Addr() net.Addr { return vsockAddr{port: l.port} }

type vsockAddr struct{ port uint32 }

func (a vsockAddr) Network() string { return "vsock" }
func (a vsockAddr) String() string  { return fmt.Sprintf("vsock://guest:%d", a.port) }

// State returns the current VZ state.
func (v *VM) State() State {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.ptr == nil {
		return StateStopped
	}
	return State(C.paca_vz_state(v.ptr))
}

// Close releases the wrapper. The VM should already be stopped and the caller
// must not use the VM afterwards.
func (v *VM) Close() {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.ptr == nil {
		return
	}
	C.paca_vz_free(v.ptr)
	v.ptr = nil
}

func takeError(cErr *C.char) error {
	if cErr != nil {
		message := C.GoString(cErr)
		C.free(unsafe.Pointer(cErr))
		return errors.New(message)
	}
	return errors.New("virtualization operation failed")
}
