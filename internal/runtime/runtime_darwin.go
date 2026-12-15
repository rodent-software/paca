//go:build darwin

// Package runtime implements Paca's macOS VM lifecycle on top of the VZ
// bridge and the guest agent.
package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"rodent.software/paca/internal/control"
	"rodent.software/paca/internal/guest"
	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/hypervisor"
	"rodent.software/paca/internal/hypervisor/vz"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/protocol"
	"rodent.software/paca/internal/run"
)

// CreateOptions are the flags accepted by `paca create`.
type CreateOptions struct {
	Name        string
	Network     string
	BootTimeout time.Duration
	MemoryMiB   int
	CPUCount    int
	Shares      []run.Share
	Publish     []string
	// VTPM is only accepted by the Windows HCS runtime.
	VTPM bool
	// Linux guest overrides. Empty values use installed assets.
	Kernel     string
	Initramfs  string
	AgentPath  string
	RootfsMode string // memory (tmpfs overlay), disk (ext4 upper) or copy
	// Pool tries to adopt an idle pre-booted slot and replenishes the pool in
	// the background. A missing or incompatible slot falls back to a cold boot.
	Pool bool
	// PoolTarget is the number of idle slots to maintain; zero uses the host
	// cap. It is ignored for a slot's own boot.
	PoolTarget int
	// PoolSlot is set only by the pool filler.
	PoolSlot string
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

// Create clones a prepared image, starts its VM host daemon and waits for the
// guest agent to become reachable.
func Create(homeDir, imageName string, options CreateOptions) (run.State, error) {
	imageDir := home.ImageDir(homeDir, imageName)
	img, err := image.Load(imageDir)
	if err != nil {
		return run.State{}, fmt.Errorf("%s is not an image: %w", imageName, err)
	}
	if img.Config.OS == "linux" {
		if options.Network == "" {
			options.Network = "none"
		}
		if options.Network != "none" && options.Network != "nat" {
			return run.State{}, fmt.Errorf("network %q is not supported for Linux guests; use none or nat", options.Network)
		}
		return createLinux(homeDir, imageName, options)
	}
	if img.Config.OS != "darwin" {
		return run.State{}, fmt.Errorf("image %s is %s/%s; this macOS host runs darwin/arm64 disk images and linux/%s rootfs images",
			img.Name, img.Config.OS, img.Config.Arch, runtime.GOARCH)
	}
	if img.Config.Arch != "arm64" {
		return run.State{}, fmt.Errorf("image is darwin/%s; macOS guests run only on Apple silicon and use darwin/arm64 disk images", img.Config.Arch)
	}
	if options.VTPM {
		return run.State{}, errors.New("--vtpm is only supported for Windows HCS guests")
	}
	if options.Network == "bridge" {
		// Keep the historical bridge alias for macOS disk images. Linux
		// guests reject it above because the VZ path has no bridge network.
		options.Network = "nat"
	}
	if options.Network == "" {
		options.Network = "nat"
	}
	if options.Network != "none" && options.Network != "nat" {
		return run.State{}, fmt.Errorf("network must be none or nat")
	}
	if options.BootTimeout <= 0 {
		options.BootTimeout = 180 * time.Second
	}
	if err := validateLimits(options.CPUCount, options.MemoryMiB); err != nil {
		return run.State{}, err
	}
	if img.Agent == nil {
		return run.State{}, fmt.Errorf("%s has no agent; run `paca image prepare %s` first", imageName, imageName)
	}
	for _, file := range []string{"config.json", "disk.img", "nvram.bin"} {
		if _, err := os.Stat(filepath.Join(imageDir, file)); err != nil {
			return run.State{}, fmt.Errorf("%s is not an assembled image (missing %s)", imageName, file)
		}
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
	if options.Pool && options.PoolSlot == "" {
		if pooled, ok, err := ClaimPoolSlot(homeDir, imageName, name, options); err != nil {
			return run.State{}, err
		} else if ok {
			startPoolFill(homeDir, imageName, options, options.PoolTarget)
			return pooled, nil
		}
	}
	if err := cloneImage(imageDir, runDir); err != nil {
		return run.State{}, err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(runDir)
		}
	}()

	mac := stableMAC("run:" + name)
	config := img.Config
	config.MACAddress = mac
	configBytes, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return run.State{}, err
	}
	if err := os.WriteFile(filepath.Join(runDir, "config.json"), configBytes, 0o644); err != nil {
		return run.State{}, err
	}
	network := options.Network
	shares := append([]run.Share(nil), options.Shares...)
	state := run.NewState(name, imageName, imageDir, runDir, img.Agent.Port)
	state.MACAddress = mac
	state.Network = &network
	if options.CPUCount > 0 {
		state.CPUCount = &options.CPUCount
	}
	if options.MemoryMiB > 0 {
		state.MemoryMiB = &options.MemoryMiB
	}
	state.Shares = shares
	state.Publish = options.Publish
	if options.PoolSlot != "" {
		state.PoolSlot = options.PoolSlot
		state.PoolImage = imageName
	}
	if options.Pool || options.PoolSlot != "" {
		state.PoolTarget = options.PoolTarget
		if state.PoolTarget <= 0 {
			state.PoolTarget = HostCapabilities().MaxGuests
		}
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
	startPoolFill(homeDir, imageName, options, options.PoolTarget)
	latest, err := run.Load(runDir)
	if err == nil {
		state = latest
	}
	return state, nil
}

func cloneImage(source, destination string) error {
	if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
		return err
	}
	// APFS clone keeps a 47 GiB image cheap; fall back for other volumes.
	output, err := exec.Command("/bin/cp", "-c", "-R", source, destination).CombinedOutput()
	if err == nil {
		return nil
	}
	_ = os.RemoveAll(destination)
	output2, err2 := exec.Command("/bin/cp", "-R", source, destination).CombinedOutput()
	if err2 != nil {
		return fmt.Errorf("clone image: %v: %s / %v: %s", err, output, err2, output2)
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

func stableMAC(seed string) string {
	sum := sha256.Sum256([]byte(seed))
	sum[0] = (sum[0] & 0xfc) | 0x02
	return fmt.Sprintf("%02x:%02x:%02x:%02x:%02x:%02x", sum[0], sum[1], sum[2], sum[3], sum[4], sum[5])
}

// Daemon is the long-lived process that owns one run's VM.
func Daemon(runDir string, bootTimeout time.Duration) error {
	state, err := run.Load(runDir)
	if err != nil {
		return err
	}
	img, err := image.Load(runDir)
	if err != nil {
		return err
	}
	if img.Config.OS == "linux" {
		return daemonLinux(runDir, state, img, bootTimeout)
	}
	network := "none"
	if state.UsesNetwork() {
		network = "nat"
	}
	cpu := img.Config.CPUCount
	if state.CPUCount != nil && *state.CPUCount > 0 {
		cpu = *state.CPUCount
	}
	memory := img.Config.MemorySize
	if state.MemoryMiB != nil && *state.MemoryMiB > 0 {
		memory = uint64(*state.MemoryMiB) << 20
	}
	shares := make([]hypervisor.Share, 0, len(state.Shares))
	for _, share := range state.Shares {
		shares = append(shares, hypervisor.Share{
			HostPath: share.HostPath, Tag: share.Tag, ReadOnly: share.ReadOnly,
		})
	}
	machine, err := vz.NewMachine(hypervisor.Spec{
		Directory:     runDir,
		DiskPath:      filepath.Join(runDir, "disk.img"),
		NVRAMPath:     filepath.Join(runDir, "nvram.bin"),
		HardwareModel: img.Config.HardwareModel,
		ECID:          img.Config.ECID,
		MACAddress:    state.MACAddress,
		CPUCount:      cpu,
		MemoryBytes:   memory,
		Network:       network,
		Shares:        shares,
		SerialLog:     filepath.Join(runDir, "serial.log"),
	})
	if err != nil {
		return err
	}
	defer machine.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Install the signal handler before boot so a cancelled boot is torn down
	// like any other cancellation instead of leaving the VM to the process exit.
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
	if err := waitForAgent(ctx, machine, state.AgentPort, bootTimeout); err != nil {
		return err
	}
	if network != "none" {
		agent, err := connectAgent(ctx, machine, state.AgentPort)
		if err != nil {
			return err
		}
		err = configureNetwork(ctx, agent, state)
		agent.Close()
		if err != nil {
			return err
		}
	}
	state, _ = run.Load(runDir)
	forwarders, err := startForwards(state)
	if err != nil {
		return err
	}
	defer func() {
		for _, closer := range forwarders {
			_ = closer.Close()
		}
	}()
	agent, err := connectAgent(ctx, machine, state.AgentPort)
	if err != nil {
		return err
	}
	err = prepareWorkspace(agent, state.Shares)
	agent.Close()
	if err != nil {
		return err
	}
	agent, err = connectAgent(ctx, machine, state.AgentPort)
	if err != nil {
		return err
	}
	err = mountShares(agent, state.Shares)
	agent.Close()
	if err != nil {
		return err
	}

	_ = os.Remove(filepath.Join(runDir, run.ReadyName))
	_ = os.Remove(filepath.Join(runDir, run.ControlName))
	if err := os.WriteFile(filepath.Join(runDir, run.ReadyName), nil, 0o644); err != nil {
		return err
	}
	control, err := net.Listen("unix", filepath.Join(runDir, run.ControlName))
	if err != nil {
		_ = os.Remove(filepath.Join(runDir, run.ReadyName))
		return err
	}
	listenerMu.Lock()
	listener = control
	listenerMu.Unlock()
	defer control.Close()
	defer os.Remove(filepath.Join(runDir, run.ReadyName))
	defer os.Remove(filepath.Join(runDir, run.ControlName))

	for {
		conn, err := control.Accept()
		if err != nil {
			break
		}
		go handleControl(conn, machine, runDir, ctx, shutdown)
	}
	return nil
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
		if state, err := run.Load(runDir); err == nil {
			if img, err := image.Load(state.ImageDirectory); err == nil && img.Config.OS == "linux" {
				if input.Environment == nil {
					input.Environment = guestEnvironment()
				} else if _, ok := input.Environment["PATH"]; !ok {
					input.Environment["PATH"] = guestEnvironment()["PATH"]
				}
			}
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
			StdinOpen: input.Stdin,
			Timeout:   24 * time.Hour,
			OnExecSent: func() {
				once.Do(startReader)
			},
			OnStdout: func(data []byte) {
				_ = c.WriteFrame(protocol.Frame{Type: protocol.FrameStdout, Payload: data})
			},
			OnStderr: func(data []byte) {
				_ = c.WriteFrame(protocol.Frame{Type: protocol.FrameStderr, Payload: data})
			},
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
		return protocol.DefaultPort
	}
	return state.AgentPort
}

func configureNetwork(_ context.Context, client *guest.Client, state run.State) error {
	address := staticAddress("run:" + state.Name)
	script := fmt.Sprintf(`count=0
for i in $(seq 1 55); do
  /sbin/ifconfig en0 inet %s netmask 255.255.255.0 >/dev/null 2>&1
  if /sbin/ifconfig en0 | /usr/bin/awk '/inet /{print $2}' | /usr/bin/grep -qx '%s'; then
    count=$((count + 1)); [ $count -ge 2 ] && break
  else count=0; fi
  sleep 1
done
/sbin/route -n add -net default 192.168.64.1 >/dev/null 2>&1
printf 'nameserver 192.168.64.1\n' | /usr/bin/tee /etc/resolv.conf >/dev/null
/sbin/ifconfig en0 | /usr/bin/awk '/inet /{print $2}'`, address, address)
	var output strings.Builder
	status, err := client.Exec(protocol.ExecRequest{Command: []string{"/bin/sh", "-c", script}}, guest.ExecOptions{
		Timeout:  90 * time.Second,
		OnStdout: func(data []byte) { output.Write(data) },
	})
	if err != nil || status != 0 || !strings.Contains(output.String(), address) {
		return fmt.Errorf("could not configure guest networking: %v %s", err, output.String())
	}
	state.GuestIP = &address
	_ = state.Save()
	return nil
}

func staticAddress(seed string) string {
	sum := sha256.Sum256([]byte(seed))
	offset := int(sum[0])<<8 | int(sum[1])
	return fmt.Sprintf("192.168.64.%d", 200+(offset%51))
}

func startForwards(state run.State) ([]io.Closer, error) {
	if len(state.Publish) == 0 {
		return nil, nil
	}
	if state.GuestIP == nil || *state.GuestIP == "" {
		return nil, errors.New("publish needs a guest network address")
	}
	var closers []io.Closer
	for _, mapping := range state.Publish {
		parts := strings.Split(mapping, ":")
		if len(parts) != 2 {
			return closers, fmt.Errorf("invalid publish mapping %q", mapping)
		}
		listener, err := net.Listen("tcp", "127.0.0.1:"+parts[0])
		if err != nil {
			return closers, fmt.Errorf("publish %s: %w", mapping, err)
		}
		closers = append(closers, listener)
		go func(listener net.Listener, guestPort string) {
			for {
				conn, err := listener.Accept()
				if err != nil {
					return
				}
				go func() {
					defer conn.Close()
					target, err := net.DialTimeout("tcp", net.JoinHostPort(*state.GuestIP, guestPort), 10*time.Second)
					if err != nil {
						return
					}
					defer target.Close()
					go func() { _, _ = io.Copy(conn, target) }()
					_, _ = io.Copy(target, conn)
				}()
			}
		}(listener, parts[1])
	}
	return closers, nil
}

func prepareWorkspace(client *guest.Client, shares []run.Share) error {
	for _, share := range shares {
		if share.MountPoint == "/workspace" {
			return nil
		}
	}
	script := `/bin/mkdir -p /run/vole && /bin/chmod 0777 /run/vole
if /sbin/mount | /usr/bin/grep -Fq ' on /workspace '; then exit 0; fi
size=$((4096 * 1024 * 1024 / 512))
device=$(/usr/bin/hdiutil attach -nomount "ram://$size" | /usr/bin/head -n 1 | /usr/bin/awk '{print $1}')
[ -n "$device" ] || { echo "no RAM disk device"; exit 1; }
/sbin/newfs_hfs -v paca-workspace "$device" >/dev/null || exit 1
/sbin/mount -t hfs "$device" /workspace || exit 1
/bin/chmod 0777 /workspace
`
	var output strings.Builder
	status, err := client.Exec(protocol.ExecRequest{Command: []string{"/bin/sh", "-c", script}}, guest.ExecOptions{
		Timeout:  60 * time.Second,
		OnStdout: func(data []byte) { output.Write(data) },
		OnStderr: func(data []byte) { output.Write(data) },
	})
	if err != nil || status != 0 {
		return fmt.Errorf("could not prepare /workspace: %v %s", err, output.String())
	}
	return nil
}

func mountShares(client *guest.Client, shares []run.Share) error {
	if len(shares) == 0 {
		return nil
	}
	var script strings.Builder
	for _, share := range shares {
		options := ""
		if share.ReadOnly {
			options = "-r "
		}
		fmt.Fprintf(&script, `if /sbin/mount | /usr/bin/grep -Fq %s; then echo "ok %s"; else /bin/mkdir -p %s && /sbin/mount_virtiofs %s%s %s && echo "ok %s" || echo "fail %s"; fi
`, shellQuote(" on "+share.MountPoint+" ("), share.Tag, shellQuote(share.MountPoint), options, shellQuote(share.Tag), shellQuote(share.MountPoint), share.Tag, share.Tag)
	}
	var output strings.Builder
	status, err := client.Exec(protocol.ExecRequest{Command: []string{"/bin/sh", "-c", script.String()}}, guest.ExecOptions{
		Timeout:  60 * time.Second,
		OnStdout: func(data []byte) { output.Write(data) },
		OnStderr: func(data []byte) { output.Write(data) },
	})
	if err != nil || status != 0 || strings.Contains(output.String(), "fail ") {
		return fmt.Errorf("could not mount shares: %v %s", err, output.String())
	}
	return nil
}

func signalNotify(ch chan<- os.Signal) {
	// Kept in one place so the daemon's signal handling is obvious.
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
		Command:     options.EnvCommand(),
		Cwd:         options.Cwd,
		Environment: options.Environment(),
		User:        options.User,
	}
	if options.Timeout <= 0 {
		options.Timeout = 24 * time.Hour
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

// EnvCommand is replaced by the CLI; it exists so ExecOptions stays small.
func (o ExecOptions) EnvCommand() []string { return o.Command }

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

// Stop asks the VM host to stop. A run that is still booting has no control
// socket yet, so Stop signals the daemon directly; a wedged daemon is killed
// with force. Cancellation must not depend on the guest being healthy.
func Stop(homeDir, name string, force bool) error {
	state, err := Find(homeDir, name)
	if err != nil {
		return err
	}
	if state.IsAlive() {
		stopped := false
		if state.IsReady() {
			client, dialErr := control.Dial(state.ControlPath(), 5*time.Second)
			if dialErr == nil {
				stopErr := client.Stop(10 * time.Second)
				client.Close()
				stopped = stopErr == nil
			}
		}
		if !stopped {
			if force {
				if err := killDaemon(state.PID); err != nil {
					return err
				}
			} else {
				// A guest still booting cannot answer a control stop, and asking
				// Virtualization.framework to stop mid-boot can wait for the boot
				// call to return. Give it a second, then destroy it.
				grace := 5 * time.Second
				if !state.IsReady() {
					grace = time.Second
				}
				_ = syscall.Kill(int(state.PID), syscall.SIGTERM)
				if !waitProcessGone(state.PID, grace) {
					if err := killDaemon(state.PID); err != nil {
						return err
					}
					_ = waitProcessGone(state.PID, 2*time.Second)
				}
			}
		}
	}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		latest, err := Find(homeDir, name)
		if err != nil && errors.Is(err, os.ErrNotExist) {
			// A cancelled create cleans the run directory as it unwinds.
			return nil
		}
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

// stopDaemon terminates a daemon that never reached the control socket and
// waits for it before the caller deletes its directory.
func stopDaemon(pid int32) {
	if pid <= 0 {
		return
	}
	_ = syscall.Kill(int(pid), syscall.SIGTERM)
	if waitProcessGone(pid, 10*time.Second) {
		return
	}
	_ = killDaemon(pid)
	_ = waitProcessGone(pid, 5*time.Second)
}

func waitProcessGone(pid int32, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if !processAlive(pid) {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return !processAlive(pid)
}

func processAlive(pid int32) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(int(pid), 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// Start boots an existing run directory again. It is used after a step-cache
// restore or snapshot has stopped the guest without removing the run.
func Start(homeDir, name string) error {
	state, err := Find(homeDir, name)
	if err != nil {
		return err
	}
	if state.IsAlive() {
		return fmt.Errorf("run %q is already running", name)
	}
	_ = os.Remove(state.ReadyPath())
	_ = os.Remove(state.ControlPath())
	pid, err := startDaemon(state.RunDirectory, 180*time.Second)
	if err != nil {
		return err
	}
	state.PID = pid
	if err := state.Save(); err != nil {
		_ = killDaemon(pid)
		return err
	}
	if err := waitReady(state.RunDirectory, 180*time.Second); err != nil {
		_ = killDaemon(pid)
		return err
	}
	return nil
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
	if err := os.RemoveAll(state.RunDirectory); err != nil {
		return err
	}
	releasePoolSlot := state.PoolSlot != ""
	wasLeased := state.PoolLease != ""
	ReleasePoolSlot(homeDir, name, state)
	alias := home.RunDir(homeDir, name)
	if alias != state.RunDirectory {
		_ = os.RemoveAll(alias)
	}
	if releasePoolSlot && wasLeased {
		target := state.PoolTarget
		if target <= 0 {
			target = 1
		}
		options := CreateOptions{Network: "nat", Pool: true, PoolTarget: target}
		if state.Network != nil {
			options.Network = *state.Network
		}
		if state.CPUCount != nil {
			options.CPUCount = *state.CPUCount
		}
		if state.MemoryMiB != nil {
			options.MemoryMiB = *state.MemoryMiB
		}
		startPoolFill(homeDir, state.Image, options, target)
	}
	return nil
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
	visible := make([]run.State, 0, len(states))
	for _, state := range states {
		// Idle warm-pool slots are host bookkeeping, not jobs. A leased slot is
		// visible through its alias entry.
		if state.PoolSlot != "" && state.PoolLease == "" {
			continue
		}
		visible = append(visible, state)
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
		entries = append(entries, ListEntry{
			ID: state.Name, PID: pid, Status: status, Bundle: bundle, Created: state.CreatedAt,
		})
	}
	return entries, visible, nil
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
		if linuxRun(homeDir, sourceRun) {
			return copyOutLinuxGuest(homeDir, sourceRun, sourcePath, destination, timeout)
		}
		return copyOut(homeDir, sourceRun, sourcePath, destination, timeout)
	}
	if linuxRun(homeDir, destRun) {
		return copyInLinuxGuest(homeDir, destRun, destPath, source, timeout)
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
	var tarOutput io.ReadCloser
	if info.IsDir() {
		tar = exec.Command("/usr/bin/tar", "-C", hostPath, "-cf", "-", ".")
		stdout, err := tar.StdoutPipe()
		if err != nil {
			return err
		}
		tar.Stderr = os.Stderr
		if err := tar.Start(); err != nil {
			return err
		}
		input = stdout
		tarOutput = stdout
		command = "mkdir -p " + shellQuote(guestPath) + " && /usr/bin/tar -xm --no-same-owner -f - -C " + shellQuote(guestPath)
		if guestPath == "/workspace" {
			command += " && /bin/chmod -R a+rwX /workspace"
		}
	} else {
		file, err := os.Open(hostPath)
		if err != nil {
			return err
		}
		defer file.Close()
		input = file
		destination := filepath.Clean(guestPath)
		parent := filepath.Dir(destination)
		command = "mkdir -p " + shellQuote(parent) + " && exec /bin/cat > " + shellQuote(destination)
	}
	status, err := client.Exec(protocol.ExecRequest{
		Command: []string{"/bin/sh", "-c", command},
	}, control.ExecOptions{
		Stdin: input, Timeout: timeout,
		OnStdout: func(data []byte) { _, _ = os.Stdout.Write(data) },
		OnStderr: func(data []byte) { _, _ = os.Stderr.Write(data) },
	})
	if tar != nil {
		if err != nil || status != 0 {
			if tarOutput != nil {
				_ = tarOutput.Close()
			}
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
	command := []string{"/usr/bin/tar", "-cf", "-", "-C", guestPath, "."}
	if !isDir {
		command = []string{"/usr/bin/tar", "-cf", "-", "-C", parent, base}
	}
	if err := os.MkdirAll(hostPath, 0o755); err != nil {
		return err
	}
	tar := exec.Command("/usr/bin/tar", "-xf", "-", "-C", hostPath)
	stdin, err := tar.StdinPipe()
	if err != nil {
		return err
	}
	tar.Stderr = os.Stderr
	if err := tar.Start(); err != nil {
		return err
	}
	status, execErr := client.Exec(protocol.ExecRequest{Command: command}, control.ExecOptions{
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
		Command: []string{"/bin/sh", "-c", script},
	}, control.ExecOptions{Timeout: 60 * time.Second})
	if err != nil {
		return 1
	}
	return status
}

func shutdownGuest(state run.State) {
	client, err := control.Dial(state.ControlPath(), 5*time.Second)
	if err != nil {
		return
	}
	defer client.Close()
	_, _ = client.Exec(protocol.ExecRequest{
		Command: []string{"/bin/sh", "-c", "/bin/sync; /sbin/shutdown -h now"},
	}, control.ExecOptions{Timeout: 30 * time.Second})
	for i := 0; i < 50; i++ {
		if !state.IsAlive() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// Shutdown powers the guest off cleanly before its disk is snapshotted or
// committed. A live disk is never used as a snapshot.
func Shutdown(homeDir, name string) error {
	state, err := Find(homeDir, name)
	if err != nil {
		return err
	}
	if !state.IsAlive() {
		return nil
	}
	shutdownGuest(state)
	latest, err := Find(homeDir, name)
	if err == nil && !latest.IsAlive() {
		return nil
	}
	return Stop(homeDir, name, false)
}

// Commit copies a run's disk, NVRAM and agent marker into a new image.
func Commit(homeDir, runName, imageName string, force bool) error {
	state, err := Find(homeDir, runName)
	if err != nil {
		return err
	}
	if img, err := image.Load(state.ImageDirectory); err == nil && img.Config.OS == "linux" {
		return fmt.Errorf("image commit is not supported for Linux rootfs runs on macOS; the overlay is discarded with the VM")
	}
	if state.IsAlive() {
		if err := Shutdown(homeDir, runName); err != nil {
			return err
		}
		state, err = Find(homeDir, runName)
		if err != nil {
			return err
		}
	}
	if !run.ValidName(imageName) {
		return fmt.Errorf("invalid image name %q", imageName)
	}
	target := home.ImageDir(homeDir, imageName)
	if _, err := os.Stat(target); err == nil {
		if !force {
			return fmt.Errorf("image %q already exists (use --force)", imageName)
		}
		if err := os.RemoveAll(target); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(target, 0o755); err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(target)
		}
	}()
	for _, file := range []string{"disk.img", "nvram.bin", "config.json", "agent.json"} {
		if err := cloneFile(filepath.Join(state.RunDirectory, file), filepath.Join(target, file)); err != nil {
			return err
		}
	}
	cleanup = false
	return nil
}

func cloneFile(source, destination string) error {
	if output, err := exec.Command("/bin/cp", "-c", source, destination).CombinedOutput(); err == nil {
		return nil
	} else if output2, err2 := exec.Command("/bin/cp", source, destination).CombinedOutput(); err2 != nil {
		return fmt.Errorf("copy %s: %v: %s / %v: %s", source, err, output, err2, output2)
	}
	return nil
}
