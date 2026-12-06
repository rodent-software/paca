//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// startFirecracker configures a microVM over the Firecracker API socket. It
// boots from the provided initramfs: Firecracker has no virtio-fs, so the S0
// run uses the same guest userspace without a shared rootfs.
func startFirecracker(opt options, dir string) (*machine, error) {
	if opt.share != "" {
		return nil, fmt.Errorf("firecracker has no virtio-fs")
	}
	if err := checkElf(opt.kernel); err != nil {
		return nil, err
	}

	apiSock := filepath.Join(dir, "fc.api")
	vsockSock := filepath.Join(dir, "fc.vsock")
	_ = os.Remove(apiSock)
	_ = os.Remove(vsockSock)
	logPath := filepath.Join(dir, "firecracker.log")

	cmd := exec.Command(opt.firecracker, "--api-sock", apiSock)
	logFile, err := openLog(logPath)
	if err != nil {
		return nil, err
	}
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}

	started := time.Now()
	if err := cmd.Start(); err != nil {
		logFile.Close()
		return nil, fmt.Errorf("start firecracker: %w", err)
	}
	m := newMachine("firecracker", cmd, started, func(context.Context) (stream, error) {
		return connectUnixVsock(vsockSock, uint32(opt.vsockPort))
	})
	m.serialPath = logPath
	m.cleanup = append(m.cleanup, func() { logFile.Close() })

	if err := waitForPath(apiSock, 5*time.Second, m.done); err != nil {
		m.close()
		return nil, err
	}

	client := firecrackerClient(apiSock)
	requests := []struct {
		path string
		body any
	}{
		{"/boot-source", map[string]any{
			"kernel_image_path": opt.kernel,
			"initrd_path":       opt.initrd,
			"boot_args":         kernelCmdline(opt),
		}},
		{"/machine-config", map[string]any{
			"vcpu_count":   opt.cpus,
			"mem_size_mib": opt.memoryMB,
		}},
		{"/vsock", map[string]any{
			"guest_cid": uint32(opt.guestCID),
			"uds_path":  vsockSock,
		}},
		{"/actions", map[string]any{"action_type": "InstanceStart"}},
	}
	for _, req := range requests {
		if err := firecrackerPut(client, req.path, req.body); err != nil {
			m.close()
			return nil, fmt.Errorf("firecracker %s: %w", req.path, err)
		}
	}
	return m, nil
}

func checkElf(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	var magic [4]byte
	if _, err := io.ReadFull(f, magic[:]); err != nil {
		return err
	}
	if magic != [4]byte{0x7f, 'E', 'L', 'F'} {
		return fmt.Errorf("%s is not an ELF vmlinux; Firecracker cannot boot a bzImage (use the Alpine vmlinuz for QEMU/Cloud Hypervisor and a vmlinux for Firecracker)", path)
	}
	return nil
}

func waitForPath(path string, timeout time.Duration, done <-chan struct{}) error {
	deadline := time.Now().Add(timeout)
	for {
		if _, err := os.Stat(path); err == nil {
			return nil
		}
		select {
		case <-done:
			return fmt.Errorf("firecracker exited before its API socket appeared")
		default:
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("firecracker API socket %s did not appear", path)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func firecrackerClient(apiSock string) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", apiSock)
			},
		},
		Timeout: 5 * time.Second,
	}
}

func firecrackerPut(client *http.Client, path string, body any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPut, "http://localhost"+path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return fmt.Errorf("%s: %s", resp.Status, strings.TrimSpace(string(msg)))
}
