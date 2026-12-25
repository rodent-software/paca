//go:build windows

package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Microsoft/go-winio/vhd"

	"rodent.software/paca/internal/control"
	"rodent.software/paca/internal/guest"
	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/hypervisor"
	"rodent.software/paca/internal/hypervisor/hcs"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/protocol"
	"rodent.software/paca/internal/run"
)

const (
	windowsSnapshotVersion    = 1
	windowsSnapshotRecordName = "snapshot.json"
	windowsSnapshotStateName  = "state.vmrs"
	windowsSnapshotDiskName   = "disk.vhdx"
	windowsSnapshotOwnerName  = ".owner"
	windowsSnapshotLockName   = "lock"
)

// WindowsSnapshotRecord describes one host-local Windows guest snapshot.
// A snapshot is a paused HCS saved state plus the child VHDX at that pause
// point. Restores create a new differencing disk whose parent is the snapshot
// disk, so the snapshot itself is immutable and can be restored concurrently.
type WindowsSnapshotRecord struct {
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

func windowsSnapshotRoot(homeDir string) string {
	return filepath.Join(homeDir, "snapshots")
}

func windowsSnapshotDir(homeDir, name string) string {
	return filepath.Join(windowsSnapshotRoot(homeDir), name)
}

func windowsSnapshotDiskPath(homeDir, name string) string {
	return filepath.Join(windowsSnapshotDir(homeDir, name), windowsSnapshotDiskName)
}

func windowsSnapshotStatePath(homeDir, name string) string {
	return filepath.Join(windowsSnapshotDir(homeDir, name), windowsSnapshotStateName)
}

func validateWindowsSnapshotName(name string) error {
	if !run.ValidName(name) || strings.HasPrefix(name, ".") || name == windowsSnapshotLockName {
		return fmt.Errorf("invalid snapshot name %q", name)
	}
	return nil
}

func withWindowsSnapshotLock(homeDir string, fn func() error) error {
	root := windowsSnapshotRoot(homeDir)
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	file, err := os.OpenFile(filepath.Join(root, windowsSnapshotLockName), os.O_CREATE|os.O_RDWR, 0o600)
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

// WindowsSnapshotLoad reads one snapshot record and verifies its files exist.
func WindowsSnapshotLoad(homeDir, name string) (WindowsSnapshotRecord, error) {
	if err := validateWindowsSnapshotName(name); err != nil {
		return WindowsSnapshotRecord{}, err
	}
	dir := windowsSnapshotDir(homeDir, name)
	data, err := os.ReadFile(filepath.Join(dir, windowsSnapshotRecordName))
	if errors.Is(err, os.ErrNotExist) {
		return WindowsSnapshotRecord{}, fmt.Errorf("snapshot %q not found", name)
	}
	if err != nil {
		return WindowsSnapshotRecord{}, err
	}
	var record WindowsSnapshotRecord
	if err := json.Unmarshal(data, &record); err != nil {
		return WindowsSnapshotRecord{}, fmt.Errorf("decode snapshot %q: %w", name, err)
	}
	if record.Name != name {
		return WindowsSnapshotRecord{}, fmt.Errorf("snapshot %q has mismatched record name %q", name, record.Name)
	}
	if record.Version != windowsSnapshotVersion {
		return WindowsSnapshotRecord{}, fmt.Errorf("snapshot %q has unsupported version %d", name, record.Version)
	}
	for _, path := range []string{
		filepath.Join(dir, windowsSnapshotStateName),
		filepath.Join(dir, windowsSnapshotDiskName),
	} {
		if info, err := os.Stat(path); err != nil || info.IsDir() {
			if err == nil {
				err = errors.New("is a directory")
			}
			return WindowsSnapshotRecord{}, fmt.Errorf("snapshot %q is incomplete: %s: %w", name, filepath.Base(path), err)
		}
	}
	return record, nil
}

// WindowsSnapshotList returns valid snapshots sorted by name. Temporary
// snapshot-creation directories are hidden.
func WindowsSnapshotList(homeDir string) ([]WindowsSnapshotRecord, error) {
	root := windowsSnapshotRoot(homeDir)
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	records := make([]WindowsSnapshotRecord, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		record, err := WindowsSnapshotLoad(homeDir, entry.Name())
		if err != nil {
			continue
		}
		records = append(records, record)
	}
	sort.Slice(records, func(i, j int) bool { return records[i].Name < records[j].Name })
	return records, nil
}

// WindowsSnapshotRemove deletes a snapshot only after every restored run that
// references its disk has been removed or collected.
func WindowsSnapshotRemove(homeDir, name string) error {
	if err := validateWindowsSnapshotName(name); err != nil {
		return err
	}
	return withWindowsSnapshotLock(homeDir, func() error {
		dir := windowsSnapshotDir(homeDir, name)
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
		diskPath := windowsSnapshotDiskPath(homeDir, name)
		images, err := image.List(homeDir)
		if err != nil {
			return err
		}
		for _, img := range images {
			for _, parent := range img.Chain.Parents {
				if sameWindowsDiskPath(parent, diskPath) {
					return fmt.Errorf("snapshot %q is a disk parent of image %q; remove that image first", name, img.Name)
				}
			}
		}
		return os.RemoveAll(dir)
	})
}

// CleanupOrphanWindowsSnapshots removes interrupted snapshot-creation staging
// directories whose owner process is gone. Final snapshot artifacts are never
// removed here.
func CleanupOrphanWindowsSnapshots(homeDir string) error {
	root := windowsSnapshotRoot(homeDir)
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
		data, readErr := os.ReadFile(filepath.Join(dir, windowsSnapshotOwnerName))
		if readErr == nil {
			if pid, parseErr := strconv.Atoi(strings.TrimSpace(string(data))); parseErr == nil && pid > 0 && windowsProcessAlive(int32(pid)) {
				continue
			}
		}
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
	}
	return nil
}

// loadWindowsSnapshotForRestore validates that a snapshot matches the current
// image, host build and VM topology before any HCS system is created.
func loadWindowsSnapshotForRestore(homeDir, name, imageName string, cpu, memoryMiB int) (WindowsSnapshotRecord, error) {
	record, err := WindowsSnapshotLoad(homeDir, name)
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
	if record.Fingerprint != fingerprint || record.Host != windowsHostIdentity() {
		return record, fmt.Errorf("snapshot %q does not match the current image or host; recreate the snapshot", name)
	}
	if record.CPU != cpu || record.MemoryMiB != memoryMiB {
		return record, fmt.Errorf("snapshot %q was created with %d CPU(s) and %d MiB memory; pass matching --cpu and --memory", name, record.CPU, record.MemoryMiB)
	}
	return record, nil
}

// validateWindowsCacheSnapshotRestore checks that a cache snapshot restore has a
// complete disk chain and saved state file before any run directory or HCS
// system is created.
func validateWindowsCacheSnapshotRestore(diskPath, statePath string, chain []string) error {
	if diskPath == "" {
		return errors.New("snapshot restore needs a disk path")
	}
	if statePath == "" {
		return errors.New("snapshot restore needs a state file")
	}
	if len(chain) == 0 {
		return errors.New("snapshot restore needs a disk chain")
	}
	if !strings.EqualFold(filepath.Clean(chain[len(chain)-1]), filepath.Clean(diskPath)) {
		return fmt.Errorf("snapshot disk chain does not end with %s", diskPath)
	}
	seen := map[string]bool{}
	for _, path := range chain {
		if path == "" {
			return errors.New("snapshot disk chain contains an empty path")
		}
		key := strings.ToLower(filepath.Clean(path))
		if seen[key] {
			return fmt.Errorf("snapshot disk chain repeats %s", path)
		}
		seen[key] = true
		info, err := os.Stat(path)
		if err != nil {
			return fmt.Errorf("snapshot disk %s: %w", path, err)
		}
		if info.IsDir() {
			return fmt.Errorf("snapshot disk %s is a directory", path)
		}
	}
	info, err := os.Stat(statePath)
	if err != nil {
		return fmt.Errorf("snapshot state %s: %w", statePath, err)
	}
	if info.IsDir() {
		return fmt.Errorf("snapshot state %s is a directory", statePath)
	}
	return nil
}

// SnapshotRun flushes a running Windows guest, pauses it, saves HCS memory and
// device state to statePath, and stops its VM host so the run disk is released.
// The caller can then move the run's disk and state into an immutable snapshot
// directory and start a new run by restoring that state on a differencing child.
func SnapshotRun(homeDir, name, statePath string) error {
	if statePath == "" {
		return errors.New("snapshot state path is empty")
	}
	state, err := Find(homeDir, name)
	if err != nil {
		return err
	}
	if !state.IsAlive() || !state.IsReady() {
		return fmt.Errorf("run %q is not running", name)
	}
	var stderr strings.Builder
	status, err := Exec(homeDir, name, ExecOptions{
		Command: []string{"fsutil.exe", "volume", "flush", "C:"},
		Timeout: 60 * time.Second,
		Stderr:  &stderr,
	})
	if err != nil {
		return fmt.Errorf("flush guest filesystem: %w", err)
	}
	if status != 0 {
		return fmt.Errorf("flush guest filesystem failed with status %d: %s", status, strings.TrimSpace(stderr.String()))
	}
	client, err := control.Dial(state.ControlPath(), 5*time.Second)
	if err != nil {
		return fmt.Errorf("connect to run %q: %w", name, err)
	}
	defer client.Close()
	if err := client.Snapshot(statePath, 3*time.Minute); err != nil {
		return fmt.Errorf("save guest state: %w", err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		latest, err := run.Load(state.RunDirectory)
		if err != nil || !latest.IsAlive() {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	if latest, err := run.Load(state.RunDirectory); err == nil && latest.IsAlive() {
		_ = killWindowsDaemon(latest.PID)
		logTail := windowsLogTail(filepath.Join(state.RunDirectory, "vmhost.log"), 2000)
		return fmt.Errorf("run %q did not stop after saving snapshot state: %s", name, strings.TrimSpace(logTail))
	}
	return fmt.Errorf("run %q did not stop after saving snapshot state", name)
}

// WindowsSnapshotCreate boots an image to the agent, optionally runs a setup
// command, flushes the guest filesystem, saves paused HCS state and renames
// the staging directory into the snapshot store atomically.
func windowsSnapshotExec(ctx context.Context, machine hypervisor.Machine, port uint32, timeout time.Duration, request protocol.ExecRequest, options guest.ExecOptions) (int32, error) {
	conn, err := machine.AgentConn(ctx, port, timeout)
	if err != nil {
		return 0, fmt.Errorf("guest agent: %w", err)
	}
	client, err := guest.Connect(conn, 10*time.Second)
	if err != nil {
		return 0, fmt.Errorf("guest agent handshake: %w", err)
	}
	defer client.Close()
	return client.Exec(request, options)
}

func WindowsSnapshotCreate(ctx context.Context, homeDir, imageName string, options SnapshotCreateOptions) (WindowsSnapshotRecord, error) {
	if err := validateWindowsSnapshotName(options.Name); err != nil {
		return WindowsSnapshotRecord{}, err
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
	img, err := ensureWindowsImage(homeDir, imageName)
	if err != nil {
		return WindowsSnapshotRecord{}, err
	}
	if img.Config.VTPM {
		return WindowsSnapshotRecord{}, errors.New("snapshot create does not support vTPM images yet")
	}
	cpu, memoryMiB := windowsResources(img, options.CPUCount, options.MemoryMiB)
	fingerprint, err := ImageFingerprint(img.Dir)
	if err != nil {
		return WindowsSnapshotRecord{}, err
	}
	host := windowsHostIdentity()
	finalDir := windowsSnapshotDir(homeDir, options.Name)
	if _, err := os.Stat(finalDir); err == nil {
		return WindowsSnapshotRecord{}, fmt.Errorf("snapshot %q already exists (use `paca snapshot rm %s` first)", options.Name, options.Name)
	} else if !errors.Is(err, os.ErrNotExist) {
		return WindowsSnapshotRecord{}, err
	}
	root := windowsSnapshotRoot(homeDir)
	if err := os.MkdirAll(root, 0o755); err != nil {
		return WindowsSnapshotRecord{}, err
	}
	staging, err := os.MkdirTemp(root, ".tmp-"+options.Name+"-")
	if err != nil {
		return WindowsSnapshotRecord{}, err
	}
	cleanupStaging := true
	defer func() {
		if cleanupStaging {
			_ = os.RemoveAll(staging)
		}
	}()
	if err := os.WriteFile(filepath.Join(staging, windowsSnapshotOwnerName), []byte(strconv.Itoa(os.Getpid())+"\n"), 0o644); err != nil {
		return WindowsSnapshotRecord{}, err
	}
	diskPath := filepath.Join(staging, windowsSnapshotDiskName)
	if err := vhd.CreateDiffVhd(diskPath, img.DiskPath(), windowsDiskBlockMiB); err != nil {
		return WindowsSnapshotRecord{}, fmt.Errorf("create differencing VHDX: %w", err)
	}
	options.Log(fmt.Sprintf("booting %s for snapshot %s on HCS", img.Name, options.Name))
	machine, err := hcs.NewMachine(hypervisor.Spec{
		Directory:   staging,
		CPUCount:    cpu,
		MemoryBytes: uint64(memoryMiB) << 20,
		Network:     "none",
		HCS:         &hypervisor.HCSConfig{DiskPath: diskPath},
	})
	if err != nil {
		return WindowsSnapshotRecord{}, err
	}
	defer func() {
		_ = machine.Stop(context.Background())
		_ = machine.Close()
	}()
	bootStart := time.Now()
	if err := machine.Start(ctx); err != nil {
		return WindowsSnapshotRecord{}, err
	}
	if err := waitWindowsAgent(ctx, machine, img.Agent.Port, options.BootTimeout); err != nil {
		return WindowsSnapshotRecord{}, err
	}
	options.Log(fmt.Sprintf("snapshot agent ready in %d ms", time.Since(bootStart).Milliseconds()))

	if len(options.Command) > 0 {
		status, execErr := windowsSnapshotExec(ctx, machine, img.Agent.Port, options.BootTimeout, protocol.ExecRequest{Command: options.Command}, guest.ExecOptions{
			Timeout:  time.Hour,
			OnStdout: func(data []byte) { _, _ = options.Stdout.Write(data) },
			OnStderr: func(data []byte) { _, _ = options.Stderr.Write(data) },
		})
		if execErr != nil {
			return WindowsSnapshotRecord{}, fmt.Errorf("snapshot setup command: %w", execErr)
		}
		if status != 0 {
			return WindowsSnapshotRecord{}, fmt.Errorf("snapshot setup command exited with status %d", status)
		}
	}
	var flushErr strings.Builder
	status, err := windowsSnapshotExec(ctx, machine, img.Agent.Port, options.BootTimeout, protocol.ExecRequest{
		Command: []string{"fsutil.exe", "volume", "flush", "C:"},
	}, guest.ExecOptions{Timeout: 60 * time.Second, OnStderr: func(data []byte) { flushErr.Write(data) }})
	if err != nil {
		return WindowsSnapshotRecord{}, fmt.Errorf("flush guest filesystem: %w", err)
	}
	if status != 0 {
		return WindowsSnapshotRecord{}, fmt.Errorf("flush guest filesystem failed with status %d: %s", status, strings.TrimSpace(flushErr.String()))
	}

	type snapshotController interface {
		Pause(context.Context, time.Duration) error
		SaveState(context.Context, string, time.Duration) error
	}
	controller, ok := machine.(snapshotController)
	if !ok {
		return WindowsSnapshotRecord{}, errors.New("HCS machine does not support save state")
	}
	if err := controller.Pause(ctx, 30*time.Second); err != nil {
		return WindowsSnapshotRecord{}, fmt.Errorf("pause guest: %w", err)
	}
	statePath := filepath.Join(staging, windowsSnapshotStateName)
	saveStart := time.Now()
	if err := controller.SaveState(ctx, statePath, 2*time.Minute); err != nil {
		return WindowsSnapshotRecord{}, fmt.Errorf("save guest state: %w", err)
	}
	saveDuration := time.Since(saveStart)
	if err := machine.Stop(context.Background()); err != nil {
		return WindowsSnapshotRecord{}, fmt.Errorf("stop snapshot guest: %w", err)
	}
	if err := machine.Close(); err != nil {
		return WindowsSnapshotRecord{}, err
	}
	options.Log(fmt.Sprintf("saved guest state in %d ms", saveDuration.Milliseconds()))

	record := WindowsSnapshotRecord{
		Version:     windowsSnapshotVersion,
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
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return WindowsSnapshotRecord{}, err
	}
	if err := os.WriteFile(filepath.Join(staging, windowsSnapshotRecordName), data, 0o644); err != nil {
		return WindowsSnapshotRecord{}, err
	}
	if err := os.Remove(filepath.Join(staging, windowsSnapshotOwnerName)); err != nil {
		return WindowsSnapshotRecord{}, err
	}
	err = withWindowsSnapshotLock(homeDir, func() error {
		if _, err := os.Stat(finalDir); err == nil {
			return fmt.Errorf("snapshot %q already exists", options.Name)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return os.Rename(staging, finalDir)
	})
	if err != nil {
		return WindowsSnapshotRecord{}, err
	}
	cleanupStaging = false
	return record, nil
}
