package image

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"rodent.software/paca/internal/oci"
)

const (
	chunk1Base64 = "YnY0MQAQAACVAAAAG6sBAB8AAQD///////////////////9w8GwAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAABidjQk"
	chunk2Base64 = "YnY0MQAQAACJAQAA/+wAAQIDBAUGBwgJCgsMDQ4PEBESExQVFhcYGRobHB0eHyAhIiMkJSYnKCkqKywtLi8wMTIzNDU2Nzg5Ojs8PT4/QEFCQ0RFRkdISUpLTE1OT1BRUlNUVVZXWFlaW1xdXl9gYWJjZGVmZ2hpamtsbW5vcHFyc3R1dnd4eXp7fH1+f4CBgoOEhYaHiImKi4yNjo+QkZKTlJWWl5iZmpucnZ6foKGio6SlpqeoqaqrrK2ur7CxsrO0tba3uLm6u7y9vr/AwcLDxMXGx8jJysvMzc7P0NHS09TV1tfY2drb3N3e3+Dh4uPk5ebn6Onq6+zt7u/w8fLz9PX29/j5+vsA//////////////////+H8GrS09TV1tfY2drb3N3e3+Dh4uPk5ebn6Onq6+zt7u/w8fLz9PX29/j5+gABAgMEBQYHCAkKCwwNDg8QERITFBUWFxgZGhscHR4fICEiIyQlJicoKSorLC0uLzAxMjM0NTY3ODk6Ozw9Pj9AQUJDREVGR0hJSktMTU5PYnY0JA=="
)

type memoryBlobs map[oci.Digest][]byte

func (m memoryBlobs) Blob(_ context.Context, digest oci.Digest, _ int64) ([]byte, error) {
	data, ok := m[digest]
	if !ok {
		return nil, os.ErrNotExist
	}
	return data, nil
}

type assemblyFixture struct {
	resolved oci.ResolvedImage
	blobs    memoryBlobs
	config   []byte
	nvram    []byte
}

func makeAssemblyFixture(config []byte, overlay string, corruptDigest bool) assemblyFixture {
	if config == nil {
		config = []byte(`{"version":1,"os":"darwin","arch":"arm64","cpuCount":2,"cpuCountMin":2,"memorySize":4294967296,"memorySizeMin":4294967296,"macAddress":"9e:df:0d:1a:6f:d2","diskFormat":"raw","ecid":"ZWNpZA==","hardwareModel":"aGFyZHdhcmU="}`)
	}
	chunk1, _ := base64.StdEncoding.DecodeString(chunk1Base64)
	chunk2, _ := base64.StdEncoding.DecodeString(chunk2Base64)
	nvram := []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}
	configDigest := oci.FromBytes(config)
	nvramDigest := oci.FromBytes(nvram)
	blobs := memoryBlobs{configDigest: config, nvramDigest: nvram}
	uncompressed := [][]byte{make([]byte, 4096), make([]byte, 4096)}
	for i := 0; i < 16; i++ {
		uncompressed[0][i] = 0xAB
	}
	for i := range uncompressed[1] {
		uncompressed[1][i] = byte(i % 251)
	}
	compressed := [][]byte{chunk1, chunk2}
	layers := []oci.Descriptor{{
		MediaType: oci.TartConfig, Digest: configDigest.String(), Size: int64(len(config)),
	}}
	for index := range compressed {
		digest := oci.FromBytes(compressed[index])
		blobs[digest] = compressed[index]
		uncompressedDigest := oci.FromBytes(uncompressed[index])
		if corruptDigest && index == 0 {
			uncompressedDigest = oci.FromBytes([]byte("not the chunk"))
		}
		mediaType := oci.TartDiskV2
		if overlay != "" && index == 0 {
			mediaType = overlay
		}
		layers = append(layers, oci.Descriptor{
			MediaType: mediaType, Digest: digest.String(), Size: int64(len(compressed[index])),
			Annotations: map[string]string{
				oci.TartSize:    "4096",
				oci.TartContent: uncompressedDigest.String(),
			},
		})
	}
	layers = append(layers, oci.Descriptor{
		MediaType: oci.TartNVRAM, Digest: nvramDigest.String(), Size: int64(len(nvram)),
	})
	manifest := oci.Manifest{
		SchemaVersion: 2,
		MediaType:     oci.MediaTypeOCIManifest,
		Config:        &oci.Descriptor{MediaType: "application/vnd.oci.image.config.v1+json", Digest: configDigest.String(), Size: int64(len(config))},
		Layers:        layers,
		Annotations:   map[string]string{oci.TartDiskSize: "8192"},
	}
	manifestBytes, _ := json.Marshal(manifest)
	reference, _ := oci.ParseReference("ghcr.io/example/test:latest")
	return assemblyFixture{
		resolved: oci.ResolvedImage{
			Reference: reference, MediaType: oci.MediaTypeOCIManifest,
			Digest: oci.FromBytes(manifestBytes), Manifest: manifest,
			ManifestBytes: manifestBytes,
		},
		blobs: blobs, config: config, nvram: nvram,
	}
}

func TestAssembleTartImage(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Apple LZ4 chunks are only decoded on darwin")
	}
	fixture := makeAssemblyFixture(nil, "", false)
	dir := filepath.Join(t.TempDir(), "test-image")
	source, err := Assemble(context.Background(), fixture.resolved, "test-image", dir, false, fixture.blobs, nil)
	if err != nil {
		t.Fatal(err)
	}
	if source.ChunkCount != 2 || source.UncompressedDisk != 8192 || source.NVRAMBytes != 10 {
		t.Fatalf("source = %+v", source)
	}
	if source.Reference != "ghcr.io/example/test:latest" {
		t.Fatalf("reference = %s", source.Reference)
	}
	config, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil || string(config) != string(fixture.config) {
		t.Fatalf("config = %q, %v", config, err)
	}
	nvram, err := os.ReadFile(filepath.Join(dir, "nvram.bin"))
	if err != nil || string(nvram) != string(fixture.nvram) {
		t.Fatalf("nvram = %q, %v", nvram, err)
	}
	disk, err := os.ReadFile(filepath.Join(dir, "disk.img"))
	if err != nil {
		t.Fatal(err)
	}
	if len(disk) != 8192 {
		t.Fatalf("disk length = %d", len(disk))
	}
	for i := 0; i < 4096; i++ {
		want := byte(0)
		if i < 16 {
			want = 0xAB
		}
		if disk[i] != want {
			t.Fatalf("disk[%d] = %#x, want %#x", i, disk[i], want)
		}
	}
	for i := 0; i < 4096; i++ {
		if disk[4096+i] != byte(i%251) {
			t.Fatalf("disk[%d] = %#x", 4096+i, disk[4096+i])
		}
	}
	for _, name := range []string{"manifest.json", "source.json"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestAssembleRefusesExistingDirectory(t *testing.T) {
	fixture := makeAssemblyFixture(nil, "", false)
	dir := filepath.Join(t.TempDir(), "exists")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "keep"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Assemble(context.Background(), fixture.resolved, "exists", dir, false, fixture.blobs, nil); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "keep")); err != nil {
		t.Fatal("existing directory was changed on refusal")
	}
}

func TestAssembleForceReplaces(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Apple LZ4 chunks are only decoded on darwin")
	}
	fixture := makeAssemblyFixture(nil, "", false)
	dir := filepath.Join(t.TempDir(), "replace")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "stale"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Assemble(context.Background(), fixture.resolved, "replace", dir, true, fixture.blobs, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "stale")); !os.IsNotExist(err) {
		t.Fatal("stale file survived force")
	}
	if _, err := os.Stat(filepath.Join(dir, "disk.img")); err != nil {
		t.Fatal("disk was not assembled")
	}
}

func TestAssembleRejectsUnsupportedOverlay(t *testing.T) {
	fixture := makeAssemblyFixture(nil, oci.TartASIF, false)
	_, err := Assemble(context.Background(), fixture.resolved, "overlay", filepath.Join(t.TempDir(), "overlay"), false, fixture.blobs, nil)
	if err == nil || !strings.Contains(err.Error(), "ASIF") {
		t.Fatalf("error = %v", err)
	}
}

func TestAssembleRejectsWrongUncompressedDigest(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Apple LZ4 chunks are only decoded on darwin")
	}
	fixture := makeAssemblyFixture(nil, "", true)
	_, err := Assemble(context.Background(), fixture.resolved, "bad", filepath.Join(t.TempDir(), "bad"), false, fixture.blobs, nil)
	if err == nil || !strings.Contains(err.Error(), "digest mismatch") {
		t.Fatalf("error = %v", err)
	}
}

func TestAssembleRejectsInvalidConfig(t *testing.T) {
	fixture := makeAssemblyFixture([]byte(`{"version":1,"cpuCount":2}`), "", false)
	_, err := Assemble(context.Background(), fixture.resolved, "bad-config", filepath.Join(t.TempDir(), "bad-config"), false, fixture.blobs, nil)
	if err == nil || !strings.Contains(err.Error(), "invalid VM config") {
		t.Fatalf("error = %v", err)
	}
}
