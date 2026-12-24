//go:build linux

package cache

import (
	"bytes"
	"context"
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

// IncrementalRootfsSnapshotter stores a Linux rootfs as GNU tar
// listed-incremental layers. The first layer for a parent is full; later layers
// contain only changed files plus deletion records. Restore walks the parent
// chain and applies each layer with `tar --incremental`.
type IncrementalRootfsSnapshotter struct {
	Store artifact.Store
	Ref   artifact.Reference
}

func (s IncrementalRootfsSnapshotter) ref() artifact.Reference {
	if s.Ref.Scheme != "" {
		return s.Ref
	}
	return artifact.Reference{Scheme: "paca", Name: "cache/rootfs"}
}

// Snapshot creates a full snapshot relative to no parent.
func (s IncrementalRootfsSnapshotter) Snapshot(ctx context.Context, directory string) (artifact.Digest, error) {
	return s.SnapshotChild(ctx, directory, "")
}

// SnapshotChild creates a rootfs snapshot relative to parent. If the parent
// has a stored tar state file, the new layer is incremental.
func (s IncrementalRootfsSnapshotter) SnapshotChild(ctx context.Context, directory string, parent artifact.Digest) (artifact.Digest, error) {
	if s.Store == nil {
		return "", errors.New("incremental snapshotter has no artifact store")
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
	configDescriptor, err := putBlob(ctx, s.Store, artifact.MediaTypeConfig, configData)
	if err != nil {
		return "", err
	}
	blobs := make([]artifact.Descriptor, 0, 3)
	if agent, err := os.ReadFile(filepath.Join(directory, "agent.json")); err == nil {
		descriptor, err := putBlob(ctx, s.Store, artifact.MediaTypeAgent, agent)
		if err != nil {
			return "", err
		}
		blobs = append(blobs, descriptor)
	} else if !os.IsNotExist(err) {
		return "", err
	}

	snar, err := s.parentSnar(ctx, parent)
	if errors.Is(err, artifact.ErrNotFound) {
		// A scratch bootstrap has a synthetic base digest that is not a stored
		// artifact. Treat it as an external base: the first snapshot is full.
		snar = nil
		parent = ""
	} else if err != nil {
		return "", err
	}
	snarFile, err := os.CreateTemp("", "paca-snar-*")
	if err != nil {
		return "", err
	}
	snarPath := snarFile.Name()
	defer os.Remove(snarPath)
	if len(snar) > 0 {
		if _, err := snarFile.Write(snar); err != nil {
			snarFile.Close()
			return "", err
		}
	}
	if err := snarFile.Close(); err != nil {
		return "", err
	}

	cmd := exec.Command("tar",
		"--listed-incremental="+snarPath,
		"-cf", "-",
		"-C", img.RootfsPath(),
		".",
	)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", err
	}
	layerChunks, chunkErr := image.WriteRootfsChunks(ctx, s.Store, stdout, artifact.MediaTypeRootfsIncrementalChunk, 0, nil)
	if chunkErr != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return "", chunkErr
	}
	if err := cmd.Wait(); err != nil {
		return "", fmt.Errorf("tar incremental snapshot: %w: %s", err, stderr.String())
	}
	snapshotClock := time.Now()
	blobs = append(blobs, layerChunks...)

	snarData, err := os.ReadFile(snarPath)
	if err != nil {
		return "", err
	}
	snarDescriptor, err := putBlob(ctx, s.Store, artifact.MediaTypeCacheSnar, snarData)
	if err != nil {
		return "", err
	}
	blobs = append(blobs, snarDescriptor)

	annotations := map[string]string{
		artifact.AnnotationSnapshotKind: "rootfs-incremental",
		artifact.AnnotationSnapshotSnar: snarDescriptor.Digest.String(),
		artifact.AnnotationChunking:     image.RootfsChunkingAlgorithm,
		"org.paca.guest.os":             img.Config.OS,
		"org.paca.guest.arch":           img.Config.Arch,
	}
	if parent != "" {
		annotations[artifact.AnnotationSnapshotParent] = parent.String()
	}
	manifest := artifact.Manifest{
		SchemaVersion: 1,
		MediaType:     artifact.MediaTypeManifest,
		Config:        configDescriptor,
		Blobs:         blobs,
		Annotations:   annotations,
	}
	digest, err := s.Store.PutManifest(ctx, s.ref(), manifest)
	if err != nil {
		return "", err
	}
	// GNU tar records the high-resolution wall clock time when a listed
	// incremental dump starts, and later dumps skip existing files whose mtime
	// is not newer than that timestamp. Filesystems with a coarse timestamp
	// clock, such as tmpfs in the HCS Linux guest, can stamp a modification
	// made immediately after the snapshot with a time earlier than the dump
	// start, so the next snapshot would miss it. Do not return until the
	// filesystem clock has advanced past the snapshot, ensuring every later
	// modification is newer than the recorded state.
	if err := waitForFilesystemClock(ctx, filepath.Dir(img.RootfsPath()), snapshotClock); err != nil {
		return "", fmt.Errorf("wait for filesystem clock after snapshot: %w", err)
	}
	return digest, nil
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

func (s IncrementalRootfsSnapshotter) parentSnar(ctx context.Context, parent artifact.Digest) ([]byte, error) {
	if parent == "" {
		return nil, nil
	}
	manifest, err := s.Store.GetManifest(ctx, parent)
	if err != nil {
		return nil, err
	}
	if manifest.Annotations[artifact.AnnotationSnapshotKind] != "rootfs-incremental" {
		// A base image has no incremental state; the first layer is full.
		return nil, nil
	}
	digestText := manifest.Annotations[artifact.AnnotationSnapshotSnar]
	if digestText == "" {
		return nil, fmt.Errorf("parent snapshot %s has no snar", parent)
	}
	digest, err := artifact.ParseDigest(digestText)
	if err != nil {
		return nil, err
	}
	info, err := s.Store.Stat(ctx, digest)
	if err != nil {
		return nil, err
	}
	return artifact.ReadAll(ctx, s.Store, digest, info.Size)
}

// Restore walks the parent chain and applies the rootfs layers.
func (s IncrementalRootfsSnapshotter) Restore(ctx context.Context, snapshot artifact.Digest, directory string) error {
	return s.restore(ctx, snapshot, directory, 0)
}

func (s IncrementalRootfsSnapshotter) restore(ctx context.Context, snapshot artifact.Digest, directory string, depth int) error {
	if depth > 64 {
		return errors.New("snapshot parent chain is too deep")
	}
	manifest, err := s.Store.GetManifest(ctx, snapshot)
	if err != nil {
		return err
	}
	if manifest.Annotations[artifact.AnnotationSnapshotKind] != "rootfs-incremental" {
		_, err := image.Materialize(ctx, manifest, "cache-snapshot", directory, true, s.Store, func(string) {})
		return err
	}
	if parentText := manifest.Annotations[artifact.AnnotationSnapshotParent]; parentText != "" {
		parent, err := artifact.ParseDigest(parentText)
		if err != nil {
			return err
		}
		if err := s.restore(ctx, parent, directory, depth+1); err != nil {
			return err
		}
	} else if err := os.MkdirAll(filepath.Join(directory, "rootfs"), 0o755); err != nil {
		return err
	}
	layers, _, err := image.CollectRootfsLayers(manifest, artifact.MediaTypeRootfsIncremental, artifact.MediaTypeRootfsIncrementalChunk)
	if err != nil {
		return err
	}
	if len(layers) == 0 {
		return fmt.Errorf("snapshot %s has no incremental rootfs layer", snapshot)
	}
	layer := layers[0]
	tmp, err := os.CreateTemp("", "paca-restore-*.tar.gz")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if layer.Descriptor != nil {
		data, err := artifact.ReadAll(ctx, s.Store, layer.Descriptor.Digest, layer.Descriptor.Size)
		if err != nil {
			tmp.Close()
			return err
		}
		if _, err := tmp.Write(data); err != nil {
			tmp.Close()
			return err
		}
	} else {
		reader, err := layer.Open(ctx, s.Store)
		if err != nil {
			tmp.Close()
			return err
		}
		_, copyErr := io.Copy(tmp, reader)
		reader.Close()
		if copyErr != nil {
			tmp.Close()
			return copyErr
		}
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	cmd := exec.Command("tar", "--incremental", "-xzf", tmpPath, "-C", filepath.Join(directory, "rootfs"))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("apply incremental snapshot: %w: %s", err, stderr.String())
	}
	if err := writeSnapshotMetadata(ctx, s.Store, manifest, directory); err != nil {
		return err
	}
	return nil
}

func writeSnapshotMetadata(ctx context.Context, store artifact.Store, manifest artifact.Manifest, directory string) error {
	config, err := artifact.ReadAll(ctx, store, manifest.Config.Digest, manifest.Config.Size)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(directory, "config.json"), config, 0o644); err != nil {
		return err
	}
	for _, descriptor := range manifest.Blobs {
		if descriptor.MediaType != artifact.MediaTypeAgent {
			continue
		}
		agent, err := artifact.ReadAll(ctx, store, descriptor.Digest, descriptor.Size)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(directory, "agent.json"), agent, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func putBlob(ctx context.Context, store artifact.Store, mediaType artifact.MediaType, data []byte) (artifact.Descriptor, error) {
	digest := artifact.FromBytes(data)
	if _, err := store.Put(ctx, digest, int64(len(data)), bytes.NewReader(data)); err != nil {
		return artifact.Descriptor{}, err
	}
	return artifact.Descriptor{MediaType: mediaType, Digest: digest, Size: int64(len(data))}, nil
}
