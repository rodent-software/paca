//go:build windows

package build

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"rodent.software/paca/artifact"
	"rodent.software/paca/internal/cache"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/pacafile"
)

func testWindowsCache(t *testing.T, homeDir, contextDir string) *windowsBuildCache {
	t.Helper()
	cache, err := newWindowsBuildCache(homeDir, windowsCacheProfile{
		Base:        artifact.FromBytes([]byte("base")),
		Image:       ".paca-base",
		Fingerprint: "fingerprint",
		Host:        "windows\x00test",
		Network:     "none",
		CPU:         2,
		MemoryMiB:   2048,
	}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	return cache
}

func writeTestWindowsCacheSnapshot(t *testing.T, c *windowsBuildCache, parent artifact.Digest, chain []artifact.Digest, disk string) windowsCacheSnapshotRecord {
	t.Helper()
	id, err := newWindowsCacheSnapshotID(parent)
	if err != nil {
		t.Fatal(err)
	}
	if len(chain) == 0 {
		chain = []artifact.Digest{id}
	} else {
		chain = append(append([]artifact.Digest(nil), chain...), id)
	}
	record := windowsCacheSnapshotRecord{
		Version:     windowsBuildCacheVersion,
		Kind:        windowsBuildCacheKind,
		ID:          id,
		Parent:      parent,
		Base:        c.profile.Base,
		Image:       c.profile.Image,
		Fingerprint: c.profile.Fingerprint,
		Host:        c.profile.Host,
		Network:     "none",
		CPU:         c.profile.CPU,
		MemoryMiB:   c.profile.MemoryMiB,
		Chain:       chain,
		CreatedAt:   "2026-01-01T00:00:00Z",
	}
	dir := windowsBuildCacheSnapshotDir(c.root, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, windowsBuildCacheStateName), []byte("state-"+id.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, windowsBuildCacheDiskName), []byte(disk), 0o644); err != nil {
		t.Fatal(err)
	}
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, windowsBuildCacheRecordName), data, 0o644); err != nil {
		t.Fatal(err)
	}
	return record
}

func testWindowsBuildWithCache(homeDir string, cache *windowsBuildCache, steps []pacafile.Step, network string, execute, ensure, capture *int, captureFn func(*windowsBuild, context.Context, artifact.Digest) (windowsCacheSnapshotRecord, error)) *windowsBuild {
	plan := windowsPlan(steps)
	plan.File.Context.Dir = homeDir
	parent := artifact.FromBytes([]byte("base"))
	if cache != nil {
		parent = cache.profile.Base
	}
	build := &windowsBuild{
		homeDir:   homeDir,
		runName:   "build-test",
		baseName:  ".paca-base",
		plan:      plan,
		log:       io.Discard,
		cpu:       2,
		memoryMiB: 2048,
		network:   network,
		cache:     cache,
		parent:    parent,
	}
	build.ensureRunFunc = func(context.Context) error {
		*ensure++
		build.runActive = true
		return nil
	}
	build.executeStepFunc = func(int, pacafile.Step) error {
		*execute++
		return nil
	}
	if capture != nil {
		build.captureSnapshotFunc = func(ctx context.Context, parent artifact.Digest) (windowsCacheSnapshotRecord, error) {
			*capture++
			if captureFn == nil {
				return windowsCacheSnapshotRecord{}, os.ErrInvalid
			}
			record, err := captureFn(build, ctx, parent)
			if err == nil {
				build.runActive = false
			}
			return record, err
		}
	}
	return build
}

func TestWindowsStepKeyChangesWithContextStepAndBase(t *testing.T) {
	contextDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(contextDir, "input.txt"), []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	plan := windowsPlan([]pacafile.Step{{Copy: &pacafile.CopyStep{From: "input.txt", To: `C:\input.txt`}}})
	plan.File.Context.Dir = contextDir
	step := plan.File.Build.Steps[0]
	parent := artifact.FromBytes([]byte("parent"))
	first, err := windowsStepKey(parent, step, plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	again, err := windowsStepKey(parent, step, plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	firstDigest, _ := first.Digest()
	againDigest, _ := again.Digest()
	if firstDigest != againDigest {
		t.Fatal("step key is not deterministic")
	}

	if err := os.WriteFile(filepath.Join(contextDir, "input.txt"), []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	changedContext, err := windowsStepKey(parent, step, plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	changedContextDigest, _ := changedContext.Digest()
	if changedContextDigest == firstDigest {
		t.Fatal("context change did not change the Windows cache key")
	}

	changedStep := step
	changedStep.Copy = &pacafile.CopyStep{From: "input.txt", To: `C:\other.txt`}
	stepDigest, err := windowsStepKey(parent, changedStep, plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	stepDigestValue, _ := stepDigest.Digest()
	if stepDigestValue == changedContextDigest {
		t.Fatal("step change did not change the Windows cache key")
	}

	changedBase, err := windowsStepKey(artifact.FromBytes([]byte("other-base")), step, plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	changedBaseDigest, _ := changedBase.Digest()
	if changedBaseDigest == changedContextDigest {
		t.Fatal("base change did not change the Windows cache key")
	}

	cached := step
	cached.Cache = true
	uncached := step
	uncached.Cache = false
	cachedKey, err := windowsStepKey(parent, cached, plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	uncachedKey, err := windowsStepKey(parent, uncached, plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	cachedDigest, _ := cachedKey.Digest()
	uncachedDigest, _ := uncachedKey.Digest()
	if cachedDigest != uncachedDigest {
		t.Fatal("cache flag changed the Windows cache key")
	}
}

func TestWindowsBuildCacheInvalidation(t *testing.T) {
	homeDir := t.TempDir()
	c := testWindowsCache(t, homeDir, t.TempDir())
	parent := c.profile.Base
	record := writeTestWindowsCacheSnapshot(t, c, parent, nil, "disk")
	if validated, err := c.validateForRestore(record.ID, parent); err != nil || validated.ID != record.ID {
		t.Fatalf("valid snapshot rejected: %+v, %v", validated, err)
	}
	if _, err := c.validateForRestore(record.ID, artifact.FromBytes([]byte("other-parent"))); err == nil {
		t.Fatal("snapshot accepted under a different parent key")
	}

	for name, mutate := range map[string]func(*windowsBuildCache) error{
		"base": func(c *windowsBuildCache) error {
			c.profile.Base = artifact.FromBytes([]byte("new-base"))
			return nil
		},
		"fingerprint": func(c *windowsBuildCache) error {
			c.profile.Fingerprint = "changed"
			return nil
		},
		"host": func(c *windowsBuildCache) error {
			c.profile.Host = "windows\x00other"
			return nil
		},
		"cpu": func(c *windowsBuildCache) error {
			c.profile.CPU = 4
			return nil
		},
		"memory": func(c *windowsBuildCache) error {
			c.profile.MemoryMiB = 4096
			return nil
		},
	} {
		cloned := *c
		if err := mutate(&cloned); err != nil {
			t.Fatal(err)
		}
		if _, err := cloned.validateForRestore(record.ID, parent); err == nil {
			t.Fatalf("%s change was accepted", name)
		}
	}

	if err := os.Remove(filepath.Join(windowsBuildCacheSnapshotDir(c.root, record.ID), windowsBuildCacheStateName)); err != nil {
		t.Fatal(err)
	}
	if _, err := c.validateForRestore(record.ID, parent); err == nil || !strings.Contains(err.Error(), "incomplete") {
		t.Fatalf("missing state error = %v", err)
	}

	first := writeTestWindowsCacheSnapshot(t, c, parent, nil, "disk1")
	second := writeTestWindowsCacheSnapshot(t, c, first.ID, []artifact.Digest{first.ID}, "disk2")
	if _, err := c.validateForRestore(second.ID, first.ID); err != nil {
		t.Fatalf("chain rejected: %v", err)
	}
	if err := os.RemoveAll(windowsBuildCacheSnapshotDir(c.root, first.ID)); err != nil {
		t.Fatal(err)
	}
	if _, err := c.validateForRestore(second.ID, first.ID); err == nil {
		t.Fatal("snapshot with a missing ancestor was accepted")
	}

	corruptID := artifact.FromBytes([]byte("corrupt"))
	corruptDir := windowsBuildCacheSnapshotDir(c.root, corruptID)
	if err := os.MkdirAll(corruptDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(corruptDir, windowsBuildCacheRecordName), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := c.validateForRestore(corruptID, parent); err == nil {
		t.Fatal("corrupt snapshot record was accepted")
	}
}

func TestWindowsBuildCacheMissThenHitSkipsStep(t *testing.T) {
	ctx := context.Background()
	homeDir := t.TempDir()
	c := testWindowsCache(t, homeDir, homeDir)
	plan := windowsPlan([]pacafile.Step{
		{Run: stringPointer("one"), Cache: true},
		{Run: stringPointer("two"), Cache: true},
	})
	_ = plan

	firstExec, firstEnsure, firstCapture := 0, 0, 0
	first := testWindowsBuildWithCache(homeDir, c, plan.File.Build.Steps, "none", &firstExec, &firstEnsure, &firstCapture, func(b *windowsBuild, _ context.Context, parent artifact.Digest) (windowsCacheSnapshotRecord, error) {
		var chain []artifact.Digest
		if b.parentSnapshot != nil {
			chain = append(chain, b.parentSnapshot.Chain...)
		}
		return writeTestWindowsCacheSnapshot(t, b.cache, parent, chain, "disk"), nil
	})
	var log strings.Builder
	first.log = &log
	if err := first.runSteps(ctx); err != nil {
		t.Fatal(err)
	}
	if firstExec != 2 || firstEnsure != 2 || firstCapture != 2 {
		t.Fatalf("first build exec=%d ensure=%d capture=%d", firstExec, firstEnsure, firstCapture)
	}
	if !strings.Contains(log.String(), "cached") {
		t.Fatalf("first build log = %s", log.String())
	}
	if first.parentSnapshot == nil {
		t.Fatal("first build did not record a final snapshot")
	}

	secondCache, err := newWindowsBuildCache(homeDir, c.profile, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	secondExec, secondEnsure, secondCapture := 0, 0, 0
	second := testWindowsBuildWithCache(homeDir, secondCache, plan.File.Build.Steps, "none", &secondExec, &secondEnsure, &secondCapture, func(b *windowsBuild, _ context.Context, parent artifact.Digest) (windowsCacheSnapshotRecord, error) {
		return windowsCacheSnapshotRecord{}, os.ErrInvalid
	})
	log.Reset()
	second.log = &log
	if err := second.runSteps(ctx); err != nil {
		t.Fatal(err)
	}
	if secondExec != 0 || secondEnsure != 0 || secondCapture != 0 {
		t.Fatalf("cache hit executed work: exec=%d ensure=%d capture=%d", secondExec, secondEnsure, secondCapture)
	}
	if strings.Count(log.String(), ": cache hit") != 2 {
		t.Fatalf("second build log = %s", log.String())
	}
	if second.parent != first.parentSnapshot.ID || second.parentSnapshot == nil || second.parentSnapshot.ID != first.parentSnapshot.ID {
		t.Fatalf("second parent = %s, want %s", second.parent, first.parentSnapshot.ID)
	}
}

func TestWindowsBuildCacheChangedInputsMiss(t *testing.T) {
	ctx := context.Background()
	homeDir := t.TempDir()
	contextDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(contextDir, "input.txt"), []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	plan := windowsPlan([]pacafile.Step{{
		Copy:  &pacafile.CopyStep{From: "input.txt", To: `C:\input.txt`},
		Cache: true,
	}})
	plan.File.Context.Dir = contextDir
	c := testWindowsCache(t, homeDir, contextDir)

	executions, ensures, captures := 0, 0, 0
	capture := func(b *windowsBuild, _ context.Context, parent artifact.Digest) (windowsCacheSnapshotRecord, error) {
		var chain []artifact.Digest
		if b.parentSnapshot != nil {
			chain = append(chain, b.parentSnapshot.Chain...)
		}
		return writeTestWindowsCacheSnapshot(t, b.cache, parent, chain, "disk"), nil
	}
	build := testWindowsBuildWithCache(homeDir, c, plan.File.Build.Steps, "none", &executions, &ensures, &captures, capture)
	build.plan = plan
	if err := build.runSteps(ctx); err != nil {
		t.Fatal(err)
	}
	if executions != 1 {
		t.Fatalf("initial executions = %d", executions)
	}

	if err := os.WriteFile(filepath.Join(contextDir, "input.txt"), []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	build2 := testWindowsBuildWithCache(homeDir, c, plan.File.Build.Steps, "none", &executions, &ensures, &captures, capture)
	build2.plan = plan
	if err := build2.runSteps(ctx); err != nil {
		t.Fatal(err)
	}
	if executions != 2 {
		t.Fatalf("context change did not rebuild: executions = %d", executions)
	}

	stepPlan := windowsPlan([]pacafile.Step{{
		Copy:  &pacafile.CopyStep{From: "input.txt", To: `C:\changed.txt`},
		Cache: true,
	}})
	stepPlan.File.Context.Dir = contextDir
	build3 := testWindowsBuildWithCache(homeDir, c, stepPlan.File.Build.Steps, "none", &executions, &ensures, &captures, capture)
	build3.plan = stepPlan
	if err := build3.runSteps(ctx); err != nil {
		t.Fatal(err)
	}
	if executions != 3 {
		t.Fatalf("step change did not rebuild: executions = %d", executions)
	}

	otherProfile := c.profile
	otherProfile.Base = artifact.FromBytes([]byte("new-base"))
	newBaseCache, err := newWindowsBuildCache(homeDir, otherProfile, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	build4 := testWindowsBuildWithCache(homeDir, newBaseCache, stepPlan.File.Build.Steps, "none", &executions, &ensures, &captures, capture)
	build4.plan = stepPlan
	if err := build4.runSteps(ctx); err != nil {
		t.Fatal(err)
	}
	if executions != 4 {
		t.Fatalf("base change did not rebuild: executions = %d", executions)
	}
}

func TestWindowsBuildCacheNoCacheExecutesEveryTime(t *testing.T) {
	ctx := context.Background()
	homeDir := t.TempDir()
	steps := []pacafile.Step{{Run: stringPointer("one"), Cache: true}}
	executions, ensures, captures := 0, 0, 0
	for run := 0; run < 2; run++ {
		build := testWindowsBuildWithCache(homeDir, nil, steps, "none", &executions, &ensures, &captures, nil)
		if err := build.runSteps(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if executions != 2 || ensures != 2 || captures != 0 {
		t.Fatalf("--no-cache run: exec=%d ensure=%d capture=%d", executions, ensures, captures)
	}
	if _, err := os.Stat(filepath.Join(homeDir, "cache", "build", "index", "keys")); !os.IsNotExist(err) {
		t.Fatalf("--no-cache wrote cache index: %v", err)
	}
}

func TestWindowsBuildCacheDirtySnapshotsAndSkipsSecretsAndCaches(t *testing.T) {
	for name, step := range map[string]pacafile.Step{
		"secret": {Run: stringPointer("secret"), Cache: true, Secrets: []string{"token"}},
		"cache":  {Run: stringPointer("cache"), Cache: true, Caches: []string{"deps"}},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			homeDir := t.TempDir()
			c := testWindowsCache(t, homeDir, homeDir)
			plan := windowsPlan([]pacafile.Step{
				step,
				{Run: stringPointer("later"), Cache: true},
			})
			plan.File.Build.Secrets = []pacafile.Secret{{ID: "token", Target: `C:\token`}}
			plan.File.Build.Caches = []pacafile.Cache{{ID: "deps", Target: `C:\deps`}}
			t.Setenv("PACA_CACHE_TEST_TOKEN", "secret-value")
			executions, ensures, captures := 0, 0, 0
			build := testWindowsBuildWithCache(homeDir, c, plan.File.Build.Steps, "none", &executions, &ensures, &captures, func(b *windowsBuild, _ context.Context, parent artifact.Digest) (windowsCacheSnapshotRecord, error) {
				var chain []artifact.Digest
				if b.parentSnapshot != nil {
					chain = append(chain, b.parentSnapshot.Chain...)
				}
				return writeTestWindowsCacheSnapshot(t, b.cache, parent, chain, "disk"), nil
			})
			build.plan = plan
			build.secretSources = map[string]string{"token": "env:PACA_CACHE_TEST_TOKEN"}
			var log strings.Builder
			build.log = &log
			if err := build.runSteps(ctx); err != nil {
				t.Fatal(err)
			}
			if executions != 2 || captures != 1 {
				t.Fatalf("exec=%d capture=%d, want 2 and 1", executions, captures)
			}
			if !strings.Contains(log.String(), "caching disabled for a step with secrets or cache mounts") {
				t.Fatalf("log = %s", log.String())
			}
			if strings.Contains(log.String(), "cached") == false {
				t.Fatalf("later cacheable step was not cached: %s", log.String())
			}
			entries, err := os.ReadDir(filepath.Join(homeDir, "cache", "build", "index", "keys"))
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 1 {
				t.Fatalf("cache entries = %d, want only the later step", len(entries))
			}
			if build.parentSnapshot == nil || len(build.parentSnapshot.Chain) != 1 {
				t.Fatalf("final chain = %+v", build.parentSnapshot)
			}
		})
	}
}

func TestWindowsBuildCacheDisabledForNAT(t *testing.T) {
	ctx := context.Background()
	homeDir := t.TempDir()
	c := testWindowsCache(t, homeDir, homeDir)
	steps := []pacafile.Step{{Run: stringPointer("one"), Cache: true}}
	executions, ensures, captures := 0, 0, 0
	build := testWindowsBuildWithCache(homeDir, c, steps, "nat", &executions, &ensures, &captures, func(b *windowsBuild, _ context.Context, parent artifact.Digest) (windowsCacheSnapshotRecord, error) {
		return windowsCacheSnapshotRecord{}, os.ErrInvalid
	})
	var log strings.Builder
	build.log = &log
	if err := build.runSteps(ctx); err != nil {
		t.Fatal(err)
	}
	if executions != 1 || captures != 0 {
		t.Fatalf("nat build exec=%d capture=%d", executions, captures)
	}
	if !strings.Contains(log.String(), "caching disabled for build.network nat") {
		t.Fatalf("nat log = %s", log.String())
	}
}

func TestCleanupWindowsBuildCache(t *testing.T) {
	ctx := context.Background()
	homeDir := t.TempDir()
	c := testWindowsCache(t, homeDir, homeDir)
	plan := windowsPlan([]pacafile.Step{{Run: stringPointer("one"), Cache: true}})
	key, err := windowsStepKey(c.profile.Base, plan.File.Build.Steps[0], plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	referenced := writeTestWindowsCacheSnapshot(t, c, c.profile.Base, nil, "referenced")
	if err := c.store.Put(ctx, key, cache.Entry{Snapshot: referenced.ID}); err != nil {
		t.Fatal(err)
	}
	imageParent := writeTestWindowsCacheSnapshot(t, c, c.profile.Base, nil, "image-parent")
	imageDir := filepath.Join(homeDir, "vms", "chain-image")
	if err := os.MkdirAll(imageDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(imageDir, "config.json"), []byte(`{"os":"windows","arch":"amd64","boot":"disk","diskFormat":"vhdx"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(imageDir, "disk.vhdx"), []byte("child"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := image.WriteDiskChain(imageDir, image.DiskChain{Version: image.DiskChainVersion, Parents: []string{filepath.Join(windowsBuildCacheSnapshotDir(c.root, imageParent.ID), windowsBuildCacheDiskName)}}); err != nil {
		t.Fatal(err)
	}
	deadFinal := writeTestWindowsCacheSnapshot(t, c, c.profile.Base, nil, "dead")
	deadFinalDir := windowsBuildCacheSnapshotDir(c.root, deadFinal.ID)
	if err := writeWindowsCacheOwner(deadFinalDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(deadFinalDir, windowsBuildCacheOwnerName), []byte("999999999\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	noOwner := writeTestWindowsCacheSnapshot(t, c, c.profile.Base, nil, "no-owner")
	deadStaging := filepath.Join(c.root, ".tmp-dead-1")
	liveStaging := filepath.Join(c.root, ".tmp-live-1")
	for _, dir := range []string{deadStaging, liveStaging} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(deadStaging, windowsBuildCacheOwnerName), []byte("999999999\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(liveStaging, windowsBuildCacheOwnerName), []byte(strconv.Itoa(os.Getpid())+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	missingParent := writeTestWindowsCacheSnapshot(t, c, artifact.FromBytes([]byte("unindexed")), nil, "missing-parent")
	staleKey, err := windowsStepKey(artifact.FromBytes([]byte("stale-parent")), plan.File.Build.Steps[0], plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.store.Put(ctx, staleKey, cache.Entry{Snapshot: missingParent.ID}); err != nil {
		t.Fatal(err)
	}
	stalePath := filepath.Join(homeDir, "cache", "build", "index", "keys")
	entries, err := os.ReadDir(stalePath)
	if err != nil {
		t.Fatal(err)
	}
	corruptPath := filepath.Join(stalePath, "corrupt.json")
	if err := os.WriteFile(corruptPath, []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = entries
	// Remove the stale snapshot's disk so cleanup drops its cache entry.
	if err := os.Remove(filepath.Join(windowsBuildCacheSnapshotDir(c.root, missingParent.ID), windowsBuildCacheDiskName)); err != nil {
		t.Fatal(err)
	}

	if err := CleanupWindowsBuildCache(homeDir, false); err != nil {
		t.Fatal(err)
	}
	for name, path := range map[string]string{
		"referenced snapshot":       filepath.Join(windowsBuildCacheSnapshotDir(c.root, referenced.ID)),
		"image-referenced snapshot": filepath.Join(windowsBuildCacheSnapshotDir(c.root, imageParent.ID)),
		"live staging":              liveStaging,
	} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("%s was removed: %v", name, err)
		}
	}
	for name, path := range map[string]string{
		"dead snapshot":  deadFinalDir,
		"no-owner snap":  windowsBuildCacheSnapshotDir(c.root, noOwner.ID),
		"dead staging":   deadStaging,
		"missing parent": windowsBuildCacheSnapshotDir(c.root, missingParent.ID),
	} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("%s survived cleanup: %v", name, err)
		}
	}
	if _, err := os.Stat(corruptPath); !os.IsNotExist(err) {
		t.Fatalf("corrupt cache entry survived: %v", err)
	}
	entries, err = os.ReadDir(stalePath)
	if err != nil {
		t.Fatal(err)
	}
	keyDigest, err := key.Digest()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != keyDigest.Hex()+".json" {
		t.Fatalf("remaining cache entries = %+v, want %s.json", entries, keyDigest.Hex())
	}
}

func stringPointer(value string) *string { return &value }

func TestWindowsBuildCacheHitAfterCopyStep(t *testing.T) {
	ctx := context.Background()
	homeDir := t.TempDir()
	contextDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(contextDir, "payload.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	plan := windowsPlan([]pacafile.Step{
		{Copy: &pacafile.CopyStep{From: "payload.txt", To: `C:\payload.txt`}},
		{Run: stringPointer("echo x >> count.txt"), Cache: true},
	})
	plan.File.Context.Dir = contextDir
	c := testWindowsCache(t, homeDir, contextDir)
	captureFn := func(b *windowsBuild, _ context.Context, parent artifact.Digest) (windowsCacheSnapshotRecord, error) {
		var chain []artifact.Digest
		if b.parentSnapshot != nil {
			chain = append(chain, b.parentSnapshot.Chain...)
		}
		return writeTestWindowsCacheSnapshot(t, b.cache, parent, chain, "disk"), nil
	}

	executions, ensures, captures := 0, 0, 0
	first := testWindowsBuildWithCache(homeDir, c, plan.File.Build.Steps, "none", &executions, &ensures, &captures, captureFn)
	first.plan = plan
	var log strings.Builder
	first.log = &log
	if err := first.runSteps(ctx); err != nil {
		t.Fatal(err)
	}
	if executions != 2 || captures != 1 {
		t.Fatalf("first build exec=%d capture=%d, want 2 and 1", executions, captures)
	}

	secondCache, err := newWindowsBuildCache(homeDir, c.profile, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	executions, ensures, captures = 0, 0, 0
	second := testWindowsBuildWithCache(homeDir, secondCache, plan.File.Build.Steps, "none", &executions, &ensures, &captures, captureFn)
	second.plan = plan
	discards := 0
	second.discardRunFunc = func(context.Context) error {
		discards++
		second.runActive = false
		return nil
	}
	log.Reset()
	second.log = &log
	if err := second.runSteps(ctx); err != nil {
		t.Fatal(err)
	}
	if executions != 1 || ensures != 1 || captures != 0 || discards != 1 {
		t.Fatalf("second build exec=%d ensure=%d capture=%d discard=%d", executions, ensures, captures, discards)
	}
	if !strings.Contains(log.String(), "cache hit") {
		t.Fatalf("second build log = %s", log.String())
	}
	if second.parentSnapshot == nil || second.parentSnapshot.ID != first.parentSnapshot.ID {
		t.Fatalf("second parent snapshot = %+v, want %s", second.parentSnapshot, first.parentSnapshot.ID)
	}
}
