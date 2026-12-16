package image

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"rodent.software/paca/artifact"
)

func TestSaveDiskChunksCompressedAndMaterialized(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name          string
		config        string
		diskName      string
		wantMediaType artifact.MediaType
	}{
		{
			name:          "raw",
			config:        `{"version":1,"os":"macos","arch":"arm64","boot":"disk","diskFormat":"raw","cpuCount":2,"memorySize":4294967296,"macAddress":"02:00:00:00:00:01"}`,
			diskName:      "disk.img",
			wantMediaType: artifact.MediaTypeDiskChunkGzip,
		},
		{
			name:          "vhdx",
			config:        `{"version":1,"os":"windows","arch":"amd64","boot":"disk","diskFormat":"vhdx","cpuCount":2,"memorySize":4294967296,"macAddress":"02:00:00:00:00:01"}`,
			diskName:      "disk.vhdx",
			wantMediaType: artifact.MediaTypeVHDXChunkGzip,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "source")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(dir, "config.json"), testCase.config)
			var diskData []byte
			for len(diskData) < 1<<20 {
				diskData = append(diskData, []byte("paca compressible disk block ")...)
			}
			diskData = append(diskData, make([]byte, 1<<20)...)
			write(t, filepath.Join(dir, testCase.diskName), string(diskData))

			img, err := Load(dir)
			if err != nil {
				t.Fatal(err)
			}
			store, err := artifact.NewLocalStore(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			ref, _ := artifact.ParseReference("paca://example/disk-" + testCase.name + ":latest")
			if _, err := Save(ctx, img, ref, store, nil); err != nil {
				t.Fatal(err)
			}
			manifest, err := store.Resolve(ctx, ref)
			if err != nil {
				t.Fatal(err)
			}
			var compressed *artifact.Descriptor
			for index := range manifest.Blobs {
				descriptor := manifest.Blobs[index]
				if descriptor.MediaType == testCase.wantMediaType {
					compressed = &manifest.Blobs[index]
				}
			}
			if compressed == nil {
				t.Fatalf("manifest has no %s blob: %+v", testCase.wantMediaType, manifest.Blobs)
			}
			if compressed.Size >= int64(len(diskData)) {
				t.Fatalf("compressed chunk size = %d, raw size = %d", compressed.Size, len(diskData))
			}
			if got := compressed.Annotations[artifact.AnnotationUncompressedSize]; got != strconv.Itoa(len(diskData)) {
				t.Fatalf("uncompressed size annotation = %q, want %d", got, len(diskData))
			}
			if got := compressed.Annotations[artifact.AnnotationUncompressedDigest]; got != artifact.FromBytes(diskData).String() {
				t.Fatalf("uncompressed digest annotation = %q", got)
			}
			if got := compressed.Annotations[artifact.AnnotationOffset]; got != "0" {
				t.Fatalf("offset annotation = %q, want 0", got)
			}

			out := filepath.Join(t.TempDir(), "out")
			if _, err := Materialize(ctx, manifest, "out", out, false, store, nil); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(filepath.Join(out, testCase.diskName))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, diskData) {
				t.Fatalf("materialized disk differs: got %d bytes, want %d", len(got), len(diskData))
			}
		})
	}
}

func TestSaveDiskChunksFallsBackToRawWhenCompressionGrows(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "source")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "config.json"), `{"version":1,"os":"macos","arch":"arm64","boot":"disk","diskFormat":"raw","cpuCount":2,"memorySize":4294967296,"macAddress":"02:00:00:00:00:01"}`)
	diskData := deterministicBytes(1 << 20)
	write(t, filepath.Join(dir, "disk.img"), string(diskData))
	img, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	store, err := artifact.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ref, _ := artifact.ParseReference("paca://example/incompressible:latest")
	if _, err := Save(ctx, img, ref, store, nil); err != nil {
		t.Fatal(err)
	}
	manifest, err := store.Resolve(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	if len(manifest.Blobs) != 1 || manifest.Blobs[0].MediaType != artifact.MediaTypeDiskChunk {
		t.Fatalf("blobs = %+v, want one uncompressed disk chunk", manifest.Blobs)
	}
	if manifest.Blobs[0].Size != int64(len(diskData)) {
		t.Fatalf("raw fallback size = %d, want %d", manifest.Blobs[0].Size, len(diskData))
	}
	if _, ok := manifest.Blobs[0].Annotations[artifact.AnnotationUncompressedDigest]; ok {
		t.Fatal("raw fallback carried compressed-chunk annotations")
	}
	out := filepath.Join(t.TempDir(), "out")
	if _, err := Materialize(ctx, manifest, "out", out, false, store, nil); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(out, "disk.img"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, diskData) {
		t.Fatal("raw fallback disk did not round-trip")
	}
}

func TestMaterializeRejectsBadCompressedDiskChunkAnnotations(t *testing.T) {
	ctx := context.Background()
	store, err := artifact.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	configData := []byte(`{"version":1,"os":"macos","arch":"arm64","boot":"disk","diskFormat":"raw","cpuCount":2,"memorySize":4294967296,"macAddress":"02:00:00:00:00:01"}`)
	config := putTestBlob(t, ctx, store, artifact.MediaTypeConfig, configData)
	raw := bytes.Repeat([]byte("compressible data "), 1024)
	compressed, err := compressChunk(raw)
	if err != nil {
		t.Fatal(err)
	}
	blobDigest := artifact.FromBytes(compressed)
	if _, err := store.Put(ctx, blobDigest, int64(len(compressed)), bytes.NewReader(compressed)); err != nil {
		t.Fatal(err)
	}
	manifest := artifact.Manifest{
		SchemaVersion: 1,
		MediaType:     artifact.MediaTypeManifest,
		Config:        config,
		Blobs: []artifact.Descriptor{{
			MediaType: artifact.MediaTypeDiskChunkGzip,
			Digest:    blobDigest,
			Size:      int64(len(compressed)),
			Annotations: map[string]string{
				artifact.AnnotationOffset:             "0",
				artifact.AnnotationUncompressedSize:   strconv.Itoa(len(raw)),
				artifact.AnnotationUncompressedDigest: artifact.FromBytes([]byte("wrong")).String(),
			},
		}},
	}
	if _, err := Materialize(ctx, manifest, "bad", filepath.Join(t.TempDir(), "out"), false, store, nil); err == nil {
		t.Fatal("materialize accepted a mismatched uncompressed digest")
	}
}
