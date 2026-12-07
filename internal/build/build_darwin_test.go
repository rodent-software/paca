//go:build darwin

package build

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	"rodent.software/paca/artifact"
	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/image"
)

func TestEnsureBaseImageReusesMaterializedBase(t *testing.T) {
	ctx := context.Background()
	homeDir := t.TempDir()
	store, err := artifact.NewLocalStore(home.Store(homeDir))
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(t.TempDir(), "source")
	if err := os.MkdirAll(source, 0o755); err != nil {
		t.Fatal(err)
	}
	configData, err := json.Marshal(artifact.Config{
		Version: 1, OS: "darwin", Arch: "arm64", Boot: "disk",
		DiskFormat: "raw", CPUCount: 2, MemorySize: 4 << 30,
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{
		"config.json": configData,
		"disk.img":    []byte("disk contents"),
		"nvram.bin":   []byte("nvram contents"),
		"agent.json":  []byte(`{"protocolVersion":1,"port":1024}`),
	} {
		if err := os.WriteFile(filepath.Join(source, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	img, err := image.Load(source)
	if err != nil {
		t.Fatal(err)
	}
	ref, err := artifact.ParseReference("paca://local/base:latest")
	if err != nil {
		t.Fatal(err)
	}
	digest, err := image.Save(ctx, img, ref, store, nil)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := store.GetManifest(ctx, digest)
	if err != nil {
		t.Fatal(err)
	}
	name, err := ensureBaseImage(ctx, store, manifest, homeDir, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	directory := home.ImageDir(homeDir, name)
	base, err := image.Load(directory)
	if err != nil {
		t.Fatal(err)
	}
	if base.Source == nil || base.Source.Digest != digest.String() {
		t.Fatalf("materialized base source = %+v", base.Source)
	}
	marker := filepath.Join(directory, "marker")
	if err := os.WriteFile(marker, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	again, err := ensureBaseImage(ctx, store, manifest, homeDir, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if again != name {
		t.Fatalf("base name changed: %s != %s", again, name)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("valid materialized base was replaced: %v", err)
	}
	if err := os.Remove(filepath.Join(directory, "source.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := ensureBaseImage(ctx, store, manifest, homeDir, io.Discard); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("invalid materialized base was reused: %v", err)
	}
}
