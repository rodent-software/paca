//go:build linux && !amd64 && !arm64

// Package runtime supplies the unsupported-architecture Linux path. The direct
// KVM backend supports linux/amd64 and linux/arm64 only.
package runtime

import (
	"fmt"
	"runtime"

	"rodent.software/paca/internal/hypervisor"
)

func linuxShareTransport() string { return "9p" }

func newLinuxMachine(homeDir string, spec hypervisor.Spec) (hypervisor.Machine, error) {
	return nil, fmt.Errorf("runtime: linux/%s is not supported; Paca supports linux/amd64 and linux/arm64", runtime.GOARCH)
}
