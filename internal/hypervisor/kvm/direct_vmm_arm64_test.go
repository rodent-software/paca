//go:build linux && arm64

package kvm

import "testing"

func TestArm64CoreRegIDs(t *testing.T) {
	if got := arm64CoreRegID(arm64CoreRegX0Offset); got != 0x6030000000100000 {
		t.Fatalf("x0 core reg id = %#x", got)
	}
	if got := arm64CoreRegID(arm64CoreRegPCOffset); got != 0x6030000000100040 {
		t.Fatalf("pc core reg id = %#x", got)
	}
	if got := arm64CoreRegID(arm64CoreRegPstateOffset); got != 0x6030000000100042 {
		t.Fatalf("pstate core reg id = %#x", got)
	}
}

func TestArm64DeviceLayout(t *testing.T) {
	bases, irqs, diskBase, diskIRQ, err := directDeviceLayout(1, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(bases) != 1 || bases[0] != arm64VirtioBase+0x1000 || irqs[0] != 6 {
		t.Fatalf("one share layout = %#x/%d", bases, irqs)
	}
	if diskBase != arm64VirtioBase+0x2000 || diskIRQ != 7 {
		t.Fatalf("disk layout = %#x/%d", diskBase, diskIRQ)
	}
}

func TestArm64DTBConfigRejectsBadCPUCount(t *testing.T) {
	if _, err := buildArm64DTB(arm64DTBConfig{CPUs: arm64MaxCPUs + 1}); err == nil {
		t.Fatal("over-limit CPU count accepted")
	}
}
