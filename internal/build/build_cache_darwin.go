//go:build darwin

package build

import (
	"context"
	"fmt"
	"io"
	"strconv"

	"rodent.software/paca/artifact"
	"rodent.software/paca/internal/cache"
	"rodent.software/paca/internal/home"
	"rodent.software/paca/pacafile"
)

// macBuildCacheBuilder versions the macOS build environment. Bump it when a
// builder change makes previously cached guest state invalid.
const macBuildCacheBuilder = macosBuilderVersion

// macStepCache keeps the step-cache key chain for one macOS build. The parent
// is the base digest for the first step or the previous snapshot. The snapshot
// itself is a host-local APFS clone, indexed by a synthetic cache ID.
type macStepCache struct {
	steps    cache.StepCache
	platform string
	builder  string
	parent   artifact.Digest
}

func newMacStepCache(index cache.Store, snapshots cache.Snapshotter, parent artifact.Digest, platform string) *macStepCache {
	return &macStepCache{
		steps:    cache.StepCache{Store: index, Snapshots: snapshots},
		platform: platform,
		builder:  macBuildCacheBuilder,
		parent:   parent,
	}
}

func (c *macStepCache) key(step artifact.Digest, inputs []artifact.Digest) cache.Key {
	return cache.Key{
		Parent:   c.parent,
		Step:     step,
		Platform: c.platform,
		Builder:  c.builder,
		Inputs:   inputs,
	}
}

func (c *macStepCache) snapshotChild(ctx context.Context, runDir string) (artifact.Digest, error) {
	if snapshotter, ok := c.steps.Snapshots.(cache.ParentSnapshotter); ok {
		return snapshotter.SnapshotChild(ctx, runDir, c.parent)
	}
	return c.steps.Snapshots.Snapshot(ctx, runDir)
}

// macBuild runs the steps for one macOS build and wires cache hits into the
// loop. dirty means the run has changes that are not represented by parent.
type macBuild struct {
	homeDir       string
	runName       string
	plan          pacafile.Plan
	secretTargets map[string]string
	secretSources map[string]string
	cache         *macStepCache
	dirty         bool
	exec          func(index int, step pacafile.Step) error
	log           io.Writer
}

func (b *macBuild) logWriter() io.Writer {
	if b.log != nil {
		return b.log
	}
	return io.Discard
}

func (b *macBuild) runDir() string { return home.RunDir(b.homeDir, b.runName) }

func (b *macBuild) runStep(ctx context.Context, index int, step pacafile.Step) error {
	if b.cache == nil {
		return b.executeStep(index, step)
	}
	cacheable := step.Cache && len(step.Secrets) == 0 && len(step.Caches) == 0
	if step.Cache && !cacheable {
		fmt.Fprintf(b.logWriter(), "paca: step %d: caching disabled for a step with secrets or cache mounts\n", index)
	}
	if cacheable && b.dirty {
		digest, err := b.cache.snapshotChild(ctx, b.runDir())
		if err != nil {
			fmt.Fprintf(b.logWriter(), "paca: step %d: cannot snapshot before cache lookup: %v\n", index, err)
			cacheable = false
		} else {
			b.cache.parent = digest
			b.dirty = false
		}
	}
	var key cache.Key
	if cacheable {
		var err error
		key, err = b.key(step)
		if err != nil {
			fmt.Fprintf(b.logWriter(), "paca: step %d: cache key: %v\n", index, err)
			cacheable = false
		}
	}
	if cacheable {
		entry, hit, err := b.cache.steps.Lookup(ctx, key)
		if err != nil {
			fmt.Fprintf(b.logWriter(), "paca: step %d: cache lookup: %v\n", index, err)
		} else if hit {
			if err := b.cache.steps.Restore(ctx, entry, b.runDir()); err != nil {
				fmt.Fprintf(b.logWriter(), "paca: step %d: cache restore: %v\n", index, err)
			} else {
				b.cache.parent = entry.Snapshot
				b.dirty = false
				fmt.Fprintf(b.logWriter(), "paca: step %d: cache hit %s\n", index, entry.Snapshot)
				return nil
			}
		}
	}
	parent := b.cache.parent
	if err := b.executeStep(index, step); err != nil {
		return err
	}
	if !cacheable {
		b.dirty = true
		return nil
	}
	entry, err := b.cache.steps.Save(ctx, key, b.runDir(), map[string]string{
		"pacafile": b.plan.File.Digest.String(),
		"step":     strconv.Itoa(index),
		"parent":   parent.String(),
	})
	if err != nil {
		fmt.Fprintf(b.logWriter(), "paca: step %d: cache save: %v\n", index, err)
		b.dirty = true
		return nil
	}
	b.cache.parent = entry.Snapshot
	b.dirty = false
	fmt.Fprintf(b.logWriter(), "paca: step %d: cached %s\n", index, entry.Snapshot)
	return nil
}

func (b *macBuild) key(step pacafile.Step) (cache.Key, error) {
	normalized, err := normalizeBuildStep(b.plan, step)
	if err != nil {
		return cache.Key{}, err
	}
	stepDigest, err := cache.DigestJSON(normalized)
	if err != nil {
		return cache.Key{}, err
	}
	inputs, err := stepInputs(b.plan, step, b.secretSources, b.homeDir)
	if err != nil {
		return cache.Key{}, err
	}
	return b.cache.key(stepDigest, inputs), nil
}

func (b *macBuild) executeStep(index int, step pacafile.Step) error {
	if b.exec != nil {
		return b.exec(index, step)
	}
	return b.execute(index, step)
}

func (b *macBuild) execute(index int, step pacafile.Step) error {
	cleanup, err := stageSecrets(b.homeDir, b.runName, step.Secrets, b.secretTargets, b.secretSources, b.logWriter())
	if err != nil {
		return fmt.Errorf("step %d secrets: %w", index, err)
	}
	stepErr := runBuildStep(b.homeDir, b.runName, b.plan, step, index, b.logWriter())
	if cleanup != nil {
		if cleanupErr := cleanup(); stepErr == nil && cleanupErr != nil {
			stepErr = fmt.Errorf("step %d secret cleanup: %w", index, cleanupErr)
		}
	}
	return stepErr
}
