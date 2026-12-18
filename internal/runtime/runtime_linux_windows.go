//go:build windows

package runtime

import (
	"archive/tar"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Microsoft/go-winio/vhd"

	"rodent.software/paca/internal/control"
	"rodent.software/paca/internal/guest"
	"rodent.software/paca/internal/hcn"
	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/hypervisor"
	"rodent.software/paca/internal/hypervisor/hcs"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/linuxhcs"
	"rodent.software/paca/internal/netpolicy"
	"rodent.software/paca/internal/protocol"
	"rodent.software/paca/internal/run"
)

const linuxHCSSharePort = 50001

// /tmp and /var/tmp are real directories in the guest's extracted rootfs, so
// keep them in the layer; /proc, /sys, /dev and /run are runtime mounts and
// host shares are excluded explicitly by linuxHCSCommitCommand. Entries are
// emitted in sorted path order with --no-recursion so the same rootfs content
// produces the same tar stream regardless of directory iteration order (for
// example after a cache snapshot is restored into a fresh guest tmpfs).
func linuxHCSCommitCommand(shares []run.Share, secrets ...run.SecretSpec) string {
	excluded := []string{"./proc", "./sys", "./dev", "./run"}
	for _, value := range commitExcludePaths(shares, secrets) {
		clean := strings.TrimPrefix(path.Clean(value), "/")
		if clean != "" && clean != "." {
			excluded = append(excluded, "./"+clean)
		}
	}
	patterns := make([]string, 0, len(excluded)*2)
	for _, entry := range excluded {
		patterns = append(patterns, shellQuote(entry), shellQuote(entry+"/")+"*")
	}
	script := "cd / && find . -xdev -mindepth 1 -print | while IFS= read -r p; do case \"$p\" in " +
		strings.Join(patterns, "|") +
		") continue;; esac; printf '%s\\n' \"$p\"; done | LC_ALL=C sort | tar --no-recursion -cf - -T -"
	return script
}

func validateLinuxWindowsRunOptions(options RunOptions) (string, []run.Share, error) {
	network, err := validateWindowsNetwork(options.Network)
	if err != nil {
		return "", nil, fmt.Errorf("network %q is not supported for Linux guests on Windows; use none or nat", options.Network)
	}
	if len(options.Policies) > 0 && network != "nat" {
		return "", nil, errors.New("--policy requires --network nat; --network none has no network")
	}
	if options.VTPM {
		return "", nil, errors.New("--vtpm is only supported for Windows guests")
	}
	if options.Snapshot != "" {
		return "", nil, errors.New("--snapshot is only supported for Windows guests")
	}
	if options.AgentPath != "" {
		return "", nil, errors.New("--agent is not supported for Linux guests on Windows; the agent is shipped in the HCS initramfs")
	}
	switch options.RootfsMode {
	case "", "memory", "copy", "disk":
	default:
		return "", nil, fmt.Errorf("rootfs mode must be memory, disk or copy on Windows, got %q", options.RootfsMode)
	}
	if err := validatePublish(options.Publish); err != nil {
		return "", nil, err
	}
	shares, err := validateLinuxWindowsShares(options.Shares)
	if err != nil {
		return "", nil, err
	}
	return network, shares, nil
}

func validateLinuxWindowsCreateOptions(options CreateOptions) (string, []run.Share, error) {
	network, err := validateWindowsNetwork(options.Network)
	if err != nil {
		return "", nil, fmt.Errorf("network %q is not supported for Linux guests on Windows; use none or nat", options.Network)
	}
	if len(options.Policies) > 0 && network != "nat" {
		return "", nil, errors.New("--policy requires --network nat; --network none has no network")
	}
	if options.VTPM {
		return "", nil, errors.New("--vtpm is only supported for Windows guests")
	}
	if options.Snapshot != "" {
		return "", nil, errors.New("--snapshot is only supported for Windows guests")
	}
	if options.SnapshotDiskPath != "" || options.SnapshotStatePath != "" || len(options.SnapshotDisks) > 0 {
		return "", nil, errors.New("snapshot restore is only supported for Windows guests")
	}
	if options.AgentPath != "" {
		return "", nil, errors.New("--agent is not supported for Linux guests on Windows; the agent is shipped in the HCS initramfs")
	}
	switch options.RootfsMode {
	case "", "memory", "copy", "disk":
	default:
		return "", nil, fmt.Errorf("rootfs mode must be memory, disk or copy on Windows, got %q", options.RootfsMode)
	}
	if err := validatePublish(options.Publish); err != nil {
		return "", nil, err
	}
	shares, err := validateLinuxWindowsShares(options.Shares)
	if err != nil {
		return "", nil, err
	}
	return network, shares, nil
}

// validateLinuxWindowsShares validates host directories and Linux guest mount
// paths. The Windows CLI parser defaults a share without an explicit guest path
// to C:\\workspace (or C:\\paca\\<tag>); remap those defaults to the Linux
// conventions /workspace and /paca/<tag>.
func validateLinuxWindowsShares(shares []run.Share) ([]run.Share, error) {
	if len(shares) == 0 {
		return nil, nil
	}
	normalized := make([]run.Share, 0, len(shares))
	seenTags := map[string]bool{}
	seenMounts := map[string]bool{}
	for index, share := range shares {
		if share.HostPath == "" {
			return nil, fmt.Errorf("share %d: host path is required", index+1)
		}
		if !isWindowsDriveAbsolute(share.HostPath) {
			return nil, fmt.Errorf("share host path must be an absolute Windows drive path such as C:\\dir: %s", share.HostPath)
		}
		host, err := filepath.Abs(share.HostPath)
		if err != nil {
			return nil, fmt.Errorf("share %s: %w", share.HostPath, err)
		}
		host = filepath.Clean(host)
		info, err := os.Stat(host)
		if err != nil || !info.IsDir() {
			return nil, fmt.Errorf("share path is not a directory: %s", share.HostPath)
		}
		share.HostPath = host
		share.Tag = strings.TrimSpace(share.Tag)
		if share.Tag == "" {
			share.Tag = sanitizeWindowsShareTag(filepath.Base(host))
		}
		if !validWindowsShareTag(share.Tag) {
			return nil, fmt.Errorf("share tag %q must contain only letters, digits, '.', '_' or '-'", share.Tag)
		}
		if strings.EqualFold(share.Tag, "paca-root") {
			return nil, errors.New("share tag paca-root is reserved for the guest transport")
		}
		tagKey := strings.ToLower(share.Tag)
		if seenTags[tagKey] {
			return nil, fmt.Errorf("duplicate share tag %q", share.Tag)
		}
		seenTags[tagKey] = true
		defaultMount := "/workspace"
		if index > 0 {
			defaultMount = "/paca/" + share.Tag
		}
		mount := strings.TrimSpace(share.MountPoint)
		if mount == "" || mount == `C:\workspace` || strings.EqualFold(mount, `C:\paca\`+share.Tag) {
			mount = defaultMount
		}
		if !strings.HasPrefix(mount, "/") {
			return nil, fmt.Errorf("Linux guest mount path must be an absolute path such as /workspace: %s", share.MountPoint)
		}
		for _, segment := range strings.Split(mount, "/") {
			if segment == ".." {
				return nil, fmt.Errorf("Linux guest mount path must not contain '..': %s", share.MountPoint)
			}
		}
		cleaned := path.Clean(mount)
		if cleaned == "/" || cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
			return nil, fmt.Errorf("Linux guest mount path is not allowed: %s", share.MountPoint)
		}
		for _, reserved := range []string{"/proc", "/sys", "/dev", "/run"} {
			if cleaned == reserved || strings.HasPrefix(cleaned, reserved+"/") {
				return nil, fmt.Errorf("Linux guest mount path %s is reserved", cleaned)
			}
		}
		if seenMounts[cleaned] {
			return nil, fmt.Errorf("duplicate guest mount path %s", cleaned)
		}
		seenMounts[cleaned] = true
		share.MountPoint = cleaned
		normalized = append(normalized, share)
	}
	return normalized, nil
}

func linuxWindowsResources(img image.Image, requestedCPU, requestedMemory int) (int, int, error) {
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
		memory = 1024
	}
	if err := validateLinuxLimits(cpu, memory); err != nil {
		return 0, 0, err
	}
	return cpu, memory, nil
}

// rootfsLayerUncompressedBytes estimates the space a rootfs layer needs after
// extraction. Paca's rootfs layers are single-member gzip tarballs, so the gzip
// trailer's ISIZE gives the uncompressed tar stream size in O(1) without
// decompressing hundreds of megabytes on the hot create/run path. Non-gzip or
// very small files fall back to their on-disk size as a conservative bound.
func rootfsLayerUncompressedBytes(path string) (int64, error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	if info.Size() < 18 {
		return info.Size(), nil
	}
	file, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	var magic [2]byte
	if _, err := io.ReadFull(file, magic[:]); err != nil {
		return 0, err
	}
	if magic[0] != 0x1f || magic[1] != 0x8b {
		return info.Size(), nil
	}
	var trailer [4]byte
	if _, err := file.ReadAt(trailer[:], info.Size()-4); err != nil {
		return 0, err
	}
	size := int64(binary.LittleEndian.Uint32(trailer[:]))
	if size < info.Size() {
		return info.Size(), nil
	}
	return size, nil
}

// linuxWindowsRootfsMode decides whether a Linux guest can use the memory
// rootfs. The guest mounts its tmpfs at size=50% of RAM, so an image whose
// uncompressed layers exceed that would panic during extraction. Keep some
// headroom for runtime writes, promote an unspecified mode to disk, and fail
// before boot when the caller explicitly asked for a memory rootfs that cannot
// fit.
func linuxWindowsRootfsMode(img image.Image, requested string, memoryMiB int) (string, error) {
	if requested == "disk" {
		return "disk", nil
	}
	layers, err := img.RootfsLayers()
	if err != nil {
		return "", err
	}
	var needed int64
	for _, layer := range layers {
		size, err := rootfsLayerUncompressedBytes(layer)
		if err != nil {
			return "", fmt.Errorf("rootfs layer %s: %w", filepath.Base(layer), err)
		}
		needed += size
	}
	limit := (int64(memoryMiB) << 20) / 2
	budget := limit * 9 / 10
	if needed <= budget {
		if requested == "" {
			return "memory", nil
		}
		return requested, nil
	}
	if requested == "" {
		return "disk", nil
	}
	return "", fmt.Errorf("rootfs layers expand to about %d MiB, more than the %d MiB tmpfs budget for --rootfs %s with %d MiB guest memory; use --rootfs disk or raise --memory",
		(needed+(1<<20)-1)>>20, (budget+(1<<20)-1)>>20, requested, memoryMiB)
}

func ensureLinuxHCSImage(homeDir, target string) (image.Image, error) {
	if target == "" {
		return image.Image{}, errors.New("image reference is required")
	}
	img, err := image.Load(home.ImageDir(homeDir, target))
	if err != nil {
		return image.Image{}, fmt.Errorf("image %q is not local; import or build it first: %w", target, err)
	}
	if err := validateLinuxRootfsImage(img); err != nil {
		return image.Image{}, err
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

type linuxHCSShareSpec struct {
	Tag        string `json:"tag"`
	Port       int    `json:"port"`
	MountPoint string `json:"mountPoint"`
	ReadOnly   bool   `json:"readOnly"`
}

type linuxHCSShareSpecFile struct {
	Shares []linuxHCSShareSpec `json:"shares"`
}

// writeLinuxHCSShareSpec stages the extra host-share mount table in the
// transport share. paca-init reads it after extracting the rootfs and mounts
// each Plan9 share before chrooting. The transport uses 50001, so user shares
// start at 50002, matching buildLinuxConfig's index-based port assignment.
func writeLinuxHCSShareSpec(transport string, shares []run.Share) error {
	target := filepath.Join(transport, "paca-shares.json")
	if len(shares) == 0 {
		_ = os.Remove(target)
		return nil
	}
	file := linuxHCSShareSpecFile{Shares: make([]linuxHCSShareSpec, 0, len(shares))}
	for index, share := range shares {
		file.Shares = append(file.Shares, linuxHCSShareSpec{
			Tag:        share.Tag,
			Port:       linuxHCSSharePort + 1 + index,
			MountPoint: share.MountPoint,
			ReadOnly:   share.ReadOnly,
		})
	}
	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(target, data, 0o644)
}

func linuxHCSCmdline(layers []string, network, ip, gateway string, prefix int, scratch bool, vsockPort uint32) string {
	scratchValue := "0"
	if scratch {
		scratchValue = "1"
	}
	cmdline := "console=ttyS0,115200 earlyprintk=serial panic=-1 rdinit=/init" +
		" paca.agent=1 paca.vsock_port=" + fmt.Sprintf("%d", image.LinuxAgentPort) +
		" paca.share_tag=paca-root paca.share_port=" + fmt.Sprintf("%d", linuxHCSSharePort) +
		" paca.scratch=" + scratchValue +
		" paca.rootfs_layers=" + strings.Join(layers, ",") +
		" paca.time=" + strconv.FormatInt(time.Now().Unix(), 10)
	if network == "nat" {
		if prefix <= 0 {
			prefix = 24
		}
		if vsockPort > 0 {
			cmdline += " paca.net=1 paca.net_transport=vsock paca.net_listen=1 paca.net_port=" + strconv.FormatUint(uint64(vsockPort), 10) +
				" paca.net_ip=" + ip + "/" + fmt.Sprintf("%d", prefix) +
				" paca.net_gateway=" + gateway + " paca.net_dns=" + gateway
		} else {
			cmdline += " paca.net=1 paca.net_transport=hcn paca.net_ip=" + ip + "/" + fmt.Sprintf("%d", prefix) +
				" paca.net_gateway=" + gateway + " paca.net_dns=" + gateway + ",8.8.8.8"
		}
	} else {
		cmdline += " paca.net=0"
	}
	return cmdline
}

func createLinuxHCSScratchDisk(path string) error {
	if err := vhd.CreateVhdx(path, 8, 32); err != nil {
		return fmt.Errorf("create scratch VHDX: %w", err)
	}
	return nil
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

func newLinuxHCSMachine(runDir string, state run.State, img image.Image, transport string, layers []string, kernel, initramfs string, policy *netpolicy.Policy) (hypervisor.Machine, error) {
	cpu, memory, err := linuxWindowsResources(img, valueOrZero(state.CPUCount), valueOrZero(state.MemoryMiB))
	if err != nil {
		return nil, err
	}
	network := "none"
	if state.Network != nil && *state.Network != "" {
		network = *state.Network
	}
	ip, gateway, prefix := "", "", 0
	vsockPort := uint32(0)
	if network == "nat" {
		if policy != nil {
			if state.NetworkPort == 0 {
				return nil, errors.New("policy run state is missing the guest network vsock port")
			}
			ip, gateway, prefix = guestNetworkIP, guestGatewayIP, 24
			if state.GuestIP != nil && *state.GuestIP != "" {
				ip = *state.GuestIP
			}
			if state.GuestGateway != "" {
				gateway = state.GuestGateway
			}
			if state.GuestPrefix > 0 {
				prefix = state.GuestPrefix
			}
			vsockPort = state.NetworkPort
		} else {
			if state.GuestIP == nil || *state.GuestIP == "" || state.GuestGateway == "" || state.EndpointID == "" || state.MACAddress == "" {
				return nil, errors.New("nat run state is missing endpoint or guest address")
			}
			ip, gateway, prefix = *state.GuestIP, state.GuestGateway, state.GuestPrefix
		}
	}
	shares := make([]hypervisor.Share, 0, len(state.Shares))
	if len(state.Shares) == 0 {
		shares = append(shares, hypervisor.Share{HostPath: transport, Tag: "paca-root", ReadOnly: true})
	} else {
		for _, share := range state.Shares {
			shares = append(shares, hypervisor.Share{HostPath: share.HostPath, Tag: share.Tag, ReadOnly: share.ReadOnly})
		}
	}
	specNetwork := network
	hcsConfig := &hypervisor.HCSConfig{}
	if policy != nil {
		specNetwork = "none"
	} else if network == "nat" {
		hcsConfig.EndpointID = state.EndpointID
		hcsConfig.MACAddress = state.MACAddress
	}
	return hcs.NewMachine(hypervisor.Spec{
		Directory:   runDir,
		CPUCount:    cpu,
		MemoryBytes: uint64(memory) << 20,
		Network:     specNetwork,
		Shares:      shares,
		SerialLog:   filepath.Join(runDir, "serial.log"),
		Linux: &hypervisor.LinuxConfig{
			KernelPath:      kernel,
			InitramfsPath:   initramfs,
			KernelCmdline:   linuxHCSCmdline(layers, network, ip, gateway, prefix, state.ScratchDisk != "", vsockPort),
			ScratchDiskPath: state.ScratchDisk,
		},
		HCS: hcsConfig,
	})
}

func allocateLinuxHCSNetPort() (uint32, error) {
	var raw [2]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return 0, err
	}
	return uint32(20000 + int(binary.BigEndian.Uint16(raw[:]))%40000), nil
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

func runLinuxWindows(ctx context.Context, homeDir, target string, options RunOptions, command []string) (int32, error) {
	network, shares, err := validateLinuxWindowsRunOptions(options)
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
	if err := reconcileSecretState(homeDir); err != nil {
		return 0, err
	}
	img, err := ensureLinuxHCSImage(homeDir, target)
	if err != nil {
		return 0, err
	}
	cpu, memory, err := linuxWindowsResources(img, options.CPUCount, options.MemoryMiB)
	if err != nil {
		return 0, err
	}
	rootfsMode, err := linuxWindowsRootfsMode(img, options.RootfsMode, memory)
	if err != nil {
		return 0, err
	}
	if options.RootfsMode == "" && rootfsMode == "disk" {
		options.Log("rootfs layers exceed the memory tmpfs budget; using --rootfs disk")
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
	secretSpecs, err := normalizeSecretSpecs(options.Secrets, "linux")
	if err != nil {
		return 0, err
	}
	secretMounts, err := prepareSecretMounts(homeDir, runDir, secretSpecs, "linux", shares)
	if err != nil {
		return 0, err
	}
	defer cleanupSecretStaging(runDir)
	secretShares := secretShareList(secretMounts)
	extraShares := append(append([]run.Share(nil), shares...), secretShares...)
	transport, layers, err := prepareLinuxHCSTransport(img, runDir)
	if err != nil {
		return 0, err
	}
	if err := writeLinuxHCSShareSpec(transport, extraShares); err != nil {
		return 0, err
	}
	if err := copyWindowsImageMetadata(img.Dir, runDir); err != nil {
		return 0, err
	}
	scratchDisk := ""
	if rootfsMode == "disk" {
		scratchDisk = filepath.Join(runDir, "scratch.vhdx")
		if err := createLinuxHCSScratchDisk(scratchDisk); err != nil {
			return 0, err
		}
	}
	var endpoint *hcn.EndpointInfo
	var networkPort uint32
	if network == "nat" {
		if policy != nil {
			port, err := allocateLinuxHCSNetPort()
			if err != nil {
				return 0, err
			}
			networkPort = port
			options.Log(fmt.Sprintf("network nat %s (gateway %s, policy %s)", guestNetworkIP, guestGatewayIP, policy.Digest))
		} else {
			mac, err := newWindowsMACAddress()
			if err != nil {
				return 0, fmt.Errorf("generate MAC address: %w", err)
			}
			ep, err := prepareWindowsNATEndpoint(homeDir, name, mac)
			if err != nil {
				return 0, err
			}
			endpoint = &ep
			defer func() { _ = deleteWindowsNATEndpoint(ep.ID) }()
			options.Log(fmt.Sprintf("network nat %s (gateway %s)", ep.IP, ep.Gateway))
		}
	}
	for _, share := range shares {
		mode := ""
		if share.ReadOnly {
			mode = " (read-only)"
		}
		options.Log(fmt.Sprintf("share %s%s %s -> %s", share.Tag, mode, share.HostPath, share.MountPoint))
	}
	state := run.NewState(name, target, img.Dir, runDir, image.LinuxAgentPort)
	state.PID = int32(os.Getpid())
	state.Network = &network
	applyPolicyState(&state, policy, runDir)
	state.CPUCount = &cpu
	state.MemoryMiB = &memory
	state.KernelPath = assets.KernelPath
	state.InitramfsPath = assets.InitramfsPath
	state.Shares = append([]run.Share{{HostPath: transport, Tag: "paca-root", ReadOnly: true}}, shares...)
	state.Secrets = secretSpecs
	state.ScratchDisk = scratchDisk
	state.Publish = options.Publish
	if endpoint != nil {
		state.MACAddress = endpoint.MACAddress
		state.EndpointID = endpoint.ID
		ip := endpoint.IP
		state.GuestIP = &ip
		state.GuestGateway = endpoint.Gateway
		state.GuestPrefix = endpoint.PrefixLength
	} else if policy != nil {
		ip := guestNetworkIP
		state.MACAddress = guestNetworkMAC
		state.GuestIP = &ip
		state.GuestGateway = guestGatewayIP
		state.GuestPrefix = 24
		state.NetworkPort = networkPort
	}
	if err := state.Save(); err != nil {
		return 0, err
	}
	machineState := state
	machineState.Shares = append(append([]run.Share(nil), state.Shares...), secretShares...)
	machine, err := newLinuxHCSMachine(runDir, machineState, img, transport, layers, assets.KernelPath, assets.InitramfsPath, policy)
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
	if network == "nat" && policy != nil {
		guestNet, err := startLinuxNetworkOnPort(ctx, machine, name, runDir, policy, options.Log, state.NetworkPort)
		if err != nil {
			return 0, err
		}
		defer guestNet.Close()
	}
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
	if err := installSecretTargets(ctx, machine, image.LinuxAgentPort, secretMounts); err != nil {
		return 0, err
	}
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
	request := execRequest(img, options, command)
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
	network, shares, err := validateLinuxWindowsCreateOptions(options)
	if err != nil {
		return run.State{}, err
	}
	if len(options.Secrets) > 0 && (options.Pool || options.PoolSlot != "" || options.Snapshot != "" || options.SnapshotDiskPath != "") {
		return run.State{}, errors.New("--secret cannot be combined with --pool or snapshots")
	}
	if options.Pool && options.PoolSlot == "" && network != "none" {
		return run.State{}, errors.New("--pool is only supported with --network none on Linux guests")
	}
	if options.BootTimeout <= 0 {
		options.BootTimeout = 60 * time.Second
	}
	if err := reconcileSecretState(homeDir); err != nil {
		return run.State{}, err
	}
	img, err := ensureLinuxHCSImage(homeDir, imageName)
	if err != nil {
		return run.State{}, err
	}
	cpu, memory, err := linuxWindowsResources(img, options.CPUCount, options.MemoryMiB)
	if err != nil {
		return run.State{}, err
	}
	rootfsMode, err := linuxWindowsRootfsMode(img, options.RootfsMode, memory)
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
	if options.Pool && options.PoolSlot == "" {
		if pooled, ok, err := ClaimPoolSlot(homeDir, imageName, name, options); err != nil {
			return run.State{}, err
		} else if ok {
			startPoolFill(homeDir, imageName, options, options.PoolTarget)
			return pooled, nil
		}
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
	secretSpecs, err := normalizeSecretSpecs(options.Secrets, "linux")
	if err != nil {
		return run.State{}, err
	}
	if err := validateSecretTargetsForShares(secretSpecs, shares, "linux"); err != nil {
		return run.State{}, err
	}
	secretShares := secretShareList(planSecretMounts(runDir, secretSpecs, "linux"))
	extraShares := append(append([]run.Share(nil), shares...), secretShares...)
	transport, _, err := prepareLinuxHCSTransport(img, runDir)
	if err != nil {
		return run.State{}, err
	}
	if err := writeLinuxHCSShareSpec(transport, extraShares); err != nil {
		return run.State{}, err
	}
	if err := copyWindowsImageMetadata(img.Dir, runDir); err != nil {
		return run.State{}, err
	}
	scratchDisk := ""
	if rootfsMode == "disk" {
		scratchDisk = filepath.Join(runDir, "scratch.vhdx")
		if err := createLinuxHCSScratchDisk(scratchDisk); err != nil {
			return run.State{}, err
		}
	}
	var endpoint *hcn.EndpointInfo
	var networkPort uint32
	endpointOwned := false
	if network == "nat" {
		if policy != nil {
			port, err := allocateLinuxHCSNetPort()
			if err != nil {
				return run.State{}, err
			}
			networkPort = port
		} else {
			mac, err := newWindowsMACAddress()
			if err != nil {
				return run.State{}, fmt.Errorf("generate MAC address: %w", err)
			}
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
	state := run.NewState(name, imageName, img.Dir, runDir, image.LinuxAgentPort)
	state.Network = &network
	applyPolicyState(&state, policy, runDir)
	state.CPUCount = &cpu
	state.MemoryMiB = &memory
	state.KernelPath = assets.KernelPath
	state.InitramfsPath = assets.InitramfsPath
	state.Shares = append([]run.Share{{HostPath: transport, Tag: "paca-root", ReadOnly: true}}, shares...)
	state.Secrets = secretSpecs
	state.ScratchDisk = scratchDisk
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
	if endpoint != nil {
		state.MACAddress = endpoint.MACAddress
		state.EndpointID = endpoint.ID
		ip := endpoint.IP
		state.GuestIP = &ip
		state.GuestGateway = endpoint.Gateway
		state.GuestPrefix = endpoint.PrefixLength
	} else if policy != nil {
		ip := guestNetworkIP
		state.MACAddress = guestNetworkMAC
		state.GuestIP = &ip
		state.GuestGateway = guestGatewayIP
		state.GuestPrefix = 24
		state.NetworkPort = networkPort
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
	startPoolFill(homeDir, imageName, options, options.PoolTarget)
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
	network := "none"
	if state.Network != nil && *state.Network != "" {
		var err error
		network, err = validateWindowsNetwork(*state.Network)
		if err != nil {
			return fmt.Errorf("Linux guests on Windows support only none or nat, got %q", *state.Network)
		}
	}
	policy, err := loadRunPolicy(runDir, state)
	if err != nil {
		return err
	}
	if network == "nat" {
		if policy != nil {
			if state.NetworkPort == 0 || state.GuestIP == nil || *state.GuestIP == "" || state.GuestGateway == "" {
				return errors.New("policy run state is missing guest network address or port")
			}
		} else {
			if state.EndpointID == "" || state.GuestIP == nil || *state.GuestIP == "" || state.GuestGateway == "" {
				return errors.New("nat run state is missing endpoint or guest address")
			}
			defer func() {
				if err := deleteWindowsNATEndpoint(state.EndpointID); err != nil {
					fmt.Fprintf(os.Stderr, "paca: cleanup NAT endpoint %s: %v\n", state.EndpointID, err)
				}
			}()
		}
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
	var ordinaryShares []run.Share
	for _, share := range state.Shares {
		if share.Tag != "paca-root" {
			ordinaryShares = append(ordinaryShares, share)
		}
	}
	if err := writeLinuxHCSShareSpec(transport, append(ordinaryShares, secretShares...)); err != nil {
		return err
	}
	machineState := state
	machineState.Shares = append(append([]run.Share(nil), state.Shares...), secretShares...)
	machine, err := newLinuxHCSMachine(runDir, machineState, img, transport, layers, assets.KernelPath, assets.InitramfsPath, policy)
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
	var guestNet *linuxNetwork
	if network == "nat" && policy != nil {
		guestNet, err = startLinuxNetworkOnPort(ctx, machine, state.Name, runDir, policy, func(message string) {
			fmt.Fprintln(os.Stderr, message)
		}, state.NetworkPort)
		if err != nil {
			return err
		}
		defer guestNet.Close()
	}
	if err := waitWindowsAgent(ctx, machine, state.AgentPort, bootTimeout); err != nil {
		return err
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
		command = []string{"/bin/sh", "-c", "mkdir -p " + shellQuote(guestPath) + " && tar -xf - -C " + shellQuote(guestPath)}
	} else {
		parent := path.Dir(guestPath)
		command = []string{"/bin/sh", "-c", "mkdir -p " + shellQuote(parent) + " && cat > " + shellQuote(guestPath)}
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
	status, execErr := client.Exec(protocol.ExecRequest{Command: command, Environment: guestEnvironment()}, control.ExecOptions{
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
	probeCommand := "test -d " + shellQuote(guestPath)
	probeStatus, err := probeClient.Exec(protocol.ExecRequest{
		Command: []string{"/bin/sh", "-c", probeCommand}, Environment: guestEnvironment(),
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
			check := "test -e " + shellQuote(guestPath)
			return c.Exec(protocol.ExecRequest{Command: []string{"/bin/sh", "-c", check}, Environment: guestEnvironment()}, control.ExecOptions{Timeout: 60 * time.Second})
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
	command := []string{"/bin/sh", "-c", "tar -cf - -C " + shellQuote(guestPath) + " ."}
	if !isDir {
		command = []string{"/bin/sh", "-c", "tar -cf - -C " + shellQuote(parent) + " " + shellQuote(base)}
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
	status, execErr := client.Exec(protocol.ExecRequest{Command: command, Environment: guestEnvironment()}, control.ExecOptions{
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

// ExportLinuxRootfsTar exports a running Linux HCS run's rootfs as a tar
// archive without stopping the run. Builders use it to checkpoint cacheable
// steps; commitLinuxWindows uses the same export before stopping and importing.
func ExportLinuxRootfsTar(homeDir, runName, destination string) error {
	state, err := Find(homeDir, runName)
	if err != nil {
		return err
	}
	if !state.IsAlive() || !state.IsReady() {
		return fmt.Errorf("run %q is not ready", runName)
	}
	return exportLinuxRootfsTar(homeDir, runName, state, destination)
}

func exportLinuxRootfsTar(homeDir, runName string, state run.State, destination string) error {
	if status, err := Exec(homeDir, runName, ExecOptions{Command: []string{"/bin/sync"}, Timeout: 30 * time.Second}); err != nil {
		return fmt.Errorf("sync guest filesystem: %w", err)
	} else if status != 0 {
		return fmt.Errorf("sync guest filesystem exited with status %d", status)
	}
	file, err := os.Create(destination)
	if err != nil {
		return err
	}
	var stderr strings.Builder
	status, execErr := Exec(homeDir, runName, ExecOptions{
		Command: []string{"/bin/sh", "-c", linuxHCSCommitCommand(state.Shares, state.Secrets...)},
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
	if info, err := os.Stat(destination); err != nil {
		return fmt.Errorf("export rootfs: %w", err)
	} else if info.Size() == 0 {
		return errors.New("export rootfs: guest wrote an empty archive")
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
	dir, err := os.MkdirTemp(homeDir, ".commit-"+runName+"-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	rawPath := filepath.Join(dir, "rootfs.tar")
	if err := exportLinuxRootfsTar(homeDir, runName, state, rawPath); err != nil {
		return err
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
	for _, name := range []string{"config.json", "agent.json", "policy.yaml"} {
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
