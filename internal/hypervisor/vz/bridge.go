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
	Network       string // "none" or "nat"
	MACAddress    string
	Shares        []Share
}

// Share is one host directory exported over virtiofs.
type Share struct {
	HostPath string `json:"host"`
	Tag      string `json:"tag"`
	ReadOnly bool   `json:"readOnly"`
}

// VM is one VZ virtual machine.
type VM struct {
	mu  sync.Mutex
	ptr *C.PacaVZ
}

// New builds and validates a VM configuration.
func New(config Config) (*VM, error) {
	if config.DiskPath == "" || config.NVRAMPath == "" {
		return nil, errors.New("disk and NVRAM paths are required")
	}
	if config.Network == "" {
		config.Network = "none"
	}
	if config.Network != "none" && config.Network != "nat" {
		return nil, fmt.Errorf("network must be none or nat, got %q", config.Network)
	}
	disk := C.CString(config.DiskPath)
	nvram := C.CString(config.NVRAMPath)
	hardware := C.CString(config.HardwareModel)
	ecid := C.CString(config.ECID)
	network := C.CString(config.Network)
	mac := C.CString(config.MACAddress)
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

	var cErr *C.char
	ptr := C.paca_vz_create(disk, nvram, hardware, ecid,
		C.uint(config.CPUCount), C.ulonglong(config.MemoryBytes),
		network, mac, sharesJSON, &cErr)
	if ptr == nil {
		return nil, takeError(cErr)
	}
	return &VM{ptr: ptr}, nil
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
