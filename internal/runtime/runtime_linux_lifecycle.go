//go:build linux

package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"rodent.software/paca/internal/control"
	"rodent.software/paca/internal/guest"
	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/hypervisor"
	"rodent.software/paca/internal/hypervisor/kvm"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/protocol"
	"rodent.software/paca/internal/run"
)

// CreateOptions are the flags accepted by `paca create` on Linux.
type CreateOptions struct {
	Name            string
	Network         string
	BootTimeout     time.Duration
	MemoryMiB       int
	CPUCount        int
	Shares          []run.Share
	Publish         []string
	Kernel          string
	Initramfs       string
	CloudHypervisor string
	VirtioFSD       string
	AgentPath       string
	RootfsMode      string // "memory" (tmpfs overlay) or "disk" (per-run copy)
}

// ExecOptions are the flags accepted by `paca exec`.
type ExecOptions struct {
	Command  []string
	Cwd      string
	User     string
	Env      []string
	Timeout  time.Duration
	Stdin    io.Reader
	Stdout   io.Writer
	Stderr   io.Writer
	OnSignal func(func(int32) error)
}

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
	img, err := ensureLinuxImage(context.Background(), homeDir, imageName, RunOptions{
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
	kernel, err := resolveAsset(options.Kernel, "PACA_LINUX_KERNEL", filepath.Join(homeDir, "assets", "linux", "vmlinuz"))
	if err != nil {
		return run.State{}, err
	}
	network := options.Network
	initramfs, err := resolveInitramfs(options.Initramfs, network, homeDir)
	if err != nil {
		return run.State{}, err
	}
	vmm, err := resolveBinary(options.CloudHypervisor, "PACA_CLOUD_HYPERVISOR", filepath.Join(homeDir, "bin", "cloud-hypervisor"), "cloud-hypervisor")
	if err != nil {
		return run.State{}, err
	}
	virtiofsd, _ := resolveBinary(options.VirtioFSD, "PACA_VIRTIOFSD", filepath.Join(homeDir, "bin", "virtiofsd"), "virtiofsd")

	state := run.NewState(name, imageName, img.Dir, runDir, image.LinuxAgentPort)
	state.Network = &network
	state.CPUCount = &options.CPUCount
	state.MemoryMiB = &options.MemoryMiB
	state.KernelPath = kernel
	state.InitramfsPath = initramfs
	state.VMMPath = vmm
	state.VirtioFSDPath = virtiofsd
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

func copyImageMetadata(source, destination string) error {
	for _, name := range []string{"config.json", "oci-config.json", "agent.json", "manifest.json", "source.json"} {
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

func startDaemon(runDir string, bootTimeout time.Duration) (int32, error) {
	executable, err := os.Executable()
	if err != nil {
		return 0, err
	}
	logPath := filepath.Join(runDir, "vmhost.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return 0, err
	}
	defer logFile.Close()
	cmd := exec.Command(executable, "__vmhost", "--run-dir", runDir,
		"--boot-timeout", strconv.Itoa(int(bootTimeout.Seconds())))
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.Stdin = nil
	cmd.Dir = runDir
	cmd.Env = append(os.Environ(), "PACA_HOME="+filepath.Dir(filepath.Dir(runDir)))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	go func() { _ = cmd.Wait() }()
	return int32(cmd.Process.Pid), nil
}

func waitReady(runDir string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	readyPath := filepath.Join(runDir, run.ReadyName)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(readyPath); err == nil {
			return nil
		}
		state, err := run.Load(runDir)
		if err == nil && !state.IsAlive() {
			return fmt.Errorf("VM host exited during boot; log (%s): %s",
				filepath.Join(runDir, "vmhost.log"), logTail(filepath.Join(runDir, "vmhost.log"), 4000))
		}
		time.Sleep(250 * time.Millisecond)
	}
	return fmt.Errorf("run did not become ready within %s; log: %s",
		timeout, logTail(filepath.Join(runDir, "vmhost.log"), 4000))
}

func logTail(path string, bytes int) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	if len(data) > bytes {
		data = data[len(data)-bytes:]
	}
	return string(data)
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
		kernel, err = resolveAsset("", "PACA_LINUX_KERNEL", filepath.Join(homeDir, "assets", "linux", "vmlinuz"))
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
	vmm := state.VMMPath
	if vmm == "" {
		vmm, err = resolveBinary("", "PACA_CLOUD_HYPERVISOR", filepath.Join(homeDir, "bin", "cloud-hypervisor"), "cloud-hypervisor")
		if err != nil {
			return err
		}
	}
	virtiofsd := state.VirtioFSDPath
	if virtiofsd == "" {
		virtiofsd, _ = resolveBinary("", "PACA_VIRTIOFSD", filepath.Join(homeDir, "bin", "virtiofsd"), "virtiofsd")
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
	machine, err := kvm.NewMachine(hypervisor.Spec{
		Directory:       runDir,
		KernelPath:      kernel,
		InitramfsPath:   initramfs,
		KernelCmdline:   linuxCmdline(rootfsOverlay, state.ScratchDisk != "", network),
		ScratchDiskPath: state.ScratchDisk,
		CPUCount:        cpu,
		MemoryBytes:     memory,
		Shares:          shares,
		SerialLog:       filepath.Join(runDir, "serial.log"),
		VMMPath:         vmm,
		VirtioFSDPath:   virtiofsd,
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
		guestNet, err = startLinuxNetwork(runDir, nil)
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
	agent, err := connectAgent(ctx, machine, state.AgentPort)
	if err != nil {
		_ = machine.Stop(ctx)
		return err
	}
	err = mountLinuxShares(agent, state.Shares)
	agent.Close()
	if err != nil {
		_ = machine.Stop(ctx)
		return err
	}

	forwarders, err := startLinuxForwards(ctx, machine, state.AgentPort, state.Publish, nil)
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
	for {
		conn, err := listener.Accept()
		if err != nil {
			break
		}
		go handleControl(conn, machine, runDir, ctx, shutdown)
	}
	return nil
}

func mountLinuxShares(client *guest.Client, shares []run.Share) error {
	for _, share := range stateSharesWithoutRoot(shares) {
		if share.MountPoint == "" {
			continue
		}
		options := ""
		if share.ReadOnly {
			options = "-o ro"
		}
		script := fmt.Sprintf(`/bin/mkdir -p %s && /bin/mount -t virtiofs %s %s %s`,
			shellQuote(share.MountPoint), options, shellQuote(share.Tag), shellQuote(share.MountPoint))
		var output strings.Builder
		status, err := client.Exec(protocol.ExecRequest{
			Command:     []string{"/bin/sh", "-c", script},
			Environment: guestEnvironment(),
		}, guest.ExecOptions{
			Timeout:  30 * time.Second,
			OnStdout: func(data []byte) { output.Write(data) },
			OnStderr: func(data []byte) { output.Write(data) },
		})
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

func connectAgent(ctx context.Context, machine hypervisor.Machine, port uint32) (*guest.Client, error) {
	conn, err := machine.AgentConn(ctx, port, 60*time.Second)
	if err != nil {
		return nil, err
	}
	client, err := guest.Connect(conn, 10*time.Second)
	if err != nil {
		return nil, err
	}
	return client, nil
}

func waitForAgent(ctx context.Context, machine hypervisor.Machine, port uint32, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	var last error
	for time.Now().Before(deadline) {
		conn, err := machine.AgentConn(ctx, port, time.Second)
		if err == nil {
			conn.Close()
			return nil
		}
		last = err
		time.Sleep(250 * time.Millisecond)
	}
	return fmt.Errorf("guest agent did not answer within %s: %v", timeout, last)
}

func handleControl(conn net.Conn, machine hypervisor.Machine, runDir string, ctx context.Context, shutdown func()) {
	defer conn.Close()
	c := protocol.NewConn(conn)
	frame, err := c.ReadFrame()
	if err != nil {
		return
	}
	switch frame.Type {
	case protocol.FrameStatus:
		state, _ := run.Load(runDir)
		_ = c.WriteJSON(protocol.FrameStatus, protocol.StatusMessage{
			Name: state.Name, Image: state.Image, PID: state.PID,
			AgentPort: state.AgentPort, Running: machine.State() == "running",
			Ready: true, GuestIP: state.GuestIP,
		})
	case protocol.FrameStop:
		_ = c.WriteJSON(protocol.FrameExit, protocol.ExitMessage{Status: 0})
		shutdown()
	case protocol.FrameExec:
		input := protocol.ExecRequest{}
		if err := json.Unmarshal(frame.Payload, &input); err != nil {
			_ = c.WriteJSON(protocol.FrameError, protocol.ErrorMessage{Message: err.Error()})
			return
		}
		if input.Environment == nil {
			input.Environment = guestEnvironment()
		} else if _, ok := input.Environment["PATH"]; !ok {
			input.Environment["PATH"] = guestEnvironment()["PATH"]
		}
		agentConn, err := machine.AgentConn(ctx, statePort(runDir), 60*time.Second)
		if err != nil {
			_ = c.WriteJSON(protocol.FrameError, protocol.ErrorMessage{Message: err.Error()})
			return
		}
		agent, err := guest.Connect(agentConn, 10*time.Second)
		if err != nil {
			_ = c.WriteJSON(protocol.FrameError, protocol.ErrorMessage{Message: err.Error()})
			return
		}
		defer agent.Close()
		var once sync.Once
		startReader := func() {
			go func() {
				for {
					in, err := c.ReadFrame()
					if err != nil {
						agent.Close()
						return
					}
					switch in.Type {
					case protocol.FrameStdin:
						_ = agent.SendStdin(in.Payload)
					case protocol.FrameStdinEnd:
						_ = agent.CloseStdin()
					case protocol.FrameSignal:
						var message protocol.SignalMessage
						if json.Unmarshal(in.Payload, &message) == nil {
							_ = agent.SendSignal(message.Signal)
						}
					}
				}
			}()
		}
		status, err := agent.Exec(input, guest.ExecOptions{
			StdinOpen:  input.Stdin,
			Timeout:    24 * time.Hour,
			OnExecSent: func() { once.Do(startReader) },
			OnStdout:   func(data []byte) { _ = c.WriteFrame(protocol.Frame{Type: protocol.FrameStdout, Payload: data}) },
			OnStderr:   func(data []byte) { _ = c.WriteFrame(protocol.Frame{Type: protocol.FrameStderr, Payload: data}) },
		})
		if err != nil {
			_ = c.WriteJSON(protocol.FrameError, protocol.ErrorMessage{Message: err.Error()})
			return
		}
		_ = c.WriteJSON(protocol.FrameExit, protocol.ExitMessage{Status: status})
	}
}

func statePort(runDir string) uint32 {
	state, err := run.Load(runDir)
	if err != nil {
		return image.LinuxAgentPort
	}
	return state.AgentPort
}

func signalNotify(ch chan<- os.Signal) {
	signal.Notify(ch, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
}

// Find returns a run by name.
func Find(homeDir, name string) (run.State, error) {
	return run.Find(home.Runs(homeDir), name)
}

// Exec runs one command in an existing run.
func Exec(homeDir, name string, options ExecOptions) (int32, error) {
	state, err := Find(homeDir, name)
	if err != nil {
		return 0, err
	}
	if !state.IsAlive() {
		return 0, fmt.Errorf("run %q is not running; `paca ps` or `paca gc`", name)
	}
	if !state.IsReady() {
		return 0, fmt.Errorf("run %q is still booting", name)
	}
	client, err := control.Dial(state.ControlPath(), 10*time.Second)
	if err != nil {
		return 0, fmt.Errorf("connect to run %q: %w", name, err)
	}
	defer client.Close()
	request := protocol.ExecRequest{
		Command:     options.Command,
		Cwd:         options.Cwd,
		Environment: options.Environment(),
		User:        options.User,
	}
	if request.Environment == nil {
		request.Environment = guestEnvironment()
	}
	if options.Timeout <= 0 {
		options.Timeout = 24 * time.Hour
	}
	if options.OnSignal != nil {
		options.OnSignal(func(signal int32) error { return client.SendSignal(signal) })
	}
	return client.Exec(request, control.ExecOptions{
		Stdin:   options.Stdin,
		Timeout: options.Timeout,
		OnStdout: func(data []byte) {
			if options.Stdout != nil {
				_, _ = options.Stdout.Write(data)
			}
		},
		OnStderr: func(data []byte) {
			if options.Stderr != nil {
				_, _ = options.Stderr.Write(data)
			}
		},
	})
}

// Environment converts KEY=VALUE flags into the agent's map.
func (o ExecOptions) Environment() map[string]string {
	if len(o.Env) == 0 {
		return nil
	}
	values := make(map[string]string, len(o.Env))
	for _, entry := range o.Env {
		if index := strings.IndexByte(entry, '='); index >= 0 {
			values[entry[:index]] = entry[index+1:]
		}
	}
	return values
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

// ListEntry is the JSON shape `paca ps --format json` exposes.
type ListEntry struct {
	ID      string  `json:"id"`
	PID     int32   `json:"pid"`
	Status  string  `json:"status"`
	Bundle  *string `json:"bundle,omitempty"`
	Created string  `json:"created"`
}

// List returns all runs.
func List(homeDir string) ([]ListEntry, []run.State, error) {
	states, err := run.List(home.Runs(homeDir))
	if err != nil {
		return nil, nil, err
	}
	entries := make([]ListEntry, 0, len(states))
	for _, state := range states {
		status := "stopped"
		pid := int32(0)
		if state.IsAlive() {
			pid = state.PID
			status = "running"
			if !state.IsReady() {
				status = "booting"
			}
		}
		var bundle *string
		if state.Bundle != "" {
			value := state.Bundle
			bundle = &value
		}
		entries = append(entries, ListEntry{ID: state.Name, PID: pid, Status: status, Bundle: bundle, Created: state.CreatedAt})
	}
	return entries, states, nil
}

// GC removes runs whose VM host is gone.
func GC(homeDir string, dryRun bool) error {
	states, err := run.List(home.Runs(homeDir))
	if err != nil {
		return err
	}
	for _, state := range states {
		if state.IsAlive() {
			continue
		}
		if dryRun {
			fmt.Printf("would remove %s\n", state.Name)
			continue
		}
		if err := os.RemoveAll(state.RunDirectory); err != nil {
			return err
		}
		fmt.Printf("removed %s\n", state.Name)
	}
	return nil
}

// IP prints the configured guest address; Linux networking is not implemented.
func IP(homeDir, name string) (string, error) {
	state, err := Find(homeDir, name)
	if err != nil {
		return "", err
	}
	if state.GuestIP == nil || *state.GuestIP == "" {
		return "", fmt.Errorf("run %q has no guest address; Linux networking is not implemented yet", name)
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

func splitRunPath(homeDir, value string) (string, string, bool) {
	index := strings.IndexByte(value, ':')
	if index <= 0 {
		return "", value, false
	}
	name, path := value[:index], value[index+1:]
	if path == "" || !run.ValidName(name) {
		return "", value, false
	}
	if _, err := run.Find(home.Runs(homeDir), name); err != nil {
		return "", value, false
	}
	return name, path, true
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
	if err := os.MkdirAll(hostPath, 0o755); err != nil {
		return err
	}
	tarPath, err := hostTar()
	if err != nil {
		return err
	}
	tar := exec.Command(tarPath, "-xf", "-", "-C", hostPath)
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
	return waitErr
}

func execStatus(client *control.Client, script string) int32 {
	status, err := client.Exec(protocol.ExecRequest{
		Command:     []string{"/bin/sh", "-c", script},
		Environment: guestEnvironment(),
	}, control.ExecOptions{Timeout: 30 * time.Second})
	if err != nil {
		return 1
	}
	return status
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

func guestEnvironment() map[string]string {
	return map[string]string{"PATH": "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"}
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}
