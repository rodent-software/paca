package image

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"rodent.software/paca/internal/run"
)

// PruneOptions bound what Prune removes.
type PruneOptions struct {
	// Images removes built images that no run references and that are older
	// than Age. Images built from a PacaFile can be rebuilt on the host, so
	// they are safe to remove; hidden staging/build entries are never listed.
	Images bool
	// Age is the minimum age of an image. Zero means any age.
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
	ImageBytes int64
	Images     []string
	// LegacyStoreBytes is the size of an obsolete <home>/store directory that
	// older Paca versions used for content-addressed image chunks, if removed.
	LegacyStoreBytes int64
}

// Reclaimed is the total number of bytes removed.
func (r PruneResult) Reclaimed() int64 { return r.ImageBytes + r.LegacyStoreBytes }

// Prune removes old built images that no run references. Images are host-local
// and reproducible from their PacaFiles, so there is no blob store to sweep.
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
		parentOf := map[string]bool{}
		for _, img := range images {
			for _, parent := range img.Chain.Parents {
				parentOf[diskPathKey(parent)] = true
			}
		}
		for _, img := range images {
			if !built(img) || inUse[img.Name] || inUse[img.Dir] || parentOf[diskPathKey(img.DiskPath())] {
				continue
			}
			created := builtAt(img)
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

	// Older Paca versions kept a content-addressed chunk store under
	// <home>/store for Git LFS distribution. Host-local images no longer use
	// it; reclaim it when it exists.
	legacyStore := filepath.Join(homeDir, "store")
	if info, err := os.Stat(legacyStore); err == nil && info.IsDir() {
		size, sizeErr := directorySize(legacyStore)
		if sizeErr != nil {
			return result, sizeErr
		}
		if options.DryRun {
			log(fmt.Sprintf("would remove legacy image store %s (%d bytes)", legacyStore, size))
			result.LegacyStoreBytes += size
		} else if err := os.RemoveAll(legacyStore); err != nil {
			return result, err
		} else {
			log(fmt.Sprintf("removed legacy image store %s (%d bytes)", legacyStore, size))
			result.LegacyStoreBytes += size
		}
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return result, err
	}
	return result, nil
}

// built reports whether an image was produced from a PacaFile and can
// therefore be rebuilt on the host.
func built(img Image) bool {
	return img.Source != nil && img.Source.Definition != ""
}

func builtAt(img Image) time.Time {
	if img.Source != nil && img.Source.BuiltAt != "" {
		if parsed, err := time.Parse(time.RFC3339, img.Source.BuiltAt); err == nil {
			return parsed
		}
	}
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
