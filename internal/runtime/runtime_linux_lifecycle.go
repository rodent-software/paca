//go:build linux

package runtime

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"rodent.software/paca/internal/control"
	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/hypervisor"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/protocol"
	"rodent.software/paca/internal/run"
)

// Create prepares a run directory, starts its VM host and waits for the agent.
func Create(homeDir, imageName string, options CreateOptions) (run.State, error) {
	if options.Network == "" {
		options.Network = "none"
	}
	if options.Network != "none" && options.Network != "nat" {
		return run.State{}, fmt.Errorf("network must be none or nat")
	}
	if err := validatePublish(options.Publish); err != nil {
		return run.State{}, err
	}
	if options.RootfsMode != "" && options.RootfsMode != "memory" && options.RootfsMode != "disk" && options.RootfsMode != "copy" {
		return run.State{}, fmt.Errorf("rootfs mode must be memory, disk or copy")
	}
	if options.BootTimeout <= 0 {
		options.BootTimeout = 60 * time.Second
	}
	if options.CPUCount <= 0 {
		options.CPUCount = 2
	}
	if options.MemoryMiB <= 0 {
		options.MemoryMiB = 512
	}
	img, err := ensureLinuxImage(homeDir, imageName, RunOptions{
		AgentPath: options.AgentPath,
		Log:       func(string) {},
	})
	if err != nil {
		return run.State{}, err
	}
	if !img.IsRootfs() {
		return run.State{}, fmt.Errorf("%s is %s/%s, not a Linux rootfs image", img.Name, img.Config.OS, img.Config.Arch)
	}
	name := options.Name
	if name == "" {
		name = img.Name + "-" + randomSuffix()
	}
	if !run.ValidName(name) {
		return run.State{}, fmt.Errorf("invalid run name %q", name)
	}
	runsDir := home.Runs(homeDir)
	if err := os.MkdirAll(runsDir, 0o755); err != nil {
		return run.State{}, err
	}
	runDir := filepath.Join(runsDir, name)
	if _, err := os.Stat(runDir); err == nil {
		return run.State{}, fmt.Errorf("run %q already exists (use `paca rm %s` first)", name, name)
	}
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return run.State{}, err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(runDir)
		}
	}()
	rootfs := img.RootfsPath()
	readOnly := true
	scratch := ""
	if options.RootfsMode == "disk" {
		scratch = filepath.Join(runDir, "scratch.ext4")
		if err := cloneScratch(homeDir, scratch); err != nil {
			return run.State{}, err
		}
	} else if options.RootfsMode == "copy" {
		rootfs = filepath.Join(runDir, "rootfs")
		if err := cloneRootfs(img.RootfsPath(), rootfs); err != nil {
			return run.State{}, err
		}
		readOnly = false
	}
	if err := copyImageMetadata(img.Dir, runDir); err != nil {
		return run.State{}, err
	}
	kernel, err := resolveLinuxKernel(options.Kernel, homeDir)
	if err != nil {
		return run.State{}, err
	}
	network := options.Network
	initramfs, err := resolveInitramfs(options.Initramfs, network, homeDir)
	if err != nil {
		return run.State{}, err
	}
	state := run.NewState(name, imageName, img.Dir, runDir, image.LinuxAgentPort)
	state.Network = &network
	state.CPUCount = &options.CPUCount
	state.MemoryMiB = &options.MemoryMiB
	state.KernelPath = kernel
	state.InitramfsPath = initramfs
	state.Shares = []run.Share{{HostPath: rootfs, Tag: "paca-root", MountPoint: "/", ReadOnly: readOnly}}
	state.ScratchDisk = scratch
	state.Publish = options.Publish
	for _, share := range options.Shares {
		if share.HostPath == "" {
			return run.State{}, errors.New("share needs a host path")
		}
		absolute, err := filepath.Abs(share.HostPath)
		if err != nil {
			return run.State{}, err
		}
		share.HostPath = absolute
		state.Shares = append(state.Shares, share)
	}
	if err := state.Save(); err != nil {
		return run.State{}, err
	}
	pid, err := startDaemon(runDir, options.BootTimeout)
	if err != nil {
		return run.State{}, err
	}
	state.PID = pid
	if err := state.Save(); err != nil {
		_ = syscall.Kill(int(pid), syscall.SIGTERM)
		return run.State{}, err
	}
	if err := waitReady(runDir, options.BootTimeout); err != nil {
		_ = syscall.Kill(int(pid), syscall.SIGTERM)
		return run.State{}, err
	}
	cleanup = false
	latest, err := run.Load(runDir)
	if err == nil {
		state = latest
	}
	return state, nil
}

// Daemon is the long-lived process that owns one Linux run's VM.
func Daemon(runDir string, bootTimeout time.Duration) error {
	state, err := run.Load(runDir)
	if err != nil {
		return err
	}
	network := "none"
	if state.UsesNetwork() {
		network = "nat"
	}
	img, err := image.Load(runDir)
	if err != nil {
		return err
	}
	cpu := img.Config.CPUCount
	if state.CPUCount != nil && *state.CPUCount > 0 {
		cpu = *state.CPUCount
	}
	memory := img.Config.MemorySize
	if state.MemoryMiB != nil && *state.MemoryMiB > 0 {
		memory = uint64(*state.MemoryMiB) << 20
	}
	if memory == 0 {
		memory = 512 << 20
	}
	homeDir := filepath.Dir(filepath.Dir(runDir))
	kernel := state.KernelPath
	if kernel == "" {
		var err error
		kernel, err = resolveLinuxKernel("", homeDir)
		if err != nil {
			return err
		}
	}
	initramfs := state.InitramfsPath
	if initramfs == "" {
		var err error
		initramfs, err = resolveInitramfs("", network, homeDir)
		if err != nil {
			return err
		}
	}
	shares := make([]hypervisor.Share, 0, len(state.Shares))
	for _, share := range state.Shares {
		shares = append(shares, hypervisor.Share{HostPath: share.HostPath, Tag: share.Tag, ReadOnly: share.ReadOnly})
	}
	rootfsOverlay := true
	for _, share := range state.Shares {
		if share.Tag == "paca-root" {
			rootfsOverlay = share.ReadOnly
			break
		}
	}
	machine, err := newLinuxMachine(homeDir, hypervisor.Spec{
		Directory:       runDir,
		KernelPath:      kernel,
		InitramfsPath:   initramfs,
		KernelCmdline:   linuxCmdline(rootfsOverlay, state.ScratchDisk != "", network),
		ScratchDiskPath: state.ScratchDisk,
		CPUCount:        cpu,
		MemoryBytes:     memory,
		Shares:          shares,
		SerialLog:       filepath.Join(runDir, "serial.log"),
	})
	if err != nil {
		return err
	}
	defer machine.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := machine.Start(ctx); err != nil {
		return err
	}
	var guestNet *linuxNetwork
	if network == "nat" {
		guestNet, err = startLinuxNetwork(ctx, machine, nil)
		if err != nil {
			_ = machine.Stop(ctx)
			return err
		}
		defer guestNet.Close()
		state.GuestIP = stringPtr(guestNetworkIP)
		_ = state.Save()
	}
	if err := waitForAgent(ctx, machine, state.AgentPort, bootTimeout); err != nil {
		_ = machine.Stop(ctx)
		return err
	}
	if err := mountLinuxShares(ctx, machine, state.AgentPort, state.Shares, linuxShareTransport()); err != nil {
		_ = machine.Stop(ctx)
		return err
	}

	forwarders, err := startAgentForwards(ctx, machine, state.AgentPort, state.Publish, nil)
	if err != nil {
		_ = machine.Stop(ctx)
		return err
	}
	defer forwarders.Close()

	_ = os.Remove(filepath.Join(runDir, run.ReadyName))
	_ = os.Remove(filepath.Join(runDir, run.ControlName))
	if err := os.WriteFile(filepath.Join(runDir, run.ReadyName), nil, 0o644); err != nil {
		_ = machine.Stop(ctx)
		return err
	}
	listener, err := net.Listen("unix", filepath.Join(runDir, run.ControlName))
	if err != nil {
		_ = os.Remove(filepath.Join(runDir, run.ReadyName))
		_ = machine.Stop(ctx)
		return err
	}
	defer listener.Close()
	defer os.Remove(filepath.Join(runDir, run.ReadyName))
	defer os.Remove(filepath.Join(runDir, run.ControlName))

	stopCh := make(chan struct{})
	var stopOnce sync.Once
	shutdown := func() {
		stopOnce.Do(func() {
			_ = machine.Stop(ctx)
			_ = listener.Close()
			close(stopCh)
		})
	}
	signals := make(chan os.Signal, 1)
	signalNotify(signals)
	go func() {
		select {
		case <-signals:
			shutdown()
		case <-stopCh:
		}
	}()
	// If the VM dies unexpectedly (guest panic or a backend VM exit), tear
	// down the daemon instead of leaving a stale ready run serving control
	// requests to a dead guest.
	go func() {
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-stopCh:
				return
			case <-ticker.C:
				if machine.State() == "stopped" {
					shutdown()
					return
				}
			}
		}
	}()
	for {
		conn, err := listener.Accept()
		if err != nil {
			break
		}
		go handleControl(conn, machine, runDir, ctx, shutdown)
	}
	return nil
}

// Stop asks the VM host to stop; force kills a wedged daemon.
func Stop(homeDir, name string, force bool) error {
	state, err := Find(homeDir, name)
	if err != nil {
		return err
	}
	if state.IsAlive() {
		client, dialErr := control.Dial(state.ControlPath(), 10*time.Second)
		if dialErr == nil {
			stopErr := client.Stop(90 * time.Second)
			client.Close()
			if stopErr != nil && !force {
				return stopErr
			}
		} else if !force {
			return dialErr
		}
		if err := killDaemon(state.PID); err != nil && !force {
			return err
		}
	}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		latest, err := Find(homeDir, name)
		if err == nil && !latest.IsAlive() {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	if force {
		return nil
	}
	return fmt.Errorf("run %q did not stop", name)
}

func killDaemon(pid int32) error {
	if pid <= 0 {
		return nil
	}
	if err := syscall.Kill(int(pid), syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	return nil
}

// Remove stops and deletes a run.
func Remove(homeDir, name string, force bool) error {
	state, err := Find(homeDir, name)
	if err != nil {
		return err
	}
	if err := Stop(homeDir, name, force); err != nil {
		return err
	}
	return os.RemoveAll(state.RunDirectory)
}

// IP prints the configured guest address.
func IP(homeDir, name string) (string, error) {
	state, err := Find(homeDir, name)
	if err != nil {
		return "", err
	}
	if state.GuestIP == nil || *state.GuestIP == "" {
		return "", fmt.Errorf("run %q has no guest address", name)
	}
	return *state.GuestIP, nil
}

// Copy copies a host path to a guest path or the reverse.
func Copy(homeDir, source, destination string, timeout time.Duration) error {
	sourceRun, sourcePath, sourceGuest := splitRunPath(homeDir, source)
	destRun, destPath, destGuest := splitRunPath(homeDir, destination)
	if sourceGuest == destGuest {
		return errors.New("copy needs one host path and one <run>:<guest-path>")
	}
	if sourceGuest {
		return copyOut(homeDir, sourceRun, sourcePath, destination, timeout)
	}
	return copyIn(homeDir, destRun, destPath, source, timeout)
}

func copyIn(homeDir, name, guestPath, hostPath string, timeout time.Duration) error {
	state, err := Find(homeDir, name)
	if err != nil {
		return err
	}
	client, err := control.Dial(state.ControlPath(), 10*time.Second)
	if err != nil {
		return err
	}
	defer client.Close()
	info, err := os.Stat(hostPath)
	if err != nil {
		return fmt.Errorf("no such file or directory: %s", hostPath)
	}
	if timeout <= 0 {
		timeout = time.Hour
	}
	var command string
	var input io.Reader
	var tar *exec.Cmd
	tarPath, err := hostTar()
	if err != nil {
		return err
	}
	if info.IsDir() {
		tar = exec.Command(tarPath, "-C", hostPath, "-cf", "-", ".")
		tar.Stderr = os.Stderr
		stdout, err := tar.StdoutPipe()
		if err != nil {
			return err
		}
		if err := tar.Start(); err != nil {
			return err
		}
		input = stdout
		command = "mkdir -p " + shellQuote(guestPath) + " && tar -xf - -C " + shellQuote(guestPath)
	} else {
		file, err := os.Open(hostPath)
		if err != nil {
			return err
		}
		defer file.Close()
		input = file
		destination := filepath.Clean(guestPath)
		command = "mkdir -p " + shellQuote(filepath.Dir(destination)) + " && exec cat > " + shellQuote(destination)
	}
	status, err := client.Exec(protocol.ExecRequest{
		Command:     []string{"/bin/sh", "-c", command},
		Environment: guestEnvironment(),
	}, control.ExecOptions{
		Stdin: input, Timeout: timeout,
		OnStdout: func(data []byte) { _, _ = os.Stdout.Write(data) },
		OnStderr: func(data []byte) { _, _ = os.Stderr.Write(data) },
	})
	if tar != nil {
		if err != nil || status != 0 {
			if tar.Process != nil {
				_ = tar.Process.Kill()
			}
		}
		_ = tar.Wait()
	}
	if err != nil {
		return err
	}
	if status != 0 {
		return fmt.Errorf("copy-in failed with status %d", status)
	}
	return nil
}

func copyOut(homeDir, name, guestPath, hostPath string, timeout time.Duration) error {
	state, err := Find(homeDir, name)
	if err != nil {
		return err
	}
	statusClient, err := control.Dial(state.ControlPath(), 10*time.Second)
	if err != nil {
		return err
	}
	isDir := execStatus(statusClient, "test -d "+shellQuote(guestPath)) == 0
	statusClient.Close()
	client, err := control.Dial(state.ControlPath(), 10*time.Second)
	if err != nil {
		return err
	}
	defer client.Close()
	parent, base := filepath.Dir(guestPath), filepath.Base(guestPath)
	command := []string{"/bin/sh", "-c", "tar -cf - -C " + shellQuote(guestPath) + " ."}
	if !isDir {
		command = []string{"/bin/sh", "-c", "tar -cf - -C " + shellQuote(parent) + " " + shellQuote(base)}
	}
	extractDir, renameFrom, err := copyOutDirectory(hostPath, base, isDir)
	if err != nil {
		return err
	}
	tarPath, err := hostTar()
	if err != nil {
		return err
	}
	tar := exec.Command(tarPath, "-xf", "-", "-C", extractDir)
	stdin, err := tar.StdinPipe()
	if err != nil {
		return err
	}
	tar.Stderr = os.Stderr
	if err := tar.Start(); err != nil {
		return err
	}
	status, execErr := client.Exec(protocol.ExecRequest{
		Command: command, Environment: guestEnvironment(),
	}, control.ExecOptions{
		Timeout: timeout,
		OnStdout: func(data []byte) {
			_, _ = stdin.Write(data)
		},
		OnStderr: func(data []byte) { _, _ = os.Stderr.Write(data) },
	})
	_ = stdin.Close()
	waitErr := tar.Wait()
	if execErr != nil {
		return execErr
	}
	if status != 0 {
		return fmt.Errorf("copy-out failed with status %d", status)
	}
	if waitErr != nil {
		return waitErr
	}
	if renameFrom != "" {
		if err := os.Rename(renameFrom, hostPath); err != nil {
			return fmt.Errorf("copy-out destination: %w", err)
		}
	}
	return nil
}
