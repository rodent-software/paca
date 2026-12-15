//go:build windows

package image

import (
	"context"

	"rodent.software/paca/artifact"
)

// MaterializeLocal turns a manifest into a local image using the platform's
// faithful representation. Windows stream-keeps Linux rootfs layers instead of
// extracting symlinks and POSIX modes onto NTFS.
func MaterializeLocal(
	ctx context.Context,
	manifest artifact.Manifest,
	name, directory string,
	force bool,
	store artifact.BlobStore,
	log func(string),
) (Source, error) {
	return MaterializeStreamed(ctx, manifest, name, directory, force, store, log)
}
