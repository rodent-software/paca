//go:build windows

package run

import "golang.org/x/sys/windows"

func (s State) IsAlive() bool {
	if s.PID <= 0 {
		return false
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(s.PID))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(handle)
	return true
}
