//go:build linux && !amd64 && !arm64

// Package kvm contains the unsupported-architecture stub. Paca's direct KVM
// VMM supports linux/amd64 and linux/arm64 only.
package kvm

import (
	"fmt"
	"runtime"

	"rodent.software/paca/internal/hypervisor"
)

// NewMachine reports that this Linux architecture has no direct KVM backend.
func NewMachine(spec hypervisor.Spec) (hypervisor.Machine, error) {
	return nil, fmt.Errorf("kvm: linux/%s is not supported; the direct KVM VMM supports linux/amd64 and linux/arm64", runtime.GOARCH)
}
