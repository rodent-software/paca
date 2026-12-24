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
)

func writeRootfsImage(t *testing.T, work string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(work, "rootfs", "etc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "config.json"), []byte(`{"version":1,"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "agent.json"), []byte(`{"guestOS":"linux"}`), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestIncrementalRootfsSnapshotter(t *testing.T) {
	ctx := context.Background()
	work := filepath.Join(t.TempDir(), "work")
	writeRootfsImage(t, work)
	if err := os.WriteFile(filepath.Join(work, "rootfs", "etc", "keep"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "rootfs", "etc", "remove"), []byte("remove"), 0o644); err != nil {
		t.Fatal(err)
	}
	snapshotter := IncrementalRootfsSnapshotter{Root: filepath.Join(t.TempDir(), "snapshots")}
	baseDigest := artifact.FromBytes([]byte("base-image"))

	// State after step one: add a file relative to a base image that has no
	// snapshot state; the first layer is full.
	if err := os.WriteFile(filepath.Join(work, "rootfs", "etc", "one"), []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	one, err := snapshotter.SnapshotChild(ctx, work, baseDigest)
	if err != nil {
		t.Fatal(err)
	}
	record, dir, err := snapshotter.readMetadata(one)
	if err != nil {
		t.Fatal(err)
	}
	if record.Parent != "" {
		t.Fatalf("first snapshot parent = %s, want none", record.Parent)
	}
	if _, err := os.Stat(filepath.Join(dir, record.Layer)); err != nil {
		t.Fatalf("snapshot layer missing: %v", err)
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
	twoRecord, _, err := snapshotter.readMetadata(two)
	if err != nil {
		t.Fatal(err)
	}
	if twoRecord.Parent != one {
		t.Fatalf("second snapshot parent = %s, want %s", twoRecord.Parent, one)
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
	if data, err := os.ReadFile(filepath.Join(restored, "config.json")); err != nil || len(data) == 0 {
		t.Fatalf("restored config = %q, %v", data, err)
	}
}

func TestIncrementalRootfsSnapshotterImmediateOverwrite(t *testing.T) {
	ctx := context.Background()
	work := filepath.Join(t.TempDir(), "work")
	writeRootfsImage(t, work)
	file := filepath.Join(work, "rootfs", "etc", "one")
	if err := os.WriteFile(file, []byte("initial"), 0o644); err != nil {
		t.Fatal(err)
	}
	snapshotter := IncrementalRootfsSnapshotter{Root: filepath.Join(t.TempDir(), "snapshots")}
	parent, err := snapshotter.SnapshotChild(ctx, work, "")
	if err != nil {
		t.Fatal(err)
	}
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
