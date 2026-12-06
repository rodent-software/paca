//go:build linux

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

func startCloudHypervisor(opt options, dir, fsSock string) (*machine, error) {
	vsockSock := filepath.Join(dir, "ch.vsock")
	_ = os.Remove(vsockSock)
	serialPath := filepath.Join(dir, "serial.log")
	logPath := filepath.Join(dir, "cloud-hypervisor.log")

	mem := fmt.Sprintf("size=%dM", opt.memoryMB)
	if fsSock != "" {
		// virtio-fs needs shared guest memory for the vhost-user backend.
		mem += ",shared=on"
	}

	args := []string{
		"--kernel", opt.kernel,
		"--initramfs", opt.initrd,
		"--cmdline", kernelCmdline(opt),
		"--cpus", fmt.Sprintf("boot=%d", opt.cpus),
		"--memory", mem,
		"--serial", "file=" + serialPath,
		"--console", "off",
		"--vsock", fmt.Sprintf("cid=%d,socket=%s", opt.guestCID, vsockSock),
	}
	if fsSock != "" {
		args = append(args, "--fs", "tag=paca-root,socket="+fsSock)
	}
	if opt.tpm != "" {
		args = append(args, "--tpm", "socket="+opt.tpm)
	}

	cmd := exec.Command(opt.cloudHypervisor, args...)
	logFile, err := openLog(logPath)
	if err != nil {
		return nil, err
	}
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}

	m, err := startProcess("cloud-hypervisor", cmd, func(context.Context) (stream, error) {
		return connectUnixVsock(vsockSock, uint32(opt.vsockPort))
	})
	if err != nil {
		logFile.Close()
		return nil, fmt.Errorf("start cloud-hypervisor: %w", err)
	}
	m.serialPath = serialPath
	m.cleanup = append(m.cleanup, func() { logFile.Close() })
	return m, nil
}
