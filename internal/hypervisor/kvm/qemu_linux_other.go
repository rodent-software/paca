//go:build linux && !amd64

package kvm

import (
	"errors"

	"rodent.software/paca/internal/hypervisor"
)

func newQEMUWindowsMachine(hypervisor.Spec) (hypervisor.Machine, error) {
	return nil, errors.New("kvm: Windows guests on Linux require the QEMU compatibility backend on linux/amd64")
}
