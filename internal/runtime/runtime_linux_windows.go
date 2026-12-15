//go:build windows

package runtime

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"rodent.software/paca/internal/control"
	"rodent.software/paca/internal/guest"
	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/hypervisor"
	"rodent.software/paca/internal/hypervisor/hcs"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/linuxhcs"
	"rodent.software/paca/internal/protocol"
	"rodent.software/paca/internal/run"
)

const linuxHCSSharePort = 50001

// /tmp and /var/tmp are real directories in the guest's extracted rootfs, so
// keep them in the layer; /proc, /sys, /dev and /run are runtime mounts.
const commitLinuxHCSArchive = "tar -cf -" +
	" --exclude=./proc --exclude=./sys --exclude=./dev" +
	" --exclude=./run -C / ."

func validateLinuxWindowsRunOptions(options RunOptions) (string, error) {
	network := options.Network
	if network == "" {
		network = "none"
	}
	if network != "none" {
		return "", fmt.Errorf("network %q is not supported for Linux guests on Windows yet; use none", options.Network)
	}
	if options.VTPM {
		return "", errors.New("--vtpm is only supported for Windows guests")
	}
	if options.Snapshot != "" {
		return "", errors.New("--snapshot is only supported for Windows guests")
	}
	if len(options.Shares) > 0 {
		return "", errors.New("--share is not supported for Linux guests on Windows yet")
	}
	if options.CloudHypervisor != "" || options.VirtioFSD != "" {
		return "", errors.New("Linux VMM options are not valid for HCS Linux guests")
	}
	if options.AgentPath != "" {
		return "", errors.New("--agent is not supported for Linux guests on Windows; the agent is shipped in the HCS initramfs")
	}
	switch options.RootfsMode {
	case "", "memory", "copy":
	case "disk":
		return "", errors.New("--rootfs disk is not supported for Linux guests on Windows yet")
	default:
		return "", fmt.Errorf("rootfs mode must be memory or copy on Windows, got %q", options.RootfsMode)
	}
	if err := validatePublish(options.Publish); err != nil {
		return "", err
	}
	return network, nil
}

func validateLinuxWindowsCreateOptions(options CreateOptions) (string, error) {
	network := options.Network
	if network == "" {
		network = "none"
	}
	if network != "none" {
		return "", fmt.Errorf("network %q is not supported for Linux guests on Windows yet; use none", options.Network)
	}
	if options.VTPM {
		return "", errors.New("--vtpm is only supported for Windows guests")
	}
	if options.Snapshot != "" {
		return "", errors.New("--snapshot is only supported for Windows guests")
	}
	if options.SnapshotDiskPath != "" || options.SnapshotStatePath != "" || len(options.SnapshotDisks) > 0 {
		return "", errors.New("snapshot restore is only supported for Windows guests")
	}
	if options.Pool || options.PoolSlot != "" {
		return "", errors.New("--pool is not supported for Linux guests on Windows yet")
	}
	if len(options.Shares) > 0 {
		return "", errors.New("--share is not supported for Linux guests on Windows yet")
	}
	if options.CloudHypervisor != "" || options.VirtioFSD != "" {
		return "", errors.New("Linux VMM options are not valid for HCS Linux guests")
	}
	if options.AgentPath != "" {
		return "", errors.New("--agent is not supported for Linux guests on Windows; the agent is shipped in the HCS initramfs")
	}
	switch options.RootfsMode {
	case "", "memory", "copy":
	case "disk":
		return "", errors.New("--rootfs disk is not supported for Linux guests on Windows yet")
	default:
		return "", fmt.Errorf("rootfs mode must be memory or copy on Windows, got %q", options.RootfsMode)
	}
	if err := validatePublish(options.Publish); err != nil {
		return "", err
	}
	return network, nil
}

func linuxWindowsResources(img image.Image, requestedCPU, requestedMemory int) (int, int, error) {
	cpu := img.Config.CPUCount
	if requestedCPU > 0 {
		cpu = requestedCPU
	}
	if cpu <= 0 {
		cpu = 2
	}
	if cpu > runtime.NumCPU() {
		return 0, 0, fmt.Errorf("cpu limit %d exceeds this host's %d CPUs", cpu, runtime.NumCPU())
	}
	memory := int(img.Config.MemorySize >> 20)
	if requestedMemory > 0 {
		memory = requestedMemory
	}
	if memory <= 0 {
		memory = 1024
	}
	if memory < 128 {
		return 0, 0, fmt.Errorf("memory limit %d MiB is below the 128 MiB minimum", memory)
	}
	return cpu, memory, nil
}

func ensureLinuxHCSImage(homeDir, target string) (image.Image, error) {
	if target == "" {
		return image.Image{}, errors.New("image reference is required")
	}
	img, err := image.Load(home.ImageDir(homeDir, target))
	if err != nil {
		return image.Image{}, fmt.Errorf("image %q is not local; import or build it first: %w", target, err)
	}
	if img.Config.OS != "linux" {
		return image.Image{}, fmt.Errorf("image %s is %s/%s; this Windows host runs Linux rootfs images or Windows disk images",
			img.Name, img.Config.OS, img.Config.Arch)
	}
	if !img.IsRootfs() {
		return image.Image{}, fmt.Errorf("%s is a Linux disk image; Linux guests on Windows run rootfs images", img.Name)
	}
	if img.Config.Arch == "" {
		return image.Image{}, fmt.Errorf("%s has no guest architecture in its config", img.Name)
	}
	if img.Config.Arch != runtime.GOARCH {
		return image.Image{}, fmt.Errorf("image %s is linux/%s; this Windows host runs linux/%s rootfs guests",
			img.Name, img.Config.Arch, runtime.GOARCH)
	}
	layers, err := img.RootfsLayers()
	if err != nil {
		return image.Image{}, err
	}
	if len(layers) == 0 {
		return image.Image{}, fmt.Errorf("image %s has no streamable rootfs layers; import with --rootfs-tar on Windows or build it in a guest", img.Name)
	}
	return img, nil
}

func prepareLinuxHCSTransport(img image.Image, runDir string) (string, []string, error) {
	layers, err := img.RootfsLayers()
	if err != nil {
		return "", nil, err
	}
	if len(layers) == 0 {
		return "", nil, fmt.Errorf("image %s has no rootfs layers", img.Name)
	}
	transport := filepath.Join(runDir, "transport")
	if err := os.MkdirAll(transport, 0o755); err != nil {
		return "", nil, err
	}
	names := make([]string, 0, len(layers))
	for index, source := range layers {
		name := fmt.Sprintf("rootfs.%04d.tar.gz", index)
		target := filepath.Join(transport, name)
		if err := os.Link(source, target); err != nil {
			if copyErr := copyWindowsFile(source, target); copyErr != nil {
				return "", nil, fmt.Errorf("stage rootfs layer %d: %w", index, copyErr)
			}
		}
		names = append(names, name)
	}
	return transport, names, nil
}

func linuxHCSCmdline(layers []string) string {
	return "console=ttyS0,115200 earlyprintk=serial panic=-1 rdinit=/init" +
		" paca.agent=1 paca.vsock_port=" + fmt.Sprintf("%d", image.LinuxAgentPort) +
		" paca.share_tag=paca-root paca.share_port=" + fmt.Sprintf("%d", linuxHCSSharePort) +
		" paca.rootfs_layers=" + strings.Join(layers, ",")
}

func linuxTransportLayers(runDir string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(runDir, "transport"))
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".tar.gz") {
			continue
		}
		names = append(names, entry.Name())
	}
	sort.Strings(names)
	if len(names) == 0 {
		return nil, errors.New("run has no staged rootfs layers")
	}
	return names, nil
}

func newLinuxHCSMachine(runDir string, state run.State, img image.Image, transport string, layers []string, kernel, initramfs string) (hypervisor.Machine, error) {
	cpu, memory, err := linuxWindowsResources(img, valueOrZero(state.CPUCount), valueOrZero(state.MemoryMiB))
	if err != nil {
		return nil, err
	}
	return hcs.NewMachine(hypervisor.Spec{
		Directory:     runDir,
		KernelPath:    kernel,
		InitramfsPath: initramfs,
		KernelCmdline: linuxHCSCmdline(layers),
		CPUCount:      cpu,
		MemoryBytes:   uint64(memory) << 20,
		Network:       "none",
		Shares:        []hypervisor.Share{{HostPath: transport, Tag: "paca-root", ReadOnly: true}},
		SerialLog:     filepath.Join(runDir, "serial.log"),
	})
}

func valueOrZero(value *int) int {
	if value == nil {
		return 0
	}
	return *value
}

func linuxSerialTail(runDir string) string {
	data, err := os.ReadFile(filepath.Join(runDir, "serial.log"))
	if err != nil || len(data) == 0 {
		return ""
	}
	if len(data) > 2000 {
		data = data[len(data)-2000:]
	}
	return strings.TrimSpace(string(data))
}

func linuxHCSExecRequest(img image.Image, options RunOptions, command []string) protocol.ExecRequest {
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
		request.Environment = windowsParseEnv(img.Config.Process.Env)
	}
	if request.Environment == nil {
		request.Environment = map[string]string{}
	}
	for key, value := range windowsParseEnv(options.Env) {
		request.Environment[key] = value
	}
	if _, ok := request.Environment["PATH"]; !ok {
		request.Environment["PATH"] = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
	}
	return request
}

func runLinuxWindows(ctx context.Context, homeDir, target string, options RunOptions, command []string) (int32, error) {
	network, err := validateLinuxWindowsRunOptions(options)
	if err != nil {
		return 0, err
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
	if options.BootTimeout <= 0 {
		options.BootTimeout = 60 * time.Second
	}
	if options.Timeout <= 0 {
		options.Timeout = 24 * time.Hour
	}
	img, err := ensureLinuxHCSImage(homeDir, target)
	if err != nil {
		return 0, err
	}
	cpu, memory, err := linuxWindowsResources(img, options.CPUCount, options.MemoryMiB)
	if err != nil {
		return 0, err
	}
	assets, err := linuxhcs.Resolve(homeDir, options.Kernel, options.Initramfs)
	if err != nil {
		return 0, err
	}
	name := options.Name
	if name == "" {
		name = "run-" + windowsRandomSuffix()
	}
	if !run.ValidName(name) {
		return 0, fmt.Errorf("invalid run name %q", name)
	}
	runsDir := home.Runs(homeDir)
	if err := os.MkdirAll(runsDir, 0o755); err != nil {
		return 0, err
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
	transport, layers, err := prepareLinuxHCSTransport(img, runDir)
	if err != nil {
		return 0, err
	}
	if err := copyWindowsImageMetadata(img.Dir, runDir); err != nil {
		return 0, err
	}
	state := run.NewState(name, target, img.Dir, runDir, image.LinuxAgentPort)
	state.PID = int32(os.Getpid())
	state.Network = &network
	state.CPUCount = &cpu
	state.MemoryMiB = &memory
	state.KernelPath = assets.KernelPath
	state.InitramfsPath = assets.InitramfsPath
	state.Shares = []run.Share{{HostPath: transport, Tag: "paca-root", ReadOnly: true}}
	state.Publish = options.Publish
	if err := state.Save(); err != nil {
		return 0, err
	}
	machine, err := newLinuxHCSMachine(runDir, state, img, transport, layers, assets.KernelPath, assets.InitramfsPath)
	if err != nil {
		return 0, err
	}
	defer machine.Close()
	options.Log(fmt.Sprintf("booting %s with HCS Linux (%s)", img.Name, assets.KernelPath))
	bootStart := time.Now()
	if err := machine.Start(ctx); err != nil {
		return 0, err
	}
	defer func() { _ = machine.Stop(context.Background()) }()
	conn, err := machine.AgentConn(ctx, image.LinuxAgentPort, options.BootTimeout)
	if err != nil {
		if serial := linuxSerialTail(runDir); serial != "" {
			return 0, fmt.Errorf("guest agent: %w; serial.log: %s", err, serial)
		}
		return 0, fmt.Errorf("guest agent: %w", err)
	}
	client, err := guest.Connect(conn, 10*time.Second)
	if err != nil {
		return 0, fmt.Errorf("guest agent handshake: %w", err)
	}
	defer client.Close()
	forwards, err := startAgentForwards(ctx, machine, image.LinuxAgentPort, options.Publish, options.Log)
	if err != nil {
		return 0, err
	}
	defer forwards.Close()
	go func() {
		<-ctx.Done()
		client.Close()
		_ = machine.Stop(context.Background())
	}()
	boot := time.Since(bootStart)
	request := linuxHCSExecRequest(img, options, command)
	execStart := time.Now()
	status, err := client.Exec(request, guest.ExecOptions{
		Timeout:  options.Timeout,
		OnStdout: func(data []byte) { _, _ = options.Stdout.Write(data) },
		OnStderr: func(data []byte) { _, _ = options.Stderr.Write(data) },
	})
	if err != nil {
		return 0, fmt.Errorf("exec: %w", err)
	}
	if options.Timing {
		options.Log(fmt.Sprintf("boot %d ms, exec %d ms", boot.Milliseconds(), time.Since(execStart).Milliseconds()))
	}
	cleanup = !options.Keep
	return status, nil
}

func createLinuxWindows(homeDir, imageName string, options CreateOptions) (run.State, error) {
	network, err := validateLinuxWindowsCreateOptions(options)
	if err != nil {
		return run.State{}, err
	}
	if options.BootTimeout <= 0 {
		options.BootTimeout = 60 * time.Second
	}
	img, err := ensureLinuxHCSImage(homeDir, imageName)
	if err != nil {
		return run.State{}, err
	}
	cpu, memory, err := linuxWindowsResources(img, options.CPUCount, options.MemoryMiB)
	if err != nil {
		return run.State{}, err
	}
	assets, err := linuxhcs.Resolve(homeDir, options.Kernel, options.Initramfs)
	if err != nil {
		return run.State{}, err
	}
	name := options.Name
	if name == "" {
		name = imageName + "-" + windowsRandomSuffix()
	}
	if !run.ValidName(name) {
		return run.State{}, fmt.Errorf("invalid run name %q", name)
	}
	runsDir := home.Runs(homeDir)
	if err := os.MkdirAll(runsDir, 0o755); err != nil {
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
			_ = os.RemoveAll(runDir)
		}
	}()
	transport, _, err := prepareLinuxHCSTransport(img, runDir)
	if err != nil {
		return run.State{}, err
	}
	if err := copyWindowsImageMetadata(img.Dir, runDir); err != nil {
		return run.State{}, err
	}
	state := run.NewState(name, imageName, img.Dir, runDir, image.LinuxAgentPort)
	state.Network = &network
	state.CPUCount = &cpu
	state.MemoryMiB = &memory
	state.KernelPath = assets.KernelPath
	state.InitramfsPath = assets.InitramfsPath
	state.Shares = []run.Share{{HostPath: transport, Tag: "paca-root", ReadOnly: true}}
	state.Publish = options.Publish
	if err := state.Save(); err != nil {
		return run.State{}, err
	}
	pid, err := startWindowsDaemon(runDir, options.BootTimeout, options.WatchParent)
	if err != nil {
		return run.State{}, err
	}
	state.PID = pid
	if err := state.Save(); err != nil {
		_ = killWindowsDaemon(pid)
		return run.State{}, err
	}
	if err := waitWindowsReady(runDir, options.BootTimeout); err != nil {
		_ = killWindowsDaemon(pid)
		return run.State{}, err
	}
	cleanup = false
	if latest, err := run.Load(runDir); err == nil {
		state = latest
	}
	return state, nil
}

func daemonLinuxWindows(runDir string, bootTimeout time.Duration, parentPID int32) error {
	state, err := run.Load(runDir)
	if err != nil {
		return err
	}
	img, err := image.Load(runDir)
	if err != nil {
		return err
	}
	if img.Config.OS != "linux" {
		return fmt.Errorf("image %s is %s, not linux", img.Name, img.Config.OS)
	}
	if state.Network != nil && *state.Network != "" && *state.Network != "none" {
		return fmt.Errorf("Linux guests on Windows only support --network none, got %q", *state.Network)
	}
	if bootTimeout <= 0 {
		bootTimeout = 60 * time.Second
	}
	homeDir := filepath.Dir(filepath.Dir(runDir))
	kernel := state.KernelPath
	if kernel == "" {
		kernel = os.Getenv("PACA_LINUX_KERNEL")
	}
	initramfs := state.InitramfsPath
	if initramfs == "" {
		initramfs = os.Getenv("PACA_LINUX_INITRAMFS")
	}
	assets, err := linuxhcs.Resolve(homeDir, kernel, initramfs)
	if err != nil {
		return err
	}
	layers, err := linuxTransportLayers(runDir)
	if err != nil {
		return err
	}
	transport := filepath.Join(runDir, "transport")
	state.KernelPath = assets.KernelPath
	state.InitramfsPath = assets.InitramfsPath
	machine, err := newLinuxHCSMachine(runDir, state, img, transport, layers, assets.KernelPath, assets.InitramfsPath)
	if err != nil {
		return err
	}
	defer machine.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stopCh := make(chan struct{})
	var stopOnce sync.Once
	var listenerMu sync.Mutex
	var listener net.Listener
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
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	go func() {
		select {
		case <-signals:
			shutdown()
		case <-stopCh:
		}
	}()
	defer shutdown()
	if parentPID > 0 {
		go func() {
			ticker := time.NewTicker(500 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-stopCh:
					return
				case <-ticker.C:
					if !windowsProcessAlive(parentPID) {
						shutdown()
						return
					}
				}
			}
		}()
	}
	if err := machine.Start(ctx); err != nil {
		return err
	}
	if err := waitWindowsAgent(ctx, machine, state.AgentPort, bootTimeout); err != nil {
		return err
	}
	forwards, err := startAgentForwards(ctx, machine, state.AgentPort, state.Publish, func(message string) {
		fmt.Fprintln(os.Stderr, message)
	})
	if err != nil {
		return err
	}
	defer forwards.Close()
	if err := os.WriteFile(filepath.Join(runDir, run.ReadyName), nil, 0o644); err != nil {
		return err
	}
	controlListener, err := net.Listen("unix", filepath.Join(runDir, run.ControlName))
	if err != nil {
		_ = os.Remove(filepath.Join(runDir, run.ReadyName))
		return err
	}
	listenerMu.Lock()
	listener = controlListener
	listenerMu.Unlock()
	defer controlListener.Close()
	defer os.Remove(filepath.Join(runDir, run.ReadyName))
	defer os.Remove(filepath.Join(runDir, run.ControlName))
	for {
		conn, err := controlListener.Accept()
		if err != nil {
			break
		}
		go handleWindowsControl(conn, machine, runDir, ctx, shutdown)
	}
	return nil
}

func isLinuxWindowsRun(homeDir, name string) bool {
	state, err := Find(homeDir, name)
	if err != nil {
		return false
	}
	img, err := image.Load(state.RunDirectory)
	return err == nil && img.Config.OS == "linux"
}

func linuxGuestEnv() map[string]string {
	return map[string]string{"PATH": "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"}
}

func linuxShellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

func linuxCopyInWindows(homeDir, name, guestPath, hostPath string, timeout time.Duration) error {
	state, err := Find(homeDir, name)
	if err != nil {
		return err
	}
	if !state.IsAlive() || !state.IsReady() {
		return fmt.Errorf("run %q is not ready", name)
	}
	info, err := os.Stat(hostPath)
	if err != nil {
		return fmt.Errorf("no such file or directory: %s", hostPath)
	}
	if timeout <= 0 {
		timeout = time.Hour
	}
	guestPath = path.Clean(strings.ReplaceAll(guestPath, "\\", "/"))
	var command []string
	if info.IsDir() {
		command = []string{"/bin/sh", "-c", "mkdir -p " + linuxShellQuote(guestPath) + " && tar -xf - -C " + linuxShellQuote(guestPath)}
	} else {
		parent := path.Dir(guestPath)
		command = []string{"/bin/sh", "-c", "mkdir -p " + linuxShellQuote(parent) + " && cat > " + linuxShellQuote(guestPath)}
	}
	var stdin io.Reader
	var pr *io.PipeReader
	var tarErr chan error
	if info.IsDir() {
		var pw *io.PipeWriter
		pr, pw = io.Pipe()
		tarErr = make(chan error, 1)
		go func() {
			tw := tar.NewWriter(pw)
			writeErr := linuxWriteHostTar(tw, hostPath)
			closeErr := tw.Close()
			if writeErr == nil {
				writeErr = closeErr
			}
			if writeErr != nil {
				_ = pw.CloseWithError(writeErr)
			} else {
				_ = pw.Close()
			}
			tarErr <- writeErr
		}()
		stdin = pr
	} else {
		file, err := os.Open(hostPath)
		if err != nil {
			return err
		}
		defer file.Close()
		stdin = file
	}
	client, err := control.Dial(state.ControlPath(), 10*time.Second)
	if err != nil {
		return err
	}
	defer client.Close()
	var stderr strings.Builder
	status, execErr := client.Exec(protocol.ExecRequest{Command: command, Environment: linuxGuestEnv()}, control.ExecOptions{
		Stdin: stdin, Timeout: timeout,
		OnStderr: func(data []byte) { stderr.Write(data) },
	})
	if pr != nil {
		_ = pr.Close()
	}
	var writeErr error
	if tarErr != nil {
		writeErr = <-tarErr
	}
	if execErr != nil {
		return execErr
	}
	if writeErr != nil {
		return fmt.Errorf("copy-in tar: %w", writeErr)
	}
	if status != 0 {
		return fmt.Errorf("copy-in failed with status %d: %s", status, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func linuxWriteHostTar(tw *tar.Writer, hostPath string) error {
	return filepath.WalkDir(hostPath, func(current string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(hostPath, current)
		if err != nil {
			return err
		}
		if relative == "." {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		link := ""
		if info.Mode()&os.ModeSymlink != 0 {
			link, err = os.Readlink(current)
			if err != nil {
				return err
			}
		}
		header, err := tar.FileInfoHeader(info, link)
		if err != nil {
			return err
		}
		header.Name = filepath.ToSlash(relative)
		if info.IsDir() {
			header.Name += "/"
		}
		header.ModTime = time.Unix(0, 0)
		if err := tw.WriteHeader(header); err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		file, err := os.Open(current)
		if err != nil {
			return err
		}
		defer file.Close()
		_, err = io.Copy(tw, file)
		return err
	})
}

func linuxCopyOutWindows(homeDir, name, guestPath, hostPath string, timeout time.Duration) error {
	state, err := Find(homeDir, name)
	if err != nil {
		return err
	}
	if !state.IsAlive() || !state.IsReady() {
		return fmt.Errorf("run %q is not ready", name)
	}
	if timeout <= 0 {
		timeout = time.Hour
	}
	guestPath = path.Clean(strings.ReplaceAll(guestPath, "\\", "/"))
	probeClient, err := control.Dial(state.ControlPath(), 10*time.Second)
	if err != nil {
		return err
	}
	var probeErr strings.Builder
	probeCommand := "test -d " + linuxShellQuote(guestPath)
	probeStatus, err := probeClient.Exec(protocol.ExecRequest{
		Command: []string{"/bin/sh", "-c", probeCommand}, Environment: linuxGuestEnv(),
	}, control.ExecOptions{Timeout: 60 * time.Second, OnStderr: func(data []byte) { probeErr.Write(data) }})
	probeClient.Close()
	if err != nil {
		return err
	}
	if probeStatus != 0 {
		missingStatus, missingErr := func() (int32, error) {
			c, err := control.Dial(state.ControlPath(), 10*time.Second)
			if err != nil {
				return 1, err
			}
			defer c.Close()
			check := "test -e " + linuxShellQuote(guestPath)
			return c.Exec(protocol.ExecRequest{Command: []string{"/bin/sh", "-c", check}, Environment: linuxGuestEnv()}, control.ExecOptions{Timeout: 60 * time.Second})
		}()
		if missingErr != nil {
			return missingErr
		}
		if missingStatus != 0 {
			return fmt.Errorf("guest path does not exist: %s", guestPath)
		}
	}
	isDir := probeStatus == 0
	parent, base := path.Dir(guestPath), path.Base(guestPath)
	command := []string{"/bin/sh", "-c", "tar -cf - -C " + linuxShellQuote(guestPath) + " ."}
	if !isDir {
		command = []string{"/bin/sh", "-c", "tar -cf - -C " + linuxShellQuote(parent) + " " + linuxShellQuote(base)}
	}
	existingIsDir := false
	if info, err := os.Stat(hostPath); err == nil && info.IsDir() {
		existingIsDir = true
	}
	if isDir {
		if err := os.MkdirAll(hostPath, 0o755); err != nil {
			return err
		}
	} else if !existingIsDir {
		if err := os.MkdirAll(filepath.Dir(hostPath), 0o755); err != nil {
			return err
		}
	}
	pr, pw := io.Pipe()
	extractErr := make(chan error, 1)
	go func() {
		err := windowsExtractGuestTar(pr, hostPath, isDir, existingIsDir)
		if err != nil {
			_ = pr.CloseWithError(err)
		} else {
			_ = pr.Close()
		}
		extractErr <- err
	}()
	client, err := control.Dial(state.ControlPath(), 10*time.Second)
	if err != nil {
		_ = pw.Close()
		_ = pr.Close()
		return err
	}
	defer client.Close()
	var stderr strings.Builder
	status, execErr := client.Exec(protocol.ExecRequest{Command: command, Environment: linuxGuestEnv()}, control.ExecOptions{
		Timeout:  timeout,
		OnStdout: func(data []byte) { _, _ = pw.Write(data) },
		OnStderr: func(data []byte) { stderr.Write(data) },
	})
	_ = pw.Close()
	extractWaitErr := <-extractErr
	if execErr != nil {
		_ = pr.Close()
		return execErr
	}
	if status != 0 {
		_ = pr.Close()
		return fmt.Errorf("copy-out failed with status %d: %s", status, strings.TrimSpace(stderr.String()))
	}
	if extractWaitErr != nil {
		return fmt.Errorf("copy-out extract: %w", extractWaitErr)
	}
	return nil
}

func commitLinuxWindows(homeDir, runName, imageName string, force bool, state run.State, runImage image.Image) error {
	if !run.ValidName(imageName) {
		return fmt.Errorf("invalid image name %q", imageName)
	}
	if !runImage.IsRootfs() {
		return fmt.Errorf("%s is not a Linux rootfs run", runName)
	}
	if !state.IsAlive() || !state.IsReady() {
		return fmt.Errorf("run %q is not ready; commit it while it is running", runName)
	}
	if status, err := Exec(homeDir, runName, ExecOptions{Command: []string{"/bin/sync"}, Timeout: 30 * time.Second}); err != nil {
		return fmt.Errorf("sync guest filesystem: %w", err)
	} else if status != 0 {
		return fmt.Errorf("sync guest filesystem exited with status %d", status)
	}
	dir, err := os.MkdirTemp(homeDir, ".commit-"+runName+"-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	rawPath := filepath.Join(dir, "rootfs.tar")
	file, err := os.Create(rawPath)
	if err != nil {
		return err
	}
	var stderr strings.Builder
	status, execErr := Exec(homeDir, runName, ExecOptions{
		Command: []string{"/bin/sh", "-c", commitLinuxHCSArchive},
		Cwd:     "/",
		User:    "root",
		Timeout: time.Hour,
		Stdout:  file,
		Stderr:  &stderr,
	})
	closeErr := file.Close()
	if execErr != nil {
		return fmt.Errorf("export rootfs: %w", execErr)
	}
	if closeErr != nil {
		return fmt.Errorf("export rootfs: %w", closeErr)
	}
	if status != 0 {
		return fmt.Errorf("export rootfs: exit status %d: %s", status, strings.TrimSpace(stderr.String()))
	}
	if info, err := os.Stat(rawPath); err != nil {
		return fmt.Errorf("export rootfs: %w", err)
	} else if info.Size() == 0 {
		return errors.New("export rootfs: guest wrote an empty archive")
	}
	if err := Stop(homeDir, runName, false); err != nil {
		return err
	}
	imported, err := image.Import(homeDir, image.ImportOptions{
		Name:      imageName,
		OS:        runImage.Config.OS,
		Arch:      runImage.Config.Arch,
		Boot:      "rootfs",
		CPUCount:  runImage.Config.CPUCount,
		MemoryMiB: int(runImage.Config.MemorySize >> 20),
		RootfsTar: rawPath,
		Force:     force,
	})
	if err != nil {
		return err
	}
	copyLinuxRunConfig(state.RunDirectory, imported.Dir)
	ensureLinuxAgentMarker(imported.Dir)
	return nil
}

func copyLinuxRunConfig(runDir, imageDir string) {
	for _, name := range []string{"config.json", "agent.json"} {
		data, err := os.ReadFile(filepath.Join(runDir, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			continue
		}
		_ = os.WriteFile(filepath.Join(imageDir, name), data, 0o644)
	}
}

func ensureLinuxAgentMarker(imageDir string) {
	path := filepath.Join(imageDir, "agent.json")
	if info, err := os.Stat(path); err == nil && info.Size() > 0 {
		return
	}
	marker := image.AgentMarker{
		ProtocolVersion: protocol.Version,
		Port:            image.LinuxAgentPort,
		User:            "root",
		InstalledAt:     time.Now().UTC().Format(time.RFC3339),
		AgentPath:       "/usr/local/bin/paca-agent",
		GuestOS:         "linux",
	}
	data, err := json.MarshalIndent(marker, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(path, data, 0o644)
}
