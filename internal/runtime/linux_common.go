//go:build linux || darwin

package runtime

// This file is the Linux-guest path shared by the KVM and VZ backends. The
// rootfs image, initramfs, overlay and agent protocol are identical; the
// hypervisor constructor, share transport and guest-network transport differ.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"rodent.software/paca/internal/agentbin"
	"rodent.software/paca/internal/guest"
	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/hypervisor"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/netpolicy"
	"rodent.software/paca/internal/protocol"
	"rodent.software/paca/internal/run"
)

// runLinux boots a Linux Paca image and runs one command and returns its exit status.
func runLinux(ctx context.Context, homeDir, target string, options RunOptions, command []string) (int32, error) {
	if options.Snapshot != "" {
		return 0, errors.New("snapshot restore is not supported for Linux guests")
	}
	if options.VTPM {
		return 0, errors.New("--vtpm is only supported for Windows HCS guests")
	}
	if len(options.Shares) > 0 {
		return 0, errors.New("--share is not supported for one-shot Linux runs; use paca create --share instead")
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
	if options.RootfsMode != "" && options.RootfsMode != "memory" && options.RootfsMode != "disk" && options.RootfsMode != "copy" {
		return 0, fmt.Errorf("rootfs mode must be memory, disk or copy")
	}
	if options.Network == "" {
		options.Network = "none"
	}
	if options.Network != "none" && options.Network != "nat" {
		return 0, fmt.Errorf("network must be none or nat")
	}
	if len(options.Policies) > 0 && options.Network != "nat" {
		return 0, errors.New("--policy requires --network nat; --network none has no network")
	}
	if err := validatePublish(options.Publish); err != nil {
		return 0, err
	}
	if options.BootTimeout <= 0 {
		options.BootTimeout = 60 * time.Second
	}
	if options.Timeout <= 0 {
		options.Timeout = 24 * time.Hour
	}
	if options.CPUCount <= 0 {
		options.CPUCount = 2
	}
	if options.MemoryMiB <= 0 {
		options.MemoryMiB = 512
	}
	if err := validateLinuxLimits(options.CPUCount, options.MemoryMiB); err != nil {
		return 0, err
	}
	if err := reconcileSecretState(homeDir); err != nil {
		return 0, err
	}

	img, err := ensureLinuxImage(homeDir, target, options)
	if err != nil {
		return 0, err
	}
	if _, err := os.Lstat(filepath.Join(img.RootfsPath(), "bin", "sh")); err != nil {
		if _, err := os.Lstat(filepath.Join(img.RootfsPath(), "usr", "bin", "env")); err != nil {
			return 0, fmt.Errorf("%s rootfs has neither /bin/sh nor /usr/bin/env", img.Name)
		}
	}
	if err := ensureLinuxGuestAssets(ctx, homeDir, options.Kernel, options.Initramfs, options.Log); err != nil {
		return 0, err
	}

	name := options.Name
	if name == "" {
		name = "run-" + randomSuffix()
	}
	if !run.ValidName(name) {
		return 0, fmt.Errorf("invalid run name %q", name)
	}
	runDir := home.RunDir(homeDir, name)
	if _, err := os.Stat(runDir); err == nil {
		return 0, fmt.Errorf("run %q already exists", name)
	}
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return 0, err
	}
	var policy *netpolicy.Policy
	cleanup := true
	defer func() {
		if cleanup && !options.Keep {
			if policy != nil {
				preserveNetworkLog(homeDir, runDir, name, options.Log)
			}
			_ = os.RemoveAll(runDir)
		}
	}()
	policy, err = preparePolicyForImage(img, options.Policies, options.Network, runDir, options.NoImagePolicy)
	if err != nil {
		return 0, err
	}
	secretSpecs, err := normalizeSecretSpecs(options.Secrets, "linux")
	if err != nil {
		return 0, err
	}
	secretMounts, err := prepareSecretMounts(homeDir, runDir, secretSpecs, "linux")
	if err != nil {
		return 0, err
	}
	defer cleanupSecretStaging(runDir)
	secretShares := secretShareList(secretMounts)

	rootfs := img.RootfsPath()
	readOnly := true
	overlay := true
	scratch := ""
	switch options.RootfsMode {
	case "disk":
		scratch = filepath.Join(runDir, "scratch.ext4")
		if err := prepareLinuxScratchDisk(homeDir, scratch, linuxScratchDiskBytes(img, options.DiskSizeBytes)); err != nil {
			return 0, err
		}
	case "copy":
		rootfs = filepath.Join(runDir, "rootfs")
		if err := cloneRootfs(img.RootfsPath(), rootfs); err != nil {
			return 0, err
		}
		readOnly = false
		overlay = false
	}
	network := options.Network
	state := run.NewState(name, img.Name, img.Dir, runDir, image.LinuxAgentPort)
	state.Network = &network
	applyPolicyState(&state, policy, runDir)
	state.CPUCount = &options.CPUCount
	state.MemoryMiB = &options.MemoryMiB
	state.Shares = []run.Share{{HostPath: rootfs, Tag: "paca-root", MountPoint: "/", ReadOnly: readOnly}}
	state.Secrets = secretSpecs
	state.ScratchDisk = scratch
	state.Publish = options.Publish
	if err := state.Save(); err != nil {
		return 0, err
	}

	kernel, err := resolveLinuxKernel(options.Kernel, homeDir)
	if err != nil {
		return 0, err
	}
	initramfs, err := resolveInitramfs(options.Initramfs, network, homeDir)
	if err != nil {
		return 0, err
	}
	state.KernelPath = kernel
	state.InitramfsPath = initramfs
	_ = state.Save()

	machineShares := []hypervisor.Share{{HostPath: rootfs, Tag: "paca-root", ReadOnly: readOnly}}
	for _, share := range secretShares {
		machineShares = append(machineShares, hypervisor.Share{HostPath: share.HostPath, Tag: share.Tag, ReadOnly: true})
	}
	machine, err := newLinuxMachine(homeDir, hypervisor.Spec{
		Directory:   runDir,
		CPUCount:    options.CPUCount,
		MemoryBytes: uint64(options.MemoryMiB) << 20,
		Shares:      machineShares,
		SerialLog:   filepath.Join(runDir, "serial.log"),
		Linux: &hypervisor.LinuxConfig{
			KernelPath:      kernel,
			InitramfsPath:   initramfs,
			KernelCmdline:   linuxCmdline(overlay, scratch != "", network),
			ScratchDiskPath: scratch,
		},
	})
	if err != nil {
		return 0, err
	}
	defer machine.Close()
	options.Log(fmt.Sprintf("booting %s with %s", img.Name, kernel))
	bootStart := time.Now()
	if err := machine.Start(ctx); err != nil {
		return 0, err
	}
	// VZ keeps a guest alive independently of the Go wrapper. Stop it on every
	// return path, including a guest exec timeout, so a one-shot run never
	// leaves a VM behind.
	defer func() { _ = machine.Stop(context.Background()) }()
	var net *linuxNetwork
	if network == "nat" {
		net, err = startLinuxNetwork(ctx, machine, name, runDir, policy, options.Log)
		if err != nil {
			return 0, err
		}
		defer net.Close()
		state.GuestIP = stringPtr(guestNetworkIP)
		_ = state.Save()
	}
	conn, err := machine.AgentConn(ctx, image.LinuxAgentPort, options.BootTimeout)
	if err != nil {
		return 0, withSerial(err, runDir)
	}
	client, err := guest.Connect(conn, 10*time.Second)
	if err != nil {
		return 0, withSerial(err, runDir)
	}
	defer client.Close()
	if len(secretShares) > 0 {
		if err := mountLinuxShares(ctx, machine, image.LinuxAgentPort, secretShares, linuxShareTransport()); err != nil {
			return 0, err
		}
		if err := installSecretTargets(ctx, machine, image.LinuxAgentPort, secretMounts); err != nil {
			return 0, err
		}
	}
	forwarders, err := startAgentForwards(ctx, machine, image.LinuxAgentPort, options.Publish, options.Log)
	if err != nil {
		return 0, err
	}
	defer forwarders.Close()
	// Ctrl-C/SIGTERM closes the exec and stops the VM before the deferred
	// Close runs. Without this, the agent exec would keep running until the
	// host process was killed.
	go func() {
		<-ctx.Done()
		client.Close()
		_ = machine.Stop(context.Background())
	}()
	boot := time.Since(bootStart)

	request := execRequest(img, options, command)
	execStart := time.Now()
	status, err := client.Exec(request, guest.ExecOptions{
		Timeout:  options.Timeout,
		OnStdout: func(data []byte) { _, _ = options.Stdout.Write(data) },
		OnStderr: func(data []byte) { _, _ = options.Stderr.Write(data) },
	})
	if err != nil {
		return 0, withSerial(fmt.Errorf("exec: %w", err), runDir)
	}
	if options.Timing {
		options.Log(fmt.Sprintf("boot %d ms, exec %d ms", boot.Milliseconds(), time.Since(execStart).Milliseconds()))
	}
	cleanup = !options.Keep
	return status, nil
}

func ensureLinuxImage(homeDir, target string, options RunOptions) (image.Image, error) {
	if target == "" {
		return image.Image{}, errors.New("image reference is required")
	}
	img, err := image.Load(home.ImageDir(homeDir, target))
	if err != nil {
		return image.Image{}, fmt.Errorf("image %q is not local; build or import it first: %w", target, err)
	}
	if err := validateLinuxGuest(img); err != nil {
		return image.Image{}, err
	}
	if err := ensureAgent(img, options); err != nil {
		return image.Image{}, err
	}
	return image.Load(img.Dir)
}

func validateLinuxGuest(img image.Image) error {
	if img.Config.OS == "windows" {
		if runtime.GOOS == "darwin" {
			return fmt.Errorf("image %s is windows/%s; Windows guests are not supported on macOS hosts (use Windows Hyper-V/HCS)", img.Name, img.Config.Arch)
		}
		return fmt.Errorf("image %s is windows/%s; Windows guests are not supported on Linux hosts (use Windows Hyper-V/HCS)", img.Name, img.Config.Arch)
	}
	if img.Config.OS == "darwin" {
		if runtime.GOOS == "darwin" {
			return fmt.Errorf("%s is a macOS disk image; use `paca create`/`paca exec` for macOS guests", img.Name)
		}
		return fmt.Errorf("image %s is darwin/%s; macOS guests run only on Apple hardware", img.Name, img.Config.Arch)
	}
	return validateLinuxRootfsImage(img)
}

func ensureAgent(img image.Image, options RunOptions) error {
	if !img.IsRootfs() {
		return fmt.Errorf("%s is %s/%s, not a Linux rootfs image", img.Name, img.Config.OS, img.Config.Arch)
	}
	need := options.AgentPath != "" || img.Agent == nil || img.Agent.Port != image.LinuxAgentPort
	if !need {
		return nil
	}
	var agent []byte
	var err error
	if options.AgentPath != "" {
		agent, err = os.ReadFile(options.AgentPath)
		if err != nil {
			return err
		}
	} else {
		agent, err = agentbin.Linux().Binary()
		if err != nil {
			return fmt.Errorf("no embedded Linux agent: %w; run Scripts/build-agents.sh or pass --agent", err)
		}
	}
	return image.InstallLinuxAgent(img.Dir, agent, image.LinuxAgentPort)
}

func linuxCmdline(overlay, scratch bool, network string) string {
	overlayValue := "1"
	if !overlay {
		overlayValue = "0"
	}
	scratchValue := "0"
	if scratch {
		scratchValue = "1"
	}
	netValue := "0"
	if network == "nat" {
		netValue = "1"
	}
	console := "console=ttyS0"
	if runtime.GOOS == "darwin" {
		console = "console=hvc0 console=ttyS0"
	} else if runtime.GOARCH == "arm64" {
		console = "console=ttyAMA0"
	}
	return console + " panic=-1 rdinit=/init paca.vsock_port=1024 paca.share_tag=paca-root paca.agent=1 paca.overlay=" + overlayValue +
		" paca.scratch=" + scratchValue + " paca.net=" + netValue +
		" paca.net_port=" + strconv.Itoa(guestNetworkPort) +
		" paca.net_ip=" + guestNetworkIP + "/24 paca.net_gateway=" + guestGatewayIP +
		" paca.net_dns=" + guestDNS + " paca.share_transport=" + linuxShareTransport() +
		" paca.time=" + strconv.FormatInt(time.Now().Unix(), 10)
}

func stringPtr(value string) *string { return &value }

func randomSuffix() string {
	return strconv.FormatInt(time.Now().UnixNano()&0xffffff, 16)
}

func cloneRootfs(source, destination string) error {
	attempts := [][]string{
		{"--reflink=auto", "-a", source, destination},
		{"-a", source, destination},
	}
	if runtime.GOOS == "darwin" {
		attempts = [][]string{
			{"-c", "-R", source, destination},
			{"-R", source, destination},
		}
	}
	var last []byte
	for _, args := range attempts {
		cmd := exec.Command("cp", args...)
		if out, err := cmd.CombinedOutput(); err == nil {
			return nil
		} else {
			last = out
			_ = os.RemoveAll(destination)
		}
	}
	return fmt.Errorf("copy rootfs: %s", strings.TrimSpace(string(last)))
}

// prepareLinuxScratchDisk creates the per-run writable overlay disk. The
// shipped template is cloned when its default size matches; a custom size is
// created as a sparse raw disk and formatted by guestinit on first mount.
func prepareLinuxScratchDisk(homeDir, destination string, size uint64) error {
	if size == 0 {
		size = defaultLinuxScratchDiskSize
	}
	if size == defaultLinuxScratchDiskSize {
		return cloneScratch(homeDir, destination)
	}
	if size > uint64(^uint64(0)>>1) {
		return fmt.Errorf("scratch disk size %d is too large", size)
	}
	file, err := os.OpenFile(destination, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("create scratch disk: %w", err)
	}
	if err := file.Truncate(int64(size)); err != nil {
		_ = file.Close()
		_ = os.Remove(destination)
		return fmt.Errorf("size scratch disk: %w", err)
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(destination)
		return fmt.Errorf("create scratch disk: %w", err)
	}
	return nil
}

func cloneScratch(homeDir, destination string) error {
	template := os.Getenv("PACA_SCRATCH_TEMPLATE")
	if template == "" {
		template = filepath.Join(homeDir, "assets", "linux", "scratch.ext4")
	}
	if _, err := os.Stat(template); err != nil {
		return fmt.Errorf("scratch template %s: %w (run `paca assets install-linux --force`)", template, err)
	}
	attempts := [][]string{
		{"--reflink=auto", "--sparse=always", template, destination},
		{"--sparse=always", template, destination},
	}
	if runtime.GOOS == "darwin" {
		attempts = [][]string{
			{"-c", template, destination},
			{template, destination},
		}
	}
	var last []byte
	for _, args := range attempts {
		cmd := exec.Command("cp", args...)
		if out, err := cmd.CombinedOutput(); err == nil {
			return nil
		} else {
			last = out
			_ = os.Remove(destination)
		}
	}
	return fmt.Errorf("copy scratch disk: %s", strings.TrimSpace(string(last)))
}

func resolveLinuxKernel(flagValue, homeDir string) (string, error) {
	if flagValue != "" {
		return resolveAsset(flagValue, "", "")
	}
	if value := os.Getenv("PACA_LINUX_KERNEL"); value != "" {
		return resolveAsset(value, "", "")
	}
	names := []string{"vmlinuz", "Image"}
	// Virtualization.framework on Apple silicon and the arm64 direct KVM VMM
	// boot an uncompressed arm64 Image. Intel Macs and x86_64 KVM boot the
	// normal vmlinuz/bzImage, so only prefer Image on arm64 hosts.
	if runtime.GOARCH == "arm64" {
		names = []string{"Image", "vmlinuz"}
	}
	for _, name := range names {
		candidate := filepath.Join(homeDir, "assets", "linux", name)
		if _, err := os.Stat(candidate); err == nil {
			return filepath.Abs(candidate)
		}
	}
	return "", fmt.Errorf("linux kernel missing under %s (tried %s); run `paca assets install-linux` or set PACA_LINUX_KERNEL",
		filepath.Join(homeDir, "assets", "linux"), strings.Join(names, ", "))
}

func resolveInitramfs(flagValue, network, homeDir string) (string, error) {
	if flagValue != "" {
		return resolveAsset(flagValue, "", "")
	}
	envName := "PACA_LINUX_INITRAMFS"
	name := "initramfs.cpio.gz"
	if network == "nat" {
		envName = "PACA_LINUX_INITRAMFS_NET"
		name = "initramfs-net.cpio.gz"
	}
	return resolveAsset("", envName, filepath.Join(homeDir, "assets", "linux", name))
}

func resolveAsset(flagValue, envName, fallback string) (string, error) {
	value := flagValue
	if value == "" && envName != "" {
		value = os.Getenv(envName)
	}
	if value == "" {
		value = fallback
	}
	if _, err := os.Stat(value); err != nil {
		return "", fmt.Errorf("%s missing: %w", value, err)
	}
	absolute, err := filepath.Abs(value)
	if err != nil {
		return "", err
	}
	return absolute, nil
}

func withSerial(err error, runDir string) error {
	data, readErr := os.ReadFile(filepath.Join(runDir, "serial.log"))
	if readErr != nil || len(data) == 0 {
		return err
	}
	if len(data) > 4000 {
		data = data[len(data)-4000:]
	}
	return fmt.Errorf("%w; serial.log: %s", err, strings.TrimSpace(string(data)))
}

// mountLinuxShares mounts each non-root share with a fresh agent connection:
// the Paca agent protocol serves one command per connection.
func mountLinuxShares(ctx context.Context, machine hypervisor.Machine, port uint32, shares []run.Share, transport string) error {
	for _, share := range stateSharesWithoutRoot(shares) {
		if share.MountPoint == "" {
			continue
		}
		var script string
		if transport == "9p" {
			options := "trans=virtio,version=9p2000.L,msize=262144"
			if share.ReadOnly {
				options += ",ro"
			}
			script = fmt.Sprintf(`/bin/mkdir -p %s && /bin/mount -t 9p -o %s %s %s`,
				shellQuote(share.MountPoint), options, shellQuote(share.Tag), shellQuote(share.MountPoint))
		} else {
			options := ""
			if share.ReadOnly {
				options = "-o ro"
			}
			script = fmt.Sprintf(`/bin/mkdir -p %s && /bin/mount -t virtiofs %s %s %s`,
				shellQuote(share.MountPoint), options, shellQuote(share.Tag), shellQuote(share.MountPoint))
		}
		agent, err := connectAgent(ctx, machine, port)
		if err != nil {
			return fmt.Errorf("mount share %s: %w", share.Tag, err)
		}
		var output strings.Builder
		status, err := agent.Exec(protocol.ExecRequest{
			Command:     []string{"/bin/sh", "-c", script},
			Environment: guestEnvironment(),
		}, guest.ExecOptions{
			Timeout:  30 * time.Second,
			OnStdout: func(data []byte) { output.Write(data) },
			OnStderr: func(data []byte) { output.Write(data) },
		})
		agent.Close()
		if err != nil {
			return fmt.Errorf("mount share %s: %w (%s)", share.Tag, err, output.String())
		}
		if status != 0 {
			return fmt.Errorf("mount share %s exited %d: %s", share.Tag, status, output.String())
		}
	}
	return nil
}

func stateSharesWithoutRoot(shares []run.Share) []run.Share {
	result := make([]run.Share, 0, len(shares))
	for _, share := range shares {
		if share.Tag == "paca-root" {
			continue
		}
		result = append(result, share)
	}
	return result
}

func hostTar() (string, error) {
	if path, err := exec.LookPath("tar"); err == nil {
		return path, nil
	}
	for _, path := range []string{"/usr/bin/tar", "/bin/tar"} {
		if _, err := os.Stat(path); err == nil {
			return path, nil
		}
	}
	return "", errors.New("tar not found on the host")
}

// copyOutDirectory returns the directory a tar stream should be extracted
// into and, when a file source is being written to a new or renamed
// destination, the extracted path that must be renamed to hostPath after
// extraction. A directory source is copied into the destination directory; a
// file source uses the destination itself unless the destination already exists
// as a directory.
func copyOutDirectory(hostPath, guestBase string, sourceIsDir bool) (extractDir, renameFrom string, err error) {
	if sourceIsDir {
		return hostPath, "", os.MkdirAll(hostPath, 0o755)
	}
	if info, statErr := os.Stat(hostPath); statErr == nil && info.IsDir() {
		return hostPath, "", nil
	}
	parent := filepath.Dir(hostPath)
	if parent == "" {
		parent = "."
	}
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return "", "", err
	}
	if guestBase == "" {
		return "", "", errors.New("copy-out source has no file name")
	}
	return parent, filepath.Join(parent, guestBase), nil
}
