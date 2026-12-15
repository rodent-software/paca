//go:build windows

package runtime

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"rodent.software/paca/internal/hypervisor/hcs"
)

const (
	windowsVTPMGuestStateName   = "vm.vmgs"
	windowsVTPMRuntimeStateName = "vm.vmrs"
)

func windowsVTPMGuestStatePath(runDir string) string {
	return filepath.Join(runDir, windowsVTPMGuestStateName)
}

func windowsVTPMRuntimeStatePath(runDir string) string {
	return filepath.Join(runDir, windowsVTPMRuntimeStateName)
}

// prepareWindowsVTPM creates the per-run empty guest and runtime state files
// consumed by HCS. They live in the run directory and are deleted with the run.
func prepareWindowsVTPM(runDir string) (guestStatePath, runtimeStatePath string, err error) {
	guestStatePath = windowsVTPMGuestStatePath(runDir)
	runtimeStatePath = windowsVTPMRuntimeStatePath(runDir)
	if err := hcs.CreateEmptyGuestStateFile(guestStatePath); err != nil {
		return "", "", fmt.Errorf("prepare vTPM guest state: %w", err)
	}
	if err := hcs.CreateEmptyRuntimeStateFile(runtimeStatePath); err != nil {
		_ = os.Remove(guestStatePath)
		return "", "", fmt.Errorf("prepare vTPM runtime state: %w", err)
	}
	return guestStatePath, runtimeStatePath, nil
}

func validateWindowsVTPMState(runDir string) (guestStatePath, runtimeStatePath string, err error) {
	guestStatePath = windowsVTPMGuestStatePath(runDir)
	runtimeStatePath = windowsVTPMRuntimeStatePath(runDir)
	for _, path := range []string{guestStatePath, runtimeStatePath} {
		info, statErr := os.Stat(path)
		if statErr != nil {
			return "", "", fmt.Errorf("vTPM run is missing its state file %s: %w", filepath.Base(path), statErr)
		}
		if info.IsDir() {
			return "", "", fmt.Errorf("vTPM state file %s is a directory", filepath.Base(path))
		}
	}
	return guestStatePath, runtimeStatePath, nil
}

// effectiveWindowsVTPM combines the explicit --vtpm flag with the image
// configuration default. Explicit enable only; vTPM remains opt-in.
func effectiveWindowsVTPM(requested bool, imgVTPM bool) bool {
	return requested || imgVTPM
}

// validateWindowsVTPMOptions rejects combinations that do not carry vTPM
// state before any run directory or HCS system is created.
func validateWindowsVTPMOptions(vtpm bool, snapshot, cacheDiskPath string, pool bool) error {
	if !vtpm {
		return nil
	}
	if snapshot != "" {
		return errors.New("--vtpm cannot be combined with --snapshot")
	}
	if cacheDiskPath != "" {
		return errors.New("--vtpm cannot be combined with a build cache snapshot")
	}
	if pool {
		return errors.New("--vtpm cannot be combined with --pool")
	}
	return nil
}
