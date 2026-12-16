//go:build darwin

package runtime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/protocol"
)

// runWindowsVZ boots a Windows arm64 raw disk image through Virtualization and
// runs one command through the guest agent. The long-lived create/exec path is
// reused so the one-shot and daemon lifecycles share exactly the same boot,
// network and cleanup code.
func runWindowsVZ(ctx context.Context, homeDir, target string, options RunOptions, command []string) (int32, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if options.Snapshot != "" {
		return 0, errors.New("--snapshot is only supported for Windows guests on Windows Hyper-V/HCS")
	}
	if options.Kernel != "" || options.Initramfs != "" {
		return 0, errors.New("Linux guest options are not valid for Windows guests")
	}
	if options.RootfsMode != "" {
		return 0, errors.New("--rootfs is only valid for Linux rootfs images")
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
	if err := validatePublish(options.Publish); err != nil {
		return 0, err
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
	options.Log(fmt.Sprintf("booting %s on VZ", target))
	bootStart := time.Now()
	state, err := Create(homeDir, target, CreateOptions{
		Name:        name,
		Network:     options.Network,
		BootTimeout: options.BootTimeout,
		MemoryMiB:   options.MemoryMiB,
		CPUCount:    options.CPUCount,
		Shares:      options.Shares,
		Publish:     options.Publish,
		VTPM:        options.VTPM,
	})
	if err != nil {
		return 0, err
	}
	if !options.Keep {
		defer func() { _ = Remove(homeDir, state.Name, true) }()
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = Stop(homeDir, state.Name, true)
		case <-done:
		}
	}()
	boot := time.Since(bootStart)
	if options.Timing {
		options.Log(fmt.Sprintf("boot %d ms", boot.Milliseconds()))
	}
	img, err := image.Load(home.ImageDir(homeDir, target))
	if err != nil {
		return 0, err
	}
	request := windowsDiskExecRequest(img, options, command)
	env := make([]string, 0, len(request.Environment))
	for key, value := range request.Environment {
		env = append(env, key+"="+value)
	}
	sort.Strings(env)
	execStart := time.Now()
	status, err := Exec(homeDir, state.Name, ExecOptions{
		Command:  request.Command,
		Cwd:      request.Cwd,
		User:     request.User,
		Env:      env,
		Timeout:  options.Timeout,
		Stdout:   options.Stdout,
		Stderr:   options.Stderr,
		OnSignal: nil,
	})
	if err != nil {
		return 0, fmt.Errorf("exec: %w", err)
	}
	if options.Timing {
		options.Log(fmt.Sprintf("exec %d ms", time.Since(execStart).Milliseconds()))
	}
	return status, nil
}

func windowsDiskExecRequest(img image.Image, options RunOptions, command []string) protocol.ExecRequest {
	if len(command) == 0 && img.Config.Process != nil {
		command = append(command, img.Config.Process.Entrypoint...)
		command = append(command, img.Config.Process.Cmd...)
	}
	if len(command) == 0 {
		command = []string{"cmd.exe", "/c", "ver"}
	}
	request := protocol.ExecRequest{Command: command, User: options.User, Cwd: options.Cwd}
	if img.Config.Process != nil {
		if request.Cwd == "" {
			request.Cwd = img.Config.Process.WorkingDir
		}
		request.Environment = parseWindowsDiskEnv(img.Config.Process.Env)
	}
	if request.Environment == nil {
		request.Environment = map[string]string{}
	}
	for key, value := range parseWindowsDiskEnv(options.Env) {
		request.Environment[key] = value
	}
	return request
}

func parseWindowsDiskEnv(values []string) map[string]string {
	if len(values) == 0 {
		return nil
	}
	env := make(map[string]string, len(values))
	for _, value := range values {
		key, val, ok := strings.Cut(value, "=")
		if ok && key != "" {
			env[key] = val
		}
	}
	return env
}
