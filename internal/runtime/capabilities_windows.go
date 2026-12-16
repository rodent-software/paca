//go:build windows

package runtime

import (
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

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
