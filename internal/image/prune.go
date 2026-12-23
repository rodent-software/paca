package image

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"rodent.software/paca/artifact"
	"rodent.software/paca/internal/run"
)

// PruneOptions bound what Prune removes.
type PruneOptions struct {
	// Images removes materialized or pulled image directories that no run
	// references and that are older than Age. A local base that was imported
	// from disk or a rootfs (source.json reference "import") and an older
	// hand-built base without source.json are never removed by image pruning.
	Images bool
	// Age is the minimum age of an image or blob. Zero means any age.
	Age time.Duration
	// DryRun reports what would be removed without removing it.
	DryRun bool
	// Now is the cutoff clock; zero means time.Now.
	Now time.Time
	// Log receives one line per candidate when non-nil.
	Log func(string)
}

// PruneResult describes what a prune reclaimed.
type PruneResult struct {
	BlobBytes  int64
	ImageBytes int64
	Images     []string
}

// Reclaimed is the total number of bytes removed.
func (r PruneResult) Reclaimed() int64 { return r.BlobBytes + r.ImageBytes }

// Prune removes unreferenced artifact blobs and, with Images set, old pulled
// or materialized VM images that no run references. Local base images imported
// with `paca image import` (source.json reference "import") and older
// hand-built bases without source.json are left alone because they cannot be
// reproduced from a store.
func Prune(ctx context.Context, homeDir string, options PruneOptions) (PruneResult, error) {
	if err := ctx.Err(); err != nil {
		return PruneResult{}, err
	}
	now := options.Now
	if now.IsZero() {
		now = time.Now()
	}
	cutoff := now.Add(-options.Age)
	log := options.Log
	if log == nil {
		log = func(string) {}
	}

	var result PruneResult
	if options.Images {
		images, err := List(homeDir)
		if err != nil {
			return result, err
		}
		runs, err := run.List(filepath.Join(homeDir, "runs"))
		if err != nil {
			return result, err
		}
		inUse := map[string]bool{}
		for _, state := range runs {
			inUse[state.Image] = true
			inUse[state.ImageDirectory] = true
		}
		for _, img := range images {
			if !materialized(img) || inUse[img.Name] || inUse[img.Dir] {
				continue
			}
			created := materializedAt(img)
			if created.IsZero() || created.After(cutoff) {
				continue
			}
			size, err := directorySize(img.Dir)
			if err != nil {
				return result, err
			}
			if options.DryRun {
				log(fmt.Sprintf("would remove image %s (%d bytes)", img.Name, size))
				result.ImageBytes += size
				result.Images = append(result.Images, img.Name)
				continue
			}
			if err := os.RemoveAll(img.Dir); err != nil {
				return result, err
			}
			log(fmt.Sprintf("removed image %s (%d bytes)", img.Name, size))
			result.ImageBytes += size
			result.Images = append(result.Images, img.Name)
		}
	}

	store, err := artifact.NewLocalStore(filepath.Join(homeDir, "store"))
	if err != nil {
		return result, err
	}
	if options.DryRun {
		// A dry run has no read-only prune, so let the caller see the age
		// decision rather than pretend a write happened.
		return result, nil
	}
	reclaimed, err := store.Prune(ctx, cutoff)
	if err != nil {
		return result, err
	}
	result.BlobBytes = reclaimed
	return result, nil
}

// materialized reports whether an image can be reproduced from a Paca store.
// Imported local bases cannot be, even though import records provenance in
// source.json with the reference "import".
func materialized(img Image) bool {
	return img.Source != nil && img.Source.Reference != ImportReference
}

func materializedAt(img Image) time.Time {
	if img.Source != nil && img.Source.AssembledAt != "" {
		if parsed, err := time.Parse(time.RFC3339, img.Source.AssembledAt); err == nil {
			return parsed
		}
	}
	info, err := os.Stat(img.Dir)
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

func directorySize(root string) (int64, error) {
	var total int64
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		total += info.Size()
		return nil
	})
	return total, err
}
