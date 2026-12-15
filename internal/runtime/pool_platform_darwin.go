//go:build darwin

package runtime

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

func lockPoolFile(file *os.File) (func(), error) {
	if err := unix.Flock(int(file.Fd()), unix.LOCK_EX); err != nil {
		return nil, err
	}
	return func() { _ = unix.Flock(int(file.Fd()), unix.LOCK_UN) }, nil
}

func poolImageFingerprintFiles(string) []string { return []string{"disk.img", "nvram.bin"} }

func prepareHostFingerprint(w byteWriter) {
	model, _ := unix.Sysctl("hw.model")
	build, _ := unix.Sysctl("kern.osversion")
	fmt.Fprintf(w, "paca-pool-v1\x00%s\x00%s\x00%s\x00", model, build, HostCapabilities().Arch)
}

func poolHostIdentity() string {
	model, _ := unix.Sysctl("hw.model")
	build, _ := unix.Sysctl("kern.osversion")
	return model + "\x00" + build
}

func normalizePoolNetwork(network string) string {
	if network == "" || network == "bridge" {
		return "nat"
	}
	return network
}

func poolNetworkAllowed(network string) bool {
	switch network {
	case "", "none", "nat", "bridge":
		return true
	default:
		return false
	}
}

func poolVMHostProcess(pid int32) bool {
	if pid <= 0 {
		return false
	}
	out, err := exec.Command("/bin/ps", "-p", strconv.Itoa(int(pid)), "-o", "command=").Output()
	return err == nil && strings.Contains(string(out), "__vmhost")
}

func poolStartDetached(executable string, args []string, logFile *os.File) error {
	cmd := exec.Command(executable, args...)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.Stdin = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
