//go:build darwin

package runtime

import (
	"rodent.software/paca/internal/hypervisor"
	"rodent.software/paca/internal/hypervisor/vz"
)

// linuxShareTransport is the guest filesystem transport used by the VZ Linux
// guest (virtio-fs).
func linuxShareTransport() string { return "virtiofs" }

// newLinuxMachine boots a Linux guest through Virtualization.framework. The
// VZ bridge selects VZLinuxBootLoader when the spec has a kernel path.
func newLinuxMachine(_ string, spec hypervisor.Spec) (hypervisor.Machine, error) {
	return vz.NewMachine(spec)
}
