//go:build linux

package runtime

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"rodent.software/paca/internal/control"
	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/hypervisor"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/netpolicy"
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
	if len(options.Policies) > 0 && options.Network != "nat" {
		return run.State{}, errors.New("--policy requires --network nat; --network none has no network")
	}
	if len(options.Secrets) > 0 && options.Snapshot != "" {
		return run.State{}, errors.New("--secret cannot be combined with --snapshot")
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
	if err := reconcileSecretState(homeDir); err != nil {
		return run.State{}, err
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
	if err := ensureLinuxGuestAssets(context.Background(), homeDir, options.Kernel, options.Initramfs, nil); err != nil {
		return run.State{}, err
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
			cleanupSecretSourceSpecs(runDir)
			_ = os.RemoveAll(runDir)
		}
	}()
	var policy *netpolicy.Policy
	policy, err = preparePolicyForImage(img, options.Policies, options.Network, runDir, options.NoImagePolicy)
	if err != nil {
		return run.State{}, err
	}
	secretSpecs, err := normalizeSecretSpecs(options.Secrets, "linux")
	if err != nil {
		return run.State{}, err
	}
	rootfs := img.RootfsPath()
	readOnly := true
	scratch := ""
	switch options.RootfsMode {
	case "disk":
		scratch = filepath.Join(runDir, "scratch.ext4")
		if err := prepareLinuxScratchDisk(homeDir, scratch, linuxScratchDiskBytes(img, options.DiskSizeBytes)); err != nil {
			return run.State{}, err
		}
	case "copy":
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
	applyPolicyState(&state, policy, runDir)
	state.CPUCount = &options.CPUCount
	state.MemoryMiB = &options.MemoryMiB
	state.KernelPath = kernel
	state.InitramfsPath = initramfs
	state.Shares = []run.Share{{HostPath: rootfs, Tag: "paca-root", MountPoint: "/", ReadOnly: readOnly}}
	state.Secrets = secretSpecs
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
	if err := validateSecretTargetsForShares(secretSpecs, state.Shares, "linux"); err != nil {
		return run.State{}, err
	}
	if err := saveSecretSources(runDir, secretSpecs); err != nil {
		return run.State{}, err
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
	policy, err := loadRunPolicy(runDir, state)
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
	secretSpecs, err := loadSecretSources(runDir, state.Secrets)
	if err != nil {
		return err
	}
	secretMounts, err := prepareSecretMounts(homeDir, runDir, secretSpecs, "linux", state.Shares)
	if err != nil {
		return err
	}
	defer cleanupSecretStaging(runDir)
	secretShares := secretShareList(secretMounts)
	shares := make([]hypervisor.Share, 0, len(state.Shares)+len(secretShares))
	for _, share := range state.Shares {
		shares = append(shares, hypervisor.Share{HostPath: share.HostPath, Tag: share.Tag, ReadOnly: share.ReadOnly})
	}
	for _, share := range secretShares {
		shares = append(shares, hypervisor.Share{HostPath: share.HostPath, Tag: share.Tag, ReadOnly: true})
	}
	rootfsOverlay := true
	for _, share := range state.Shares {
		if share.Tag == "paca-root" {
			rootfsOverlay = share.ReadOnly
			break
		}
	}
	machine, err := newLinuxMachine(homeDir, hypervisor.Spec{
		Directory:   runDir,
		CPUCount:    cpu,
		MemoryBytes: memory,
		Shares:      shares,
		SerialLog:   filepath.Join(runDir, "serial.log"),
		Linux: &hypervisor.LinuxConfig{
			KernelPath:      kernel,
			InitramfsPath:   initramfs,
			KernelCmdline:   linuxCmdline(rootfsOverlay, state.ScratchDisk != "", network),
			ScratchDiskPath: state.ScratchDisk,
		},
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
		guestNet, err = startLinuxNetwork(ctx, machine, state.Name, runDir, policy, nil)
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
	allShares := append(append([]run.Share(nil), state.Shares...), secretShares...)
	if err := mountLinuxShares(ctx, machine, state.AgentPort, allShares, linuxShareTransport()); err != nil {
		_ = machine.Stop(ctx)
		return err
	}
	if err := installSecretTargets(ctx, machine, state.AgentPort, secretMounts); err != nil {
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
		cleanupGuestSecretTargets(homeDir, name, state)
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
			cleanupSecretStaging(latest.RunDirectory)
			cleanupSecretRootfsPaths(latest)
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	if force {
		cleanupSecretStaging(state.RunDirectory)
		cleanupSecretRootfsPaths(state)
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
	cleanupSecretSourceSpecs(state.RunDirectory)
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
		return copyOutLinuxGuest(homeDir, sourceRun, sourcePath, destination, timeout)
	}
	return copyInLinuxGuest(homeDir, destRun, destPath, source, timeout)
}
