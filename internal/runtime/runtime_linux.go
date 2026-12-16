//go:build linux && (amd64 || arm64)

// Package runtime implements Paca's Linux rootfs microVM path on KVM. The
// shared Linux-guest path is in linux_common.go; this file supplies the direct
// KVM machine constructor and virtio-fs helper resolution for amd64 and arm64.

package runtime

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"rodent.software/paca/internal/hypervisor"
	"rodent.software/paca/internal/hypervisor/kvm"
)

// newLinuxMachine resolves the virtio-fs helper and boots the shared Linux spec
// directly on /dev/kvm.
func newLinuxMachine(homeDir string, spec hypervisor.Spec) (hypervisor.Machine, error) {
	virtiofsd, _ := resolveBinary(spec.VirtioFSDPath, "PACA_VIRTIOFSD", filepath.Join(homeDir, "bin", "virtiofsd"), "virtiofsd")
	spec.VirtioFSDPath = virtiofsd
	return kvm.NewMachine(spec)
}

// resolveVMMBinary is a no-op on amd64 and arm64: the direct VMM is built into
// paca and no Cloud Hypervisor executable is required.
func resolveVMMBinary(flagValue, homeDir string) (string, error) {
	return "", nil
}

func resolveBinary(flagValue, envName, local, name string) (string, error) {
	value := flagValue
	if value == "" {
		value = os.Getenv(envName)
	}
	if value == "" {
		value = local
	}
	if strings.ContainsRune(value, os.PathSeparator) {
		if _, err := os.Stat(value); err != nil {
			return "", err
		}
		return filepath.Abs(value)
	}
	if path, err := exec.LookPath(value); err == nil {
		return filepath.Abs(path)
	}
	if _, err := os.Stat(local); err == nil {
		return filepath.Abs(local)
	}
	return "", fmt.Errorf("%s not found (set %s)", name, envName)
}
