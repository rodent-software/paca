package image

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"rodent.software/paca/internal/artifact"
)

func tarGzForTest(t *testing.T, name, body string) []byte {
	t.Helper()
	var compressed bytes.Buffer
	gz := gzip.NewWriter(&compressed)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return compressed.Bytes()
}

func TestMaterializeRootfs(t *testing.T) {
	ctx := context.Background()
	store, err := artifact.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	config := artifact.Config{Version: 1, OS: "linux", Arch: "amd64", Boot: "rootfs", DiskFormat: "rootfs"}
	configData, _ := json.Marshal(config)
	layer := tarGzForTest(t, "etc/os-release", "Paca")
	configDigest := artifact.FromBytes(configData)
	layerDigest := artifact.FromBytes(layer)
	for _, blob := range []struct {
		digest artifact.Digest
		data   []byte
	}{{configDigest, configData}, {layerDigest, layer}} {
		if _, err := store.Put(ctx, blob.digest, int64(len(blob.data)), bytes.NewReader(blob.data)); err != nil {
			t.Fatal(err)
		}
	}
	manifest := artifact.Manifest{
		SchemaVersion: 1,
		MediaType:     artifact.MediaTypeManifest,
		Config:        artifact.Descriptor{MediaType: artifact.MediaTypeConfig, Digest: configDigest, Size: int64(len(configData))},
		Blobs:         []artifact.Descriptor{{MediaType: artifact.MediaTypeRootfsLayer, Digest: layerDigest, Size: int64(len(layer))}},
	}
	dir := filepath.Join(t.TempDir(), "image")
	source, err := Materialize(ctx, manifest, "image", dir, false, store, nil)
	if err != nil {
		t.Fatal(err)
	}
	if source.ChunkCount != 1 || source.Digest == "" {
		t.Fatalf("source = %+v", source)
	}
	img, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !img.IsRootfs() || img.Config.OS != "linux" {
		t.Fatalf("image = %+v", img.Config)
	}
	data, err := os.ReadFile(filepath.Join(dir, "rootfs", "etc", "os-release"))
	if err != nil || string(data) != "Paca" {
		t.Fatalf("rootfs = %q, %v", data, err)
	}
}

func TestMaterializeDisk(t *testing.T) {
	ctx := context.Background()
	store, err := artifact.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	config := artifact.Config{Version: 1, OS: "macos", Arch: "arm64", Boot: "disk", DiskFormat: "raw"}
	configData, _ := json.Marshal(config)
	chunk := []byte("disk")
	nvram := []byte("nvram")
	configDigest := artifact.FromBytes(configData)
	chunkDigest := artifact.FromBytes(chunk)
	nvramDigest := artifact.FromBytes(nvram)
	for _, blob := range []struct {
		digest artifact.Digest
		data   []byte
	}{{configDigest, configData}, {chunkDigest, chunk}, {nvramDigest, nvram}} {
		if _, err := store.Put(ctx, blob.digest, int64(len(blob.data)), bytes.NewReader(blob.data)); err != nil {
			t.Fatal(err)
		}
	}
	manifest := artifact.Manifest{
		SchemaVersion: 1,
		MediaType:     artifact.MediaTypeManifest,
		Config:        artifact.Descriptor{MediaType: artifact.MediaTypeConfig, Digest: configDigest, Size: int64(len(configData))},
		Blobs: []artifact.Descriptor{
			{MediaType: artifact.MediaTypeDiskChunk, Digest: chunkDigest, Size: int64(len(chunk)), Annotations: map[string]string{artifact.AnnotationOffset: "0"}},
			{MediaType: artifact.MediaTypeNVRAM, Digest: nvramDigest, Size: int64(len(nvram))},
		},
	}
	dir := filepath.Join(t.TempDir(), "mac")
	source, err := Materialize(ctx, manifest, "mac", dir, false, store, nil)
	if err != nil {
		t.Fatal(err)
	}
	if source.NVRAMBytes != len(nvram) || source.ChunkCount != 1 {
		t.Fatalf("source = %+v", source)
	}
	disk, err := os.ReadFile(filepath.Join(dir, "disk.img"))
	if err != nil || string(disk) != "disk" {
		t.Fatalf("disk = %q, %v", disk, err)
	}
}
