//go:build linux

package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/hypervisor"
	"rodent.software/paca/internal/hypervisor/kvm"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/protocol"
	"rodent.software/paca/internal/run"
)

const (
	windowsKVMDiskName      = "disk.qcow2"
	windowsKVMEfivarsName   = "efivars.fd"
	windowsKVMTpmDir        = "vtpm"
	windowsKVMSerialName    = "serial.log"
	windowsKVMBootTimeout   = 180 * time.Second
	windowsKVMDefaultMemory = 4096
)

type windowsKVMHost struct {
	qemuPath     string
	qemuImgPath  string
	firmwareCode string
	firmwareVars string
	secureBoot   bool
	swtpmPath    string
}

func windowsKVMEnv(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

// resolveWindowsKVMTools locates the host-provided QEMU, OVMF and optional
// swtpm binaries/files. Device access is checked separately so tools can be
// inspected without /dev/kvm.
func resolveWindowsKVMTools(vtpm bool) (windowsKVMHost, error) {
	if runtime.GOARCH != "amd64" {
		return windowsKVMHost{}, fmt.Errorf("Windows guests on Linux KVM require a linux/amd64 host, got linux/%s", runtime.GOARCH)
	}
	var host windowsKVMHost
	var err error
	qemu := windowsKVMEnv("PACA_QEMU", "qemu-system-x86_64")
	host.qemuPath, err = exec.LookPath(qemu)
	if err != nil {
		return host, fmt.Errorf("Windows guests on Linux KVM need QEMU (%s); install qemu-system-x86 or set PACA_QEMU: %w", qemu, err)
	}
	host.qemuImgPath, err = findQEMUImg()
	if err != nil {
		return host, err
	}

	codeEnv := os.Getenv("PACA_KVM_FIRMWARE_CODE")
	varsEnv := os.Getenv("PACA_KVM_FIRMWARE_VARS")
	if codeEnv != "" || varsEnv != "" {
		if codeEnv == "" || varsEnv == "" {
			return host, errors.New("set both PACA_KVM_FIRMWARE_CODE and PACA_KVM_FIRMWARE_VARS")
		}
		host.firmwareCode, host.firmwareVars = codeEnv, varsEnv
		host.secureBoot = strings.Contains(strings.ToLower(filepath.Base(codeEnv)), "secboot") ||
			strings.Contains(strings.ToLower(filepath.Base(codeEnv)), "secure")
	} else {
		code, vars, secureBoot, found, err := discoverOVMF()
		if err != nil {
			return host, err
		}
		if !found {
			return host, errors.New("Windows guests on Linux KVM need OVMF firmware (install ovmf/edk2-ovmf, or set PACA_KVM_FIRMWARE_CODE and PACA_KVM_FIRMWARE_VARS)")
		}
		host.firmwareCode, host.firmwareVars, host.secureBoot = code, vars, secureBoot
	}
	for name, path := range map[string]string{"firmware code": host.firmwareCode, "firmware vars": host.firmwareVars} {
		if _, err := os.Stat(path); err != nil {
			return host, fmt.Errorf("Windows guests on Linux KVM: %s %s: %w", name, path, err)
		}
	}
	swtpm := windowsKVMEnv("PACA_SWTPM", "swtpm")
	if path, err := exec.LookPath(swtpm); err == nil {
		host.swtpmPath = path
	} else if vtpm {
		return host, fmt.Errorf("Windows vTPM on Linux KVM needs swtpm (%s); install swtpm or set PACA_SWTPM: %w", swtpm, err)
	}
	return host, nil
}

func findQEMUImg() (string, error) {
	candidate := windowsKVMEnv("PACA_QEMU_IMG", "qemu-img")
	path, err := exec.LookPath(candidate)
	if err != nil {
		return "", fmt.Errorf("Windows guests on Linux KVM need qemu-img (%s); install qemu-utils: %w", candidate, err)
	}
	return path, nil
}

func discoverOVMF() (code, vars string, secureBoot, found bool, err error) {
	type pair struct {
		code       string
		vars       string
		secureBoot bool
	}
	candidates := []pair{
		{"/usr/share/OVMF/OVMF_CODE_4M.secboot.fd", "/usr/share/OVMF/OVMF_VARS_4M.ms.fd", true},
		{"/usr/share/OVMF/OVMF_CODE_4M.fd", "/usr/share/OVMF/OVMF_VARS_4M.fd", false},
		{"/usr/share/edk2/ovmf/OVMF_CODE.secboot.fd", "/usr/share/edk2/ovmf/OVMF_VARS.secboot.fd", true},
		{"/usr/share/edk2/ovmf/OVMF_CODE.fd", "/usr/share/edk2/ovmf/OVMF_VARS.fd", false},
		{"/usr/share/edk2-ovmf/x64/OVMF_CODE.secboot.fd", "/usr/share/edk2-ovmf/x64/OVMF_VARS.fd", true},
		{"/usr/share/edk2-ovmf/x64/OVMF_CODE.fd", "/usr/share/edk2-ovmf/x64/OVMF_VARS.fd", false},
	}
	for _, candidate := range candidates {
		if _, err := os.Stat(candidate.code); err != nil {
			continue
		}
		if _, err := os.Stat(candidate.vars); err != nil {
			continue
		}
		return candidate.code, candidate.vars, candidate.secureBoot, true, nil
	}
	return "", "", false, false, nil
}

func checkWindowsKVMDevices() error {
	for _, device := range []string{"/dev/kvm", "/dev/vhost-vsock"} {
		file, err := os.OpenFile(device, os.O_RDWR, 0)
		if err != nil {
			if device == "/dev/vhost-vsock" {
				return fmt.Errorf("Windows guests on Linux KVM require /dev/vhost-vsock access: %w; add your user to the kvm group or grant an ACL (for example `sudo setfacl -m u:$USER:rw /dev/vhost-vsock`)", err)
			}
			return fmt.Errorf("Windows guests on Linux KVM require /dev/kvm access: %w", err)
		}
		_ = file.Close()
	}
	return nil
}

func windowsKVMAvailable() bool {
	if runtime.GOARCH != "amd64" {
		return false
	}
	if _, err := resolveWindowsKVMTools(false); err != nil {
		return false
	}
	return checkWindowsKVMDevices() == nil
}

// validateWindowsKVMDevicesAt is testable device validation helper.
func validateWindowsKVMDevicesAt(kvmPath, vhostPath string) error {
	for _, device := range []string{kvmPath, vhostPath} {
		file, err := os.OpenFile(device, os.O_RDWR, 0)
		if err != nil {
			return err
		}
		_ = file.Close()
	}
	return nil
}

func validateWindowsKVMNetwork(network string) (string, error) {
	switch network {
	case "", "none":
		return "none", nil
	case "nat":
		return "nat", nil
	default:
		return "", fmt.Errorf("network %q is not supported for Windows guests; use none or nat", network)
	}
}

func ensureWindowsKVMImage(homeDir, target string) (image.Image, error) {
	if target == "" {
		return image.Image{}, errors.New("image reference is required")
	}
	img, err := image.Load(home.ImageDir(homeDir, target))
	if err != nil {
		return image.Image{}, fmt.Errorf("image %q is not local; import or build it first: %w", target, err)
	}
	if err := image.ValidateGuestPlatform(img.Config, runtime.GOOS, runtime.GOARCH, "kvm"); err != nil {
		return image.Image{}, fmt.Errorf("image %s: %w", img.Name, err)
	}
	if _, err := os.Stat(img.DiskPath()); err != nil {
		return image.Image{}, fmt.Errorf("image %s disk %s: %w", img.Name, img.DiskPath(), err)
	}
	if img.Agent == nil {
		return image.Image{}, fmt.Errorf("image %s has no prepared agent marker; install paca-agent.exe as service paca-agent and run `paca image prepare %s`", img.Name, img.Name)
	}
	if img.Agent.GuestOS != "" && img.Agent.GuestOS != "windows" {
		return image.Image{}, fmt.Errorf("image %s agent marker is for %s, not windows", img.Name, img.Agent.GuestOS)
	}
	return img, nil
}

func windowsKVMResources(img image.Image, requestedCPU, requestedMemory int) (int, int, error) {
	cpu := img.Config.CPUCount
	if requestedCPU > 0 {
		cpu = requestedCPU
	}
	if cpu <= 0 {
		cpu = 2
	}
	memory := int(img.Config.MemorySize >> 20)
	if requestedMemory > 0 {
		memory = requestedMemory
	}
	if memory <= 0 {
		memory = windowsKVMDefaultMemory
	}
	caps := HostCapabilities()
	if cpu > caps.CPUs {
		return 0, 0, fmt.Errorf("cpu limit %d exceeds this host's %d CPUs", cpu, caps.CPUs)
	}
	if memory < 1024 {
		return 0, 0, fmt.Errorf("memory limit %d MiB is below the 1024 MiB minimum for Windows guests", memory)
	}
	if caps.MemoryBytes > 0 && uint64(memory)<<20 > caps.MemoryBytes {
		return 0, 0, fmt.Errorf("memory limit %d MiB exceeds this host's %d MiB", memory, caps.MemoryBytes>>20)
	}
	return cpu, memory, nil
}

func windowsKVMEffectiveVTPM(requested bool, img image.Image) bool {
	return requested || img.Config.VTPM
}

func createWindowsKVMDisk(runDir string, img image.Image, qemuImg string) (string, error) {
	destination := filepath.Join(runDir, windowsKVMDiskName)
	base, err := filepath.Abs(img.DiskPath())
	if err != nil {
		return "", err
	}
	format := img.Config.EffectiveDiskFormat()
	if format != "raw" && format != "vhdx" {
		return "", fmt.Errorf("Windows base image has unsupported disk format %q", format)
	}
	args := []string{"create", "-f", "qcow2", "-F", format, "-b", base, destination}
	cmd := exec.Command(qemuImg, args...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("create per-run disk overlay: %w: %s", err, strings.TrimSpace(string(output)))
	}
	return destination, nil
}

func prepareWindowsKVMEfivars(runDir, imageDir string, host windowsKVMHost) (string, error) {
	destination := filepath.Join(runDir, windowsKVMEfivarsName)
	source := host.firmwareVars
	if imageVars := filepath.Join(imageDir, "nvram.bin"); fileExists(imageVars) {
		source = imageVars
	}
	data, err := os.ReadFile(source)
	if err != nil {
		return "", fmt.Errorf("read EFI variables %s: %w", source, err)
	}
	if err := os.WriteFile(destination, data, 0o644); err != nil {
		return "", fmt.Errorf("write per-run EFI variables: %w", err)
	}
	return destination, nil
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func buildWindowsKVMSpec(runDir string, cpu, memoryMiB int, network string, vtpm bool, host windowsKVMHost, diskPath, efivarsPath string) hypervisor.Spec {
	// Guest CID is allocated by kvm.NewMachine from KVMConfig.GuestCID when
	// zero (or PACA_GUEST_CID for deterministic tests).
	spec := hypervisor.Spec{
		Directory:   runDir,
		CPUCount:    cpu,
		MemoryBytes: uint64(memoryMiB) << 20,
		Network:     network,
		SerialLog:   filepath.Join(runDir, windowsKVMSerialName),
		KVM: &hypervisor.KVMConfig{
			Windows: &hypervisor.KVMWindowsConfig{
				DiskPath:         diskPath,
				DiskFormat:       "qcow2",
				EFIVarsPath:      efivarsPath,
				FirmwareCodePath: host.firmwareCode,
				SecureBoot:       host.secureBoot,
				VTPM:             vtpm,
				TPMStateDir:      filepath.Join(runDir, windowsKVMTpmDir),
				QEMUPath:         host.qemuPath,
				SwtpmPath:        host.swtpmPath,
			},
		},
	}
	return spec
}

func createKVMWindows(homeDir, imageName string, options CreateOptions) (run.State, error) {
	if options.RootfsMode != "" {
		return run.State{}, errors.New("--rootfs is only valid for Linux rootfs images")
	}
	if options.Kernel != "" || options.Initramfs != "" {
		return run.State{}, errors.New("Linux VMM options are not valid for Windows guests")
	}
	if options.AgentPath != "" {
		return run.State{}, errors.New("--agent is not valid for Windows guests; the agent is preinstalled in the image")
	}
	if options.Snapshot != "" || options.SnapshotDiskPath != "" || options.SnapshotStatePath != "" || len(options.SnapshotDisks) > 0 {
		return run.State{}, errors.New("--snapshot is only supported for Windows guests on Windows Hyper-V/HCS")
	}
	if options.Pool || options.PoolSlot != "" {
		return run.State{}, errors.New("--pool is not supported for Windows guests on Linux KVM yet")
	}
	if len(options.Shares) > 0 {
		return run.State{}, errors.New("--share is not supported for Windows guests on Linux KVM yet")
	}
	if err := validatePublish(options.Publish); err != nil {
		return run.State{}, err
	}
	network, err := validateWindowsKVMNetwork(options.Network)
	if err != nil {
		return run.State{}, err
	}
	if options.BootTimeout <= 0 {
		options.BootTimeout = windowsKVMBootTimeout
	}
	img, err := ensureWindowsKVMImage(homeDir, imageName)
	if err != nil {
		return run.State{}, err
	}
	cpu, memoryMiB, err := windowsKVMResources(img, options.CPUCount, options.MemoryMiB)
	if err != nil {
		return run.State{}, err
	}
	vtpm := windowsKVMEffectiveVTPM(options.VTPM, img)
	if vtpm && img.Config.OS != "windows" {
		return run.State{}, errors.New("--vtpm is only supported for Windows guests")
	}
	host, err := resolveWindowsKVMTools(vtpm)
	if err != nil {
		return run.State{}, err
	}
	if err := checkWindowsKVMDevices(); err != nil {
		return run.State{}, err
	}
	name := options.Name
	if name == "" {
		name = imageName + "-" + randomSuffix()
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
	if _, err := createWindowsKVMDisk(runDir, img, host.qemuImgPath); err != nil {
		return run.State{}, err
	}
	if _, err := prepareWindowsKVMEfivars(runDir, img.Dir, host); err != nil {
		return run.State{}, err
	}
	if err := copyImageMetadata(img.Dir, runDir); err != nil {
		return run.State{}, err
	}
	state := run.NewState(name, imageName, img.Dir, runDir, img.Agent.Port)
	state.Network = &network
	state.CPUCount = &cpu
	state.MemoryMiB = &memoryMiB
	state.Publish = options.Publish
	state.VTPM = vtpm
	if err := state.Save(); err != nil {
		return run.State{}, err
	}
	pid, err := startDaemon(runDir, options.BootTimeout)
	if err != nil {
		return run.State{}, err
	}
	state.PID = pid
	if err := state.Save(); err != nil {
		_ = killDaemon(pid)
		return run.State{}, err
	}
	if err := waitReady(runDir, options.BootTimeout); err != nil {
		_ = killDaemon(pid)
		return run.State{}, err
	}
	cleanup = false
	latest, err := run.Load(runDir)
	if err == nil {
		state = latest
	}
	return state, nil
}

func daemonKVMWindows(runDir string, state run.State, img image.Image, bootTimeout time.Duration) error {
	network := "none"
	if state.UsesNetwork() {
		network = "nat"
	}
	cpu := img.Config.CPUCount
	if state.CPUCount != nil && *state.CPUCount > 0 {
		cpu = *state.CPUCount
	}
	memory := int(img.Config.MemorySize >> 20)
	if state.MemoryMiB != nil && *state.MemoryMiB > 0 {
		memory = *state.MemoryMiB
	}
	if cpu <= 0 {
		cpu = 2
	}
	if memory <= 0 {
		memory = windowsKVMDefaultMemory
	}
	vtpm := state.VTPM || img.Config.VTPM
	host, err := resolveWindowsKVMTools(vtpm)
	if err != nil {
		return err
	}
	if err := checkWindowsKVMDevices(); err != nil {
		return err
	}
	diskPath := filepath.Join(runDir, windowsKVMDiskName)
	efivarsPath := filepath.Join(runDir, windowsKVMEfivarsName)
	if !fileExists(diskPath) {
		return fmt.Errorf("Windows run is missing its disk overlay %s", diskPath)
	}
	if !fileExists(efivarsPath) {
		return fmt.Errorf("Windows run is missing its EFI variables %s", efivarsPath)
	}
	spec := buildWindowsKVMSpec(runDir, cpu, memory, network, vtpm, host, diskPath, efivarsPath)
	machine, err := kvm.NewMachine(spec)
	if err != nil {
		return err
	}
	defer machine.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := machine.Start(ctx); err != nil {
		return err
	}
	if err := waitForAgent(ctx, machine, state.AgentPort, bootTimeout); err != nil {
		_ = machine.Stop(ctx)
		return err
	}
	if network == "nat" {
		if err := configureWindowsGuestNetwork(machine, state.AgentPort, guestNetworkIP, guestGatewayIP, 24, bootTimeout); err != nil {
			_ = machine.Stop(ctx)
			return err
		}
		state.GuestIP = stringPtr(guestNetworkIP)
		_ = state.Save()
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

func runKVMWindowsGuest(ctx context.Context, homeDir, target string, options RunOptions, command []string) (int32, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if options.Snapshot != "" {
		return 0, errors.New("--snapshot is only supported for Windows guests on Windows Hyper-V/HCS")
	}
	if options.RootfsMode != "" {
		return 0, errors.New("--rootfs is only valid for Linux rootfs images")
	}
	if options.Kernel != "" || options.Initramfs != "" {
		return 0, errors.New("Linux VMM options are not valid for Windows guests")
	}
	if options.AgentPath != "" {
		return 0, errors.New("--agent is not valid for Windows guests; the agent is preinstalled in the image")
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
		options.BootTimeout = windowsKVMBootTimeout
	}
	if options.Timeout <= 0 {
		options.Timeout = 24 * time.Hour
	}
	name := options.Name
	if name == "" {
		name = "run-" + randomSuffix()
	}
	options.Log(fmt.Sprintf("booting %s on Linux KVM (QEMU compatibility backend)", target))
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
	} else {
		defer func() { _ = Stop(homeDir, state.Name, true) }()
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
	request := windowsKVMExecRequest(img, options, command)
	env := make([]string, 0, len(request.Environment))
	for key, value := range request.Environment {
		env = append(env, key+"="+value)
	}
	sort.Strings(env)
	execStart := time.Now()
	status, err := Exec(homeDir, state.Name, ExecOptions{
		Command: request.Command,
		Cwd:     request.Cwd,
		User:    request.User,
		Env:     env,
		Timeout: options.Timeout,
		Stdout:  options.Stdout,
		Stderr:  options.Stderr,
	})
	if err != nil {
		return 0, fmt.Errorf("exec: %w", err)
	}
	if options.Timing {
		options.Log(fmt.Sprintf("exec %d ms", time.Since(execStart).Milliseconds()))
	}
	return status, nil
}

func windowsKVMExecRequest(img image.Image, options RunOptions, command []string) protocol.ExecRequest {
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
		request.Environment = parseWindowsKVMEnv(img.Config.Process.Env)
	}
	if request.Environment == nil {
		request.Environment = map[string]string{}
	}
	for key, value := range parseWindowsKVMEnv(options.Env) {
		request.Environment[key] = value
	}
	return request
}

func parseWindowsKVMEnv(values []string) map[string]string {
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

func commitKVMWindows(homeDir string, state run.State, img image.Image, imageName string, force bool) error {
	if !run.ValidName(imageName) {
		return fmt.Errorf("invalid image name %q", imageName)
	}
	runDir := state.RunDirectory
	overlay := filepath.Join(runDir, windowsKVMDiskName)
	if !fileExists(overlay) {
		return fmt.Errorf("run %q has no Windows disk overlay", state.Name)
	}
	if state.IsAlive() {
		if !state.IsReady() {
			return fmt.Errorf("run %q is still booting; wait for its agent before committing", state.Name)
		}
		var stdout, stderr strings.Builder
		status, err := Exec(homeDir, state.Name, ExecOptions{
			Command: []string{"fsutil.exe", "volume", "flush", "C:"},
			Timeout: time.Minute,
			Stdout:  &stdout,
			Stderr:  &stderr,
		})
		if err != nil {
			return fmt.Errorf("flush guest filesystem: %w", err)
		}
		if status != 0 {
			return fmt.Errorf("flush guest filesystem failed with status %d: %s", status, strings.TrimSpace(stderr.String()))
		}
		if err := Stop(homeDir, state.Name, false); err != nil {
			return err
		}
	}
	format := img.Config.EffectiveDiskFormat()
	if format != "vhdx" {
		format = "raw"
	}
	qemuImg, err := findQEMUImg()
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(homeDir, ".commit-"+state.Name+"-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	outputName := "disk.img"
	if format == "vhdx" {
		outputName = "disk.vhdx"
	}
	output := filepath.Join(tmp, outputName)
	cmd := exec.Command(qemuImg, "convert", "-O", format, overlay, output)
	if combined, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("convert committed Windows disk: %w: %s", err, strings.TrimSpace(string(combined)))
	}
	options := image.ImportOptions{
		Name:       imageName,
		OS:         "windows",
		Arch:       img.Config.Arch,
		Boot:       "disk",
		DiskFormat: format,
		Disk:       output,
		CPUCount:   img.Config.CPUCount,
		MemoryMiB:  int(img.Config.MemorySize >> 20),
		VTPM:       img.Config.VTPM || state.VTPM,
		Force:      force,
	}
	if vars := filepath.Join(runDir, windowsKVMEfivarsName); fileExists(vars) {
		options.NVRAM = vars
	}
	imported, err := image.Import(homeDir, options)
	if err != nil {
		return err
	}
	copyRunConfig(runDir, imported.Dir)
	if state.VTPM && !img.Config.VTPM {
		imported.Config.VTPM = true
		data, err := json.MarshalIndent(imported.Config, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(imported.Dir, "config.json"), data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func capabilitiesWindowsKVM() (windows, vtpm bool) {
	if !windowsKVMAvailable() {
		return false, false
	}
	host, err := resolveWindowsKVMTools(false)
	if err != nil {
		return false, false
	}
	return true, host.swtpmPath != ""
}
