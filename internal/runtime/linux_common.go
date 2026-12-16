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
	"rodent.software/paca/internal/protocol"
	"rodent.software/paca/internal/run"
)

// Run boots a Linux Paca image and runs one command. A non-zero guest status is
// returned as ExitError; the caller decides whether to print it.
func Run(ctx context.Context, homeDir, target string, options RunOptions, command []string) (int32, error) {
	if options.Snapshot != "" {
		return 0, errors.New("--snapshot requires a Windows host with Hyper-V")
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

	img, err := ensureLinuxImage(homeDir, target, options)
	if err != nil {
		return 0, err
	}
	if _, err := os.Lstat(filepath.Join(img.RootfsPath(), "bin", "sh")); err != nil {
		if _, err := os.Lstat(filepath.Join(img.RootfsPath(), "usr", "bin", "env")); err != nil {
			return 0, fmt.Errorf("%s rootfs has neither /bin/sh nor /usr/bin/env", img.Name)
		}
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
	cleanup := true
	defer func() {
		if cleanup && !options.Keep {
			_ = os.RemoveAll(runDir)
		}
	}()

	rootfs := img.RootfsPath()
	readOnly := true
	overlay := true
	scratch := ""
	if options.RootfsMode == "disk" {
		scratch = filepath.Join(runDir, "scratch.ext4")
		if err := cloneScratch(homeDir, scratch); err != nil {
			return 0, err
		}
	} else if options.RootfsMode == "copy" {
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
	state.CPUCount = &options.CPUCount
	state.MemoryMiB = &options.MemoryMiB
	state.Shares = []run.Share{{HostPath: rootfs, Tag: "paca-root", MountPoint: "/", ReadOnly: readOnly}}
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

	machine, err := newLinuxMachine(homeDir, hypervisor.Spec{
		Directory:       runDir,
		KernelPath:      kernel,
		InitramfsPath:   initramfs,
		KernelCmdline:   linuxCmdline(overlay, scratch != "", network),
		ScratchDiskPath: scratch,
		CPUCount:        options.CPUCount,
		MemoryBytes:     uint64(options.MemoryMiB) << 20,
		Shares:          []hypervisor.Share{{HostPath: rootfs, Tag: "paca-root", ReadOnly: readOnly}},
		SerialLog:       filepath.Join(runDir, "serial.log"),
		VMMPath:         options.CloudHypervisor,
		VirtioFSDPath:   options.VirtioFSD,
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
		net, err = startLinuxNetwork(ctx, runDir, machine, options.Log)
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
	if img.Config.OS == "darwin" {
		if runtime.GOOS == "darwin" {
			return fmt.Errorf("%s is a macOS disk image; use `paca create`/`paca exec` for macOS guests", img.Name)
		}
		return fmt.Errorf("image %s is darwin/%s; macOS guests run only on Apple hardware", img.Name, img.Config.Arch)
	}
	if img.Config.OS != "linux" {
		return fmt.Errorf("image %s is %s/%s; this host runs Linux rootfs guests, not %s",
			img.Name, img.Config.OS, img.Config.Arch, img.Config.OS)
	}
	if !img.IsRootfs() {
		return fmt.Errorf("%s is a Linux disk image; this host runs Linux rootfs images", img.Name)
	}
	if img.Config.Arch == "" {
		return fmt.Errorf("%s has no guest architecture in its config", img.Name)
	}
	if img.Config.Arch != runtime.GOARCH {
		return fmt.Errorf("image %s is linux/%s; this %s host can only run linux/%s rootfs guests (emulation is not supported)",
			img.Name, img.Config.Arch, runtime.GOARCH, runtime.GOARCH)
	}
	return nil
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

func execRequest(img image.Image, options RunOptions, command []string) protocol.ExecRequest {
	if len(command) == 0 && img.Config.Process != nil {
		command = append(command, img.Config.Process.Entrypoint...)
		command = append(command, img.Config.Process.Cmd...)
	}
	if len(command) == 0 {
		command = []string{"/bin/sh"}
	}
	request := protocol.ExecRequest{Command: command, User: options.User, Cwd: options.Cwd}
	if img.Config.Process != nil {
		if request.User == "" {
			request.User = img.Config.Process.User
		}
		if request.Cwd == "" {
			request.Cwd = img.Config.Process.WorkingDir
		}
		request.Environment = parseEnv(img.Config.Process.Env)
	}
	if request.Environment == nil {
		request.Environment = map[string]string{}
	}
	for key, value := range parseEnv(options.Env) {
		request.Environment[key] = value
	}
	return request
}

func parseEnv(values []string) map[string]string {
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
		" paca.net_dns=" + guestDNS + " paca.share_transport=" + linuxShareTransport()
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

func cloneScratch(homeDir, destination string) error {
	template := os.Getenv("PACA_SCRATCH_TEMPLATE")
	if template == "" {
		template = filepath.Join(homeDir, "assets", "linux", "scratch.ext4")
	}
	if _, err := os.Stat(template); err != nil {
		return fmt.Errorf("scratch template %s: %w (run Scripts/install-linux-assets.sh)", template, err)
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
	return "", fmt.Errorf("Linux kernel missing under %s (tried %s); run Scripts/install-linux-assets.sh or set PACA_LINUX_KERNEL",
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

func validateLinuxLimits(cpu, memoryMiB int) error {
	if cpu > 0 && cpu > runtime.NumCPU() {
		return fmt.Errorf("cpu limit %d exceeds this host's %d CPUs", cpu, runtime.NumCPU())
	}
	if memoryMiB > 0 && memoryMiB < 128 {
		return fmt.Errorf("memory limit %d MiB is below the 128 MiB minimum", memoryMiB)
	}
	return nil
}

func copyImageMetadata(source, destination string) error {
	for _, name := range []string{"config.json", "agent.json", "manifest.json", "source.json"} {
		data, err := os.ReadFile(filepath.Join(source, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(destination, name), data, 0o644); err != nil {
			return err
		}
	}
	return nil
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
			options := "trans=virtio,version=9p2000.L,msize=65536"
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
		if err != nil || status != 0 {
			return fmt.Errorf("mount share %s: %v %s", share.Tag, err, output.String())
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

func guestEnvironment() map[string]string {
	return map[string]string{"PATH": "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"}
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

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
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
