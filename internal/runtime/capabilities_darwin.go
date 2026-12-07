//go:build darwin

package runtime

import (
	"fmt"
	"runtime"

	"golang.org/x/sys/unix"
)

// Capabilities is the macOS backend's honest host and guest contract.
type Capabilities struct {
	Backend     string   `json:"backend"`
	OS          string   `json:"os"`
	Arch        string   `json:"arch"`
	CPUs        int      `json:"cpus"`
	MemoryBytes uint64   `json:"memoryBytes"`
	MaxGuests   int      `json:"maxGuests"`
	Network     []string `json:"network"`
	Limits      bool     `json:"limits"`
	Services    bool     `json:"services"`
	Root        bool     `json:"root"`
	Pool        bool     `json:"pool"`
}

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
