//go:build linux && !amd64 && !arm64

// Package runtime implements Paca's Linux rootfs microVM path on KVM. The
// shared Linux-guest path is in linux_common.go; this file supplies the Cloud
// Hypervisor machine constructor and its binary resolution for Linux hosts
// without a direct VMM.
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

// linuxShareTransport is the guest filesystem transport used by the Cloud
// Hypervisor fallback.
func linuxShareTransport() string { return "virtiofs" }

// newLinuxMachine resolves the KVM engine and its virtio-fs helper, then boots
// the shared Linux spec with Cloud Hypervisor on Linux hosts without a direct
// VMM.
func newLinuxMachine(homeDir string, spec hypervisor.Spec) (hypervisor.Machine, error) {
	vmm, err := resolveBinary(spec.VMMPath, "PACA_CLOUD_HYPERVISOR", filepath.Join(homeDir, "bin", "cloud-hypervisor"), "cloud-hypervisor")
	if err != nil {
		return nil, err
	}
	virtiofsd, _ := resolveBinary(spec.VirtioFSDPath, "PACA_VIRTIOFSD", filepath.Join(homeDir, "bin", "virtiofsd"), "virtiofsd")
	spec.VMMPath = vmm
	spec.VirtioFSDPath = virtiofsd
	return kvm.NewMachine(spec)
}

func resolveVMMBinary(flagValue, homeDir string) (string, error) {
	return resolveBinary(flagValue, "PACA_CLOUD_HYPERVISOR", filepath.Join(homeDir, "bin", "cloud-hypervisor"), "cloud-hypervisor")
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
