//go:build darwin

package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"rodent.software/paca/internal/guest"
	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/hypervisor"
	"rodent.software/paca/internal/hypervisor/vz"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/protocol"
	"rodent.software/paca/internal/run"
)

const (
	macOSSnapshotVersion    = 1
	macOSSnapshotRecordName = "snapshot.json"
	macOSSnapshotStateName  = "state.vzvmsave"
	macOSSnapshotDiskName   = "disk.img"
	macOSSnapshotNVRAMName  = "nvram.bin"
	macOSSnapshotOwnerName  = ".owner"
	macOSSnapshotLockName   = "lock"
)

// MacOSSnapshotRecord describes one host-local macOS guest snapshot. The
// snapshot holds Virtualization.framework saved state together with the disk
// and NVRAM at the pause point. Restores clone the immutable disk and NVRAM
// into a fresh run directory and restore the saved memory/device state.
type MacOSSnapshotRecord struct {
	Version     int    `json:"version"`
	Name        string `json:"name"`
	Image       string `json:"image"`
	Fingerprint string `json:"fingerprint"`
	Host        string `json:"host"`
	Network     string `json:"network"`
	CPU         int    `json:"cpu"`
	MemoryMiB   int    `json:"memoryMiB"`
	CreatedAt   string `json:"createdAt"`
	StateBytes  int64  `json:"stateBytes,omitempty"`
	DiskBytes   int64  `json:"diskBytes,omitempty"`
	NVRAMBytes  int64  `json:"nvramBytes,omitempty"`
}

// SnapshotCreateOptions controls `paca snapshot create`.
type SnapshotCreateOptions struct {
	Name        string
	CPUCount    int
	MemoryMiB   int
	BootTimeout time.Duration
	Command     []string
	Stdout      io.Writer
	Stderr      io.Writer
	Log         func(string)
}

func macOSSnapshotRoot(homeDir string) string {
	return filepath.Join(homeDir, "snapshots")
}

func macOSSnapshotDir(homeDir, name string) string {
	return filepath.Join(macOSSnapshotRoot(homeDir), name)
}

func macOSSnapshotDiskPath(homeDir, name string) string {
	return filepath.Join(macOSSnapshotDir(homeDir, name), macOSSnapshotDiskName)
}

func macOSSnapshotNVRAMPath(homeDir, name string) string {
	return filepath.Join(macOSSnapshotDir(homeDir, name), macOSSnapshotNVRAMName)
}

func macOSSnapshotStatePath(homeDir, name string) string {
	return filepath.Join(macOSSnapshotDir(homeDir, name), macOSSnapshotStateName)
}

func validateMacOSSnapshotName(name string) error {
	if !run.ValidName(name) || strings.HasPrefix(name, ".") || name == macOSSnapshotLockName {
		return fmt.Errorf("invalid snapshot name %q", name)
	}
	return nil
}

func withMacOSSnapshotLock(homeDir string, fn func() error) error {
	root := macOSSnapshotRoot(homeDir)
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	file, err := os.OpenFile(filepath.Join(root, macOSSnapshotLockName), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer file.Close()
	unlock, err := lockFile(file)
	if err != nil {
		return err
	}
	defer unlock()
	return fn()
}

// MacOSSnapshotLoad reads one snapshot record and verifies its files exist.
func MacOSSnapshotLoad(homeDir, name string) (MacOSSnapshotRecord, error) {
	if err := validateMacOSSnapshotName(name); err != nil {
		return MacOSSnapshotRecord{}, err
	}
	dir := macOSSnapshotDir(homeDir, name)
	data, err := os.ReadFile(filepath.Join(dir, macOSSnapshotRecordName))
	if errors.Is(err, os.ErrNotExist) {
		return MacOSSnapshotRecord{}, fmt.Errorf("snapshot %q not found", name)
	}
	if err != nil {
		return MacOSSnapshotRecord{}, err
	}
	var record MacOSSnapshotRecord
	if err := json.Unmarshal(data, &record); err != nil {
		return MacOSSnapshotRecord{}, fmt.Errorf("decode snapshot %q: %w", name, err)
	}
	if record.Name != name {
		return MacOSSnapshotRecord{}, fmt.Errorf("snapshot %q has mismatched record name %q", name, record.Name)
	}
	if record.Version != macOSSnapshotVersion {
		return MacOSSnapshotRecord{}, fmt.Errorf("snapshot %q has unsupported version %d", name, record.Version)
	}
	for _, path := range []string{
		filepath.Join(dir, macOSSnapshotStateName),
		filepath.Join(dir, macOSSnapshotDiskName),
		filepath.Join(dir, macOSSnapshotNVRAMName),
	} {
		if info, err := os.Stat(path); err != nil || info.IsDir() {
			if err == nil {
				err = errors.New("is a directory")
			}
			return MacOSSnapshotRecord{}, fmt.Errorf("snapshot %q is incomplete: %s: %w", name, filepath.Base(path), err)
		}
	}
	return record, nil
}

// MacOSSnapshotList returns valid snapshots sorted by name. Temporary
// snapshot-creation directories are hidden.
func MacOSSnapshotList(homeDir string) ([]MacOSSnapshotRecord, error) {
	root := macOSSnapshotRoot(homeDir)
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	records := make([]MacOSSnapshotRecord, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		record, err := MacOSSnapshotLoad(homeDir, entry.Name())
		if err != nil {
			continue
		}
		records = append(records, record)
	}
	sort.Slice(records, func(i, j int) bool { return records[i].Name < records[j].Name })
	return records, nil
}

// MacOSSnapshotRemove deletes a snapshot only after every restored run that
// references it has been removed or collected.
func MacOSSnapshotRemove(homeDir, name string) error {
	if err := validateMacOSSnapshotName(name); err != nil {
		return err
	}
	return withMacOSSnapshotLock(homeDir, func() error {
		dir := macOSSnapshotDir(homeDir, name)
		if info, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("snapshot %q not found", name)
		} else if err != nil {
			return err
		} else if !info.IsDir() {
			return fmt.Errorf("snapshot %q not found", name)
		}
		states, err := run.List(home.Runs(homeDir))
		if err != nil {
			return err
		}
		for _, state := range states {
			if state.Snapshot == name {
				return fmt.Errorf("snapshot %q is in use by run %q; remove or gc the run first", name, state.Name)
			}
		}
		return os.RemoveAll(dir)
	})
}

// CleanupOrphanMacOSSnapshots removes interrupted snapshot-creation staging
// directories whose owner process is gone. Final snapshot artifacts are never
// removed here.
func CleanupOrphanMacOSSnapshots(homeDir string) error {
	root := macOSSnapshotRoot(homeDir)
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), ".tmp-") {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		data, readErr := os.ReadFile(filepath.Join(dir, macOSSnapshotOwnerName))
		if readErr == nil {
			if pid, parseErr := strconv.Atoi(strings.TrimSpace(string(data))); parseErr == nil && pid > 0 && processAlive(int32(pid)) {
				continue
			}
		}
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
	}
	return nil
}

// loadMacOSSnapshotForRestore validates that a snapshot matches the current
// image, host build and VM topology before any run directory or VM is created.
func loadMacOSSnapshotForRestore(homeDir, name, imageName string, cpu, memoryMiB int) (MacOSSnapshotRecord, error) {
	record, err := MacOSSnapshotLoad(homeDir, name)
	if err != nil {
		return record, err
	}
	if record.Image != imageName {
		return record, fmt.Errorf("snapshot %q was created from image %q, not %q", name, record.Image, imageName)
	}
	if record.Network != "" && record.Network != "none" {
		return record, fmt.Errorf("snapshot %q cannot be restored: unsupported network profile %q", name, record.Network)
	}
	fingerprint, err := ImageFingerprint(home.ImageDir(homeDir, imageName))
	if err != nil {
		return record, err
	}
	if record.Fingerprint != fingerprint || record.Host != hostIdentity() {
		return record, fmt.Errorf("snapshot %q does not match the current image or host; recreate the snapshot", name)
	}
	if record.CPU != cpu || record.MemoryMiB != memoryMiB {
		return record, fmt.Errorf("snapshot %q was created with %d CPU(s) and %d MiB memory; pass matching --cpu and --memory", name, record.CPU, record.MemoryMiB)
	}
	return record, nil
}

func macOSResources(img image.Image, requestedCPU, requestedMemory int) (int, int) {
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

func ensureMacOSSnapshotImage(homeDir, imageName string) (image.Image, error) {
	img, err := image.Load(home.ImageDir(homeDir, imageName))
	if err != nil {
		return image.Image{}, fmt.Errorf("%s is not an image: %w", imageName, err)
	}
	if img.Config.OS != "darwin" {
		return image.Image{}, fmt.Errorf("image %s is %s/%s; snapshots on macOS support macOS guests only", img.Name, img.Config.OS, img.Config.Arch)
	}
	if err := image.ValidateGuestPlatform(img.Config, runtime.GOOS, runtime.GOARCH, "vz"); err != nil {
		return image.Image{}, fmt.Errorf("image %s: %w", img.Name, err)
	}
	if img.Agent == nil {
		return image.Image{}, fmt.Errorf("%s has no agent; run `paca image prepare %s` first", imageName, imageName)
	}
	for _, file := range []string{"config.json", filepath.Base(img.DiskPath()), "nvram.bin"} {
		if _, err := os.Stat(filepath.Join(img.Dir, file)); err != nil {
			return image.Image{}, fmt.Errorf("%s is not an assembled image (missing %s)", imageName, file)
		}
	}
	return img, nil
}

// cloneMacOSSnapshotRunDir creates a fresh run directory whose disk and NVRAM
// are APFS clones of the immutable snapshot and whose metadata matches the
// current base image.
func cloneMacOSSnapshotRunDir(imageDir, snapshotDir, runDir string) error {
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return err
	}
	if err := copyImageMetadata(imageDir, runDir); err != nil {
		return err
	}
	for _, name := range []string{macOSSnapshotDiskName, macOSSnapshotNVRAMName} {
		if err := cloneFile(filepath.Join(snapshotDir, name), filepath.Join(runDir, name)); err != nil {
			return fmt.Errorf("restore snapshot %s: %w", name, err)
		}
	}
	return nil
}

// MacOSSnapshotCreate boots an image to the agent, optionally runs a setup
// command, prepares the workspace, pauses the VM and saves Virtualization
// state together with the disk and NVRAM into an immutable snapshot.
func MacOSSnapshotCreate(ctx context.Context, homeDir, imageName string, options SnapshotCreateOptions) (MacOSSnapshotRecord, error) {
	if err := validateMacOSSnapshotName(options.Name); err != nil {
		return MacOSSnapshotRecord{}, err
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
		options.BootTimeout = 180 * time.Second
	}
	img, err := ensureMacOSSnapshotImage(homeDir, imageName)
	if err != nil {
		return MacOSSnapshotRecord{}, err
	}
	cpu, memoryMiB := macOSResources(img, options.CPUCount, options.MemoryMiB)
	if err := validateLimits(cpu, memoryMiB); err != nil {
		return MacOSSnapshotRecord{}, err
	}
	fingerprint, err := ImageFingerprint(img.Dir)
	if err != nil {
		return MacOSSnapshotRecord{}, err
	}
	host := hostIdentity()
	finalDir := macOSSnapshotDir(homeDir, options.Name)
	if _, err := os.Stat(finalDir); err == nil {
		return MacOSSnapshotRecord{}, fmt.Errorf("snapshot %q already exists (use `paca snapshot rm %s` first)", options.Name, options.Name)
	} else if !errors.Is(err, os.ErrNotExist) {
		return MacOSSnapshotRecord{}, err
	}
	root := macOSSnapshotRoot(homeDir)
	if err := os.MkdirAll(root, 0o755); err != nil {
		return MacOSSnapshotRecord{}, err
	}
	staging, err := os.MkdirTemp(root, ".tmp-"+options.Name+"-")
	if err != nil {
		return MacOSSnapshotRecord{}, err
	}
	cleanupStaging := true
	defer func() {
		if cleanupStaging {
			_ = os.RemoveAll(staging)
		}
	}()
	if err := os.WriteFile(filepath.Join(staging, macOSSnapshotOwnerName), []byte(strconv.Itoa(os.Getpid())+"\n"), 0o644); err != nil {
		return MacOSSnapshotRecord{}, err
	}
	diskPath := filepath.Join(staging, macOSSnapshotDiskName)
	nvramPath := filepath.Join(staging, macOSSnapshotNVRAMName)
	if err := cloneFile(img.DiskPath(), diskPath); err != nil {
		return MacOSSnapshotRecord{}, fmt.Errorf("prepare snapshot disk: %w", err)
	}
	if err := cloneFile(filepath.Join(img.Dir, "nvram.bin"), nvramPath); err != nil {
		return MacOSSnapshotRecord{}, fmt.Errorf("prepare snapshot NVRAM: %w", err)
	}
	options.Log(fmt.Sprintf("booting %s for snapshot %s on VZ", img.Name, options.Name))
	machine, err := vz.NewMachine(hypervisor.Spec{
		Directory:   staging,
		CPUCount:    cpu,
		MemoryBytes: uint64(memoryMiB) << 20,
		Network:     "none",
		VZ: &hypervisor.VZConfig{
			DiskPath:      diskPath,
			NVRAMPath:     nvramPath,
			HardwareModel: img.Config.HardwareModel,
			ECID:          img.Config.ECID,
		},
	})
	if err != nil {
		return MacOSSnapshotRecord{}, err
	}
	defer machine.Close()
	controller, ok := machine.(interface {
		ValidateSaveRestore(context.Context) error
		Pause(context.Context) error
		SaveState(context.Context, string) error
	})
	if !ok {
		return MacOSSnapshotRecord{}, errors.New("VZ machine does not support save state")
	}
	if err := controller.ValidateSaveRestore(ctx); err != nil {
		return MacOSSnapshotRecord{}, fmt.Errorf("VZ save/restore is not supported: %w", err)
	}
	bootStart := time.Now()
	if err := machine.Start(ctx); err != nil {
		return MacOSSnapshotRecord{}, err
	}
	defer func() { _ = machine.Stop(context.Background()) }()
	if err := waitForAgent(ctx, machine, img.Agent.Port, options.BootTimeout); err != nil {
		return MacOSSnapshotRecord{}, err
	}
	options.Log(fmt.Sprintf("snapshot agent ready in %d ms", time.Since(bootStart).Milliseconds()))

	agent, err := connectAgent(ctx, machine, img.Agent.Port)
	if err != nil {
		return MacOSSnapshotRecord{}, err
	}
	if err := prepareWorkspace(agent, nil); err != nil {
		agent.Close()
		return MacOSSnapshotRecord{}, err
	}
	agent.Close()
	if len(options.Command) > 0 {
		agent, err := connectAgent(ctx, machine, img.Agent.Port)
		if err != nil {
			return MacOSSnapshotRecord{}, err
		}
		var stderr strings.Builder
		status, execErr := agent.Exec(protocol.ExecRequest{Command: options.Command}, guest.ExecOptions{
			Timeout:  time.Hour,
			OnStdout: func(data []byte) { _, _ = options.Stdout.Write(data) },
			OnStderr: func(data []byte) {
				_, _ = options.Stderr.Write(data)
				stderr.Write(data)
			},
		})
		agent.Close()
		if execErr != nil {
			return MacOSSnapshotRecord{}, fmt.Errorf("snapshot setup command: %w", execErr)
		}
		if status != 0 {
			return MacOSSnapshotRecord{}, fmt.Errorf("snapshot setup command exited with status %d: %s", status, strings.TrimSpace(stderr.String()))
		}
	}
	agent, err = connectAgent(ctx, machine, img.Agent.Port)
	if err != nil {
		return MacOSSnapshotRecord{}, err
	}
	var syncErr strings.Builder
	status, err := agent.Exec(protocol.ExecRequest{Command: []string{"/bin/sync"}}, guest.ExecOptions{
		Timeout:  60 * time.Second,
		OnStderr: func(data []byte) { syncErr.Write(data) },
	})
	agent.Close()
	if err != nil {
		return MacOSSnapshotRecord{}, fmt.Errorf("sync snapshot guest: %w", err)
	}
	if status != 0 {
		return MacOSSnapshotRecord{}, fmt.Errorf("sync snapshot guest failed with status %d: %s", status, strings.TrimSpace(syncErr.String()))
	}

	pauseStart := time.Now()
	if err := controller.Pause(ctx); err != nil {
		return MacOSSnapshotRecord{}, fmt.Errorf("pause snapshot guest: %w", err)
	}
	statePath := filepath.Join(staging, macOSSnapshotStateName)
	saveStart := time.Now()
	if err := controller.SaveState(ctx, statePath); err != nil {
		return MacOSSnapshotRecord{}, fmt.Errorf("save snapshot guest state: %w", err)
	}
	saveDuration := time.Since(saveStart)
	if err := machine.Stop(context.Background()); err != nil {
		return MacOSSnapshotRecord{}, fmt.Errorf("stop snapshot guest: %w", err)
	}
	if err := machine.Close(); err != nil {
		return MacOSSnapshotRecord{}, err
	}
	options.Log(fmt.Sprintf("paused in %d ms, saved guest state in %d ms", time.Since(pauseStart).Milliseconds(), saveDuration.Milliseconds()))

	record := MacOSSnapshotRecord{
		Version:     macOSSnapshotVersion,
		Name:        options.Name,
		Image:       imageName,
		Fingerprint: fingerprint,
		Host:        host,
		Network:     "none",
		CPU:         cpu,
		MemoryMiB:   memoryMiB,
		CreatedAt:   run.CreatedAtNow(),
	}
	if info, err := os.Stat(statePath); err == nil {
		record.StateBytes = info.Size()
	}
	if info, err := os.Stat(diskPath); err == nil {
		record.DiskBytes = info.Size()
	}
	if info, err := os.Stat(nvramPath); err == nil {
		record.NVRAMBytes = info.Size()
	}
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return MacOSSnapshotRecord{}, err
	}
	if err := os.WriteFile(filepath.Join(staging, macOSSnapshotRecordName), data, 0o644); err != nil {
		return MacOSSnapshotRecord{}, err
	}
	if err := os.Remove(filepath.Join(staging, macOSSnapshotOwnerName)); err != nil {
		return MacOSSnapshotRecord{}, err
	}
	err = withMacOSSnapshotLock(homeDir, func() error {
		if _, err := os.Stat(finalDir); err == nil {
			return fmt.Errorf("snapshot %q already exists", options.Name)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return os.Rename(staging, finalDir)
	})
	if err != nil {
		return MacOSSnapshotRecord{}, err
	}
	cleanupStaging = false
	return record, nil
}

// setRestoredMacOSGuestClock corrects the guest wall clock after a VZ state
// restore. The guest clock can stay frozen at suspend time, and NTP does not
// repair every restore quickly enough.
func setRestoredMacOSGuestClock(ctx context.Context, machine hypervisor.Machine, port uint32, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	deadline := time.Now().Add(timeout)
	var client *guest.Client
	var err error
	for {
		client, err = connectAgent(ctx, machine, port)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("connect to restored guest for clock: %w", err)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("connect to restored guest for clock: %w", ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
	defer client.Close()
	stamp := time.Now().UTC().Format("010215042006.05")
	var stderr strings.Builder
	status, err := client.Exec(protocol.ExecRequest{Command: []string{"/bin/date", "-u", stamp}}, guest.ExecOptions{
		Timeout:  30 * time.Second,
		OnStderr: func(data []byte) { stderr.Write(data) },
	})
	if err != nil {
		return fmt.Errorf("set restored guest clock: %w", err)
	}
	if status != 0 {
		return fmt.Errorf("set restored guest clock failed with status %d: %s", status, strings.TrimSpace(stderr.String()))
	}
	return nil
}
