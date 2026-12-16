//go:build linux && (amd64 || arm64)

// Package runtime implements Paca's Linux rootfs microVM path on KVM. The
// shared Linux-guest path is in linux_common.go; this file supplies the direct
// KVM machine constructor for amd64 and arm64.

package runtime

import (
	"rodent.software/paca/internal/hypervisor"
	"rodent.software/paca/internal/hypervisor/kvm"
)

// linuxShareTransport is the guest filesystem transport used by the direct
// KVM backend.
func linuxShareTransport() string { return "9p" }

// newLinuxMachine boots the shared Linux spec directly on /dev/kvm.
func newLinuxMachine(homeDir string, spec hypervisor.Spec) (hypervisor.Machine, error) {
	return kvm.NewMachine(spec)
}
