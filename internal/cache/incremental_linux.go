//go:build linux

package cache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"rodent.software/paca/artifact"
	"rodent.software/paca/internal/image"
)

const incrementalMetadataName = "snapshot.json"

type incrementalMetadata struct {
	Version int             `json:"version"`
	Kind    string          `json:"kind"`
	Parent  artifact.Digest `json:"parent,omitempty"`
	Digest  artifact.Digest `json:"digest"`
	Layer   string          `json:"layer"`
	Snar    string          `json:"snar"`
}

// IncrementalRootfsSnapshotter stores Linux rootfs step snapshots as
// GNU tar listed-incremental layers in a host-local directory tree under Root.
// The first layer for a parent is full; later layers contain only changed files
// plus deletion records. Restore walks the parent chain and applies each layer
// with `tar --incremental`.
type IncrementalRootfsSnapshotter struct {
	Root string
}

func (s IncrementalRootfsSnapshotter) root() (string, error) {
	if s.Root == "" {
		return "", errors.New("incremental rootfs snapshotter has no snapshot root")
	}
	if err := os.MkdirAll(s.Root, 0o755); err != nil {
		return "", err
	}
	return s.Root, nil
}

func (s IncrementalRootfsSnapshotter) snapshotDir(digest artifact.Digest) string {
	return filepath.Join(s.Root, digest.Hex())
}

// Snapshot creates a full snapshot relative to no parent.
func (s IncrementalRootfsSnapshotter) Snapshot(ctx context.Context, directory string) (artifact.Digest, error) {
	return s.SnapshotChild(ctx, directory, "")
}

// SnapshotChild creates a rootfs snapshot relative to parent. If the parent
// has a stored snapshot with tar state, the new layer is incremental.
func (s IncrementalRootfsSnapshotter) SnapshotChild(ctx context.Context, directory string, parent artifact.Digest) (artifact.Digest, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	root, err := s.root()
	if err != nil {
		return "", err
	}
	img, err := image.Load(directory)
	if err != nil {
		return "", err
	}
	if !img.IsRootfs() {
		return "", fmt.Errorf("incremental rootfs snapshotter only supports Linux rootfs images")
	}
	configData, err := os.ReadFile(filepath.Join(directory, "config.json"))
	if err != nil {
		return "", err
	}
	agentData, agentErr := os.ReadFile(filepath.Join(directory, "agent.json"))
	if agentErr != nil && !errors.Is(agentErr, os.ErrNotExist) {
		return "", agentErr
	}

	parentSnar, parentErr := s.parentSnar(parent)
	if parentErr != nil && !errors.Is(parentErr, os.ErrNotExist) {
		return "", parentErr
	}
	if parentErr != nil {
		// A base image has no incremental state; the first layer is full.
		parent = ""
		parentSnar = nil
	}

	temp, err := os.MkdirTemp(root, ".snapshot-*")
	if err != nil {
		return "", err
	}
	committed := false
	defer func() {
		if !committed {
			_ = os.RemoveAll(temp)
		}
	}()
	snarPath := filepath.Join(temp, "tar.snar")
	if len(parentSnar) > 0 {
		if err := os.WriteFile(snarPath, parentSnar, 0o600); err != nil {
			return "", err
		}
	}
	layerName := "layer.tar.gz"
	layerPath := filepath.Join(temp, layerName)
	layerFile, err := os.Create(layerPath)
	if err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, "tar",
		"--listed-incremental="+snarPath,
		"-czf", "-",
		"-C", img.RootfsPath(),
		".",
	)
	cmd.Stdout = layerFile
	var stderrBuilder limitedBuffer
	cmd.Stderr = &stderrBuilder
	runErr := cmd.Run()
	closeErr := layerFile.Close()
	if runErr != nil {
		return "", fmt.Errorf("tar incremental snapshot: %w: %s", runErr, stderrBuilder.String())
	}
	if closeErr != nil {
		return "", closeErr
	}
	snapshotClock := time.Now()
	layerDigest, err := fileDigest(layerPath)
	if err != nil {
		return "", err
	}
	digest := artifact.FromBytes([]byte("paca-rootfs-snapshot\x00" + parent.String() + "\x00" + layerDigest.String() +
		"\x00" + artifact.FromBytes(configData).String() + "\x00" + artifact.FromBytes(agentData).String()))
	record := incrementalMetadata{
		Version: 1,
		Kind:    "rootfs-incremental",
		Parent:  parent,
		Digest:  digest,
		Layer:   layerName,
		Snar:    "tar.snar",
	}
	recordData, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(temp, incrementalMetadataName), recordData, 0o644); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(temp, "config.json"), configData, 0o644); err != nil {
		return "", err
	}
	if len(agentData) > 0 {
		if err := os.WriteFile(filepath.Join(temp, "agent.json"), agentData, 0o644); err != nil {
			return "", err
		}
	}
	target := s.snapshotDir(digest)
	if _, err := os.Stat(target); err == nil {
		return digest, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if err := os.Rename(temp, target); err != nil {
		return "", err
	}
	committed = true
	// GNU tar records the wall clock time when a listed incremental dump
	// starts, and later dumps skip existing files whose mtime is not newer than
	// that timestamp. Do not return until the filesystem clock has advanced
	// past the snapshot.
	if err := waitForFilesystemClock(ctx, filepath.Dir(img.RootfsPath()), snapshotClock); err != nil {
		return "", fmt.Errorf("wait for filesystem clock after snapshot: %w", err)
	}
	return digest, nil
}

type limitedBuffer struct {
	data []byte
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if len(b.data) < 4096 {
		remaining := 4096 - len(b.data)
		if len(p) < remaining {
			remaining = len(p)
		}
		b.data = append(b.data, p[:remaining]...)
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string { return string(b.data) }

func fileDigest(path string) (artifact.Digest, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return artifact.Digest("sha256:" + hex.EncodeToString(hash.Sum(nil))), nil
}

// waitForFilesystemClock waits until a file created in dir has a modification
// time strictly after after. It uses a file in dir (outside the rootfs) so the
// probe observes the timestamp granularity of the same filesystem.
func waitForFilesystemClock(ctx context.Context, dir string, after time.Time) error {
	probeDir := dir
	fallback := false
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	delay := 100 * time.Microsecond
	for {
		probe, err := os.CreateTemp(probeDir, ".paca-clock-*")
		if err != nil {
			if !fallback {
				probeDir = os.TempDir()
				fallback = true
				continue
			}
			return err
		}
		name := probe.Name()
		closeErr := probe.Close()
		var modTime time.Time
		var statErr error
		if closeErr == nil {
			var info os.FileInfo
			info, statErr = os.Stat(name)
			if statErr == nil {
				modTime = info.ModTime()
			}
		}
		removeErr := os.Remove(name)
		if closeErr != nil {
			return closeErr
		}
		if statErr != nil {
			return statErr
		}
		if removeErr != nil {
			return removeErr
		}
		if modTime.After(after) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return fmt.Errorf("filesystem clock at %s did not advance past %s", modTime, after)
		case <-time.After(delay):
		}
		if delay < 2*time.Millisecond {
			delay *= 2
			if delay > 2*time.Millisecond {
				delay = 2 * time.Millisecond
			}
		}
	}
}

func (s IncrementalRootfsSnapshotter) readMetadata(digest artifact.Digest) (incrementalMetadata, string, error) {
	dir := s.snapshotDir(digest)
	data, err := os.ReadFile(filepath.Join(dir, incrementalMetadataName))
	if err != nil {
		return incrementalMetadata{}, "", err
	}
	var record incrementalMetadata
	if err := json.Unmarshal(data, &record); err != nil {
		return incrementalMetadata{}, "", fmt.Errorf("decode snapshot %s: %w", digest, err)
	}
	if record.Version != 1 || record.Kind != "rootfs-incremental" || record.Digest != digest {
		return incrementalMetadata{}, "", fmt.Errorf("snapshot %s has invalid metadata", digest)
	}
	return record, dir, nil
}

func (s IncrementalRootfsSnapshotter) parentSnar(parent artifact.Digest) ([]byte, error) {
	if parent == "" {
		return nil, nil
	}
	record, dir, err := s.readMetadata(parent)
	if err != nil {
		return nil, err
	}
	if record.Snar == "" {
		return nil, nil
	}
	return os.ReadFile(filepath.Join(dir, record.Snar))
}

// Restore walks the parent chain and applies the rootfs layers.
func (s IncrementalRootfsSnapshotter) Restore(ctx context.Context, snapshot artifact.Digest, directory string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var chain []incrementalMetadata
	var dirs []string
	seen := map[artifact.Digest]bool{}
	for current := snapshot; current != ""; {
		if seen[current] {
			return errors.New("snapshot parent chain contains a cycle")
		}
		seen[current] = true
		if len(chain) > 64 {
			return errors.New("snapshot parent chain is too deep")
		}
		record, dir, err := s.readMetadata(current)
		if err != nil {
			return err
		}
		chain = append(chain, record)
		dirs = append(dirs, dir)
		current = record.Parent
	}
	if len(chain) == 0 {
		return fmt.Errorf("snapshot %s has no rootfs layer", snapshot)
	}
	if err := os.RemoveAll(directory); err != nil {
		return err
	}
	rootfs := filepath.Join(directory, "rootfs")
	if err := os.MkdirAll(rootfs, 0o755); err != nil {
		return err
	}
	// Apply oldest -> newest.
	for index := len(chain) - 1; index >= 0; index-- {
		if err := ctx.Err(); err != nil {
			return err
		}
		layerPath := filepath.Join(dirs[index], chain[index].Layer)
		cmd := exec.CommandContext(ctx, "tar", "--incremental", "-xzf", layerPath, "-C", rootfs)
		var stderr limitedBuffer
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("apply incremental snapshot: %w: %s", err, stderr.String())
		}
	}
	// Copy metadata from the newest snapshot.
	newestDir := dirs[0]
	for _, name := range []string{"config.json", "agent.json"} {
		data, err := os.ReadFile(filepath.Join(newestDir, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(directory, name), data, 0o644); err != nil {
			return err
		}
	}
	return nil
}
