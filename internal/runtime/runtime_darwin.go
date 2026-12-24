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
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"rodent.software/paca/internal/control"
	"rodent.software/paca/internal/guest"
	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/hypervisor"
	"rodent.software/paca/internal/hypervisor/vz"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/protocol"
	"rodent.software/paca/internal/run"
)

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
	if img.Config.OS == "windows" {
		return run.State{}, fmt.Errorf("image %s is windows/%s; Windows guests are not supported on macOS hosts; use Windows Hyper-V/HCS", img.Name, img.Config.Arch)
	}
	if img.Config.OS != "darwin" {
		return run.State{}, fmt.Errorf("image %s is %s/%s; this macOS host runs darwin/arm64 disk images and host-architecture linux rootfs images",
			img.Name, img.Config.OS, img.Config.Arch)
	}
	if options.VTPM {
		return run.State{}, errors.New("--vtpm is only supported for Windows HCS guests on Windows hosts")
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
	if len(options.Policies) > 0 && options.Network != "nat" {
		return run.State{}, errors.New("--policy requires --network nat; --network none has no network")
	}
	if options.Snapshot != "" {
		if options.Network != "none" {
			return run.State{}, errors.New("--snapshot is only supported with --network none on macOS guests")
		}
		if len(options.Shares) > 0 {
			return run.State{}, errors.New("--snapshot cannot be combined with --share")
		}
		if len(options.Publish) > 0 {
			return run.State{}, errors.New("--snapshot cannot be combined with --publish")
		}
	}
	if len(options.Secrets) > 0 && (options.Snapshot != "" || options.SnapshotDiskPath != "") {
		return run.State{}, errors.New("--secret cannot be combined with snapshots")
	}
	if err := image.ValidateGuestPlatform(img.Config, runtime.GOOS, runtime.GOARCH, "vz"); err != nil {
		return run.State{}, fmt.Errorf("image %s: %w", img.Name, err)
	}
	if options.BootTimeout <= 0 {
		options.BootTimeout = 180 * time.Second
	}
	if err := validateLimits(options.CPUCount, options.MemoryMiB); err != nil {
		return run.State{}, err
	}
	if err := reconcileSecretState(homeDir); err != nil {
		return run.State{}, err
	}
	if img.Agent == nil {
		return run.State{}, fmt.Errorf("%s has no agent; run `paca image prepare %s` first", imageName, imageName)
	}
	for _, file := range []string{"config.json", filepath.Base(img.DiskPath()), "nvram.bin"} {
		if _, err := os.Stat(filepath.Join(imageDir, file)); err != nil {
			return run.State{}, fmt.Errorf("%s is not an assembled image (missing %s)", imageName, file)
		}
	}
	var snapshotRecord *MacOSSnapshotRecord
	if options.Snapshot != "" {
		cpu, memoryMiB := macOSResources(img, options.CPUCount, options.MemoryMiB)
		if err := validateLimits(cpu, memoryMiB); err != nil {
			return run.State{}, err
		}
		record, err := loadMacOSSnapshotForRestore(homeDir, options.Snapshot, imageName, cpu, memoryMiB)
		if err != nil {
			return run.State{}, err
		}
		snapshotRecord = &record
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
	if snapshotRecord != nil {
		if err := cloneMacOSSnapshotRunDir(imageDir, macOSSnapshotDir(homeDir, options.Snapshot), runDir); err != nil {
			_ = os.RemoveAll(runDir)
			return run.State{}, err
		}
	} else if err := cloneImage(imageDir, runDir); err != nil {
		return run.State{}, err
	}
	cleanup := true
	defer func() {
		if cleanup {
			cleanupSecretSourceSpecs(runDir)
			_ = os.RemoveAll(runDir)
		}
	}()
	policy, err := preparePolicyForImage(img, options.Policies, options.Network, runDir, options.NoImagePolicy)
	if err != nil {
		return run.State{}, err
	}
	secretSpecs, err := normalizeSecretSpecs(options.Secrets, "darwin")
	if err != nil {
		return run.State{}, err
	}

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
	applyPolicyState(&state, policy, runDir)
	if policy != nil {
		state.GuestIP = stringPtr(guestNetworkIP)
		state.GuestGateway = guestGatewayIP
		state.GuestPrefix = 24
	}
	if options.CPUCount > 0 {
		state.CPUCount = &options.CPUCount
	}
	if options.MemoryMiB > 0 {
		state.MemoryMiB = &options.MemoryMiB
	}
	if snapshotRecord != nil {
		cpu, memoryMiB := snapshotRecord.CPU, snapshotRecord.MemoryMiB
		state.CPUCount = &cpu
		state.MemoryMiB = &memoryMiB
		state.Snapshot = options.Snapshot
		state.SnapshotStatePath = macOSSnapshotStatePath(homeDir, options.Snapshot)
	}
	state.Shares = shares
	state.Secrets = secretSpecs
	state.Publish = options.Publish
	if err := validateSecretTargetsForShares(secretSpecs, shares, "darwin"); err != nil {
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
	secretSpecs, err = loadSecretSources(runDir, state.Secrets)
	if err != nil {
		stopDaemon(pid)
		return run.State{}, err
	}
	secretMounts, err := prepareSecretMounts(homeDir, runDir, secretSpecs, "darwin", state.Shares)
	if err != nil {
		stopDaemon(pid)
		return run.State{}, err
	}
	if err := syncDarwinSharesIn(homeDir, name, state.Shares); err != nil {
		cleanupSecretStaging(runDir)
		stopDaemon(pid)
		return run.State{}, err
	}
	if err := installDarwinSecrets(homeDir, name, secretMounts); err != nil {
		cleanupSecretStaging(runDir)
		stopDaemon(pid)
		return run.State{}, err
	}
	cleanupSecretStaging(runDir)
	cleanup = false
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
	if img.Config.OS != "darwin" {
		return fmt.Errorf("image %s is %s/%s; this macOS host runs darwin/arm64 disk images and host-architecture linux rootfs images", img.Name, img.Config.OS, img.Config.Arch)
	}
	network := "none"
	if state.UsesNetwork() {
		network = "nat"
	}
	homeDir := filepath.Dir(filepath.Dir(runDir))
	restoreStatePath := ""
	if state.Snapshot != "" || state.SnapshotStatePath != "" {
		if network != "none" {
			return errors.New("snapshot runs require --network none")
		}
		if len(state.Shares) > 0 {
			return errors.New("snapshot runs cannot have shares")
		}
		if len(state.Secrets) > 0 {
			return errors.New("snapshot runs cannot have secrets")
		}
		restoreStatePath = state.SnapshotStatePath
		if restoreStatePath == "" && state.Snapshot != "" {
			restoreStatePath = macOSSnapshotStatePath(homeDir, state.Snapshot)
		}
		if restoreStatePath == "" {
			return errors.New("snapshot run is missing its saved state path")
		}
		if _, err := os.Stat(restoreStatePath); err != nil {
			return fmt.Errorf("snapshot state: %w", err)
		}
	}
	policy, err := loadRunPolicy(runDir, state)
	if err != nil {
		return err
	}
	if policy != nil && network != "nat" {
		return errors.New("network policy requires --network nat")
	}
	networkMode := network
	var hostNetwork net.Conn
	guestNetworkFD := -1
	if policy != nil {
		hostNetwork, guestNetworkFD, err = openVZNetworkPair()
		if err != nil {
			return err
		}
		defer func() {
			if guestNetworkFD >= 0 {
				_ = syscall.Close(guestNetworkFD)
			}
		}()
		networkMode = "filehandle"
	}
	cpu := img.Config.CPUCount
	if state.CPUCount != nil && *state.CPUCount > 0 {
		cpu = *state.CPUCount
	}
	memory := img.Config.MemorySize
	if state.MemoryMiB != nil && *state.MemoryMiB > 0 {
		memory = uint64(*state.MemoryMiB) << 20
	}
	machine, err := vz.NewMachine(hypervisor.Spec{
		Directory:   runDir,
		CPUCount:    cpu,
		MemoryBytes: memory,
		Network:     networkMode,
		SerialLog:   filepath.Join(runDir, "serial.log"),
		VZ: &hypervisor.VZConfig{
			DiskPath:      filepath.Join(runDir, filepath.Base(img.DiskPath())),
			NVRAMPath:     filepath.Join(runDir, "nvram.bin"),
			HardwareModel: img.Config.HardwareModel,
			ECID:          img.Config.ECID,
			MACAddress:    state.MACAddress,
			NetworkFD:     guestNetworkFD,
		},
	})
	if err != nil {
		if hostNetwork != nil {
			_ = hostNetwork.Close()
		}
		return err
	}
	if guestNetworkFD >= 0 {
		_ = syscall.Close(guestNetworkFD)
		guestNetworkFD = -1
	}
	defer machine.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if hostNetwork != nil {
		guestNet, err := startDatagramNetwork(ctx, hostNetwork, state.Name, runDir, state.MACAddress, policy, nil)
		if err != nil {
			_ = hostNetwork.Close()
			return err
		}
		defer guestNet.Close()
		hostNetwork = nil
	}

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

	if restoreStatePath != "" {
		controller, ok := machine.(interface {
			RestoreState(context.Context, string) error
			Resume(context.Context) error
		})
		if !ok {
			return errors.New("VZ machine does not support restore state")
		}
		restoreStart := time.Now()
		if err := controller.RestoreState(ctx, restoreStatePath); err != nil {
			return fmt.Errorf("restore snapshot state: %w", err)
		}
		restoreDuration := time.Since(restoreStart)
		resumeStart := time.Now()
		if err := controller.Resume(ctx); err != nil {
			return fmt.Errorf("resume restored snapshot: %w", err)
		}
		fmt.Fprintf(os.Stderr, "paca: restored snapshot state in %d ms, resumed in %d ms\n",
			restoreDuration.Milliseconds(), time.Since(resumeStart).Milliseconds())
	} else {
		start := time.Now()
		fmt.Fprintf(os.Stderr, "paca: starting macOS VM %s\n", state.Name)
		if err := machine.Start(ctx); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "paca: macOS VM %s started in %s; waiting for the guest agent\n",
			state.Name, time.Since(start).Round(time.Millisecond))
		if err := waitForAgent(ctx, machine, state.AgentPort, bootTimeout); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "paca: guest agent ready after %s\n", time.Since(start).Round(time.Millisecond))
	}
	if restoreStatePath != "" {
		// Connecting to set the clock also proves the restored agent answers.
		if err := setRestoredMacOSGuestClock(ctx, machine, state.AgentPort, bootTimeout); err != nil {
			return err
		}
	}
	if network != "none" {
		agent, err := connectAgent(ctx, machine, state.AgentPort)
		if err != nil {
			return err
		}
		err = configureNetwork(ctx, agent, state, policy != nil)
		agent.Close()
		if err != nil {
			return err
		}
	}
	state, _ = run.Load(runDir)
	if policy != nil {
		forwards, err := startAgentForwards(ctx, machine, state.AgentPort, state.Publish, nil)
		if err != nil {
			return err
		}
		defer forwards.Close()
	} else {
		forwarders, err := startForwards(state)
		if err != nil {
			return err
		}
		defer func() {
			for _, closer := range forwarders {
				_ = closer.Close()
			}
		}()
	}
	if restoreStatePath == "" {
		agent, err := connectAgent(ctx, machine, state.AgentPort)
		if err != nil {
			return err
		}
		err = prepareWorkspace(agent, state.Shares)
		agent.Close()
		if err != nil {
			return err
		}
	}
	_ = os.Remove(filepath.Join(runDir, run.ReadyName))
	_ = os.Remove(filepath.Join(runDir, run.ControlName))
	control, err := net.Listen("unix", filepath.Join(runDir, run.ControlName))
	if err != nil {
		return err
	}
	listenerMu.Lock()
	listener = control
	listenerMu.Unlock()
	defer control.Close()
	defer os.Remove(filepath.Join(runDir, run.ReadyName))
	defer os.Remove(filepath.Join(runDir, run.ControlName))
	if err := os.WriteFile(filepath.Join(runDir, run.ReadyName), nil, 0o644); err != nil {
		return err
	}

	for {
		conn, err := control.Accept()
		if err != nil {
			break
		}
		go handleControl(conn, machine, runDir, ctx, shutdown)
	}
	return nil
}

func configureNetwork(_ context.Context, client *guest.Client, state run.State, policyRun bool) error {
	if !policyRun {
		var output strings.Builder
		status, err := client.Exec(protocol.ExecRequest{
			Command: []string{"/bin/sh", "-c", macOSDHCPNetworkScript()},
		}, guest.ExecOptions{
			Timeout:  90 * time.Second,
			OnStdout: func(data []byte) { output.Write(data) },
		})
		if err != nil || status != 0 {
			return fmt.Errorf("could not configure guest networking: %v %s", err, output.String())
		}
		var address string
		for _, line := range strings.Split(output.String(), "\n") {
			if line = strings.TrimSpace(line); line != "" {
				address = line
			}
		}
		if net.ParseIP(address) == nil {
			return fmt.Errorf("could not configure guest networking: guest returned no IPv4 address: %q", output.String())
		}
		state.GuestIP = &address
		_ = state.Save()
		return nil
	}
	address := guestNetworkIP
	gateway := guestGatewayIP
	script := macOSNetworkScript(address, gateway)
	var output strings.Builder
	status, err := client.Exec(protocol.ExecRequest{Command: []string{"/bin/sh", "-c", script}}, guest.ExecOptions{
		Timeout:  90 * time.Second,
		OnStdout: func(data []byte) { output.Write(data) },
	})
	if err != nil || status != 0 || !strings.Contains(output.String(), address) {
		return fmt.Errorf("could not configure guest networking: %v %s", err, output.String())
	}
	state.GuestIP = &address
	state.GuestGateway = gateway
	state.GuestPrefix = 24
	_ = state.Save()
	return nil
}

// macOSDHCPNetworkScript waits for VZ's NAT DHCP lease and reports the address.
// Letting macOS configure the interface through DHCP keeps mDNSResponder's DNS
// resolver in sync; overriding en0 with ifconfig races the lease and leaves
// hostnames unresolvable even though the address is correct.
func macOSDHCPNetworkScript() string {
	return `set -eu
addr=""
for i in $(seq 1 600); do
  addr=$(/sbin/ifconfig en0 2>/dev/null | /usr/bin/awk '/inet /{print $2; exit}')
  if [ -n "$addr" ]; then break; fi
  sleep 0.1
done
if [ -z "$addr" ]; then
  echo "en0 did not get a DHCP address" >&2
  exit 1
fi
sleep 1
printf '%s\n' "$addr"`
}

func macOSNetworkScript(address, gateway string) string {
	return fmt.Sprintf(`count=0
for i in $(seq 1 550); do
  /sbin/ifconfig en0 inet %s netmask 255.255.255.0 >/dev/null 2>&1
  if /sbin/ifconfig en0 | /usr/bin/awk '/inet /{print $2}' | /usr/bin/grep -qx '%s'; then
    count=$((count + 1)); [ $count -ge 2 ] && break
  else count=0; fi
  sleep 0.1
done
/sbin/route -n add -net default %s >/dev/null 2>&1
printf 'nameserver %s\n' | /usr/bin/tee /etc/resolv.conf >/dev/null
/sbin/ifconfig en0 | /usr/bin/awk '/inet /{print $2}'`, address, address, gateway, gateway)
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
	script := `/bin/mkdir -p /run/vole /workspace && /bin/chmod 0777 /run/vole
if /sbin/mount | /usr/bin/grep -Fq ' on /workspace '; then exit 0; fi
/sbin/mount_tmpfs -s 4g /workspace || exit 1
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

// Stop asks the VM host to stop. A run that is still booting has no control
// socket yet, so Stop signals the daemon directly; a wedged daemon is killed
// with force. Cancellation must not depend on the guest being healthy.
func Stop(homeDir, name string, force bool) error {
	state, err := Find(homeDir, name)
	if err != nil {
		return err
	}
	if state.IsAlive() {
		if state.IsReady() {
			if err := syncDarwinSharesOut(homeDir, name, state); err != nil {
				fmt.Fprintf(os.Stderr, "paca: syncing shares for %s: %v\n", name, err)
			}
		}
		cleanupGuestSecretTargets(homeDir, name, state)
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
	secretSpecs, err := loadSecretSources(state.RunDirectory, state.Secrets)
	if err != nil {
		_ = killDaemon(pid)
		return err
	}
	secretMounts, err := prepareSecretMounts(homeDir, state.RunDirectory, secretSpecs, "darwin", state.Shares)
	if err != nil {
		_ = killDaemon(pid)
		return err
	}
	if err := syncDarwinSharesIn(homeDir, name, state.Shares); err != nil {
		cleanupSecretStaging(state.RunDirectory)
		_ = killDaemon(pid)
		return err
	}
	if err := installDarwinSecrets(homeDir, name, secretMounts); err != nil {
		cleanupSecretStaging(state.RunDirectory)
		_ = killDaemon(pid)
		return err
	}
	cleanupSecretStaging(state.RunDirectory)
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
	cleanupSecretSourceSpecs(state.RunDirectory)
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
		tar = exec.Command("/usr/bin/tar",
			"--exclude", ".fseventsd", "--exclude", ".Spotlight-V100", "--exclude", ".Trashes",
			"-C", hostPath, "-cf", "-", ".")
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
	command := []string{"/usr/bin/tar",
		"--exclude", ".fseventsd", "--exclude", ".Spotlight-V100", "--exclude", ".Trashes",
		"-cf", "-", "-C", guestPath, "."}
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

func shutdownGuest(state run.State) {
	client, err := control.Dial(state.ControlPath(), 5*time.Second)
	if err != nil {
		return
	}
	defer client.Close()
	command := []string{"/bin/sh", "-c", "/bin/sync; /sbin/shutdown -h now"}
	_, _ = client.Exec(protocol.ExecRequest{Command: command}, control.ExecOptions{Timeout: 30 * time.Second})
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
	if err := syncDarwinSharesOut(homeDir, name, state); err != nil {
		return fmt.Errorf("sync shares before shutdown: %w", err)
	}
	shutdownGuest(state)
	latest, err := Find(homeDir, name)
	if err == nil && !latest.IsAlive() {
		return nil
	}
	return Stop(homeDir, name, false)
}

// Commit creates a new image from a run. Linux rootfs runs export their merged
// rootfs through the agent or copy a host-visible rootfs; macOS runs copy their
// disk, NVRAM and agent marker.
func Commit(homeDir, runName, imageName string, force bool) error {
	state, err := Find(homeDir, runName)
	if err != nil {
		return err
	}
	if img, err := image.Load(state.RunDirectory); err == nil && img.Config.OS == "linux" {
		return commitRootfs(homeDir, runName, imageName, force)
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
	img, err := image.Load(state.RunDirectory)
	if err != nil {
		return err
	}
	for _, file := range []string{filepath.Base(img.DiskPath()), "nvram.bin", "config.json", "agent.json"} {
		if err := cloneFile(filepath.Join(state.RunDirectory, file), filepath.Join(target, file)); err != nil {
			return err
		}
	}
	if _, err := os.Stat(filepath.Join(state.RunDirectory, "policy.yaml")); err == nil {
		if err := cloneFile(filepath.Join(state.RunDirectory, "policy.yaml"), filepath.Join(target, "policy.yaml")); err != nil {
			return err
		}
	}
	cleanup = false
	return nil
}

func cloneFile(source, destination string) error {
	if err := unix.Clonefile(source, destination, 0); err == nil {
		return nil
	}
	if output, err := exec.Command("/bin/cp", "-c", source, destination).CombinedOutput(); err == nil {
		return nil
	} else if output2, err2 := exec.Command("/bin/cp", source, destination).CombinedOutput(); err2 != nil {
		return fmt.Errorf("copy %s: %v: %s / %v: %s", source, err, output, err2, output2)
	}
	return nil
}
