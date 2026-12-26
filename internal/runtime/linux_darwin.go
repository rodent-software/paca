//go:build darwin

package runtime

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/hypervisor"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/netpolicy"
	"rodent.software/paca/internal/run"
)

// createLinux prepares a Linux rootfs run on macOS. The image rootfs is shared
// read-only over virtio-fs and the guest builds its writable overlay in tmpfs
// (memory) or on a per-run ext4 scratch disk (disk), matching the KVM path.
func createLinux(homeDir, imageName string, options CreateOptions) (run.State, error) {
	if len(options.Policies) > 0 && options.Network != "nat" {
		return run.State{}, errors.New("--policy requires --network nat; --network none has no network")
	}
	if len(options.Secrets) > 0 && options.Snapshot != "" {
		return run.State{}, errors.New("--secret cannot be combined with --snapshot")
	}
	if err := validatePublish(options.Publish); err != nil {
		return run.State{}, err
	}
	switch options.RootfsMode {
	case "", "memory", "disk", "copy":
	default:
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
	if err := validateLinuxLimits(options.CPUCount, options.MemoryMiB); err != nil {
		return run.State{}, err
	}
	if err := reconcileSecretState(homeDir); err != nil {
		return run.State{}, err
	}
	img, err := ensureLinuxImage(homeDir, imageName, RunOptions{AgentPath: options.AgentPath})
	if err != nil {
		return run.State{}, err
	}
	if err := ensureLinuxGuestAssets(context.Background(), homeDir, options.Kernel, options.Initramfs, nil); err != nil {
		return run.State{}, err
	}

	name := options.Name
	if name == "" {
		name = imageName + "-" + randomSuffix()
	}
	if !run.ValidName(name) {
		return run.State{}, fmt.Errorf("invalid run name %q", name)
	}
	if err := os.MkdirAll(home.Runs(homeDir), 0o755); err != nil {
		return run.State{}, err
	}
	runDir := home.RunDir(homeDir, name)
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
		stopDaemon(pid)
		return run.State{}, err
	}
	if err := waitReady(runDir, options.BootTimeout); err != nil {
		stopDaemon(pid)
		return run.State{}, err
	}
	cleanup = false
	latest, err := run.Load(runDir)
	if err == nil {
		state = latest
	}
	return state, nil
}

// daemonLinux owns a Linux VZ guest for `paca create`/`exec`/`cp`.
func daemonLinux(runDir string, state run.State, img image.Image, bootTimeout time.Duration) error {
	network := "none"
	if state.UsesNetwork() {
		network = "nat"
	}
	policy, err := loadRunPolicy(runDir, state)
	if err != nil {
		return err
	}
	cpu := img.Config.CPUCount
	if state.CPUCount != nil && *state.CPUCount > 0 {
		cpu = *state.CPUCount
	}
	if cpu <= 0 {
		cpu = 2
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

	stopCh := make(chan struct{})
	var stopOnce sync.Once
	var listener net.Listener
	var listenerMu sync.Mutex
	shutdown := func() {
		stopOnce.Do(func() {
			listenerMu.Lock()
			current := listener
			listenerMu.Unlock()
			if current != nil {
				_ = current.Close()
			}
			cancel()
			_ = machine.Stop(context.Background())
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
	defer shutdown()

	if err := machine.Start(ctx); err != nil {
		return err
	}
	if network == "nat" {
		guestNet, err := startLinuxNetwork(ctx, machine, state.Name, runDir, policy, nil)
		if err != nil {
			return err
		}
		defer guestNet.Close()
		state.GuestIP = stringPtr(guestNetworkIP)
		_ = state.Save()
	}
	if err := waitForAgent(ctx, machine, state.AgentPort, bootTimeout); err != nil {
		return err
	}
	allShares := append(append([]run.Share(nil), state.Shares...), secretShares...)
	if err := mountLinuxShares(ctx, machine, state.AgentPort, allShares, linuxShareTransport()); err != nil {
		return err
	}
	if err := installSecretTargets(ctx, machine, state.AgentPort, secretMounts); err != nil {
		return err
	}
	forwarders, err := startAgentForwards(ctx, machine, state.AgentPort, state.Publish, nil)
	if err != nil {
		return err
	}
	defer forwarders.Close()

	_ = os.Remove(filepath.Join(runDir, run.ReadyName))
	_ = os.Remove(filepath.Join(runDir, run.ControlName))
	control, err := net.Listen("unix", filepath.Join(runDir, run.ControlName))
	if err != nil {
		return err
	}
	defer control.Close()
	defer os.Remove(filepath.Join(runDir, run.ControlName))
	listenerMu.Lock()
	listener = control
	listenerMu.Unlock()
	if err := os.WriteFile(filepath.Join(runDir, run.ReadyName), nil, 0o644); err != nil {
		return err
	}
	defer os.Remove(filepath.Join(runDir, run.ReadyName))

	for {
		conn, err := control.Accept()
		if err != nil {
			break
		}
		go handleControl(conn, machine, runDir, ctx, shutdown)
	}
	return nil
}
