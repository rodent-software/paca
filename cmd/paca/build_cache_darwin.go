//go:build darwin

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"rodent.software/paca/internal/artifact"
	"rodent.software/paca/internal/cache"
	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/pacafile"
)

// macBuildCacheBuilder versions the macOS build environment. Bump it when a
// builder change makes previously cached guest state invalid.
const macBuildCacheBuilder = "paca-macos-vz-v1"

// macStepCache keeps the step-cache key chain for one macOS build. The parent
// is the base digest for the first step, a cached snapshot after a cacheable
// step, or a deterministic layer digest after a copy step. A run that is not
// cached breaks the chain because its result cannot be identified.
type macStepCache struct {
	steps       cache.StepCache
	platform    string
	builder     string
	parent      artifact.Digest
	parentKnown bool
	enabled     bool
}

func newMacStepCache(store cache.Store, snapshots cache.Snapshotter, base artifact.Digest, platform string) *macStepCache {
	return &macStepCache{
		steps:       cache.StepCache{Store: store, Snapshots: snapshots},
		platform:    platform,
		builder:     macBuildCacheBuilder,
		parent:      base,
		parentKnown: true,
		enabled:     true,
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

func (c *macStepCache) lookup(ctx context.Context, step artifact.Digest, inputs []artifact.Digest) (cache.Entry, bool, error) {
	if !c.enabled || !c.parentKnown {
		return cache.Entry{}, false, nil
	}
	return c.steps.Lookup(ctx, c.key(step, inputs))
}

func (c *macStepCache) save(ctx context.Context, step artifact.Digest, inputs []artifact.Digest, runDir string, metadata map[string]string) (cache.Entry, error) {
	if !c.enabled || !c.parentKnown {
		return cache.Entry{}, errors.New("step cache chain is not usable")
	}
	entry, err := c.steps.Save(ctx, c.key(step, inputs), runDir, metadata)
	if err != nil {
		return cache.Entry{}, err
	}
	c.parent = entry.Snapshot
	c.parentKnown = true
	return entry, nil
}

// advance records a deterministic step that produced no snapshot. Copy steps
// qualify because their result is fully described by the copied input digest.
func (c *macStepCache) advance(step artifact.Digest, inputs []artifact.Digest) {
	if !c.enabled || !c.parentKnown {
		return
	}
	next, err := c.key(step, inputs).Digest()
	if err != nil {
		c.parentKnown = false
		return
	}
	c.parent = next
}

func (c *macStepCache) breakChain() {
	c.parentKnown = false
}

// normalizedBuildStep is the stable part of a cache key. It deliberately omits
// the cache flag itself so turning caching on or off does not change the key.
type normalizedBuildStep struct {
	Platform  pacafile.Platform  `json:"platform"`
	Resources pacafile.Resources `json:"resources"`
	Workdir   string             `json:"workdir,omitempty"`
	User      string             `json:"user,omitempty"`
	Shell     string             `json:"shell,omitempty"`
	Network   string             `json:"network,omitempty"`
	Timeout   string             `json:"timeout,omitempty"`
	Env       map[string]string  `json:"env,omitempty"`
	Secrets   []pacafile.Secret  `json:"secrets,omitempty"`
	Caches    []pacafile.Cache   `json:"caches,omitempty"`
	Step      normalizedStep     `json:"step"`
}

type normalizedStep struct {
	Run     string               `json:"run,omitempty"`
	Copy    *pacafile.CopyStep   `json:"copy,omitempty"`
	Reboot  *pacafile.RebootStep `json:"reboot,omitempty"`
	Cwd     string               `json:"cwd,omitempty"`
	User    string               `json:"user,omitempty"`
	Shell   string               `json:"shell,omitempty"`
	Timeout string               `json:"timeout,omitempty"`
	Env     map[string]string    `json:"env,omitempty"`
}

func normalizeBuildStep(plan pacafile.Plan, step pacafile.Step) (normalizedBuildStep, error) {
	secretIDs := map[string]bool{}
	for _, id := range step.Secrets {
		secretIDs[id] = true
	}
	cacheIDs := map[string]bool{}
	for _, id := range step.Caches {
		cacheIDs[id] = true
	}
	normalized := normalizedBuildStep{
		Platform:  plan.File.Spec.Platform,
		Resources: plan.File.Spec.Resources,
		Workdir:   plan.File.Spec.Build.Workdir,
		User:      plan.File.Spec.Build.User,
		Shell:     plan.File.Spec.Build.Shell,
		Network:   plan.File.Spec.Build.Network,
		Timeout:   plan.File.Spec.Build.Timeout,
		Env:       plan.File.Spec.Build.Env,
		Step: normalizedStep{
			Cwd:     step.Cwd,
			User:    step.User,
			Shell:   step.Shell,
			Timeout: step.Timeout,
			Env:     step.Env,
		},
	}
	for _, secret := range plan.File.Spec.Build.Secrets {
		if secretIDs[secret.ID] {
			normalized.Secrets = append(normalized.Secrets, secret)
		}
	}
	for _, declared := range plan.File.Spec.Build.Caches {
		if cacheIDs[declared.ID] {
			normalized.Caches = append(normalized.Caches, declared)
		}
	}
	if step.Run != nil {
		normalized.Step.Run = *step.Run
	}
	if step.Copy != nil {
		copyStep := *step.Copy
		normalized.Step.Copy = &copyStep
	}
	if step.Reboot != nil {
		rebootStep := *step.Reboot
		normalized.Step.Reboot = &rebootStep
	}
	return normalized, nil
}

// stepInputs returns the content digests that influence a step. A copied
// context tree and every secret source are included. Declared caches are
// deliberately represented by their declaration, not their mutable contents.
func stepInputs(plan pacafile.Plan, step pacafile.Step, secretSources map[string]string) ([]artifact.Digest, error) {
	var inputs []artifact.Digest
	if step.Copy != nil {
		source := step.Copy.From
		if !filepath.IsAbs(source) {
			contextDir := plan.File.Spec.Context.Dir
			if contextDir == "" {
				contextDir = "."
			}
			source = filepath.Join(contextDir, source)
		}
		digest, err := cache.TreeDigest(source)
		if err != nil {
			return nil, fmt.Errorf("digest copy source %s: %w", source, err)
		}
		inputs = append(inputs, digest)
	}
	for _, id := range step.Secrets {
		source, ok := secretSources[id]
		if !ok {
			return nil, fmt.Errorf("secret %q has no --secret source", id)
		}
		digest, err := secretFingerprint(source)
		if err != nil {
			return nil, fmt.Errorf("fingerprint secret %q: %w", id, err)
		}
		inputs = append(inputs, digest)
	}
	return inputs, nil
}

func secretFingerprint(spec string) (artifact.Digest, error) {
	switch {
	case strings.HasPrefix(spec, "env:"):
		name := strings.TrimPrefix(spec, "env:")
		value, ok := os.LookupEnv(name)
		if !ok {
			return "", fmt.Errorf("secret environment variable %s is unset", name)
		}
		return artifact.FromBytes([]byte("env\x00" + value)), nil
	case strings.HasPrefix(spec, "file:"):
		return fileFingerprint(strings.TrimPrefix(spec, "file:"))
	default:
		return fileFingerprint(spec)
	}
}

func fileFingerprint(path string) (artifact.Digest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return artifact.FromBytes(append([]byte("file\x00"), data...)), nil
}

// macBuild runs the steps for one macOS build and wires cache hits into the
// loop.
type macBuild struct {
	homeDir       string
	runName       string
	plan          pacafile.Plan
	secretTargets map[string]string
	secretSources map[string]string
	cache         *macStepCache
	exec          func(index int, step pacafile.Step) error
}

func (b *macBuild) runDir() string { return home.RunDir(b.homeDir, b.runName) }

func (b *macBuild) runStep(ctx context.Context, index int, step pacafile.Step) error {
	if b.cache == nil {
		return b.executeStep(index, step)
	}
	normalized, err := normalizeBuildStep(b.plan, step)
	if err != nil {
		return err
	}
	stepDigest, err := cache.DigestJSON(normalized)
	if err != nil {
		return fmt.Errorf("step %d digest: %w", index, err)
	}
	inputs, err := stepInputs(b.plan, step, b.secretSources)
	if err != nil {
		return fmt.Errorf("step %d inputs: %w", index, err)
	}
	cacheable := b.cache != nil && b.cache.enabled && b.cache.parentKnown && step.Cache
	if cacheable {
		entry, ok, err := b.cache.lookup(ctx, stepDigest, inputs)
		if err != nil {
			return fmt.Errorf("step %d cache lookup: %w", index, err)
		}
		if ok {
			if err := b.cache.steps.Restore(ctx, entry, b.runDir()); err != nil {
				return fmt.Errorf("step %d cache restore: %w", index, err)
			}
			b.cache.parent = entry.Snapshot
			b.cache.parentKnown = true
			fmt.Fprintf(os.Stderr, "step %d cache hit\n", index)
			return nil
		}
	}

	parent := artifact.Digest("")
	if b.cache.parentKnown {
		parent = b.cache.parent
	}
	if err := b.executeStep(index, step); err != nil {
		return err
	}

	if cacheable {
		entry, err := b.cache.save(ctx, stepDigest, inputs, b.runDir(), map[string]string{
			"pacafile": b.plan.File.Digest.String(),
			"step":     strconv.Itoa(index),
			"parent":   string(parent),
		})
		if err != nil {
			return fmt.Errorf("step %d cache save: %w", index, err)
		}
		fmt.Fprintf(os.Stderr, "step %d cache miss; saved %s\n", index, entry.Snapshot)
		return nil
	}
	if step.Copy != nil {
		b.cache.advance(stepDigest, inputs)
	} else {
		b.cache.breakChain()
	}
	return nil
}

func (b *macBuild) executeStep(index int, step pacafile.Step) error {
	if b.exec != nil {
		return b.exec(index, step)
	}
	return b.execute(index, step)
}

func (b *macBuild) execute(index int, step pacafile.Step) error {
	cleanup, err := stageSecrets(b.homeDir, b.runName, step.Secrets, b.secretTargets, b.secretSources)
	if err != nil {
		return fmt.Errorf("step %d secrets: %w", index, err)
	}
	stepErr := runBuildStep(b.homeDir, b.runName, b.plan, step, index)
	if cleanup != nil {
		if cleanupErr := cleanup(); stepErr == nil && cleanupErr != nil {
			stepErr = fmt.Errorf("step %d secret cleanup: %w", index, cleanupErr)
		}
	}
	return stepErr
}
