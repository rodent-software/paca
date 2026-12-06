//go:build linux

// Package runtime implements the Linux rootfs microVM path: pull an OCI image,
// share its rootfs over virtio-fs, boot Cloud Hypervisor and run one command
// through the guest agent.
package runtime

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"rodent.software/paca/internal/agentbin"
	"rodent.software/paca/internal/guest"
	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/hypervisor"
	"rodent.software/paca/internal/hypervisor/kvm"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/oci"
	"rodent.software/paca/internal/protocol"
	"rodent.software/paca/internal/run"
)

// RunOptions are the flags accepted by `paca run` on Linux.
type RunOptions struct {
	Name            string
	Kernel          string
	Initramfs       string
	CloudHypervisor string
	VirtioFSD       string
	AgentPath       string
	CPUCount        int
	MemoryMiB       int
	User            string
	Cwd             string
	Env             []string
	Timeout         time.Duration
	BootTimeout     time.Duration
	Keep            bool
	Timing          bool
	RootfsMode      string // "memory" (tmpfs overlay) or "disk" (per-run copy)
	Network         string // "none" (default) or "nat"
	Publish         []string
	Stdout          io.Writer
	Stderr          io.Writer
	Log             func(string)
}

// ExitError reports a non-zero guest status without an infrastructure error.
type ExitError struct{ Status int32 }

func (e ExitError) Error() string { return fmt.Sprintf("command exited with status %d", e.Status) }

// Run boots a Linux OCI image and runs one command. A non-zero guest status is
// returned as ExitError; the caller decides whether to print it.
func Run(ctx context.Context, homeDir, target string, options RunOptions, command []string) (int32, error) {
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

	img, err := ensureLinuxImage(ctx, homeDir, target, options)
	if err != nil {
		return 0, err
	}
	if !img.IsRootfs() {
		return 0, fmt.Errorf("%s is %s/%s, not a Linux rootfs image", img.Name, img.Config.OS, img.Config.Arch)
	}
	if _, err := os.Stat(filepath.Join(img.RootfsPath(), "bin", "sh")); err != nil {
		if _, err := os.Stat(filepath.Join(img.RootfsPath(), "usr", "bin", "env")); err != nil {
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

	kernel, err := resolveAsset(options.Kernel, "PACA_LINUX_KERNEL", filepath.Join(homeDir, "assets", "linux", "vmlinuz"))
	if err != nil {
		return 0, err
	}
	initramfs, err := resolveInitramfs(options.Initramfs, network, homeDir)
	if err != nil {
		return 0, err
	}
	vmm, err := resolveBinary(options.CloudHypervisor, "PACA_CLOUD_HYPERVISOR", filepath.Join(homeDir, "bin", "cloud-hypervisor"), "cloud-hypervisor")
	if err != nil {
		return 0, err
	}
	virtiofsd, _ := resolveBinary(options.VirtioFSD, "PACA_VIRTIOFSD", filepath.Join(homeDir, "bin", "virtiofsd"), "virtiofsd")

	machine, err := kvm.NewMachine(hypervisor.Spec{
		Directory:       runDir,
		KernelPath:      kernel,
		InitramfsPath:   initramfs,
		KernelCmdline:   linuxCmdline(overlay, scratch != "", network),
		ScratchDiskPath: scratch,
		CPUCount:        options.CPUCount,
		MemoryBytes:     uint64(options.MemoryMiB) << 20,
		Shares:          []hypervisor.Share{{HostPath: rootfs, Tag: "paca-root", ReadOnly: readOnly}},
		SerialLog:       filepath.Join(runDir, "serial.log"),
		VMMPath:         vmm,
		VirtioFSDPath:   virtiofsd,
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
	var net *linuxNetwork
	if network == "nat" {
		net, err = startLinuxNetwork(runDir, options.Log)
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
	forwarders, err := startLinuxForwards(ctx, machine, image.LinuxAgentPort, options.Publish, options.Log)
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

func cloneRootfs(source, destination string) error {
	attempts := [][]string{
		{"--reflink=auto", "-a", source, destination},
		{"-a", source, destination},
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

func ensureLinuxImage(ctx context.Context, homeDir, target string, options RunOptions) (image.Image, error) {
	if target == "" {
		return image.Image{}, errors.New("image reference is required")
	}
	if run.ValidName(target) {
		if img, err := image.Load(home.ImageDir(homeDir, target)); err == nil {
			if err := ensureAgent(img, options); err != nil {
				return image.Image{}, err
			}
			return image.Load(img.Dir)
		}
	} else if ref, err := oci.ParseReference(target); err == nil {
		// A reference such as alpine:3.22 maps to the local name used by
		// `image pull`; use it instead of trying to pull over an existing image.
		local := oci.DefaultImageName(ref)
		if img, err := image.Load(home.ImageDir(homeDir, local)); err == nil {
			if err := ensureAgent(img, options); err != nil {
				return image.Image{}, err
			}
			return image.Load(img.Dir)
		}
	}
	var agent []byte
	var err error
	if options.AgentPath != "" {
		agent, err = os.ReadFile(options.AgentPath)
		if err != nil {
			return image.Image{}, err
		}
	} else {
		agent, err = agentbin.Linux().Binary()
		if err != nil {
			return image.Image{}, fmt.Errorf("no embedded Linux agent: %w; run Scripts/build-agents.sh or pass --agent", err)
		}
	}
	options.Log(fmt.Sprintf("pulling %s", target))
	img, err := image.Pull(ctx, homeDir, target, image.PullOptions{
		Agent: agent,
		Log:   options.Log,
	})
	if err != nil {
		return image.Image{}, err
	}
	if err := ensureAgent(img, options); err != nil {
		return image.Image{}, err
	}
	return image.Load(img.Dir)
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
	if len(command) == 0 && img.OCIConfig != nil {
		command = append(command, img.OCIConfig.Config.Entrypoint...)
		command = append(command, img.OCIConfig.Config.Cmd...)
	}
	if len(command) == 0 {
		command = []string{"/bin/sh"}
	}
	request := protocol.ExecRequest{Command: command, User: options.User, Cwd: options.Cwd}
	if img.OCIConfig != nil {
		if request.User == "" {
			request.User = img.OCIConfig.Config.User
		}
		if request.Cwd == "" {
			request.Cwd = img.OCIConfig.Config.WorkingDir
		}
		request.Environment = parseEnv(img.OCIConfig.Config.Env)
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
	return "console=ttyS0 panic=-1 rdinit=/init paca.vsock_port=1024 paca.share_tag=paca-root paca.agent=1 paca.overlay=" + overlayValue +
		" paca.scratch=" + scratchValue + " paca.net=" + netValue +
		" paca.net_port=" + strconv.Itoa(guestNetworkPort) +
		" paca.net_ip=" + guestNetworkIP + "/24 paca.net_gateway=" + guestGatewayIP +
		" paca.net_dns=" + guestDNS
}

func stringPtr(value string) *string { return &value }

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
	if value == "" {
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

func resolveBinary(flagValue, envName, local, name string) (string, error) {
	value := flagValue
	if value == "" {
		value = os.Getenv(envName)
	}
	if value == "" {
		value = local
	}
	if strings.ContainsRune(value, os.PathSeparator) {
		if _, err := os.Stat(value); err != nil {
			return "", err
		}
		return filepath.Abs(value)
	}
	if path, err := exec.LookPath(value); err == nil {
		return filepath.Abs(path)
	}
	if _, err := os.Stat(local); err == nil {
		return filepath.Abs(local)
	}
	return "", fmt.Errorf("%s not found (set %s)", name, envName)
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

func randomSuffix() string {
	return strconv.FormatInt(time.Now().UnixNano()&0xffffff, 16)
}
