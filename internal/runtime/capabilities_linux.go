//go:build linux

package runtime

import (
	"runtime"

	"golang.org/x/sys/unix"
)

// Capabilities is the Linux KVM backend's honest host contract.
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

// HostCapabilities describes what this Linux host can honour. Direct KVM has
// no fixed guest count cap; practical density is bounded by host resources.
func HostCapabilities() Capabilities {
	var memory uint64
	var info unix.Sysinfo_t
	if err := unix.Sysinfo(&info); err == nil {
		memory = info.Totalram * uint64(info.Unit)
	}
	backend := "kvm"
	limits := true
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		backend = "unsupported"
		limits = false
	}
	return Capabilities{
		Backend:     backend,
		OS:          "linux",
		Arch:        runtime.GOARCH,
		CPUs:        runtime.NumCPU(),
		MemoryBytes: memory,
		Network:     []string{"none", "nat"},
		Limits:      limits,
		Services:    false,
		Root:        false,
		Pool:        false,
	}
}
