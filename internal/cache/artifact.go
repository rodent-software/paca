package cache

import (
	"context"
	"fmt"

	"rodent.software/paca/internal/artifact"
	"rodent.software/paca/internal/image"
)

// ArtifactSnapshotter snapshots a local image directory as a Paca artifact
// manifest and restores it by materializing that manifest. It is the portable
// fallback for Linux rootfs builds and for macOS/Windows disk builds after the
// guest has been quiesced.
type ArtifactSnapshotter struct {
	Store artifact.Store
	Ref   artifact.Reference
	Name  string
}

func (s ArtifactSnapshotter) ref() artifact.Reference {
	if s.Ref.Scheme != "" {
		return s.Ref
	}
	return artifact.Reference{Scheme: "paca", Name: "cache/snapshot"}
}

func (s ArtifactSnapshotter) name() string {
	if s.Name != "" {
		return s.Name
	}
	return "snapshot"
}

// Snapshot writes the image directory as a Paca artifact and returns its
// manifest digest.
func (s ArtifactSnapshotter) Snapshot(ctx context.Context, directory string) (artifact.Digest, error) {
	if s.Store == nil {
		return "", fmt.Errorf("snapshotter has no artifact store")
	}
	img, err := image.Load(directory)
	if err != nil {
		return "", err
	}
	return image.SaveWithOptions(ctx, img, s.ref(), s.Store, image.SaveOptions{
		Annotations: map[string]string{"org.paca.cache.snapshot": "true"},
	})
}

// Restore materializes a snapshot manifest into directory, replacing it.
func (s ArtifactSnapshotter) Restore(ctx context.Context, digest artifact.Digest, directory string) error {
	if s.Store == nil {
		return fmt.Errorf("snapshotter has no artifact store")
	}
	manifest, err := s.Store.GetManifest(ctx, digest)
	if err != nil {
		return err
	}
	_, err = image.Materialize(ctx, manifest, s.name(), directory, true, s.Store, func(string) {})
	return err
}
