//go:build linux

package main

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
)

func startQEMU(opt options, dir, fsSock string) (*machine, error) {
	serialPath := filepath.Join(dir, "serial.log")
	logPath := filepath.Join(dir, "qemu.log")

	var args []string
	if fsSock != "" {
		args = append(args,
			"-object", fmt.Sprintf("memory-backend-memfd,id=mem,size=%dM,share=on", opt.memoryMB),
			"-machine", "q35,accel=kvm,memory-backend=mem",
		)
	} else {
		args = append(args, "-machine", "q35,accel=kvm")
	}
	args = append(args,
		"-cpu", "host",
		"-smp", strconv.Itoa(opt.cpus),
		"-m", fmt.Sprintf("%dM", opt.memoryMB),
		"-nodefaults",
		"-no-reboot",
		"-display", "none",
		"-monitor", "none",
		"-serial", "file:"+serialPath,
		"-kernel", opt.kernel,
		"-initrd", opt.initrd,
		"-append", kernelCmdline(opt),
		"-device", fmt.Sprintf("vhost-vsock-pci,guest-cid=%d", opt.guestCID),
	)
	if fsSock != "" {
		args = append(args,
			"-chardev", "socket,id=fs0,path="+fsSock,
			"-device", "vhost-user-fs-pci,chardev=fs0,tag=paca-root",
		)
	}

	cmd := exec.Command(opt.qemu, args...)
	logFile, err := openLog(logPath)
	if err != nil {
		return nil, err
	}
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}

	m, err := startProcess("qemu", cmd, func(context.Context) (stream, error) {
		return connectGuestVsock(uint32(opt.guestCID), uint32(opt.vsockPort))
	})
	if err != nil {
		logFile.Close()
		return nil, fmt.Errorf("start qemu: %w", err)
	}
	m.serialPath = serialPath
	m.cleanup = append(m.cleanup, func() { logFile.Close() })
	return m, nil
}
