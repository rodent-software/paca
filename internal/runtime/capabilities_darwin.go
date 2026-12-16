//go:build darwin

package runtime

import (
	"fmt"
	"runtime"

	"golang.org/x/sys/unix"
)

// HostCapabilities describes what this Mac can honour. The two-guest cap is an
// Apple licence and Virtualization.framework limit, not a policy knob.
func HostCapabilities() Capabilities {
	memory, err := unix.SysctlUint64("hw.memsize")
	if err != nil {
		memory = 0
	}
	return Capabilities{
		Backend:     "vz",
		OS:          "darwin",
		Arch:        runtime.GOARCH,
		CPUs:        runtime.NumCPU(),
		MemoryBytes: memory,
		MaxGuests:   2,
		Network:     []string{"none", "nat"},
		Limits:      true,
		Services:    false,
		Root:        false,
		Pool:        true,
		Linux:       true,
		Windows:     runtime.GOARCH == "arm64",
		VTPM:        false,
	}
}

func validateLimits(cpu int, memoryMiB int) error {
	caps := HostCapabilities()
	if cpu > 0 && cpu > caps.CPUs {
		return fmt.Errorf("cpu limit %d exceeds this host's %d CPUs", cpu, caps.CPUs)
	}
	if memoryMiB > 0 {
		if memoryMiB < 1024 {
			return fmt.Errorf("memory limit %d MiB is below the 1024 MiB minimum", memoryMiB)
		}
		if caps.MemoryBytes > 0 && uint64(memoryMiB)<<20 > caps.MemoryBytes {
			return fmt.Errorf("memory limit %d MiB exceeds this host's %d MiB", memoryMiB, caps.MemoryBytes>>20)
		}
	}
	return nil
}
