//go:build linux

package cache

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"rodent.software/paca/artifact"
	"rodent.software/paca/internal/image"
)

func TestIncrementalRootfsSnapshotter(t *testing.T) {
	ctx := context.Background()
	store, err := artifact.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(t.TempDir(), "work")
	if err := os.MkdirAll(filepath.Join(work, "rootfs", "etc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "config.json"), []byte(`{"version":1,"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "rootfs", "etc", "keep"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "rootfs", "etc", "remove"), []byte("remove"), 0o644); err != nil {
		t.Fatal(err)
	}
	baseImage, err := image.Load(work)
	if err != nil {
		t.Fatal(err)
	}
	baseRef, _ := artifact.ParseReference("paca://cache/base:latest")
	baseDigest, err := image.Save(ctx, baseImage, baseRef, store, nil)
	if err != nil {
		t.Fatal(err)
	}
	snapshotter := IncrementalRootfsSnapshotter{Store: store}

	// State after step one: add a file.
	if err := os.WriteFile(filepath.Join(work, "rootfs", "etc", "one"), []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	one, err := snapshotter.SnapshotChild(ctx, work, baseDigest)
	if err != nil {
		t.Fatal(err)
	}

	// State after step two: change one, add two, remove a base file.
	if err := os.WriteFile(filepath.Join(work, "rootfs", "etc", "one"), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "rootfs", "etc", "two"), []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(work, "rootfs", "etc", "remove")); err != nil {
		t.Fatal(err)
	}
	two, err := snapshotter.SnapshotChild(ctx, work, one)
	if err != nil {
		t.Fatal(err)
	}
	twoManifest, err := store.GetManifest(ctx, two)
	if err != nil {
		t.Fatal(err)
	}
	chunkCount := 0
	for _, descriptor := range twoManifest.Blobs {
		if descriptor.MediaType == artifact.MediaTypeRootfsIncrementalChunk {
			chunkCount++
		}
		if descriptor.MediaType == artifact.MediaTypeRootfsIncremental {
			t.Fatal("new incremental snapshot wrote a monolithic layer")
		}
	}
	if chunkCount == 0 {
		t.Fatal("incremental snapshot has no chunked rootfs blobs")
	}
	if got := twoManifest.Annotations[artifact.AnnotationChunking]; got != image.RootfsChunkingAlgorithm {
		t.Fatalf("chunking annotation = %q, want %q", got, image.RootfsChunkingAlgorithm)
	}

	restored := filepath.Join(t.TempDir(), "restored")
	if err := snapshotter.Restore(ctx, two, restored); err != nil {
		t.Fatal(err)
	}
	check := func(path, want string) {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(restored, "rootfs", "etc", path))
		if err != nil || string(data) != want {
			t.Fatalf("%s = %q, %v", path, data, err)
		}
	}
	check("keep", "keep")
	check("one", "changed")
	check("two", "two")
	if _, err := os.Stat(filepath.Join(restored, "rootfs", "etc", "remove")); !os.IsNotExist(err) {
		t.Fatalf("deleted file survived: %v", err)
	}

	// A scratch bootstrap has a synthetic base digest with no artifact in the
	// store. The first snapshot relative to it must be full and restorable.
	external := artifact.FromBytes([]byte("scratch-base"))
	externalSnapshot, err := snapshotter.SnapshotChild(ctx, work, external)
	if err != nil {
		t.Fatal(err)
	}
	externalManifest, err := store.GetManifest(ctx, externalSnapshot)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := externalManifest.Annotations[artifact.AnnotationSnapshotParent]; ok {
		t.Fatalf("external base snapshot records missing parent: %v", externalManifest.Annotations)
	}
	restoredExternal := filepath.Join(t.TempDir(), "restored-external")
	if err := snapshotter.Restore(ctx, externalSnapshot, restoredExternal); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(restoredExternal, "rootfs", "etc", "keep")); err != nil || string(data) != "keep" {
		t.Fatalf("external snapshot keep = %q, %v", data, err)
	}
}

func TestIncrementalRootfsSnapshotterImmediateOverwrite(t *testing.T) {
	ctx := context.Background()
	store, err := artifact.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(t.TempDir(), "work")
	if err := os.MkdirAll(filepath.Join(work, "rootfs", "etc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "config.json"), []byte(`{"version":1,"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(work, "rootfs", "etc", "one")
	if err := os.WriteFile(file, []byte("initial"), 0o644); err != nil {
		t.Fatal(err)
	}
	baseImage, err := image.Load(work)
	if err != nil {
		t.Fatal(err)
	}
	baseRef, _ := artifact.ParseReference("paca://cache/base-immediate:latest")
	parent, err := image.Save(ctx, baseImage, baseRef, store, nil)
	if err != nil {
		t.Fatal(err)
	}
	snapshotter := IncrementalRootfsSnapshotter{Store: store}
	for step := 0; step < 8; step++ {
		want := fmt.Sprintf("value-%d", step)
		if err := os.WriteFile(file, []byte(want), 0o644); err != nil {
			t.Fatal(err)
		}
		parent, err = snapshotter.SnapshotChild(ctx, work, parent)
		if err != nil {
			t.Fatal(err)
		}
		restored := filepath.Join(t.TempDir(), fmt.Sprintf("restored-%d", step))
		if err := snapshotter.Restore(ctx, parent, restored); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(restored, "rootfs", "etc", "one"))
		if err != nil || string(got) != want {
			t.Fatalf("step %d: one = %q, %v; want %q", step, got, err, want)
		}
	}
}

func TestWaitForFilesystemClock(t *testing.T) {
	dir := t.TempDir()
	after := time.Now()
	if err := waitForFilesystemClock(context.Background(), dir, after); err != nil {
		t.Fatal(err)
	}
	probe, err := os.CreateTemp(dir, "probe-*")
	if err != nil {
		t.Fatal(err)
	}
	name := probe.Name()
	if err := probe.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().After(after) {
		t.Fatalf("filesystem time after wait = %s, want after %s", info.ModTime(), after)
	}
}

func TestWaitForFilesystemClockCanceled(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	err := waitForFilesystemClock(ctx, t.TempDir(), time.Now().Add(time.Hour))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("wait error = %v, want context deadline exceeded", err)
	}
}
