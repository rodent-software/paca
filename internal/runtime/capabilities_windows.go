//go:build windows

package runtime

import (
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Capabilities is the Windows HCS backend's honest host and guest contract.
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
	Snapshot    bool     `json:"snapshot"`
	VTPM        bool     `json:"vtpm"`
	Linux       bool     `json:"linux"`
}

var procGetPhysicallyInstalledSystemMemory = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetPhysicallyInstalledSystemMemory")

func installedMemoryBytes() uint64 {
	var kilobytes uint64
	ok, _, _ := procGetPhysicallyInstalledSystemMemory.Call(uintptr(unsafe.Pointer(&kilobytes)))
	if ok == 0 {
		return 0
	}
	return kilobytes * 1024
}

// HostCapabilities describes this Windows host. The two-guest cap is a
// conservative default for warm pool accounting on a typical workstation, not
// a Windows licence limit.
func HostCapabilities() Capabilities {
	return Capabilities{
		Backend:     "hcs",
		OS:          "windows",
		Arch:        runtime.GOARCH,
		CPUs:        runtime.NumCPU(),
		MemoryBytes: installedMemoryBytes(),
		MaxGuests:   2,
		Network:     []string{"none", "nat"},
		Limits:      true,
		Services:    false,
		Root:        false,
		Pool:        true,
		Snapshot:    true,
		VTPM:        true,
		Linux:       true,
	}
}
