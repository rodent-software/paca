//go:build windows

package runtime

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

func lockPoolFile(file *os.File) (func(), error) {
	var overlapped windows.Overlapped
	if err := windows.LockFileEx(windows.Handle(file.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &overlapped); err != nil {
		return nil, err
	}
	return func() {
		_ = windows.UnlockFileEx(windows.Handle(file.Fd()), 0, 1, 0, &overlapped)
	}, nil
}

func poolImageFingerprintFiles(imageDir string) []string {
	if _, err := os.Stat(filepath.Join(imageDir, "disk.vhdx")); err == nil {
		return []string{"disk.vhdx"}
	}
	entries, err := os.ReadDir(filepath.Join(imageDir, "rootfs-layers"))
	if err != nil {
		return nil
	}
	var names []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".tar.gz") {
			names = append(names, filepath.ToSlash(filepath.Join("rootfs-layers", entry.Name())))
		}
	}
	sort.Strings(names)
	return names
}

func prepareHostFingerprint(w byteWriter) {
	version := windows.RtlGetVersion()
	fmt.Fprintf(w, "paca-pool-v1\x00windows\x00%d.%d.%d\x00%s\x00",
		version.MajorVersion, version.MinorVersion, version.BuildNumber, HostCapabilities().Arch)
}

func poolHostIdentity() string {
	version := windows.RtlGetVersion()
	return fmt.Sprintf("windows\x00%d.%d.%d", version.MajorVersion, version.MinorVersion, version.BuildNumber)
}

// WindowsHostIdentity identifies the Windows host build for host-local
// snapshot and build-cache validation.
func WindowsHostIdentity() string { return poolHostIdentity() }

func normalizePoolNetwork(network string) string {
	if network == "" || network == "none" {
		return "none"
	}
	return network
}

func poolNetworkAllowed(network string) bool {
	return network == "" || network == "none"
}

func poolVMHostProcess(pid int32) bool {
	if !windowsProcessAlive(pid) {
		return false
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	buffer := make([]uint16, 32768)
	size := uint32(len(buffer))
	err = windows.QueryFullProcessImageName(handle, 0, &buffer[0], &size)
	_ = windows.CloseHandle(handle)
	if err != nil {
		return false
	}
	executable, err := os.Executable()
	if err != nil {
		return false
	}
	if !strings.EqualFold(filepath.Base(windows.UTF16ToString(buffer[:size])), filepath.Base(executable)) {
		return false
	}
	out, err := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
		fmt.Sprintf("(Get-CimInstance Win32_Process -Filter 'ProcessId=%d').CommandLine", pid)).Output()
	return err == nil && strings.Contains(string(out), "__vmhost")
}

func poolStartDetached(executable string, args []string, logFile *os.File) error {
	cmd := exec.Command(executable, args...)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.Stdin = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS,
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
