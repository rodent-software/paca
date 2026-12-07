//go:build windows

package runtime

import (
	"errors"

	"rodent.software/paca/internal/hypervisor"
)

// newLinuxMachine is not implemented on Windows yet. The Linux-guest runtime
// files stay portable; only the HCS machine constructor is missing.
func newLinuxMachine(_ string, _ hypervisor.Spec) (hypervisor.Machine, error) {
	return nil, errors.New("Linux guests are not implemented on Windows yet")
}
