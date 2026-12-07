//go:build darwin

// Package macossnapshot implements the host-local macOS step-cache snapshot
// adapter. A snapshot is an APFS clone of the run's disk and NVRAM, not a
// chunked Paca artifact.
package macossnapshot

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"

	"rodent.software/paca/internal/artifact"
	"rodent.software/paca/internal/cache"
	"rodent.software/paca/internal/runtime"
)

const metadataName = "snapshot.json"

// Snapshotter stores a macOS build guest's disk and NVRAM as APFS clones under
// Root. It shuts the guest down cleanly before cloning and boots the same run
// again afterwards so the build can continue.
type Snapshotter struct {
	Root    string
	HomeDir string
	Log     func(string)
	Stop    func(runDir string) error
	Start   func(runDir string) error
	Clone   func(source, target string) (kind string, err error)
}

var _ cache.ParentSnapshotter = (*Snapshotter)(nil)

type metadata struct {
	Version      int             `json:"version"`
	Kind         string          `json:"kind"`
	Parent       artifact.Digest `json:"parent,omitempty"`
	DiskBytes    int64           `json:"diskBytes"`
	NVRAMBytes   int64           `json:"nvramBytes"`
	Clone        string          `json:"clone"`
	ConfigDigest artifact.Digest `json:"configDigest,omitempty"`
	AgentDigest  artifact.Digest `json:"agentDigest,omitempty"`
	CreatedAt    string          `json:"createdAt"`
}

// New returns the macOS adapter. Snapshots live under root and the run stop
// and start hooks default to the runtime lifecycle.
func New(root, homeDir string, log func(string)) *Snapshotter {
	if log == nil {
		log = func(string) {}
	}
	return &Snapshotter{
		Root:    root,
		HomeDir: homeDir,
		Log:     log,
		Stop: func(runDir string) error {
			return runtime.Shutdown(homeDir, filepath.Base(runDir))
		},
		Start: func(runDir string) error {
			return runtime.Start(homeDir, filepath.Base(runDir))
		},
	}
}

// Snapshot creates a snapshot without a known parent.
func (s *Snapshotter) Snapshot(ctx context.Context, runDir string) (artifact.Digest, error) {
	return s.SnapshotChild(ctx, runDir, "")
}

// SnapshotChild cleanly stops the guest, clones disk.img and nvram.bin under
// Root, then starts the run again. The returned digest is the host-local
// snapshot ID used by the cache index; it is not a portable content digest.
func (s *Snapshotter) SnapshotChild(ctx context.Context, runDir string, parent artifact.Digest) (artifact.Digest, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if s.Root == "" {
		return "", errors.New("macOS snapshotter has no snapshot root")
	}
	if s.Stop == nil || s.Start == nil {
		return "", errors.New("macOS snapshotter has no run stop/start hooks")
	}
	if err := s.Stop(runDir); err != nil {
		return "", fmt.Errorf("stop build guest: %w", err)
	}
	digest, snapshotErr := s.snapshotStopped(runDir, parent)
	startErr := s.Start(runDir)
	if err := errors.Join(snapshotErr, startErr); err != nil {
		return "", err
	}
	return digest, nil
}

func (s *Snapshotter) snapshotStopped(runDir string, parent artifact.Digest) (artifact.Digest, error) {
	if err := os.MkdirAll(s.Root, 0o755); err != nil {
		return "", err
	}
	digest, err := newSnapshotID(parent)
	if err != nil {
		return "", err
	}
	temp, err := os.MkdirTemp(s.Root, ".snapshot-*")
	if err != nil {
		return "", err
	}
	committed := false
	defer func() {
		if !committed {
			_ = os.RemoveAll(temp)
		}
	}()

	cloneKind := "apfs-clone"
	for _, name := range []string{"disk.img", "nvram.bin"} {
		kind, err := s.cloneFile(filepath.Join(runDir, name), filepath.Join(temp, name))
		if err != nil {
			return "", fmt.Errorf("snapshot %s: %w", name, err)
		}
		if kind != "apfs-clone" {
			cloneKind = kind
			s.Log(fmt.Sprintf("snapshot %s used %s fallback", name, kind))
		}
	}
	diskInfo, err := os.Stat(filepath.Join(temp, "disk.img"))
	if err != nil {
		return "", err
	}
	nvramInfo, err := os.Stat(filepath.Join(temp, "nvram.bin"))
	if err != nil {
		return "", err
	}
	record := metadata{
		Version:    1,
		Kind:       "macos-native",
		Parent:     parent,
		DiskBytes:  diskInfo.Size(),
		NVRAMBytes: nvramInfo.Size(),
		Clone:      cloneKind,
		CreatedAt:  time.Now().UTC().Format(time.RFC3339),
	}
	if digest, err := configDigest(filepath.Join(runDir, "config.json")); err == nil {
		record.ConfigDigest = digest
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if digest, err := fileDigest(filepath.Join(runDir, "agent.json")); err == nil {
		record.AgentDigest = digest
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(temp, metadataName), data, 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(temp, filepath.Join(s.Root, digest.Hex())); err != nil {
		return "", err
	}
	committed = true
	return digest, nil
}

// Restore replaces the run's disk and NVRAM with clones from a snapshot and
// boots it. The run's config, agent marker and run state stay in place; the
// snapshot metadata is checked against them before the guest is stopped.
func (s *Snapshotter) Restore(ctx context.Context, snapshot artifact.Digest, runDir string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if snapshot == "" {
		return errors.New("cache snapshot has no ID")
	}
	if s.Stop == nil || s.Start == nil {
		return errors.New("macOS snapshotter has no run stop/start hooks")
	}
	directory := filepath.Join(s.Root, snapshot.Hex())
	data, err := os.ReadFile(filepath.Join(directory, metadataName))
	if err != nil {
		return fmt.Errorf("load cache snapshot %s: %w", snapshot, err)
	}
	var record metadata
	if err := json.Unmarshal(data, &record); err != nil {
		return fmt.Errorf("decode cache snapshot %s: %w", snapshot, err)
	}
	if record.Kind != "macos-native" {
		return fmt.Errorf("cache snapshot %s has unsupported kind %q", snapshot, record.Kind)
	}
	if err := verifyConfigDigest(filepath.Join(runDir, "config.json"), record.ConfigDigest); err != nil {
		return fmt.Errorf("cache snapshot %s does not match the base config: %w", snapshot, err)
	}
	if err := verifyFileDigest(filepath.Join(runDir, "agent.json"), record.AgentDigest); err != nil {
		return fmt.Errorf("cache snapshot %s does not match the base agent: %w", snapshot, err)
	}
	if err := s.Stop(runDir); err != nil {
		return fmt.Errorf("stop build guest: %w", err)
	}
	restoreErr := s.restoreStopped(directory, runDir)
	startErr := s.Start(runDir)
	if err := errors.Join(restoreErr, startErr); err != nil {
		return err
	}
	return nil
}

func (s *Snapshotter) restoreStopped(snapshotDir, runDir string) error {
	temp, err := os.MkdirTemp(filepath.Dir(runDir), "."+filepath.Base(runDir)+".restore-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	for _, name := range []string{"disk.img", "nvram.bin"} {
		if _, err := s.cloneFile(filepath.Join(snapshotDir, name), filepath.Join(temp, name)); err != nil {
			return fmt.Errorf("restore %s: %w", name, err)
		}
	}
	for _, name := range []string{"disk.img", "nvram.bin"} {
		target := filepath.Join(runDir, name)
		if err := os.Remove(target); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := os.Rename(filepath.Join(temp, name), target); err != nil {
			return err
		}
	}
	return nil
}

func (s *Snapshotter) cloneFile(source, target string) (string, error) {
	if s.Clone != nil {
		return s.Clone(source, target)
	}
	if err := unix.Clonefile(source, target, 0); err == nil {
		return "apfs-clone", nil
	} else if copyErr := copyFile(source, target); copyErr != nil {
		return "", fmt.Errorf("clonefile: %v; copy fallback: %w", err, copyErr)
	}
	return "copy", nil
}

func copyFile(source, target string) error {
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil {
		return err
	}
	output, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm())
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(output, input)
	syncErr := output.Sync()
	closeErr := output.Close()
	if copyErr != nil {
		_ = os.Remove(target)
		return copyErr
	}
	if syncErr != nil {
		_ = os.Remove(target)
		return syncErr
	}
	if closeErr != nil {
		_ = os.Remove(target)
		return closeErr
	}
	return nil
}

func newSnapshotID(parent artifact.Digest) (artifact.Digest, error) {
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	return artifact.FromBytes([]byte("paca-macos-snapshot\x00" + parent.String() + "\x00" + hex.EncodeToString(random[:]))), nil
}

func fileDigest(path string) (artifact.Digest, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	return artifact.FromReader(file)
}

func verifyFileDigest(path string, expected artifact.Digest) error {
	if expected == "" {
		return nil
	}
	actual, err := fileDigest(path)
	if err != nil {
		return err
	}
	if actual != expected {
		return fmt.Errorf("%s digest is %s, snapshot expects %s", filepath.Base(path), actual, expected)
	}
	return nil
}

// configDigest ignores the run MAC address. A new build run gets a new MAC,
// but the base firmware and machine identity must otherwise match.
func configDigest(path string) (artifact.Digest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	var config artifact.Config
	if err := json.Unmarshal(data, &config); err != nil {
		return "", err
	}
	config.MACAddress = ""
	normalized, err := json.Marshal(config)
	if err != nil {
		return "", err
	}
	return artifact.FromBytes(normalized), nil
}

func verifyConfigDigest(path string, expected artifact.Digest) error {
	if expected == "" {
		return nil
	}
	actual, err := configDigest(path)
	if err != nil {
		return err
	}
	if actual != expected {
		return fmt.Errorf("%s digest is %s, snapshot expects %s", filepath.Base(path), actual, expected)
	}
	return nil
}
