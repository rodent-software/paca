//go:build linux && (amd64 || arm64)

package kvm

import (
	"testing"

	"rodent.software/paca/internal/hypervisor"
)

func TestRandomGuestCIDRange(t *testing.T) {
	for i := 0; i < 100; i++ {
		cid := randomGuestCID()
		if cid < 3 || cid > maxGuestCID {
			t.Fatalf("cid = %d", cid)
		}
	}
}

func TestNewMachineAllocatesCID(t *testing.T) {
	m, err := NewMachine(hypervisor.Spec{
		Directory: t.TempDir(),
		Linux:     &hypervisor.LinuxConfig{KernelPath: "/kernel", InitramfsPath: "/initramfs"},
	})
	if err != nil {
		t.Fatal(err)
	}
	machine := requireMachine(t, m)
	if machine.spec.KVM.GuestCID < 3 || machine.spec.KVM.GuestCID > maxGuestCID {
		t.Fatalf("cid = %d", machine.spec.KVM.GuestCID)
	}
}

func TestSanitizeTag(t *testing.T) {
	for input, want := range map[string]string{"paca-root": "paca-root", "a/b c": "a-b-c", "": "share"} {
		if got := sanitize(input); got != want {
			t.Errorf("sanitize(%q) = %q, want %q", input, got, want)
		}
	}
}
