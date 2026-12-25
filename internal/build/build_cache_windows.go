//go:build windows

package build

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
	goruntime "runtime"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/windows"

	"rodent.software/paca/artifact"
	"rodent.software/paca/internal/cache"
	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/run"
	pacaRuntime "rodent.software/paca/internal/runtime"
	"rodent.software/paca/pacafile"
)

const (
	windowsBuildCacheVersion    = 1
	windowsBuildCacheKind       = "windows-hcs-build"
	windowsBuildCacheRecordName = "build-snapshot.json"
	windowsBuildCacheStateName  = "state.vmrs"
	windowsBuildCacheDiskName   = "disk.vhdx"
	windowsBuildCacheOwnerName  = ".owner"
	windowsBuildCacheLockName   = "lock"
)

// windowsCacheSnapshotRecord describes one immutable host-local build state
// snapshot: saved HCS memory/device state plus a differencing VHDX at that
// point. Chain is ordered from oldest to newest and includes this snapshot.
type windowsCacheSnapshotRecord struct {
	Version     int               `json:"version"`
	Kind        string            `json:"kind"`
	ID          artifact.Digest   `json:"id"`
	Parent      artifact.Digest   `json:"parent"`
	Base        artifact.Digest   `json:"base"`
	Image       string            `json:"image"`
	Fingerprint string            `json:"fingerprint"`
	Host        string            `json:"host"`
	Network     string            `json:"network"`
	CPU         int               `json:"cpu"`
	MemoryMiB   int               `json:"memoryMiB"`
	Chain       []artifact.Digest `json:"chain,omitempty"`
	CreatedAt   string            `json:"createdAt"`
	StateBytes  int64             `json:"stateBytes,omitempty"`
	DiskBytes   int64             `json:"diskBytes,omitempty"`
}

// windowsCacheProfile identifies the base image, host and topology a build
// cache snapshot is valid for.
type windowsCacheProfile struct {
	Base        artifact.Digest
	Image       string
	Fingerprint string
	Host        string
	Network     string
	CPU         int
	MemoryMiB   int
}

type windowsBuildCache struct {
	homeDir string
	root    string
	store   cache.Store
	profile windowsCacheProfile
	log     io.Writer
}

func windowsBuildCacheRoot(homeDir string) string {
	return filepath.Join(homeDir, "cache", "build", "snapshots")
}

func windowsBuildCacheSnapshotDir(root string, id artifact.Digest) string {
	return filepath.Join(root, id.Hex())
}

func (c *windowsBuildCache) diskPath(id artifact.Digest) string {
	return filepath.Join(windowsBuildCacheSnapshotDir(c.root, id), windowsBuildCacheDiskName)
}

func (c *windowsBuildCache) statePath(id artifact.Digest) string {
	return filepath.Join(windowsBuildCacheSnapshotDir(c.root, id), windowsBuildCacheStateName)
}

func newWindowsBuildCache(homeDir string, profile windowsCacheProfile, log io.Writer) (*windowsBuildCache, error) {
	store, err := cache.NewLocalStore(filepath.Join(homeDir, "cache", "build", "index"))
	if err != nil {
		return nil, err
	}
	root := windowsBuildCacheRoot(homeDir)
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, err
	}
	if log == nil {
		log = io.Discard
	}
	return &windowsBuildCache{
		homeDir: homeDir,
		root:    root,
		store:   store,
		profile: profile,
		log:     log,
	}, nil
}

func withWindowsBuildCacheLock(homeDir string, fn func() error) error {
	root := windowsBuildCacheRoot(homeDir)
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	file, err := os.OpenFile(filepath.Join(root, windowsBuildCacheLockName), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer file.Close()
	var overlapped windows.Overlapped
	if err := windows.LockFileEx(windows.Handle(file.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &overlapped); err != nil {
		return err
	}
	defer windows.UnlockFileEx(windows.Handle(file.Fd()), 0, 1, 0, &overlapped)
	return fn()
}

func windowsCachePIDAlive(pid int32) bool {
	return run.ProcessAlive(pid)
}

func windowsCacheOwnerAlive(dir string) bool {
	data, err := os.ReadFile(filepath.Join(dir, windowsBuildCacheOwnerName))
	if err != nil {
		return false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 0 {
		return false
	}
	return windowsCachePIDAlive(int32(pid))
}

func writeWindowsCacheOwner(dir string) error {
	return os.WriteFile(filepath.Join(dir, windowsBuildCacheOwnerName), []byte(strconv.Itoa(os.Getpid())+"\n"), 0o644)
}

func newWindowsCacheSnapshotID(parent artifact.Digest) (artifact.Digest, error) {
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	return artifact.FromBytes([]byte("paca-windows-build-snapshot\x00" + parent.String() + "\x00" + hex.EncodeToString(random[:]))), nil
}

func readWindowsCacheSnapshotRecord(root string, id artifact.Digest) (windowsCacheSnapshotRecord, error) {
	var record windowsCacheSnapshotRecord
	if id == "" {
		return record, errors.New("build cache snapshot has no ID")
	}
	dir := windowsBuildCacheSnapshotDir(root, id)
	data, err := os.ReadFile(filepath.Join(dir, windowsBuildCacheRecordName))
	if errors.Is(err, os.ErrNotExist) {
		return record, fmt.Errorf("build cache snapshot %s not found", id)
	}
	if err != nil {
		return record, err
	}
	if err := json.Unmarshal(data, &record); err != nil {
		return record, fmt.Errorf("decode build cache snapshot %s: %w", id, err)
	}
	if record.Version != windowsBuildCacheVersion || record.Kind != windowsBuildCacheKind {
		return record, fmt.Errorf("build cache snapshot %s has unsupported kind or version", id)
	}
	if record.ID != id {
		return record, fmt.Errorf("build cache snapshot %s names ID %s", id, record.ID)
	}
	if len(record.Chain) == 0 || record.Chain[len(record.Chain)-1] != id {
		return record, fmt.Errorf("build cache snapshot %s has an invalid chain", id)
	}
	for _, path := range []string{
		filepath.Join(dir, windowsBuildCacheStateName),
		filepath.Join(dir, windowsBuildCacheDiskName),
	} {
		info, err := os.Stat(path)
		if err != nil {
			return record, fmt.Errorf("build cache snapshot %s is incomplete: %s: %w", id, filepath.Base(path), err)
		}
		if info.IsDir() {
			return record, fmt.Errorf("build cache snapshot %s is incomplete: %s is a directory", id, filepath.Base(path))
		}
	}
	return record, nil
}

// validateChain verifies every ancestor record and disk in the physical VHDX
// chain and returns the ordered disk paths above the base image.
func (c *windowsBuildCache) validateChain(record windowsCacheSnapshotRecord) ([]string, error) {
	disks := make([]string, 0, len(record.Chain))
	for index, id := range record.Chain {
		ancestor, err := readWindowsCacheSnapshotRecord(c.root, id)
		if err != nil {
			return nil, err
		}
		if len(ancestor.Chain) != index+1 {
			return nil, fmt.Errorf("build cache snapshot %s has a mismatched parent chain", record.ID)
		}
		for position := 0; position <= index; position++ {
			if ancestor.Chain[position] != record.Chain[position] {
				return nil, fmt.Errorf("build cache snapshot %s has a mismatched parent chain", record.ID)
			}
		}
		disks = append(disks, c.diskPath(id))
	}
	return disks, nil
}

func (c *windowsBuildCache) validateProfile(record windowsCacheSnapshotRecord) error {
	if record.Base != c.profile.Base || record.Image != c.profile.Image {
		return fmt.Errorf("build cache snapshot %s was created from a different base image", record.ID)
	}
	if record.Fingerprint != c.profile.Fingerprint || record.Host != c.profile.Host {
		return fmt.Errorf("build cache snapshot %s does not match the current image or host", record.ID)
	}
	if record.Network != "none" || c.profile.Network != "" && c.profile.Network != "none" {
		return fmt.Errorf("build cache snapshot %s has an unsupported network profile", record.ID)
	}
	if record.CPU != c.profile.CPU || record.MemoryMiB != c.profile.MemoryMiB {
		return fmt.Errorf("build cache snapshot %s does not match the current CPU or memory profile", record.ID)
	}
	return nil
}

// validateForRestore validates a cache entry's snapshot against the expected
// parent key and current profile. Corrupt, missing or stale entries are safe to
// treat as cache misses.
func (c *windowsBuildCache) validateForRestore(id artifact.Digest, expectedParent artifact.Digest) (windowsCacheSnapshotRecord, error) {
	record, err := readWindowsCacheSnapshotRecord(c.root, id)
	if err != nil {
		return record, err
	}
	if err := c.validateProfile(record); err != nil {
		return record, err
	}
	if expectedParent != "" && record.Parent != expectedParent {
		return record, fmt.Errorf("build cache snapshot %s parent does not match the step key", id)
	}
	if _, err := c.validateChain(record); err != nil {
		return record, err
	}
	return record, nil
}

// cleanupWindowsBuildCache removes dead staging directories, corrupt cache
// index entries and unreferenced finalized snapshots. Referenced snapshots and
// snapshots owned by a live build process are kept.
func CleanupWindowsBuildCache(homeDir string, dryRun bool) error {
	root := windowsBuildCacheRoot(homeDir)
	if _, err := os.Stat(root); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	return withWindowsBuildCacheLock(homeDir, func() error {
		entries, err := os.ReadDir(root)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if !entry.IsDir() || !strings.HasPrefix(entry.Name(), ".tmp-") {
				continue
			}
			dir := filepath.Join(root, entry.Name())
			if windowsCacheOwnerAlive(dir) {
				continue
			}
			if dryRun {
				fmt.Printf("would remove cache snapshot staging %s\n", entry.Name())
				continue
			}
			if err := os.RemoveAll(dir); err != nil {
				return err
			}
		}

		referenced := map[string]bool{}
		indexDir := filepath.Join(homeDir, "cache", "build", "index", "keys")
		keyEntries, err := os.ReadDir(indexDir)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		for _, entry := range keyEntries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
				continue
			}
			path := filepath.Join(indexDir, entry.Name())
			data, readErr := os.ReadFile(path)
			var stored cache.Entry
			parseErr := json.Unmarshal(data, &stored)
			var id artifact.Digest
			if readErr == nil && parseErr == nil {
				if parsed, err := artifact.ParseDigest(string(stored.Snapshot)); err == nil {
					id = parsed
				}
			}
			valid := id != ""
			var record windowsCacheSnapshotRecord
			if valid {
				record, readErr = readWindowsCacheSnapshotRecord(root, id)
				valid = readErr == nil
			}
			if valid {
				for _, chainID := range record.Chain {
					if _, err := readWindowsCacheSnapshotRecord(root, chainID); err != nil {
						valid = false
						break
					}
				}
			}
			if !valid {
				if dryRun {
					fmt.Printf("would remove stale cache entry %s\n", entry.Name())
					continue
				}
				if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
					return err
				}
				continue
			}
			for _, chainID := range record.Chain {
				referenced[chainID.Hex()] = true
			}
		}

		// Live runs may temporarily reference snapshots that are not indexed
		// yet, such as a dirty-state parent or a snapshot being committed.
		if states, err := run.List(home.Runs(homeDir)); err == nil {
			for _, state := range states {
				if !state.IsAlive() {
					continue
				}
				paths := append([]string(nil), state.SnapshotDisks...)
				if state.SnapshotStatePath != "" {
					paths = append(paths, state.SnapshotStatePath)
				}
				for _, path := range paths {
					clean := filepath.Clean(path)
					relative, err := filepath.Rel(root, filepath.Dir(clean))
					if err != nil || strings.HasPrefix(relative, "..") || strings.ContainsAny(relative, `\/`) {
						continue
					}
					referenced[strings.ToLower(relative)] = true
				}
			}
		}

		// Committed or prepared images may keep a differencing chain through one
		// or more build-cache snapshots. Keep those parents until the image is
		// removed or replaced.
		if images, err := image.List(homeDir); err == nil {
			for _, img := range images {
				for _, parent := range img.Chain.Parents {
					clean := filepath.Clean(parent)
					relative, relErr := filepath.Rel(root, filepath.Dir(clean))
					if relErr != nil || relative == "." || strings.HasPrefix(relative, "..") || strings.ContainsAny(relative, `\/`) {
						continue
					}
					referenced[strings.ToLower(relative)] = true
				}
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}

		entries, err = os.ReadDir(root)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
				continue
			}
			if referenced[strings.ToLower(entry.Name())] {
				continue
			}
			dir := filepath.Join(root, entry.Name())
			if windowsCacheOwnerAlive(dir) {
				continue
			}
			if dryRun {
				fmt.Printf("would remove cache snapshot %s\n", entry.Name())
				continue
			}
			if err := os.RemoveAll(dir); err != nil {
				return err
			}
		}
		return nil
	})
}

func windowsStepKey(parent artifact.Digest, step pacafile.Step, plan pacafile.Plan, secretSources map[string]string, homeDirs ...string) (cache.Key, error) {
	normalized, err := normalizeBuildStep(plan, step)
	if err != nil {
		return cache.Key{}, err
	}
	stepDigest, err := cache.DigestJSON(normalized)
	if err != nil {
		return cache.Key{}, err
	}
	inputs, err := stepInputs(plan, step, secretSources, homeDirs...)
	if err != nil {
		return cache.Key{}, err
	}
	arch := plan.Platform.Arch
	if arch == "" {
		arch = goruntime.GOARCH
	}
	return cache.Key{
		Parent:   parent,
		Step:     stepDigest,
		Platform: "windows/" + arch,
		Builder:  windowsBuilderVersion,
		Inputs:   inputs,
	}, nil
}

func (b *windowsBuild) logWriter() io.Writer {
	if b.log != nil {
		return b.log
	}
	return io.Discard
}

func (b *windowsBuild) configError(format string, args ...any) {
	fmt.Fprintf(b.logWriter(), format, args...)
}

func windowsStepStateDigest(parent artifact.Digest, step pacafile.Step, plan pacafile.Plan, secretSources map[string]string, homeDirs ...string) (artifact.Digest, error) {
	key, err := windowsStepKey(parent, step, plan, secretSources, homeDirs...)
	if err != nil {
		return "", err
	}
	return key.Digest()
}

func (b *windowsBuild) runSteps(ctx context.Context) error {
	log := b.logWriter()
	started := b.buildStart
	if started.IsZero() {
		started = time.Now()
	}
	totalSteps := len(b.plan.File.Build.Steps)
	cacheHits := 0
	executed := 0
	for index, step := range b.plan.File.Build.Steps {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("build cancelled: %w", err)
		}
		total := stepTotal(b.plan, index)
		stepStart := logStepStart(log, b.plan, index, step)
		cacheable := b.cache != nil && step.Cache && len(step.Secrets) == 0 && len(step.Caches) == 0 && b.network == "none"
		if b.cache != nil && step.Cache && !cacheable {
			switch {
			case len(step.Secrets) > 0 || len(step.Caches) > 0:
				logStepCacheDisabled(log, index, total, "for a step with secrets or cache mounts")
			case b.network != "none":
				logStepCacheDisabled(log, index, total, "for build.network "+b.network)
			}
		}
		var key cache.Key
		if cacheable {
			var err error
			key, err = windowsStepKey(b.parent, step, b.plan, b.secretSources, b.homeDir)
			if err != nil {
				fmt.Fprintf(log, "    %s: cache key: %v\n", stepPrefix(index, total), err)
				cacheable = false
			}
		}
		if cacheable {
			entry, hit, err := b.cache.store.Lookup(ctx, key)
			if err != nil {
				fmt.Fprintf(log, "    %s: cache lookup: %v\n", stepPrefix(index, total), err)
			} else if hit {
				var record windowsCacheSnapshotRecord
				record, err = b.cache.validateForRestore(entry.Snapshot, key.Parent)
				if err == nil {
					if err := b.discard(ctx); err != nil {
						return fmt.Errorf("%s cache hit cleanup: %w", stepPrefix(index, total), err)
					}
					b.parent = record.ID
					b.parentSnapshot = &record
					b.dirty = false
					cacheHits++
					logStepCacheHit(log, index, total, record.ID)
					continue
				}
				fmt.Fprintf(log, "    %s: cache lookup: %v\n", stepPrefix(index, total), err)
			}
			logStepCacheMiss(log, index, total)
		}
		if err := b.ensure(ctx); err != nil {
			return err
		}
		if err := b.execute(ctx, index, step); err != nil {
			return err
		}
		executed++
		if !cacheable {
			if err := b.advanceUncached(step); err != nil {
				return fmt.Errorf("%s state key: %w", stepPrefix(index, total), err)
			}
			b.dirty = true
			logStepDone(log, index, total, time.Since(stepStart))
			continue
		}
		record, err := b.capture(ctx, key.Parent)
		if err != nil {
			if !b.runActive {
				return fmt.Errorf("%s cache save: %w", stepPrefix(index, total), err)
			}
			fmt.Fprintf(log, "    %s: cache save: %v\n", stepPrefix(index, total), err)
			if advanceErr := b.advanceUncached(step); advanceErr != nil {
				return fmt.Errorf("%s state key: %w", stepPrefix(index, total), advanceErr)
			}
			b.dirty = true
			logStepDone(log, index, total, time.Since(stepStart))
			continue
		}
		entry := cache.Entry{
			Snapshot: record.ID,
			Metadata: map[string]string{
				"pacafile": b.plan.File.Digest.String(),
				"step":     strconv.Itoa(index),
				"parent":   key.Parent.String(),
			},
		}
		if err := b.cache.store.Put(ctx, key, entry); err != nil {
			fmt.Fprintf(log, "    %s: cache save: %v\n", stepPrefix(index, total), err)
		} else {
			logStepCached(log, index, total, record.ID)
		}
		b.parent = record.ID
		b.parentSnapshot = &record
		b.dirty = false
		logStepDone(log, index, total, time.Since(stepStart))
	}
	logBuildSummary(log, totalSteps, cacheHits, executed, time.Since(started))
	return nil
}

func (b *windowsBuild) advanceUncached(step pacafile.Step) error {
	next, err := windowsStepStateDigest(b.parent, step, b.plan, b.secretSources, b.homeDir)
	if err != nil {
		b.configError("paca: state key: %v\n", err)
		random, randomErr := newWindowsCacheSnapshotID(b.parent)
		if randomErr != nil {
			return err
		}
		b.parent = random
		return nil
	}
	b.parent = next
	return nil
}

func (b *windowsBuild) discard(ctx context.Context) error {
	if b.discardRunFunc != nil {
		return b.discardRunFunc(ctx)
	}
	if !b.runActive {
		return nil
	}
	if err := pacaRuntime.Remove(b.homeDir, b.runName, true); err != nil {
		return err
	}
	b.runActive = false
	return nil
}

func (b *windowsBuild) ensure(ctx context.Context) error {
	if b.ensureRunFunc != nil {
		return b.ensureRunFunc(ctx)
	}
	return b.ensureWindowsRun(ctx)
}

func (b *windowsBuild) execute(ctx context.Context, index int, step pacafile.Step) error {
	if b.executeStepFunc != nil {
		return b.executeStepFunc(index, step)
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("build cancelled: %w", err)
	}
	return b.executeStep(index, step)
}

func (b *windowsBuild) capture(ctx context.Context, parent artifact.Digest) (windowsCacheSnapshotRecord, error) {
	if b.captureSnapshotFunc != nil {
		return b.captureSnapshotFunc(ctx, parent)
	}
	return b.captureWindowsSnapshot(ctx, parent)
}

func (b *windowsBuild) ensureWindowsRun(ctx context.Context) error {
	if b.runActive {
		return nil
	}
	options := pacaRuntime.CreateOptions{
		Name:          b.runName,
		Network:       b.network,
		NoImagePolicy: true,
		CPUCount:      b.cpu,
		MemoryMiB:     b.memoryMiB,
		VTPM:          b.vtpm,
		WatchParent:   true,
		Secrets:       b.secretSpecs,
	}
	if b.parentSnapshot != nil {
		if b.cache == nil {
			return errors.New("build cache snapshot is set while caching is disabled")
		}
		disks, err := b.cache.validateChain(*b.parentSnapshot)
		if err != nil {
			return fmt.Errorf("restore build cache snapshot: %w", err)
		}
		if err := b.cache.validateProfile(*b.parentSnapshot); err != nil {
			return fmt.Errorf("restore build cache snapshot: %w", err)
		}
		options.Network = "none"
		options.SnapshotDiskPath = b.cache.diskPath(b.parentSnapshot.ID)
		options.SnapshotStatePath = b.cache.statePath(b.parentSnapshot.ID)
		options.SnapshotDisks = disks
		b.configError("paca: restoring build cache snapshot %s\n", b.parentSnapshot.ID)
	}
	if _, err := pacaRuntime.Create(b.homeDir, b.baseName, options); err != nil {
		return err
	}
	b.runActive = true
	return nil
}

func (b *windowsBuild) captureWindowsSnapshot(ctx context.Context, parent artifact.Digest) (windowsCacheSnapshotRecord, error) {
	if b.cache == nil {
		return windowsCacheSnapshotRecord{}, errors.New("build cache is not enabled")
	}
	if !b.runActive {
		return windowsCacheSnapshotRecord{}, errors.New("no active build run")
	}
	if err := ctx.Err(); err != nil {
		return windowsCacheSnapshotRecord{}, fmt.Errorf("build cancelled: %w", err)
	}
	id, err := newWindowsCacheSnapshotID(parent)
	if err != nil {
		return windowsCacheSnapshotRecord{}, err
	}
	if err := os.MkdirAll(b.cache.root, 0o755); err != nil {
		return windowsCacheSnapshotRecord{}, err
	}
	staging, err := os.MkdirTemp(b.cache.root, ".tmp-"+id.Hex()[:12]+"-")
	if err != nil {
		return windowsCacheSnapshotRecord{}, err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(staging)
		}
	}()
	if err := writeWindowsCacheOwner(staging); err != nil {
		return windowsCacheSnapshotRecord{}, err
	}
	statePath := filepath.Join(staging, windowsBuildCacheStateName)
	if err := pacaRuntime.SnapshotRun(b.homeDir, b.runName, statePath); err != nil {
		if latest, loadErr := run.Load(home.RunDir(b.homeDir, b.runName)); loadErr != nil || !latest.IsAlive() {
			b.runActive = false
		}
		return windowsCacheSnapshotRecord{}, err
	}
	b.runActive = false
	runDir := home.RunDir(b.homeDir, b.runName)
	diskTarget := filepath.Join(staging, windowsBuildCacheDiskName)
	if err := os.Rename(filepath.Join(runDir, "disk.vhdx"), diskTarget); err != nil {
		return windowsCacheSnapshotRecord{}, fmt.Errorf("move run disk into cache snapshot: %w", err)
	}
	if err := os.RemoveAll(runDir); err != nil {
		return windowsCacheSnapshotRecord{}, err
	}
	var chain []artifact.Digest
	if b.parentSnapshot != nil {
		chain = append(chain, b.parentSnapshot.Chain...)
	}
	chain = append(chain, id)
	record := windowsCacheSnapshotRecord{
		Version:     windowsBuildCacheVersion,
		Kind:        windowsBuildCacheKind,
		ID:          id,
		Parent:      parent,
		Base:        b.cache.profile.Base,
		Image:       b.cache.profile.Image,
		Fingerprint: b.cache.profile.Fingerprint,
		Host:        b.cache.profile.Host,
		Network:     "none",
		CPU:         b.cache.profile.CPU,
		MemoryMiB:   b.cache.profile.MemoryMiB,
		Chain:       chain,
		CreatedAt:   run.CreatedAtNow(),
	}
	if info, err := os.Stat(statePath); err == nil {
		record.StateBytes = info.Size()
	}
	if info, err := os.Stat(diskTarget); err == nil {
		record.DiskBytes = info.Size()
	}
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return windowsCacheSnapshotRecord{}, err
	}
	if err := os.WriteFile(filepath.Join(staging, windowsBuildCacheRecordName), data, 0o644); err != nil {
		return windowsCacheSnapshotRecord{}, err
	}
	finalDir := windowsBuildCacheSnapshotDir(b.cache.root, id)
	err = withWindowsBuildCacheLock(b.homeDir, func() error {
		if _, statErr := os.Stat(finalDir); statErr == nil {
			return fmt.Errorf("build cache snapshot %s already exists", id)
		} else if !errors.Is(statErr, os.ErrNotExist) {
			return statErr
		}
		return os.Rename(staging, finalDir)
	})
	if err != nil {
		return windowsCacheSnapshotRecord{}, err
	}
	cleanup = false
	return record, nil
}
