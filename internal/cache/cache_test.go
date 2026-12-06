package cache

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"rodent.software/paca/internal/artifact"
)

func digest(value string) artifact.Digest { return artifact.FromBytes([]byte(value)) }

func TestKeyIsDeterministicAndInputsSorted(t *testing.T) {
	parent, step := digest("parent"), digest("step")
	first := Key{Parent: parent, Step: step, Platform: "linux/amd64", Builder: "linux-v1", Inputs: []artifact.Digest{digest("b"), digest("a")}}
	second := Key{Parent: parent, Step: step, Platform: "linux/amd64", Builder: "linux-v1", Inputs: []artifact.Digest{digest("a"), digest("b")}}
	one, err := first.Digest()
	if err != nil {
		t.Fatal(err)
	}
	two, err := second.Digest()
	if err != nil {
		t.Fatal(err)
	}
	if one != two {
		t.Fatalf("key digests differ: %s != %s", one, two)
	}
	second.Inputs = []artifact.Digest{digest("c"), digest("b")}
	if changed, _ := second.Digest(); changed == one {
		t.Fatal("input change did not change the key")
	}
}

func TestLocalStoreRoundTrip(t *testing.T) {
	ctx := context.Background()
	store, err := NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	key := Key{Parent: digest("p"), Step: digest("s"), Platform: "macos/arm64", Builder: "macos-v1"}
	if _, ok, err := store.Lookup(ctx, key); err != nil || ok {
		t.Fatalf("empty lookup = %v, %v", ok, err)
	}
	entry := Entry{Snapshot: digest("snapshot"), Metadata: map[string]string{"result": "ok"}}
	if err := store.Put(ctx, key, entry); err != nil {
		t.Fatal(err)
	}
	got, ok, err := store.Lookup(ctx, key)
	if err != nil || !ok {
		t.Fatalf("lookup = %v, %v", ok, err)
	}
	if got.Snapshot != entry.Snapshot || got.Metadata["result"] != "ok" {
		t.Fatalf("entry = %+v", got)
	}
	if err := store.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := store.Lookup(ctx, key); err != nil || ok {
		t.Fatalf("deleted lookup = %v, %v", ok, err)
	}
}

func TestStepCache(t *testing.T) {
	ctx := context.Background()
	store, err := NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	snapshotter := &fakeSnapshotter{snapshot: digest("snap")}
	cache := StepCache{Store: store, Snapshots: snapshotter}
	key := Key{Parent: digest("p"), Step: digest("s"), Platform: "linux/amd64", Builder: "linux-v1"}
	entry, err := cache.Save(ctx, key, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if entry.Snapshot != snapshotter.snapshot {
		t.Fatalf("snapshot = %s", entry.Snapshot)
	}
	got, ok, err := cache.Lookup(ctx, key)
	if err != nil || !ok || got.Snapshot != snapshotter.snapshot {
		t.Fatalf("lookup = %+v, %v, %v", got, ok, err)
	}
	target := t.TempDir()
	if err := cache.Restore(ctx, got, target); err != nil {
		t.Fatal(err)
	}
	if snapshotter.restoredTo != target {
		t.Fatalf("restored to %s", snapshotter.restoredTo)
	}
}

type fakeSnapshotter struct {
	snapshot   artifact.Digest
	restoredTo string
}

func (f *fakeSnapshotter) Snapshot(_ context.Context, _ string) (artifact.Digest, error) {
	return f.snapshot, nil
}

func (f *fakeSnapshotter) Restore(_ context.Context, snapshot artifact.Digest, runDir string) error {
	f.restoredTo = runDir
	return nil
}

func TestTreeDigest(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "dir", "file"), []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	one, err := TreeDigest(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "dir", "file"), []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	two, err := TreeDigest(root)
	if err != nil {
		t.Fatal(err)
	}
	if one == two {
		t.Fatal("content change did not change tree digest")
	}
}

func TestArtifactSnapshotter(t *testing.T) {
	ctx := context.Background()
	store, err := artifact.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(t.TempDir(), "source")
	if err := os.MkdirAll(filepath.Join(source, "rootfs", "etc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "config.json"), []byte(`{"version":1,"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "rootfs", "etc", "marker"), []byte("cached"), 0o644); err != nil {
		t.Fatal(err)
	}
	snapshotter := ArtifactSnapshotter{Store: store}
	digest, err := snapshotter.Snapshot(ctx, source)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "restored")
	if err := snapshotter.Restore(ctx, digest, target); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(target, "rootfs", "etc", "marker"))
	if err != nil || string(data) != "cached" {
		t.Fatalf("restored marker = %q, %v", data, err)
	}
}
