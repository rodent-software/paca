package image

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"rodent.software/paca/artifact"
)

func deterministicBytes(size int) []byte {
	data := make([]byte, size)
	state := uint64(0x123456789abcdef)
	for index := range data {
		state ^= state << 13
		state ^= state >> 7
		state ^= state << 17
		data[index] = byte(state)
	}
	return data
}

func gunzipTest(t *testing.T, data []byte) []byte {
	t.Helper()
	reader, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	out, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestWriteRootfsChunksContentDefined(t *testing.T) {
	ctx := context.Background()
	store, err := artifact.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data := deterministicBytes(6 << 20)
	first, err := WriteRootfsChunks(ctx, store, bytes.NewReader(data), artifact.MediaTypeRootfsChunk, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) < 2 {
		t.Fatalf("got %d chunks for a 6 MiB stream, want multiple chunks", len(first))
	}
	second, err := WriteRootfsChunks(ctx, store, bytes.NewReader(data), artifact.MediaTypeRootfsChunk, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != len(second) {
		t.Fatalf("chunk count changed: %d vs %d", len(first), len(second))
	}
	var expectedOffset int64
	for index := range first {
		if first[index].Digest != second[index].Digest || first[index].Size != second[index].Size {
			t.Fatalf("chunk %d was not deterministic", index)
		}
		if index > 0 && first[index].Digest == first[index-1].Digest && first[index].Size == first[index-1].Size {
			// Repeated digests are allowed for repeated content, but this
			// pseudorandom stream should not produce adjacent duplicates.
			t.Fatalf("chunk %d repeated the previous chunk", index)
		}
		offset, err := parseAnnotationInt64(first[index], artifact.AnnotationOffset)
		if err != nil {
			t.Fatal(err)
		}
		uncompressed, err := parseAnnotationInt64(first[index], artifact.AnnotationUncompressedSize)
		if err != nil {
			t.Fatal(err)
		}
		if offset != expectedOffset {
			t.Fatalf("chunk %d offset = %d, want %d", index, offset, expectedOffset)
		}
		if uncompressed <= 0 || uncompressed > RootfsChunkMaxSize {
			t.Fatalf("chunk %d uncompressed size = %d", index, uncompressed)
		}
		expectedOffset += uncompressed
	}
	if expectedOffset != int64(len(data)) {
		t.Fatalf("chunks cover %d bytes, want %d", expectedOffset, len(data))
	}

	// Changing only the tail must leave the earlier chunks reusable.
	changed := append([]byte(nil), data...)
	copy(changed[len(changed)-1024:], deterministicBytes(1024))
	third, err := WriteRootfsChunks(ctx, store, bytes.NewReader(changed), artifact.MediaTypeRootfsChunk, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(third) != len(first) {
		t.Fatalf("tail change changed chunk count: %d vs %d", len(third), len(first))
	}
	shared := 0
	for index := 0; index < len(first)-1; index++ {
		if index < len(third) && first[index].Digest == third[index].Digest {
			shared++
		}
	}
	if shared == 0 {
		t.Fatal("content-defined chunking did not reuse any chunks after a tail change")
	}

	manifest := artifact.Manifest{
		SchemaVersion: 1,
		MediaType:     artifact.MediaTypeManifest,
		Config:        artifact.Descriptor{MediaType: artifact.MediaTypeConfig, Digest: artifact.FromBytes([]byte("{}")), Size: 2},
		Blobs:         first,
	}
	layers, others, err := CollectRootfsLayers(manifest, artifact.MediaTypeRootfsLayer, artifact.MediaTypeRootfsChunk)
	if err != nil {
		t.Fatal(err)
	}
	if len(others) != 0 || len(layers) != 1 || !layers[0].IsChunked() {
		t.Fatalf("layers = %+v, others = %+v", layers, others)
	}
	reader, err := layers[0].Open(ctx, store)
	if err != nil {
		t.Fatal(err)
	}
	compressed, err := io.ReadAll(reader)
	reader.Close()
	if err != nil {
		t.Fatal(err)
	}
	if len(compressed) == 0 {
		t.Fatal("assembled layer is empty")
	}
	if !bytes.Equal(gunzipTest(t, compressed), data) {
		t.Fatal("assembled chunks did not reproduce the original stream")
	}
}

func TestSaveRootfsUsesMultipleChunksAndMaterializes(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "source")
	if err := os.MkdirAll(filepath.Join(dir, "rootfs", "usr", "share"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "config.json"), `{"version":1,"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs","cpuCount":2,"memorySize":536870912,"macAddress":"02:00:00:00:00:01"}`)
	payload := deterministicBytes(5 << 20)
	write(t, filepath.Join(dir, "rootfs", "usr", "share", "payload.bin"), string(payload))
	img, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	store, err := artifact.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ref, _ := artifact.ParseReference("paca://example/chunked:latest")
	if _, err := Save(ctx, img, ref, store, nil); err != nil {
		t.Fatal(err)
	}
	manifest, err := store.Resolve(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	chunks := 0
	for _, descriptor := range manifest.Blobs {
		if descriptor.MediaType == artifact.MediaTypeRootfsChunk {
			chunks++
		}
		if descriptor.MediaType == artifact.MediaTypeRootfsLayer {
			t.Fatal("new rootfs save wrote a monolithic layer")
		}
	}
	if chunks < 2 {
		t.Fatalf("rootfs save produced %d chunks for 5 MiB, want multiple", chunks)
	}
	if got := manifest.Annotations[artifact.AnnotationChunking]; got != RootfsChunkingAlgorithm {
		t.Fatalf("chunking annotation = %q, want %q", got, RootfsChunkingAlgorithm)
	}
	out := filepath.Join(t.TempDir(), "out")
	if _, err := Materialize(ctx, manifest, "out", out, false, store, nil); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(out, "rootfs", "usr", "share", "payload.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("materialized payload differs: got %d bytes, want %d", len(got), len(payload))
	}
}

func TestCollectRootfsLayersRejectsBadChunkLayout(t *testing.T) {
	chunk := func(offset, size string) artifact.Descriptor {
		data := []byte("chunk")
		return artifact.Descriptor{
			MediaType: artifact.MediaTypeRootfsChunk,
			Digest:    artifact.FromBytes(data),
			Size:      int64(len(data)),
			Annotations: map[string]string{
				artifact.AnnotationLayer:            "0",
				artifact.AnnotationOffset:           offset,
				artifact.AnnotationUncompressedSize: size,
			},
		}
	}
	manifest := artifact.Manifest{
		SchemaVersion: 1,
		MediaType:     artifact.MediaTypeManifest,
		Config:        artifact.Descriptor{MediaType: artifact.MediaTypeConfig, Digest: artifact.FromBytes([]byte("{}")), Size: 2},
		Blobs:         []artifact.Descriptor{chunk("5", "4")},
	}
	if _, _, err := CollectRootfsLayers(manifest, artifact.MediaTypeRootfsLayer, artifact.MediaTypeRootfsChunk); err == nil {
		t.Fatal("non-zero first chunk offset was accepted")
	}
	manifest.Blobs = []artifact.Descriptor{chunk("0", "4"), chunk("8", "4")}
	if _, _, err := CollectRootfsLayers(manifest, artifact.MediaTypeRootfsLayer, artifact.MediaTypeRootfsChunk); err == nil {
		t.Fatal("gap between chunks was accepted")
	}
}

func parseAnnotationInt64(descriptor artifact.Descriptor, key string) (int64, error) {
	text, ok := descriptor.Annotations[key]
	if !ok {
		return 0, &os.PathError{Op: "annotation " + key, Err: os.ErrNotExist}
	}
	value, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return 0, err
	}
	return value, nil
}

func TestSaveStreamedRootfsChunksMultipleLayers(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "source")
	layersDir := filepath.Join(dir, RootfsLayersDirectory)
	if err := os.MkdirAll(layersDir, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "config.json"), `{"version":1,"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs","cpuCount":2,"memorySize":536870912,"macAddress":"02:00:00:00:00:01"}`)
	var normalized [2][]byte
	for index, entries := range [][]testTarEntry{
		{{name: "etc/one", body: "one", mode: 0o644}},
		{{name: "etc/two", body: "two", mode: 0o644}},
	} {
		raw := makeTestTar(t, false, entries)
		var buf bytes.Buffer
		if err := NormalizeRootfsArchive(bytes.NewReader(raw), &buf); err != nil {
			t.Fatal(err)
		}
		normalized[index] = buf.Bytes()
		if err := os.WriteFile(filepath.Join(layersDir, fmt.Sprintf("%04d.tar.gz", index)), normalized[index], 0o644); err != nil {
			t.Fatal(err)
		}
	}
	img, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	store, err := artifact.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ref, _ := artifact.ParseReference("paca://example/layered:latest")
	if _, err := Save(ctx, img, ref, store, nil); err != nil {
		t.Fatal(err)
	}
	manifest, err := store.Resolve(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	layers, others, err := CollectRootfsLayers(manifest, artifact.MediaTypeRootfsLayer, artifact.MediaTypeRootfsChunk)
	if err != nil {
		t.Fatal(err)
	}
	if len(others) != 0 || len(layers) != 2 {
		t.Fatalf("layers = %d, others = %+v", len(layers), others)
	}
	for index, layer := range layers {
		if !layer.IsChunked() || layer.Index != index {
			t.Fatalf("layer %d = %+v", index, layer)
		}
		offset, err := parseAnnotationInt64(layer.Chunks[0], artifact.AnnotationOffset)
		if err != nil || offset != 0 {
			t.Fatalf("layer %d first offset = %d, %v", index, offset, err)
		}
		if layerText := layer.Chunks[0].Annotations[artifact.AnnotationLayer]; layerText != strconv.Itoa(index) {
			t.Fatalf("layer %d annotation = %q", index, layerText)
		}
	}
	out := filepath.Join(t.TempDir(), "out")
	if _, err := MaterializeStreamed(ctx, manifest, "out", out, false, store, nil); err != nil {
		t.Fatal(err)
	}
	outImage, err := Load(out)
	if err != nil {
		t.Fatal(err)
	}
	paths, err := outImage.RootfsLayers()
	if err != nil || len(paths) != 2 {
		t.Fatalf("output layers = %v, %v", paths, err)
	}
	for index, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(gunzipTest(t, data), gunzipTest(t, normalized[index])) {
			t.Fatalf("layer %d did not round-trip", index)
		}
	}
}
