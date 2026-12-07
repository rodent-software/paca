//go:build darwin

package main

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"rodent.software/paca/internal/artifact"
	"rodent.software/paca/internal/cache"
	"rodent.software/paca/internal/pacafile"
)

func testBuildPlan(contextDir string) pacafile.Plan {
	file := pacafile.File{
		Spec: pacafile.Spec{
			Platform: pacafile.Platform{OS: "macos", Arch: "arm64", Boot: "disk"},
			Context:  pacafile.Context{Dir: contextDir},
			Build: pacafile.Build{
				Shell:   "/bin/sh -euc",
				Workdir: "/workspace",
			},
		},
	}
	file.Digest = artifact.FromBytes([]byte("pacafile"))
	return pacafile.Plan{File: file, Backend: "macos-vz"}
}

func TestStepInputDigests(t *testing.T) {
	contextDir := t.TempDir()
	source := filepath.Join(contextDir, "scripts")
	if err := os.MkdirAll(source, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "install.sh"), []byte("one"), 0o755); err != nil {
		t.Fatal(err)
	}
	plan := testBuildPlan(contextDir)
	step := pacafile.Step{Copy: &pacafile.CopyStep{From: "scripts", To: "/tmp/scripts"}}
	first, err := stepInputs(plan, step, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "install.sh"), []byte("two"), 0o755); err != nil {
		t.Fatal(err)
	}
	second, err := stepInputs(plan, step, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 1 || len(second) != 1 || first[0] == second[0] {
		t.Fatalf("copy inputs did not track content: %v / %v", first, second)
	}

	command := "true"
	withSecret := pacafile.Step{Run: &command, Secrets: []string{"token"}}
	t.Setenv("PACA_TEST_TOKEN", "one")
	one, err := stepInputs(plan, withSecret, map[string]string{"token": "env:PACA_TEST_TOKEN"})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PACA_TEST_TOKEN", "two")
	two, err := stepInputs(plan, withSecret, map[string]string{"token": "env:PACA_TEST_TOKEN"})
	if err != nil {
		t.Fatal(err)
	}
	if len(one) != 1 || len(two) != 1 || one[0] == two[0] {
		t.Fatalf("secret inputs did not track content: %v / %v", one, two)
	}
}

func TestNormalizedStepOmitsCacheFlag(t *testing.T) {
	plan := testBuildPlan(t.TempDir())
	command := "true"
	step := pacafile.Step{Run: &command, Cache: false}
	cached := pacafile.Step{Run: &command, Cache: true}
	first, err := normalizeBuildStep(plan, step)
	if err != nil {
		t.Fatal(err)
	}
	second, err := normalizeBuildStep(plan, cached)
	if err != nil {
		t.Fatal(err)
	}
	one, _ := cache.DigestJSON(first)
	two, _ := cache.DigestJSON(second)
	if one != two {
		t.Fatalf("cache flag changed the normalized step: %s != %s", one, two)
	}
}

type testSnapshotter struct {
	snapshot      artifact.Digest
	snapshotCalls int
	restored      []string
}

func (s *testSnapshotter) Snapshot(_ context.Context, _ string) (artifact.Digest, error) {
	s.snapshotCalls++
	return s.snapshot, nil
}

func (s *testSnapshotter) Restore(_ context.Context, _ artifact.Digest, runDir string) error {
	s.restored = append(s.restored, runDir)
	return nil
}

type testParentSnapshotter struct {
	testSnapshotter
	childCalls int
	parents    []artifact.Digest
}

func (s *testParentSnapshotter) SnapshotChild(_ context.Context, _ string, parent artifact.Digest) (artifact.Digest, error) {
	s.childCalls++
	s.parents = append(s.parents, parent)
	return artifact.FromBytes([]byte("child-snapshot-" + strconv.Itoa(s.childCalls))), nil
}

func TestMacStepCacheMissThenHit(t *testing.T) {
	ctx := context.Background()
	store, err := cache.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	base := artifact.FromBytes([]byte("base"))
	snapshot := &testSnapshotter{snapshot: artifact.FromBytes([]byte("snapshot"))}
	step := artifact.FromBytes([]byte("step"))
	input := artifact.FromBytes([]byte("input"))
	runDir := t.TempDir()

	first := newMacStepCache(store, snapshot, base, "macos/arm64")
	key := first.key(step, []artifact.Digest{input})
	if _, ok, err := first.steps.Lookup(ctx, key); err != nil || ok {
		t.Fatalf("initial lookup = %v, %v", ok, err)
	}
	entry, err := first.steps.Save(ctx, key, runDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	first.parent = entry.Snapshot
	if entry.Snapshot != snapshot.snapshot || first.parent != snapshot.snapshot {
		t.Fatalf("saved entry = %+v, parent = %s", entry, first.parent)
	}

	second := newMacStepCache(store, snapshot, base, "macos/arm64")
	hit, ok, err := second.steps.Lookup(ctx, second.key(step, []artifact.Digest{input}))
	if err != nil || !ok {
		t.Fatalf("second lookup = %v, %v", ok, err)
	}
	if hit.Snapshot != snapshot.snapshot {
		t.Fatalf("hit snapshot = %s", hit.Snapshot)
	}
	if err := second.steps.Restore(ctx, hit, runDir); err != nil {
		t.Fatal(err)
	}
	if len(snapshot.restored) != 1 || snapshot.restored[0] != runDir {
		t.Fatalf("restored runs = %v", snapshot.restored)
	}

	third := newMacStepCache(store, snapshot, base, "macos/arm64")
	changed := []artifact.Digest{artifact.FromBytes([]byte("changed"))}
	if _, ok, err := third.steps.Lookup(ctx, third.key(step, changed)); err != nil || ok {
		t.Fatalf("changed input lookup = %v, %v", ok, err)
	}
}

func TestMacBuildSnapshotsDirtyStateBeforeLookup(t *testing.T) {
	ctx := context.Background()
	store, err := cache.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	base := artifact.FromBytes([]byte("base"))
	snapshot := &testParentSnapshotter{}
	plan := testBuildPlan(t.TempDir())
	command := "/usr/bin/true"
	step := pacafile.Step{Run: &command, Cache: true}
	build := &macBuild{
		homeDir: t.TempDir(),
		runName: "build-run",
		plan:    plan,
		cache:   newMacStepCache(store, snapshot, base, "macos/arm64"),
		dirty:   true,
		exec:    func(int, pacafile.Step) error { return nil },
	}
	if err := build.runStep(ctx, 0, step); err != nil {
		t.Fatal(err)
	}
	if snapshot.childCalls != 2 {
		t.Fatalf("snapshot calls = %d, want a pre-lookup and post-step snapshot", snapshot.childCalls)
	}
	if len(snapshot.parents) != 2 || snapshot.parents[0] != base {
		t.Fatalf("snapshot parents = %v", snapshot.parents)
	}
	if build.dirty || build.cache.parent == base {
		t.Fatalf("build state = dirty %v, parent %s", build.dirty, build.cache.parent)
	}
}

func TestMacBuildDoesNotCacheSecretsOrCacheMounts(t *testing.T) {
	for name, step := range map[string]pacafile.Step{
		"secret": {Run: stringPointer("true"), Cache: true, Secrets: []string{"token"}},
		"cache":  {Run: stringPointer("true"), Cache: true, Caches: []string{"deps"}},
	} {
		t.Run(name, func(t *testing.T) {
			store, err := cache.NewLocalStore(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			snapshot := &testSnapshotter{snapshot: artifact.FromBytes([]byte("snapshot"))}
			build := &macBuild{
				homeDir: t.TempDir(),
				runName: "build-run",
				plan:    testBuildPlan(t.TempDir()),
				cache:   newMacStepCache(store, snapshot, artifact.FromBytes([]byte("base")), "macos/arm64"),
				exec:    func(int, pacafile.Step) error { return nil },
			}
			if err := build.runStep(context.Background(), 0, step); err != nil {
				t.Fatal(err)
			}
			if snapshot.snapshotCalls != 0 {
				t.Fatalf("non-cacheable step took %d snapshots", snapshot.snapshotCalls)
			}
			if !build.dirty {
				t.Fatal("non-cacheable step did not mark the build dirty")
			}
		})
	}
}

func stringPointer(value string) *string { return &value }

func TestMacBuildCacheMissThenHitSkipsStep(t *testing.T) {
	ctx := context.Background()
	store, err := cache.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	base := artifact.FromBytes([]byte("base"))
	plan := testBuildPlan(t.TempDir())
	command := "/usr/bin/true"
	step := pacafile.Step{Run: &command, Cache: true}
	homeDir := t.TempDir()
	runDir := filepath.Join(homeDir, "runs", "build-run")

	snapshot := &testSnapshotter{snapshot: artifact.FromBytes([]byte("step-snapshot"))}
	executions := 0
	first := &macBuild{
		homeDir: homeDir,
		runName: "build-run",
		plan:    plan,
		cache:   newMacStepCache(store, snapshot, base, "macos/arm64"),
		exec: func(int, pacafile.Step) error {
			executions++
			return nil
		},
	}
	if err := first.runStep(ctx, 0, step); err != nil {
		t.Fatal(err)
	}
	if executions != 1 {
		t.Fatalf("first build executions = %d", executions)
	}

	second := &macBuild{
		homeDir: homeDir,
		runName: "build-run",
		plan:    plan,
		cache:   newMacStepCache(store, snapshot, base, "macos/arm64"),
		exec: func(int, pacafile.Step) error {
			executions++
			return nil
		},
	}
	if err := second.runStep(ctx, 0, step); err != nil {
		t.Fatal(err)
	}
	if executions != 1 {
		t.Fatalf("cache hit executed the step: %d executions", executions)
	}
	if len(snapshot.restored) != 1 || snapshot.restored[0] != runDir {
		t.Fatalf("restored runs = %v, want %s", snapshot.restored, runDir)
	}
}

type sequenceSnapshotter struct {
	testSnapshotter
	next int
}

func (s *sequenceSnapshotter) SnapshotChild(_ context.Context, _ string, _ artifact.Digest) (artifact.Digest, error) {
	s.next++
	return artifact.FromBytes([]byte("sequence-snapshot-" + strconv.Itoa(s.next))), nil
}

func TestMacBuildChangedStepInvalidatesLaterParent(t *testing.T) {
	ctx := context.Background()
	store, err := cache.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	base := artifact.FromBytes([]byte("base"))
	plan := testBuildPlan(t.TempDir())
	snapshot := &sequenceSnapshotter{}
	homeDir := t.TempDir()
	first := pacafile.Step{Run: stringPointer("/bin/echo one"), Cache: true}
	second := pacafile.Step{Run: stringPointer("/bin/echo two"), Cache: true}
	changed := pacafile.Step{Run: stringPointer("/bin/echo one-changed"), Cache: true}

	runBuild := func(firstStep pacafile.Step) int {
		executions := 0
		build := &macBuild{
			homeDir: homeDir,
			runName: "build-run",
			plan:    plan,
			cache:   newMacStepCache(store, snapshot, base, "macos/arm64"),
			exec: func(int, pacafile.Step) error {
				executions++
				return nil
			},
		}
		if err := build.runStep(ctx, 0, firstStep); err != nil {
			t.Fatal(err)
		}
		if err := build.runStep(ctx, 1, second); err != nil {
			t.Fatal(err)
		}
		return executions
	}

	if got := runBuild(first); got != 2 {
		t.Fatalf("first build executions = %d, want 2", got)
	}
	if got := runBuild(first); got != 0 {
		t.Fatalf("unchanged build executions = %d, want a hit for both steps", got)
	}
	if got := runBuild(changed); got != 2 {
		t.Fatalf("changed step0 build executions = %d, want both steps to miss", got)
	}
}
