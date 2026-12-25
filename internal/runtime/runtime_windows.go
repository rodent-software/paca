//go:build windows

// Package runtime implements Paca's Windows guest runtime on Hyper-V/HCS.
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
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Microsoft/go-winio/vhd"
	"golang.org/x/sys/windows"

	"rodent.software/paca/internal/control"
	"rodent.software/paca/internal/guest"
	"rodent.software/paca/internal/hcn"
	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/hypervisor"
	"rodent.software/paca/internal/hypervisor/hcs"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/netpolicy"
	"rodent.software/paca/internal/protocol"
	"rodent.software/paca/internal/run"
)

const windowsDiskBlockMiB = 32

// Run boots a Windows VHDX image on Hyper-V/HCS and runs one command through
// the HvSocket agent. It is the one-shot `paca run` path.
func Run(ctx context.Context, homeDir, target string, options RunOptions, command []string) (int32, error) {
	if target != "" {
		if img, err := image.Load(home.ImageDir(homeDir, target)); err == nil && img.Config.OS == "linux" {
			return runLinuxWindows(ctx, homeDir, target, options, command)
		}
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
	if options.RootfsMode != "" {
		return 0, errors.New("--rootfs is only valid for Linux rootfs images")
	}
	if options.Kernel != "" || options.Initramfs != "" {
		return 0, errors.New("Linux VMM options are not valid for Windows guests")
	}
	network, err := validateWindowsNetwork(options.Network)
	if err != nil {
		return 0, err
	}
	if len(options.Policies) > 0 && network != "nat" {
		return 0, errors.New("--policy requires --network nat; --network none has no network")
	}
	options.Network = network
	if err := validatePublish(options.Publish); err != nil {
		return 0, err
	}
	shares, err := validateWindowsShares(options.Shares)
	if err != nil {
		return 0, err
	}
	options.Shares = shares
	if options.Snapshot != "" {
		if network != "none" {
			return 0, errors.New("--snapshot is only supported with --network none on Windows guests")
		}
		if len(shares) > 0 {
			return 0, errors.New("--snapshot cannot be combined with --share")
		}
		if len(options.Secrets) > 0 {
			return 0, errors.New("--snapshot cannot be combined with --secret")
		}
	}
	if err := validateWindowsVTPMOptions(options.VTPM, options.Snapshot, ""); err != nil {
		return 0, err
	}
	if options.User != "" {
		return 0, errors.New("guest user selection is not implemented on Windows yet")
	}
	if options.BootTimeout <= 0 {
		options.BootTimeout = 180 * time.Second
	}
	if options.Timeout <= 0 {
		options.Timeout = 24 * time.Hour
	}
	if err := reconcileSecretState(homeDir); err != nil {
		return 0, err
	}

	if target == "" {
		return 0, errors.New("image reference is required")
	}
	img, err := ensureWindowsImage(homeDir, target)
	if err != nil {
		return 0, err
	}
	vtpm := effectiveWindowsVTPM(options.VTPM, img.Config.VTPM)
	if err := validateWindowsVTPMOptions(vtpm, options.Snapshot, ""); err != nil {
		return 0, err
	}
	cpu, memoryMiB := windowsResources(img, options.CPUCount, options.MemoryMiB)
	var snapshotRecord *WindowsSnapshotRecord
	if options.Snapshot != "" {
		record, err := loadWindowsSnapshotForRestore(homeDir, options.Snapshot, target, cpu, memoryMiB)
		if err != nil {
			return 0, err
		}
		snapshotRecord = &record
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
	policy, err = preparePolicyForImage(img, options.Policies, network, runDir, options.NoImagePolicy)
	if err != nil {
		return 0, err
	}
	secretSpecs, err := normalizeSecretSpecs(options.Secrets, "windows")
	if err != nil {
		return 0, err
	}
	secretMounts, err := prepareSecretMounts(homeDir, runDir, secretSpecs, "windows", shares)
	if err != nil {
		return 0, err
	}
	defer cleanupSecretStaging(runDir)
	secretShares := secretShareList(secretMounts)
	combinedShares := append(append([]run.Share(nil), shares...), secretShares...)

	snapshotPath := ""
	if snapshotRecord != nil {
		snapshotPath = windowsSnapshotDiskPath(homeDir, options.Snapshot)
	}
	diskParents, err := windowsRunDiskParents(img, snapshotPath, nil)
	if err != nil {
		return 0, err
	}
	diskParent, err := windowsRunDiskParent(diskParents)
	if err != nil {
		return 0, err
	}
	disk := filepath.Join(runDir, "disk.vhdx")
	if err := vhd.CreateDiffVhd(disk, diskParent, windowsDiskBlockMiB); err != nil {
		return 0, fmt.Errorf("create differencing VHDX: %w", err)
	}
	if err := copyWindowsImageMetadata(img.Dir, runDir); err != nil {
		return 0, err
	}
	guestStatePath, runtimeStatePath := "", ""
	if vtpm {
		guestStatePath, runtimeStatePath, err = prepareWindowsVTPM(runDir)
		if err != nil {
			return 0, err
		}
	}
	var endpoint *hcn.EndpointInfo
	var policyStack *windowsPolicyStack
	if network == "nat" {
		mac, err := newWindowsMACAddress()
		if err != nil {
			return 0, fmt.Errorf("generate MAC address: %w", err)
		}
		if policy != nil {
			stack, err := startWindowsPolicyStack(ctx, homeDir, runDir, name, mac, policy)
			if err != nil {
				return 0, err
			}
			policyStack = stack
			defer func() { _ = stack.Close() }()
			ep := stack.endpoint
			endpoint = &ep
		} else {
			ep, err := prepareWindowsNATEndpoint(homeDir, name, mac)
			if err != nil {
				return 0, err
			}
			endpoint = &ep
			defer func() { _ = deleteWindowsNATEndpoint(ep.ID) }()
		}
	}
	state := run.NewState(name, target, img.Dir, runDir, img.Agent.Port)
	state.PID = int32(os.Getpid())
	state.Network = &network
	applyPolicyState(&state, policy, runDir)
	state.Shares = shares
	state.Secrets = secretSpecs
	state.Publish = options.Publish
	state.CPUCount = &cpu
	state.MemoryMiB = &memoryMiB
	state.VTPM = vtpm
	if snapshotRecord != nil {
		state.Snapshot = options.Snapshot
		state.SnapshotStatePath = windowsSnapshotStatePath(homeDir, options.Snapshot)
	}
	state.DiskParents = append([]string(nil), diskParents...)
	if endpoint != nil {
		state.MACAddress = endpoint.MACAddress
		state.EndpointID = endpoint.ID
		ip := endpoint.IP
		state.GuestIP = &ip
		state.GuestGateway = endpoint.Gateway
		state.GuestPrefix = endpoint.PrefixLength
		if policyStack != nil {
			state.NetworkID = endpoint.NetworkID
		}
	}
	if err := state.Save(); err != nil {
		return 0, err
	}

	restoreStatePath := ""
	if snapshotRecord != nil {
		restoreStatePath = state.SnapshotStatePath
	}
	hcsConfig := &hypervisor.HCSConfig{
		DiskPath:         disk,
		RestoreStatePath: restoreStatePath,
		EnableTPM:        vtpm,
		GuestStatePath:   guestStatePath,
		RuntimeStatePath: runtimeStatePath,
	}
	if endpoint != nil {
		hcsConfig.EndpointID = endpoint.ID
		hcsConfig.MACAddress = endpoint.MACAddress
		if policyStack != nil {
			options.Log(fmt.Sprintf("network nat %s (gateway %s, policy %s)", endpoint.IP, endpoint.Gateway, policy.Digest))
		} else {
			options.Log(fmt.Sprintf("network nat %s (gateway %s)", endpoint.IP, endpoint.Gateway))
		}
	}
	spec := hypervisor.Spec{
		Directory:   runDir,
		CPUCount:    cpu,
		MemoryBytes: uint64(memoryMiB) << 20,
		Network:     network,
		Shares:      windowsHypervisorShares(combinedShares),
		HCS:         hcsConfig,
	}
	machine, err := hcs.NewMachine(spec)
	if err != nil {
		return 0, err
	}
	defer machine.Close()
	if snapshotRecord != nil {
		options.Log(fmt.Sprintf("restoring snapshot %s", options.Snapshot))
	} else {
		options.Log(fmt.Sprintf("booting %s on HCS", img.Name))
	}
	bootStart := time.Now()
	if err := machine.Start(ctx); err != nil {
		return 0, err
	}
	defer func() { _ = machine.Stop(context.Background()) }()
	if network == "nat" {
		var err error
		if policy != nil {
			err = configureWindowsGuestNetworkDNS(machine, state.AgentPort, *state.GuestIP, state.GuestGateway, state.GuestPrefix, []string{state.GuestGateway}, options.BootTimeout)
		} else {
			err = configureWindowsGuestNetwork(machine, state.AgentPort, *state.GuestIP, state.GuestGateway, state.GuestPrefix, options.BootTimeout)
		}
		if err != nil {
			return 0, err
		}
	}
	if len(shares) > 0 {
		for _, share := range shares {
			mode := ""
			if share.ReadOnly {
				mode = " (read-only)"
			}
			options.Log(fmt.Sprintf("share %s%s %s -> %s", share.Tag, mode, share.HostPath, share.MountPoint))
		}
	}
	for _, spec := range secretSpecs {
		options.Log(fmt.Sprintf("secret %s -> %s (read-only)", spec.ID, spec.Target))
	}
	if len(combinedShares) > 0 {
		if err := configureWindowsGuestShares(machine, state.AgentPort, combinedShares, options.BootTimeout); err != nil {
			return 0, err
		}
	}
	if err := installSecretTargets(ctx, machine, state.AgentPort, secretMounts); err != nil {
		return 0, err
	}

	conn, err := machine.AgentConn(ctx, state.AgentPort, options.BootTimeout)
	if err != nil {
		return 0, fmt.Errorf("guest agent: %w", err)
	}
	client, err := guest.Connect(conn, 10*time.Second)
	if err != nil {
		return 0, fmt.Errorf("guest agent handshake: %w", err)
	}
	defer client.Close()
	forwards, err := startAgentForwards(ctx, machine, state.AgentPort, options.Publish, options.Log)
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

	request := windowsExecRequest(img, options, command)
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

func ensureWindowsImage(homeDir, target string) (image.Image, error) {
	img, err := image.Load(home.ImageDir(homeDir, target))
	if err != nil {
		return image.Image{}, fmt.Errorf("image %q is not local; import or build it first: %w", target, err)
	}
	if img.Config.OS != "windows" {
		return image.Image{}, fmt.Errorf("image %s is %s/%s; this Windows host requires a windows/amd64 disk image",
			img.Name, img.Config.OS, img.Config.Arch)
	}
	if err := image.ValidateGuestPlatform(img.Config, runtime.GOOS, runtime.GOARCH, "hcs"); err != nil {
		return image.Image{}, fmt.Errorf("image %s: %w", img.Name, err)
	}
	if img.Config.Arch == "" || img.Config.Arch != runtime.GOARCH {
		return image.Image{}, fmt.Errorf("image %s is windows/%s; this host can run windows/%s",
			img.Name, img.Config.Arch, runtime.GOARCH)
	}
	if img.Config.Boot != "" && img.Config.Boot != "disk" {
		return image.Image{}, fmt.Errorf("image %s has boot %q; Windows guests require boot disk", img.Name, img.Config.Boot)
	}
	if img.Config.DiskFormat != "vhdx" && img.Config.DiskFormat != "" {
		return image.Image{}, fmt.Errorf("image %s has disk format %q; Windows guests require vhdx", img.Name, img.Config.DiskFormat)
	}
	if _, err := os.Stat(img.DiskPath()); err != nil {
		return image.Image{}, fmt.Errorf("image %s disk %s: %w", img.Name, img.DiskPath(), err)
	}
	if err := img.Chain.Validate(img.DiskPath(), true); err != nil {
		return image.Image{}, fmt.Errorf("image %s: %w", img.Name, err)
	}
	if img.Agent == nil {
		return image.Image{}, fmt.Errorf("image %s has no prepared agent marker; install paca-agent.exe as service paca-agent and mark the image", img.Name)
	}
	if img.Agent.GuestOS != "" && img.Agent.GuestOS != "windows" {
		return image.Image{}, fmt.Errorf("image %s agent marker is for %s, not windows", img.Name, img.Agent.GuestOS)
	}
	return img, nil
}

func windowsResources(img image.Image, requestedCPU, requestedMemory int) (int, int) {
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
		memory = 4096
	}
	return cpu, memory
}

func copyWindowsImageMetadata(source, destination string) error {
	for _, name := range []string{"config.json", "agent.json", "policy.yaml", "manifest.json", "source.json"} {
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

func windowsExecRequest(img image.Image, options RunOptions, command []string) protocol.ExecRequest {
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

func windowsRandomSuffix() string {
	return strconv.FormatInt(time.Now().UnixNano()&0xffffff, 16)
}

// Create clones a prepared image, starts its HCS VM host daemon and waits for
// the guest agent.
func Create(homeDir, imageName string, options CreateOptions) (run.State, error) {
	if imageName != "" {
		if img, err := image.Load(home.ImageDir(homeDir, imageName)); err == nil && img.Config.OS == "linux" {
			return createLinuxWindows(homeDir, imageName, options)
		}
	}
	if options.RootfsMode != "" {
		return run.State{}, errors.New("--rootfs is only valid for Linux rootfs images")
	}
	if options.Kernel != "" || options.Initramfs != "" {
		return run.State{}, errors.New("Linux VMM options are not valid for Windows guests")
	}
	network, err := validateWindowsNetwork(options.Network)
	if err != nil {
		return run.State{}, err
	}
	if len(options.Policies) > 0 && network != "nat" {
		return run.State{}, errors.New("--policy requires --network nat; --network none has no network")
	}
	options.Network = network
	shares, err := validateWindowsShares(options.Shares)
	if err != nil {
		return run.State{}, err
	}
	options.Shares = shares
	if err := validateWindowsVTPMOptions(options.VTPM, options.Snapshot, options.SnapshotDiskPath); err != nil {
		return run.State{}, err
	}
	if len(options.Secrets) > 0 && (options.Snapshot != "" || options.SnapshotDiskPath != "") {
		return run.State{}, errors.New("--secret cannot be combined with snapshots")
	}
	if options.Snapshot != "" {
		if options.SnapshotDiskPath != "" || options.SnapshotStatePath != "" || len(options.SnapshotDisks) > 0 {
			return run.State{}, errors.New("named snapshot and cache snapshot restore cannot be combined")
		}
		if network != "none" {
			return run.State{}, errors.New("--snapshot is only supported with --network none on Windows guests")
		}
		if len(shares) > 0 {
			return run.State{}, errors.New("--snapshot cannot be combined with --share")
		}
	}
	cacheSnapshot := options.SnapshotDiskPath != ""
	if cacheSnapshot {
		if network != "none" {
			return run.State{}, errors.New("snapshot restore is only supported with --network none on Windows guests")
		}
		if len(shares) > 0 {
			return run.State{}, errors.New("snapshot restore cannot be combined with --share")
		}
		if err := validateWindowsCacheSnapshotRestore(options.SnapshotDiskPath, options.SnapshotStatePath, options.SnapshotDisks); err != nil {
			return run.State{}, err
		}
	} else if options.SnapshotStatePath != "" || len(options.SnapshotDisks) > 0 {
		return run.State{}, errors.New("snapshot restore requires SnapshotDiskPath")
	}
	if err := validatePublish(options.Publish); err != nil {
		return run.State{}, err
	}
	if options.BootTimeout <= 0 {
		options.BootTimeout = 180 * time.Second
	}
	if err := reconcileSecretState(homeDir); err != nil {
		return run.State{}, err
	}
	img, err := ensureWindowsImage(homeDir, imageName)
	if err != nil {
		return run.State{}, err
	}
	vtpm := effectiveWindowsVTPM(options.VTPM, img.Config.VTPM)
	if err := validateWindowsVTPMOptions(vtpm, options.Snapshot, options.SnapshotDiskPath); err != nil {
		return run.State{}, err
	}
	cpu, memoryMiB := windowsResources(img, options.CPUCount, options.MemoryMiB)
	var snapshotRecord *WindowsSnapshotRecord
	if options.Snapshot != "" {
		record, err := loadWindowsSnapshotForRestore(homeDir, options.Snapshot, imageName, cpu, memoryMiB)
		if err != nil {
			return run.State{}, err
		}
		snapshotRecord = &record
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
	var policy *netpolicy.Policy
	cleanup := true
	defer func() {
		if cleanup {
			cleanupSecretSourceSpecs(runDir)
			_ = os.RemoveAll(runDir)
		}
	}()
	policy, err = preparePolicyForImage(img, options.Policies, network, runDir, options.NoImagePolicy)
	if err != nil {
		return run.State{}, err
	}
	secretSpecs, err := normalizeSecretSpecs(options.Secrets, "windows")
	if err != nil {
		return run.State{}, err
	}
	if err := validateSecretTargetsForShares(secretSpecs, shares, "windows"); err != nil {
		return run.State{}, err
	}
	snapshotPath := ""
	var snapshotDisks []string
	if snapshotRecord != nil {
		snapshotPath = windowsSnapshotDiskPath(homeDir, options.Snapshot)
	} else if cacheSnapshot {
		snapshotPath = options.SnapshotDiskPath
		snapshotDisks = append([]string(nil), options.SnapshotDisks...)
	}
	diskParents, err := windowsRunDiskParents(img, snapshotPath, snapshotDisks)
	if err != nil {
		return run.State{}, err
	}
	diskParent, err := windowsRunDiskParent(diskParents)
	if err != nil {
		return run.State{}, err
	}
	disk := filepath.Join(runDir, "disk.vhdx")
	if err := vhd.CreateDiffVhd(disk, diskParent, windowsDiskBlockMiB); err != nil {
		return run.State{}, fmt.Errorf("create differencing VHDX: %w", err)
	}
	if err := copyWindowsImageMetadata(img.Dir, runDir); err != nil {
		return run.State{}, err
	}
	if vtpm {
		if _, _, err := prepareWindowsVTPM(runDir); err != nil {
			return run.State{}, err
		}
	}
	var endpoint *hcn.EndpointInfo
	var policyEndpoint windowsPolicyEndpoint
	endpointOwned := false
	if network == "nat" {
		mac, err := newWindowsMACAddress()
		if err != nil {
			return run.State{}, fmt.Errorf("generate MAC address: %w", err)
		}
		if policy != nil {
			pe, err := createWindowsPolicyEndpoint(homeDir, name, mac, policy)
			if err != nil {
				return run.State{}, err
			}
			policyEndpoint = pe
			ep := pe.endpoint
			endpoint = &ep
			endpointOwned = true
			defer func() {
				if endpointOwned {
					_ = windowsPolicyEndpointCleanup(pe.endpoint.ID, pe.network.ID)
				}
			}()
		} else {
			ep, err := prepareWindowsNATEndpoint(homeDir, name, mac)
			if err != nil {
				return run.State{}, err
			}
			endpoint = &ep
			endpointOwned = true
			defer func() {
				if endpointOwned {
					_ = deleteWindowsNATEndpoint(ep.ID)
				}
			}()
		}
	}
	state := run.NewState(name, imageName, img.Dir, runDir, img.Agent.Port)
	state.Network = &network
	applyPolicyState(&state, policy, runDir)
	state.Shares = shares
	state.Secrets = secretSpecs
	state.Publish = options.Publish
	state.CPUCount = &cpu
	state.MemoryMiB = &memoryMiB
	state.VTPM = vtpm
	if snapshotRecord != nil {
		state.Snapshot = options.Snapshot
		state.SnapshotStatePath = windowsSnapshotStatePath(homeDir, options.Snapshot)
	} else if cacheSnapshot {
		state.SnapshotStatePath = options.SnapshotStatePath
		state.SnapshotDisks = append([]string(nil), options.SnapshotDisks...)
	}
	state.DiskParents = append([]string(nil), diskParents...)
	if endpoint != nil {
		state.MACAddress = endpoint.MACAddress
		state.EndpointID = endpoint.ID
		ip := endpoint.IP
		state.GuestIP = &ip
		state.GuestGateway = endpoint.Gateway
		state.GuestPrefix = endpoint.PrefixLength
		if policy != nil {
			state.NetworkID = policyEndpoint.network.ID
		}
	}
	if err := saveSecretSources(runDir, secretSpecs); err != nil {
		return run.State{}, err
	}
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
	endpointOwned = false
	cleanup = false
	if latest, err := run.Load(runDir); err == nil {
		state = latest
	}
	return state, nil
}

func startWindowsDaemon(runDir string, bootTimeout time.Duration, watchParent bool) (int32, error) {
	executable, err := os.Executable()
	if err != nil {
		return 0, err
	}
	logFile, err := os.OpenFile(filepath.Join(runDir, "vmhost.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return 0, err
	}
	defer logFile.Close()
	args := []string{"__vmhost", "--run-dir", runDir,
		"--boot-timeout", strconv.Itoa(int(bootTimeout.Seconds()))}
	if watchParent {
		args = append(args, "--parent-pid", strconv.Itoa(os.Getpid()))
	}
	cmd := exec.Command(executable, args...)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.Stdin = nil
	cmd.Dir = runDir
	cmd.Env = append(os.Environ(), "PACA_HOME="+filepath.Dir(filepath.Dir(runDir)))
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS}
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	go func() { _ = cmd.Wait() }()
	return int32(cmd.Process.Pid), nil
}

func waitWindowsReady(runDir string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	readyPath := filepath.Join(runDir, run.ReadyName)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(readyPath); err == nil {
			return nil
		}
		state, err := run.Load(runDir)
		if err == nil && !state.IsAlive() {
			return fmt.Errorf("VM host exited during boot; log (%s): %s",
				filepath.Join(runDir, "vmhost.log"), windowsLogTail(filepath.Join(runDir, "vmhost.log"), 4000))
		}
		time.Sleep(250 * time.Millisecond)
	}
	return fmt.Errorf("run did not become ready within %s; log: %s",
		timeout, windowsLogTail(filepath.Join(runDir, "vmhost.log"), 4000))
}

func windowsLogTail(path string, maxBytes int) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	if len(data) > maxBytes {
		data = data[len(data)-maxBytes:]
	}
	return string(data)
}

// Daemon is the long-lived process that owns one Windows HCS VM.
func Daemon(runDir string, bootTimeout time.Duration, parentPID int32) error {
	state, err := run.Load(runDir)
	if err != nil {
		return err
	}
	img, err := image.Load(runDir)
	if err != nil {
		return err
	}
	if img.Config.OS == "linux" {
		return daemonLinuxWindows(runDir, bootTimeout, parentPID)
	}
	if img.Config.OS != "windows" {
		return fmt.Errorf("image %s is %s, not windows", img.Name, img.Config.OS)
	}
	network := "none"
	if state.Network != nil && *state.Network != "" {
		var err error
		network, err = validateWindowsNetwork(*state.Network)
		if err != nil {
			return err
		}
	}
	policy, err := loadRunPolicy(runDir, state)
	if err != nil {
		return err
	}
	if network == "nat" {
		if state.EndpointID == "" || state.GuestIP == nil || *state.GuestIP == "" || state.GuestGateway == "" {
			return errors.New("nat run state is missing endpoint or guest address")
		}
		if policy != nil && state.NetworkID == "" {
			return errors.New("policy run state is missing network")
		}
		defer func() {
			var cleanupErr error
			if policy != nil {
				cleanupErr = windowsPolicyEndpointCleanup(state.EndpointID, state.NetworkID)
			} else {
				cleanupErr = deleteWindowsNATEndpoint(state.EndpointID)
			}
			if cleanupErr != nil {
				fmt.Fprintf(os.Stderr, "paca: cleanup NAT endpoint %s: %v\n", state.EndpointID, cleanupErr)
			}
		}()
	}
	cpu := img.Config.CPUCount
	if state.CPUCount != nil && *state.CPUCount > 0 {
		cpu = *state.CPUCount
	}
	if cpu <= 0 {
		cpu = 2
	}
	memoryMiB := int(img.Config.MemorySize >> 20)
	if state.MemoryMiB != nil && *state.MemoryMiB > 0 {
		memoryMiB = *state.MemoryMiB
	}
	if memoryMiB <= 0 {
		memoryMiB = 4096
	}
	if bootTimeout <= 0 {
		bootTimeout = 180 * time.Second
	}
	shares, err := validateWindowsShares(state.Shares)
	if err != nil {
		return err
	}
	homeDir := filepath.Dir(filepath.Dir(runDir))
	secretSpecs, err := loadSecretSources(runDir, state.Secrets)
	if err != nil {
		return err
	}
	secretMounts, err := prepareSecretMounts(homeDir, runDir, secretSpecs, "windows", shares)
	if err != nil {
		return err
	}
	defer cleanupSecretStaging(runDir)
	secretShares := secretShareList(secretMounts)
	combinedShares := append(append([]run.Share(nil), shares...), secretShares...)

	restoreStatePath := ""
	if state.Snapshot != "" || state.SnapshotStatePath != "" {
		if network != "none" {
			return errors.New("snapshot runs require --network none")
		}
		if len(shares) > 0 {
			return errors.New("snapshot runs cannot have shares")
		}
		if len(secretMounts) > 0 {
			return errors.New("snapshot runs cannot have secrets")
		}
		restoreStatePath = state.SnapshotStatePath
		if restoreStatePath == "" && state.Snapshot != "" {
			homeDir := filepath.Dir(filepath.Dir(runDir))
			restoreStatePath = windowsSnapshotStatePath(homeDir, state.Snapshot)
		}
		if restoreStatePath == "" {
			return errors.New("snapshot run is missing its saved state path")
		}
		if _, err := os.Stat(restoreStatePath); err != nil {
			return fmt.Errorf("snapshot state: %w", err)
		}
	}
	guestStatePath, runtimeStatePath := "", ""
	if state.VTPM {
		if restoreStatePath != "" {
			return errors.New("vTPM runs cannot restore a saved snapshot state")
		}
		guestStatePath, runtimeStatePath, err = validateWindowsVTPMState(runDir)
		if err != nil {
			return err
		}
	}
	hcsConfig := &hypervisor.HCSConfig{
		DiskPath:         filepath.Join(runDir, "disk.vhdx"),
		RestoreStatePath: restoreStatePath,
		EnableTPM:        state.VTPM,
		GuestStatePath:   guestStatePath,
		RuntimeStatePath: runtimeStatePath,
	}
	if network == "nat" {
		hcsConfig.EndpointID = state.EndpointID
		hcsConfig.MACAddress = state.MACAddress
	}
	spec := hypervisor.Spec{
		Directory:   runDir,
		CPUCount:    cpu,
		MemoryBytes: uint64(memoryMiB) << 20,
		Network:     network,
		Shares:      windowsHypervisorShares(combinedShares),
		HCS:         hcsConfig,
	}
	machine, err := hcs.NewMachine(spec)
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

	var policyListeners *windowsPolicyListeners
	if policy != nil {
		policyListeners, err = startWindowsPolicyListeners(ctx, runDir, state.Name, state, policy)
		if err != nil {
			return err
		}
		defer policyListeners.Close()
	}
	if err := machine.Start(ctx); err != nil {
		return err
	}
	if err := waitWindowsAgent(ctx, machine, state.AgentPort, bootTimeout); err != nil {
		return err
	}
	if network == "nat" {
		var err error
		if policy != nil {
			err = configureWindowsGuestNetworkDNS(machine, state.AgentPort, *state.GuestIP, state.GuestGateway, state.GuestPrefix, []string{state.GuestGateway}, bootTimeout)
		} else {
			err = configureWindowsGuestNetwork(machine, state.AgentPort, *state.GuestIP, state.GuestGateway, state.GuestPrefix, bootTimeout)
		}
		if err != nil {
			return err
		}
	}
	if len(combinedShares) > 0 {
		if err := configureWindowsGuestShares(machine, state.AgentPort, combinedShares, bootTimeout); err != nil {
			return err
		}
	}
	if err := installSecretTargets(ctx, machine, state.AgentPort, secretMounts); err != nil {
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

func windowsProcessAlive(pid int32) bool {
	return run.ProcessAlive(pid)
}

func waitWindowsAgent(ctx context.Context, machine hypervisor.Machine, port uint32, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	var last error
	for time.Now().Before(deadline) {
		if err := ctx.Err(); err != nil {
			return err
		}
		remaining := time.Until(deadline)
		if remaining > 5*time.Second {
			remaining = 5 * time.Second
		}
		conn, err := machine.AgentConn(ctx, port, remaining)
		if err != nil {
			last = err
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(250 * time.Millisecond):
			}
			continue
		}
		client, err := guest.Connect(conn, 5*time.Second)
		if err != nil {
			last = err
			_ = conn.Close()
			time.Sleep(250 * time.Millisecond)
			continue
		}
		client.Close()
		return nil
	}
	if last == nil {
		last = errors.New("timed out")
	}
	return fmt.Errorf("guest agent did not answer within %s: %w", timeout, last)
}

func handleWindowsControl(conn net.Conn, machine hypervisor.Machine, runDir string, ctx context.Context, shutdown func()) {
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
	case protocol.FrameSnapshot:
		var request protocol.SnapshotMessage
		if err := json.Unmarshal(frame.Payload, &request); err != nil {
			_ = c.WriteJSON(protocol.FrameError, protocol.ErrorMessage{Message: err.Error()})
			return
		}
		if request.StatePath == "" {
			_ = c.WriteJSON(protocol.FrameError, protocol.ErrorMessage{Message: "snapshot state path is empty"})
			return
		}
		controller, ok := machine.(interface {
			Pause(context.Context, time.Duration) error
			Resume(context.Context, time.Duration) error
			SaveState(context.Context, string, time.Duration) error
		})
		if !ok {
			_ = c.WriteJSON(protocol.FrameError, protocol.ErrorMessage{Message: "HCS machine does not support save state"})
			return
		}
		if err := controller.Pause(ctx, 30*time.Second); err != nil {
			_ = c.WriteJSON(protocol.FrameError, protocol.ErrorMessage{Message: err.Error()})
			return
		}
		if err := controller.SaveState(ctx, request.StatePath, 2*time.Minute); err != nil {
			_ = controller.Resume(context.Background(), 30*time.Second)
			_ = c.WriteJSON(protocol.FrameError, protocol.ErrorMessage{Message: err.Error()})
			return
		}
		_ = c.WriteJSON(protocol.FrameExit, protocol.ExitMessage{Status: 0})
		shutdown()
	case protocol.FrameExec:
		input := protocol.ExecRequest{}
		if err := json.Unmarshal(frame.Payload, &input); err != nil {
			_ = c.WriteJSON(protocol.FrameError, protocol.ErrorMessage{Message: err.Error()})
			return
		}
		state, _ := run.Load(runDir)
		if input.Environment == nil {
			input.Environment = map[string]string{}
		}
		agentConn, err := machine.AgentConn(ctx, state.AgentPort, 60*time.Second)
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

// Find returns a run by name.
func Find(homeDir, name string) (run.State, error) {
	return run.Find(home.Runs(homeDir), name)
}

// Exec runs one command in an existing Windows run.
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

// Stop asks the VM host to stop; force kills a wedged daemon.
func Stop(homeDir, name string, force bool) error {
	state, err := Find(homeDir, name)
	if err != nil {
		return err
	}
	if state.IsAlive() {
		cleanupGuestSecretTargets(homeDir, name, state)
		stopped := false
		if state.IsReady() {
			client, dialErr := control.Dial(state.ControlPath(), 5*time.Second)
			if dialErr == nil {
				stopErr := client.Stop(90 * time.Second)
				client.Close()
				if stopErr == nil {
					stopped = true
				} else if !force {
					return stopErr
				}
			} else if !force {
				return dialErr
			}
		}
		if !stopped {
			if err := killWindowsDaemon(state.PID); err != nil && !force {
				return err
			}
		}
	}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		latest, err := Find(homeDir, name)
		if err != nil && errors.Is(err, os.ErrNotExist) {
			cleanupSecretStaging(state.RunDirectory)
			cleanupSecretRootfsPaths(state)
			return deleteWindowsRunEndpoint(state.EndpointID, state.NetworkID)
		}
		if err == nil && !latest.IsAlive() {
			cleanupSecretStaging(latest.RunDirectory)
			cleanupSecretRootfsPaths(latest)
			return deleteWindowsRunEndpoint(state.EndpointID, state.NetworkID)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if force {
		cleanupSecretStaging(state.RunDirectory)
		cleanupSecretRootfsPaths(state)
		return deleteWindowsRunEndpoint(state.EndpointID, state.NetworkID)
	}
	return fmt.Errorf("run %q did not stop", name)
}

func killWindowsDaemon(pid int32) error {
	if pid <= 0 {
		return nil
	}
	proc, err := os.FindProcess(int(pid))
	if err != nil {
		return nil
	}
	if err := proc.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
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

// List returns all runs.
func List(homeDir string) ([]ListEntry, []run.State, error) {
	states, err := run.List(home.Runs(homeDir))
	if err != nil {
		return nil, nil, err
	}
	if err := cleanupStaleSecretStaging(homeDir, states, false); err != nil {
		return nil, nil, err
	}
	if err := cleanupStaleSecretSources(homeDir, states, false); err != nil {
		return nil, nil, err
	}
	entries := make([]ListEntry, 0, len(states))
	visible := make([]run.State, 0, len(states))
	for _, state := range states {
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
		entries = append(entries, ListEntry{ID: state.Name, PID: pid, Status: status, Bundle: bundle, Created: state.CreatedAt})
	}
	return entries, visible, nil
}

// GC removes runs whose VM host is gone.
func GC(homeDir string, dryRun bool) error {
	states, err := run.List(home.Runs(homeDir))
	if err != nil {
		return err
	}
	activeEndpoints := map[string]bool{}
	activeNetworks := map[string]bool{}
	for _, state := range states {
		if state.IsAlive() && state.EndpointID != "" {
			activeEndpoints[strings.ToLower(state.EndpointID)] = true
		}
		if state.IsAlive() && state.NetworkID != "" {
			activeNetworks[strings.ToLower(state.NetworkID)] = true
		}
	}
	for _, state := range states {
		if state.IsAlive() {
			continue
		}
		if dryRun {
			fmt.Printf("would remove %s\n", state.Name)
			continue
		}
		if state.EndpointID != "" || state.NetworkID != "" {
			if err := deleteWindowsRunEndpoint(state.EndpointID, state.NetworkID); err != nil {
				return err
			}
		}
		cleanupSecretStaging(state.RunDirectory)
		cleanupSecretSourceSpecs(state.RunDirectory)
		if err := os.RemoveAll(state.RunDirectory); err != nil {
			return err
		}
		fmt.Printf("removed %s\n", state.Name)
	}
	if err := cleanupStaleSecretStaging(homeDir, states, dryRun); err != nil {
		return fmt.Errorf("cleanup secret staging: %w", err)
	}
	if err := cleanupStaleSecretSources(homeDir, states, dryRun); err != nil {
		return fmt.Errorf("cleanup secret sources: %w", err)
	}
	if !dryRun {
		if err := hcn.CleanupOrphanNATEndpoints(homeDir, activeEndpoints); err != nil {
			return fmt.Errorf("cleanup NAT endpoints: %w", err)
		}
		if err := hcn.CleanupOrphanPolicyNetworks(homeDir, activeNetworks); err != nil {
			return fmt.Errorf("cleanup policy NAT networks: %w", err)
		}
		if err := CleanupOrphanWindowsSnapshots(homeDir); err != nil {
			return fmt.Errorf("cleanup snapshot staging: %w", err)
		}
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
		return "", fmt.Errorf("run %q has no guest address; start it with --network nat", name)
	}
	return *state.GuestIP, nil
}

// Copy copies a host path to a Windows guest path or the reverse through the
// agent and the guest's built-in tar.exe.
func Copy(homeDir, source, destination string, timeout time.Duration) error {
	sourceRun, sourcePath, sourceGuest := windowsSplitRunPath(homeDir, source)
	destRun, destPath, destGuest := windowsSplitRunPath(homeDir, destination)
	if sourceGuest == destGuest {
		return errors.New("copy needs one host path and one <run>:<guest-path>")
	}
	if timeout <= 0 {
		timeout = time.Hour
	}
	if sourceGuest {
		if linuxRun(homeDir, sourceRun) {
			return linuxCopyOutWindows(homeDir, sourceRun, sourcePath, destination, timeout)
		}
		return windowsCopyOut(homeDir, sourceRun, sourcePath, destination, timeout)
	}
	if linuxRun(homeDir, destRun) {
		return linuxCopyInWindows(homeDir, destRun, destPath, source, timeout)
	}
	var err error
	for attempt := 1; attempt <= 3; attempt++ {
		err = windowsCopyIn(homeDir, destRun, destPath, source, timeout)
		if err == nil || !transientWindowsCopyError(err) {
			return err
		}
		time.Sleep(time.Duration(attempt) * 500 * time.Millisecond)
	}
	return err
}

func transientWindowsCopyError(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	for _, token := range []string{"hvsock", "control.sock", "wsarecv", "forcibly closed", "i/o timeout", "broken pipe", "eof"} {
		if strings.Contains(message, token) {
			return true
		}
	}
	return false
}

func windowsSplitRunPath(homeDir, value string) (string, string, bool) {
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

func windowsControlExec(state run.State, request protocol.ExecRequest, options control.ExecOptions) (int32, error) {
	client, err := control.Dial(state.ControlPath(), 10*time.Second)
	if err != nil {
		return 0, err
	}
	defer client.Close()
	return client.Exec(request, options)
}

func windowsCopyIn(homeDir, name, guestPath, hostPath string, timeout time.Duration) error {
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
	guestPath = filepath.Clean(guestPath)
	if info.IsDir() {
		if err := windowsMkdirGuest(state, guestPath); err != nil {
			return err
		}
	} else {
		if err := windowsMkdirGuest(state, filepath.Dir(guestPath)); err != nil {
			return err
		}
	}

	pr, pw := io.Pipe()
	tarErr := make(chan error, 1)
	go func() {
		tw := tar.NewWriter(pw)
		writeErr := windowsWriteHostTar(tw, hostPath, guestPath, info)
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

	var stdout, stderr strings.Builder
	status, execErr := windowsControlExec(state, protocol.ExecRequest{
		Command: []string{"tar.exe", "-xf", "-", "-C", windowsTarExtractDir(guestPath, info.IsDir())},
	}, control.ExecOptions{
		Stdin: pr, Timeout: timeout,
		OnStdout: func(data []byte) { stdout.Write(data) },
		OnStderr: func(data []byte) { stderr.Write(data) },
	})
	_ = pr.Close()
	writeErr := <-tarErr
	if execErr != nil {
		return fmt.Errorf("copy-in: %w", execErr)
	}
	if writeErr != nil {
		return fmt.Errorf("copy-in tar: %w", writeErr)
	}
	if status != 0 {
		return fmt.Errorf("copy-in failed with status %d: %s%s", status, strings.TrimSpace(stdout.String()), strings.TrimSpace(stderr.String()))
	}
	return nil
}

func windowsTarExtractDir(guestPath string, isDir bool) string {
	if isDir {
		return guestPath
	}
	return filepath.Dir(guestPath)
}

func windowsMkdirGuest(state run.State, dir string) error {
	if dir == "" || dir == "." {
		return nil
	}
	script := "New-Item -ItemType Directory -Force -Path '" + windowsPSQuote(dir) + "' | Out-Null"
	var stderr strings.Builder
	status, err := windowsControlExec(state, protocol.ExecRequest{
		Command: []string{"powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script},
	}, control.ExecOptions{
		Timeout:  60 * time.Second,
		OnStderr: func(data []byte) { stderr.Write(data) },
	})
	if err != nil {
		return fmt.Errorf("prepare guest directory %s: %w", dir, err)
	}
	if status != 0 {
		return fmt.Errorf("prepare guest directory %s failed: %s", dir, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func windowsWriteHostTar(tw *tar.Writer, hostPath, guestPath string, info os.FileInfo) error {
	addFile := func(path, name string) error {
		fileInfo, err := os.Stat(path)
		if err != nil {
			return err
		}
		if !fileInfo.Mode().IsRegular() {
			return nil
		}
		header, err := tar.FileInfoHeader(fileInfo, "")
		if err != nil {
			return err
		}
		header.Name = name
		header.ModTime = time.Unix(0, 0)
		if err := tw.WriteHeader(header); err != nil {
			return err
		}
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		defer file.Close()
		_, err = io.Copy(tw, file)
		return err
	}

	if !info.IsDir() {
		return addFile(hostPath, filepath.Base(guestPath))
	}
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
		name := filepath.ToSlash(relative)
		if entry.IsDir() {
			info, err := entry.Info()
			if err != nil {
				return err
			}
			header, err := tar.FileInfoHeader(info, "")
			if err != nil {
				return err
			}
			header.Name = name + "/"
			header.ModTime = time.Unix(0, 0)
			return tw.WriteHeader(header)
		}
		return addFile(current, name)
	})
}

func windowsCopyOut(homeDir, name, guestPath, hostPath string, timeout time.Duration) error {
	state, err := Find(homeDir, name)
	if err != nil {
		return err
	}
	if !state.IsAlive() || !state.IsReady() {
		return fmt.Errorf("run %q is not ready", name)
	}
	guestPath = filepath.Clean(guestPath)

	var kindOut strings.Builder
	probe := "if (Test-Path -LiteralPath '" + windowsPSQuote(guestPath) + "' -PathType Container) { 'dir' } elseif (Test-Path -LiteralPath '" + windowsPSQuote(guestPath) + "') { 'file' } else { 'missing' }"
	status, err := windowsControlExec(state, protocol.ExecRequest{
		Command: []string{"powershell.exe", "-NoProfile", "-NonInteractive", "-Command", probe},
	}, control.ExecOptions{Timeout: 60 * time.Second, OnStdout: func(data []byte) { kindOut.Write(data) }})
	if err != nil {
		return fmt.Errorf("inspect guest path: %w", err)
	}
	if status != 0 {
		return fmt.Errorf("inspect guest path %s failed with status %d", guestPath, status)
	}
	kind := strings.TrimSpace(kindOut.String())
	if kind == "missing" {
		return fmt.Errorf("guest path does not exist: %s", guestPath)
	}
	isDir := kind == "dir"

	parent := filepath.Dir(guestPath)
	base := filepath.Base(guestPath)
	command := []string{"tar.exe", "-cf", "-", "-C", guestPath, "."}
	if !isDir {
		command = []string{"tar.exe", "-cf", "-", "-C", parent, base}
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

	var stderr strings.Builder
	status, execErr := windowsControlExec(state, protocol.ExecRequest{Command: command}, control.ExecOptions{
		Timeout: timeout,
		OnStdout: func(data []byte) {
			_, _ = pw.Write(data)
		},
		OnStderr: func(data []byte) { stderr.Write(data) },
	})
	_ = pw.Close()
	wErr := <-extractErr
	if execErr != nil {
		_ = pr.Close()
		return fmt.Errorf("copy-out: %w", execErr)
	}
	if status != 0 {
		_ = pr.Close()
		return fmt.Errorf("copy-out failed with status %d: %s", status, strings.TrimSpace(stderr.String()))
	}
	if wErr != nil {
		return fmt.Errorf("copy-out extract: %w", wErr)
	}
	return nil
}

func windowsExtractGuestTar(reader io.Reader, hostPath string, isDir, existingIsDir bool) error {
	tr := tar.NewReader(reader)
	for {
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name := strings.TrimPrefix(filepath.ToSlash(header.Name), "./")
		name = strings.TrimSuffix(name, "/")
		if name == "" || name == "." {
			continue
		}
		if strings.Contains(name, "..") || strings.HasPrefix(name, "/") {
			return fmt.Errorf("unsafe archive path %q", header.Name)
		}
		var target string
		if isDir {
			target = filepath.Join(hostPath, filepath.FromSlash(name))
		} else if existingIsDir {
			target = filepath.Join(hostPath, filepath.Base(name))
		} else {
			target = hostPath
		}
		switch header.Typeflag {
		case tar.TypeDir:
			if isDir {
				if err := os.MkdirAll(target, 0o755); err != nil {
					return err
				}
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			if err := clearWindowsReadOnly(target); err != nil {
				return err
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, tr); err != nil {
				out.Close()
				return err
			}
			if err := out.Close(); err != nil {
				return err
			}
		}
	}
}

// clearWindowsReadOnly removes the read-only attribute from an existing file
// before a copy-out overwrites it. Git pack files and other read-only files
// would otherwise make os.OpenFile fail with Access is denied.
func clearWindowsReadOnly(target string) error {
	info, err := os.Stat(target)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.IsDir() || info.Mode().Perm()&0o200 != 0 {
		return nil
	}
	return os.Chmod(target, info.Mode().Perm()|0o200)
}

// Commit copies a run's disk into a new local image. It stops the run,
// flushes the guest filesystem, and copies the image metadata into a new local
// image directory. Windows runs record their VHDX parent chain, so the common
// path copies only the run's differencing child and keeps the cached base and
// build snapshots intact; runs created before chain metadata still flatten.
func Commit(homeDir, runName, imageName string, force bool) error {
	return commitWindows(homeDir, runName, imageName, force, false)
}

// CommitBuild is Commit for builders that discard the source run afterwards.
// It moves the run's differencing child into the committed image instead of
// copying it, so a build avoids copying the disk changes Windows wrote at boot.
func CommitBuild(homeDir, runName, imageName string, force bool) error {
	return commitWindows(homeDir, runName, imageName, force, true)
}

func commitWindows(homeDir, runName, imageName string, force, moveChild bool) error {
	state, err := Find(homeDir, runName)
	if err != nil {
		return err
	}
	if !run.ValidName(imageName) {
		return fmt.Errorf("invalid image name %q", imageName)
	}
	runImage, err := image.Load(state.RunDirectory)
	if err != nil {
		return fmt.Errorf("load run image: %w", err)
	}
	if runImage.Config.OS == "linux" {
		return commitLinuxWindows(homeDir, runName, imageName, force, state, runImage)
	}
	if runImage.Config.OS != "windows" {
		return fmt.Errorf("%s is %s, not a Windows run", runName, runImage.Config.OS)
	}
	target := home.ImageDir(homeDir, imageName)
	if _, err := os.Stat(target); err == nil && !force {
		return fmt.Errorf("image %q already exists (use --force)", imageName)
	}
	baseDir := state.ImageDirectory
	if baseDir == "" {
		return fmt.Errorf("run %q has no source image directory", runName)
	}
	baseImage, err := image.Load(baseDir)
	if err != nil {
		return fmt.Errorf("load base image: %w", err)
	}
	if baseImage.Config.OS != "windows" {
		return fmt.Errorf("run %q base image is %s, not windows", runName, baseImage.Config.OS)
	}
	baseDisk := baseImage.DiskPath()
	if _, err := os.Stat(baseDisk); err != nil {
		return fmt.Errorf("base disk: %w", err)
	}
	childDisk := filepath.Join(state.RunDirectory, "disk.vhdx")
	if _, err := os.Stat(childDisk); err != nil {
		return fmt.Errorf("run disk: %w", err)
	}
	if state.IsAlive() {
		if state.IsReady() {
			var stderr strings.Builder
			status, execErr := Exec(homeDir, runName, ExecOptions{
				Command: []string{"fsutil.exe", "volume", "flush", "C:"},
				Timeout: 60 * time.Second,
				Stderr:  &stderr,
			})
			if execErr != nil {
				return fmt.Errorf("flush guest filesystem: %w", execErr)
			}
			if status != 0 {
				return fmt.Errorf("flush guest filesystem failed with status %d: %s", status, strings.TrimSpace(stderr.String()))
			}
		}
		if err := Stop(homeDir, runName, false); err != nil {
			return err
		}
	}
	parent := filepath.Dir(target)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(parent, "."+imageName+".commit-")
	if err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(tmp)
		}
	}()
	targetDisk := filepath.Join(tmp, "disk.vhdx")
	movedChild := false
	committed := false
	defer func() {
		if movedChild && !committed {
			_ = os.Rename(targetDisk, childDisk)
		}
	}()
	if len(state.DiskParents) > 0 {
		chain := image.DiskChain{Version: image.DiskChainVersion, Parents: state.DiskParents}
		if err := chain.Validate(childDisk, true); err != nil {
			return fmt.Errorf("run disk chain: %w", err)
		}
		if moveChild {
			if err := os.Rename(childDisk, targetDisk); err == nil {
				movedChild = true
			} else if err := copyWindowsFile(childDisk, targetDisk); err != nil {
				return fmt.Errorf("move run disk: %w", err)
			}
		} else if err := copyWindowsFile(childDisk, targetDisk); err != nil {
			return fmt.Errorf("copy run disk: %w", err)
		}
		if err := image.WriteDiskChain(tmp, chain); err != nil {
			return fmt.Errorf("write disk chain: %w", err)
		}
	} else {
		if err := copyWindowsFile(baseDisk, targetDisk); err != nil {
			return fmt.Errorf("copy base disk: %w", err)
		}
		var snapshotDisks []string
		if state.Snapshot != "" {
			snapshotDisks = append(snapshotDisks, windowsSnapshotDiskPath(homeDir, state.Snapshot))
		}
		snapshotDisks = append(snapshotDisks, state.SnapshotDisks...)
		for _, snapshotDisk := range snapshotDisks {
			if _, err := os.Stat(snapshotDisk); err != nil {
				return fmt.Errorf("snapshot disk %s: %w", snapshotDisk, err)
			}
			snapshotMerge := filepath.Join(tmp, "snapshot.vhdx")
			if err := copyWindowsFile(snapshotDisk, snapshotMerge); err != nil {
				return fmt.Errorf("copy snapshot disk: %w", err)
			}
			if err := windowsMergeVHDX(snapshotMerge, targetDisk); err != nil {
				return fmt.Errorf("merge snapshot VHDX chain: %w", err)
			}
			_ = os.Remove(snapshotMerge)
		}
		mergeChild := filepath.Join(tmp, "child.vhdx")
		if err := copyWindowsFile(childDisk, mergeChild); err != nil {
			return fmt.Errorf("copy run disk: %w", err)
		}
		if err := windowsMergeVHDX(mergeChild, targetDisk); err != nil {
			return fmt.Errorf("merge VHDX chain: %w", err)
		}
		_ = os.Remove(mergeChild)
	}
	for _, name := range []string{"config.json", "agent.json", "policy.yaml"} {
		data, readErr := os.ReadFile(filepath.Join(state.RunDirectory, name))
		if errors.Is(readErr, os.ErrNotExist) {
			continue
		}
		if readErr != nil {
			return readErr
		}
		if err := os.WriteFile(filepath.Join(tmp, name), data, 0o644); err != nil {
			return err
		}
	}
	if _, err := image.Load(tmp); err != nil {
		return fmt.Errorf("load committed image: %w", err)
	}
	if existing, loadErr := image.Load(target); loadErr == nil {
		referencedBy, err := image.DiskChainReferences(homeDir, existing.DiskPath(), imageName)
		if err != nil {
			return err
		}
		if referencedBy != "" {
			return fmt.Errorf("image %q is a disk parent of image %q; remove the dependent image first", imageName, referencedBy)
		}
	}
	if _, err := os.Stat(target); err == nil {
		if err := os.RemoveAll(target); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(tmp, target); err != nil {
		return err
	}
	committed = true
	cleanup = false
	return nil
}

func copyWindowsFile(source, destination string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(destination, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return err
	}
	buffer := make([]byte, 4<<20)
	if _, err := io.CopyBuffer(out, in, buffer); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func windowsMergeVHDX(child, destination string) error {
	script := "Set-VHD -Path '" + windowsPSQuote(child) + "' -ParentPath '" + windowsPSQuote(destination) + "' -ErrorAction Stop; " +
		"Merge-VHD -Path '" + windowsPSQuote(child) + "' -DestinationPath '" + windowsPSQuote(destination) + "' -Force -ErrorAction Stop"
	return runWindowsPowerShell(script)
}

func runWindowsPowerShell(script string) error {
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script)
	output, err := cmd.CombinedOutput()
	if err != nil {
		message := strings.TrimSpace(string(output))
		if message == "" {
			return err
		}
		return fmt.Errorf("%w: %s", err, message)
	}
	return nil
}
