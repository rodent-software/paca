//go:build linux && arm64

package kvm

import "unsafe"

const (
	kvmARMIRQTypeSPI = 1
	kvmARMSPIBase    = 32
)

func setDeviceIRQ(vmFd int, irq uint32, assert bool) bool {
	// The virtio-mmio SPIs are described as edge-triggered in the DTB. KVM's
	// VGIC treats an edge injection as a pending latch, so only assert pulses
	// should reach KVM; a deassert is local state bookkeeping.
	if !assert {
		return true
	}
	line := kvmIRQLevel{
		Irq:   (kvmARMIRQTypeSPI << 24) | (kvmARMSPIBase + irq),
		Level: 1,
	}
	_, err := ioctlPtr(uintptr(vmFd), kvmIRQLine, unsafe.Pointer(&line))
	return err == nil
}
