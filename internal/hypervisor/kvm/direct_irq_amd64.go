//go:build linux && amd64

package kvm

import "unsafe"

const kvmSetInterruptV = 0x4008AE86 // _IOW(KVMIO, 0x86, struct kvm_interrupt)

func setDeviceIRQ(vmFd int, irq uint32, assert bool) bool {
	level := uint32(0)
	if assert {
		level = 1
	}
	line := kvmIRQLevel{Irq: irq, Level: level}
	if _, err := ioctlPtr(uintptr(vmFd), kvmIRQLine, unsafe.Pointer(&line)); err == nil {
		return true
	}
	if assert {
		vec := uint32(0x20 + irq)
		if _, err := ioctlPtr(uintptr(vmFd), kvmSetInterruptV, unsafe.Pointer(&vec)); err == nil {
			return true
		}
	}
	return false
}
