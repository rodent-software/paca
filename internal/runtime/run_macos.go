//go:build darwin

package runtime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"rodent.software/paca/internal/control"
	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/run"
)

// runMacOS boots a macOS disk image, optionally restoring a saved snapshot,
// and runs one command through the guest agent.
func runMacOS(ctx context.Context, homeDir, target string, options RunOptions, command []string) (int32, error) {
	if options.VTPM {
		return 0, errors.New("--vtpm is only supported for Windows HCS guests")
	}
	if options.RootfsMode != "" {
		return 0, errors.New("--rootfs is only valid for Linux rootfs images")
	}
	if options.Kernel != "" || options.Initramfs != "" {
		return 0, errors.New("kernel and initramfs options are only valid for Linux guests")
	}
	if options.AgentPath != "" {
		return 0, errors.New("--agent is not supported for macOS one-shot runs; prepare the image with `paca image prepare`")
	}
	if options.Stdout == nil {
		options.Stdout = os.Stdout
	}
	if options.Stderr == nil {
		options.Stderr = os.Stderr
	}
	if options.Log == nil {
		options.Log = func(string) {}
	}
	if options.Network == "" {
		if options.Snapshot != "" {
			options.Network = "none"
		} else {
			options.Network = "nat"
		}
	}
	if options.BootTimeout <= 0 {
		options.BootTimeout = 180 * time.Second
	}
	if options.Timeout <= 0 {
		options.Timeout = 24 * time.Hour
	}
	name := options.Name
	if name == "" {
		name = "run-" + randomSuffix()
	}
	if !run.ValidName(name) {
		return 0, fmt.Errorf("invalid run name %q", name)
	}
	createOptions := CreateOptions{
		Name:        name,
		Network:     options.Network,
		Policies:    options.Policies,
		BootTimeout: options.BootTimeout,
		MemoryMiB:   options.MemoryMiB,
		CPUCount:    options.CPUCount,
		Shares:      options.Shares,
		Secrets:     options.Secrets,
		Publish:     options.Publish,
		VTPM:        options.VTPM,
		Snapshot:    options.Snapshot,
	}
	start := time.Now()
	state, err := Create(homeDir, target, createOptions)
	if err != nil {
		return 0, err
	}
	cleanup := true
	defer func() {
		if !cleanup {
			return
		}
		if options.Keep {
			_ = Stop(homeDir, name, false)
		} else {
			_ = Remove(homeDir, name, false)
		}
	}()
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = Remove(homeDir, name, true)
		case <-done:
		}
	}()
	defer close(done)
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	boot := time.Since(start)

	img, err := image.Load(home.ImageDir(homeDir, target))
	if err != nil {
		return 0, err
	}
	request := execRequest(img, options, command)
	client, err := control.Dial(state.ControlPath(), 10*time.Second)
	if err != nil {
		return 0, fmt.Errorf("connect to run %q: %w", name, err)
	}
	defer client.Close()
	execStart := time.Now()
	status, err := client.Exec(request, control.ExecOptions{
		Timeout: options.Timeout,
		OnStdout: func(data []byte) {
			_, _ = options.Stdout.Write(data)
		},
		OnStderr: func(data []byte) {
			_, _ = options.Stderr.Write(data)
		},
	})
	if err != nil {
		return 0, fmt.Errorf("exec: %w", err)
	}
	if options.Timing {
		options.Log(fmt.Sprintf("boot %d ms, exec %d ms", boot.Milliseconds(), time.Since(execStart).Milliseconds()))
	}
	return status, nil
}
