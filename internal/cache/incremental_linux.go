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

	"rodent.software/paca/internal/artifact"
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
	if err != nil {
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

	layerFile, err := os.CreateTemp("", "paca-rootfs-layer-*.tar.gz")
	if err != nil {
		return "", err
	}
	layerPath := layerFile.Name()
	if err := layerFile.Close(); err != nil {
		os.Remove(layerPath)
		return "", err
	}
	defer os.Remove(layerPath)

	cmd := exec.Command("tar",
		"--listed-incremental="+snarPath,
		"-czf", layerPath,
		"-C", img.RootfsPath(),
		".",
	)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("tar incremental snapshot: %w: %s", err, stderr.String())
	}
	layerDescriptor, err := putFileBlob(ctx, s.Store, artifact.MediaTypeRootfsIncremental, layerPath)
	if err != nil {
		return "", err
	}
	blobs = append(blobs, layerDescriptor)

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
	return s.Store.PutManifest(ctx, s.ref(), manifest)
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
	var layer *artifact.Descriptor
	for index := range manifest.Blobs {
		if manifest.Blobs[index].MediaType == artifact.MediaTypeRootfsIncremental {
			layer = &manifest.Blobs[index]
			break
		}
	}
	if layer == nil {
		return fmt.Errorf("snapshot %s has no incremental rootfs layer", snapshot)
	}
	data, err := artifact.ReadAll(ctx, s.Store, layer.Digest, layer.Size)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp("", "paca-restore-*.tar.gz")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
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

func putFileBlob(ctx context.Context, store artifact.Store, mediaType artifact.MediaType, path string) (artifact.Descriptor, error) {
	file, err := os.Open(path)
	if err != nil {
		return artifact.Descriptor{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return artifact.Descriptor{}, err
	}
	// Hash first so the store sees the declared digest.
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return artifact.Descriptor{}, err
	}
	hash, err := artifact.FromReader(file)
	if err != nil {
		return artifact.Descriptor{}, err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return artifact.Descriptor{}, err
	}
	if _, err := store.Put(ctx, hash, info.Size(), file); err != nil {
		return artifact.Descriptor{}, err
	}
	return artifact.Descriptor{MediaType: mediaType, Digest: hash, Size: info.Size()}, nil
}
