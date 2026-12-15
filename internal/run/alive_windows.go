//go:build windows

package run

import "golang.org/x/sys/windows"

const stillActive = 259

// ProcessAlive reports whether pid names a running process. OpenProcess can
// succeed for a terminated process while handles to its object remain open, so
// check the exit code as well.
func ProcessAlive(pid int32) bool {
	if pid <= 0 {
		return false
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(handle)
	var code uint32
	if err := windows.GetExitCodeProcess(handle, &code); err != nil {
		return false
	}
	return code == stillActive
}

func (s State) IsAlive() bool {
	return ProcessAlive(s.PID)
}
