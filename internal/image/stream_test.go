package image

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"rodent.software/paca/artifact"
)

type testTarEntry struct {
	name     string
	body     string
	mode     int64
	typeflag byte
	linkname string
	modTime  time.Time
}

func makeTestTar(t *testing.T, gzipIt bool, entries []testTarEntry) []byte {
	t.Helper()
	var buffer bytes.Buffer
	var tw *tar.Writer
	var gz *gzip.Writer
	if gzipIt {
		gz = gzip.NewWriter(&buffer)
		tw = tar.NewWriter(gz)
	} else {
		tw = tar.NewWriter(&buffer)
	}
	for _, entry := range entries {
		header := &tar.Header{
			Name: entry.name, Mode: entry.mode, Typeflag: entry.typeflag,
			Linkname: entry.linkname, Size: int64(len(entry.body)), ModTime: entry.modTime,
		}
		if header.Typeflag == 0 {
			header.Typeflag = tar.TypeReg
		}
		if err := tw.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if header.Typeflag == tar.TypeReg {
			if _, err := tw.Write([]byte(entry.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if gz != nil {
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return buffer.Bytes()
}

func readTarEntries(t *testing.T, data []byte) map[string]tar.Header {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	reader := tar.NewReader(gz)
	headers := map[string]tar.Header{}
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		headers[header.Name] = *header
	}
	return headers
}

func TestNormalizeRootfsArchiveModesAndDeterminism(t *testing.T) {
	entries := []testTarEntry{
		{name: "./usr/bin/", mode: 0o755, typeflag: tar.TypeDir, modTime: time.Unix(100, 0)},
		{name: "./usr/bin/tool", body: "tool-body", mode: 0o750, modTime: time.Unix(123456, 0)},
		{name: "./usr/bin/link", mode: 0o777, typeflag: tar.TypeSymlink, linkname: "tool", modTime: time.Unix(99, 0)},
		{name: "./tmp", mode: 0o1777, typeflag: tar.TypeDir, modTime: time.Unix(50, 0)},
	}
	firstRaw := makeTestTar(t, true, entries)
	entries[1].modTime = time.Unix(999999, 0)
	secondRaw := makeTestTar(t, false, entries)
	var first, second bytes.Buffer
	if err := NormalizeRootfsArchive(bytes.NewReader(firstRaw), &first); err != nil {
		t.Fatal(err)
	}
	if err := NormalizeRootfsArchive(bytes.NewReader(secondRaw), &second); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first.Bytes(), second.Bytes()) {
		t.Fatal("normalization depended on input compression or mtime")
	}
	headers := readTarEntries(t, first.Bytes())
	if _, ok := headers["usr/bin/"]; !ok {
		t.Fatalf("directory name was not normalized: %v", headers)
	}
	tool, ok := headers["usr/bin/tool"]
	if !ok || tool.Mode != 0o750 || !tool.ModTime.Equal(reproducibleMtime) {
		t.Fatalf("tool header = %+v", tool)
	}
	link, ok := headers["usr/bin/link"]
	if !ok || link.Typeflag != tar.TypeSymlink || link.Linkname != "tool" {
		t.Fatalf("link header = %+v", link)
	}
	if headers["tmp/"].Mode&0o1000 == 0 {
		t.Fatalf("sticky bit lost: %o", headers["tmp/"].Mode)
	}
}

func TestNormalizeRootfsArchiveRejectsEscapingEntry(t *testing.T) {
	raw := makeTestTar(t, false, []testTarEntry{{name: "../escape", body: "x", mode: 0o644}})
	var out bytes.Buffer
	if err := NormalizeRootfsArchive(bytes.NewReader(raw), &out); err == nil {
		t.Fatal("escaping tar entry was accepted")
	}
}

func putTestBlob(t *testing.T, ctx context.Context, store artifact.Store, mediaType artifact.MediaType, data []byte) artifact.Descriptor {
	t.Helper()
	digest := artifact.FromBytes(data)
	if _, err := store.Put(ctx, digest, int64(len(data)), bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	return artifact.Descriptor{MediaType: mediaType, Digest: digest, Size: int64(len(data))}
}

func TestMaterializeStreamedAndSaveRootfsLayers(t *testing.T) {
	ctx := context.Background()
	sourceStore, err := artifact.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var normalized bytes.Buffer
	raw := makeTestTar(t, true, []testTarEntry{
		{name: "etc/os-release", body: "Paca", mode: 0o644},
		{name: "etc/link", mode: 0o777, typeflag: tar.TypeSymlink, linkname: "os-release"},
	})
	if err := NormalizeRootfsArchive(bytes.NewReader(raw), &normalized); err != nil {
		t.Fatal(err)
	}
	configData := []byte(`{"version":1,"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs","cpuCount":2,"memorySize":1073741824,"macAddress":"02:00:00:00:00:01"}`)
	agentData := []byte(`{"protocolVersion":1,"port":1024,"user":"root","guestOS":"linux"}`)
	config := putTestBlob(t, ctx, sourceStore, artifact.MediaTypeConfig, configData)
	agent := putTestBlob(t, ctx, sourceStore, artifact.MediaTypeAgent, agentData)
	layer := putTestBlob(t, ctx, sourceStore, artifact.MediaTypeRootfsLayer, normalized.Bytes())
	ref, _ := artifact.ParseReference("paca://local/base:latest")
	manifest := artifact.Manifest{
		SchemaVersion: 1,
		MediaType:     artifact.MediaTypeManifest,
		Config:        config,
		Blobs:         []artifact.Descriptor{agent, layer},
		Annotations: map[string]string{
			"org.paca.reference": ref.String(), "org.paca.guest.os": "linux", "org.paca.guest.arch": "amd64",
			"org.paca.disk-format": "rootfs", "org.paca.boot": "rootfs",
		},
	}
	digest, err := sourceStore.PutManifest(ctx, ref, manifest)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := sourceStore.Resolve(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "base")
	source, err := MaterializeStreamed(ctx, resolved, "base", dir, false, sourceStore, nil)
	if err != nil {
		t.Fatal(err)
	}
	if source.Digest != digest.String() || source.ChunkCount != 1 {
		t.Fatalf("source = %+v", source)
	}
	if _, err := os.Stat(filepath.Join(dir, "rootfs")); !os.IsNotExist(err) {
		t.Fatalf("MaterializeStreamed extracted rootfs: %v", err)
	}
	img, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	layers, err := img.RootfsLayers()
	if err != nil || len(layers) != 1 {
		t.Fatalf("layers = %v, %v", layers, err)
	}
	stored, err := os.ReadFile(layers[0])
	if err != nil || !bytes.Equal(stored, normalized.Bytes()) {
		t.Fatalf("stored layer differs: %v", err)
	}
	if img.Summary().DiskBytes != int64(normalized.Len()) {
		t.Fatalf("summary bytes = %d, want %d", img.Summary().DiskBytes, normalized.Len())
	}

	// Saving the streamed image must reuse the layer blob bytes verbatim and
	// produce a manifest equal to the source artifact when metadata matches.
	targetStore, err := artifact.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	outRef, _ := artifact.ParseReference("paca://local/base2:latest")
	marker := AgentMarker{ProtocolVersion: 1, Port: 1024, User: "root", GuestOS: "linux", InstalledAt: ""}
	if _, err := SaveWithOptions(ctx, img, outRef, targetStore, SaveOptions{Agent: &marker}); err != nil {
		t.Fatal(err)
	}
	saved, err := targetStore.Resolve(ctx, outRef)
	if err != nil {
		t.Fatal(err)
	}
	chunkCount := 0
	for index := range saved.Blobs {
		switch saved.Blobs[index].MediaType {
		case artifact.MediaTypeRootfsChunk:
			chunkCount++
		case artifact.MediaTypeRootfsLayer:
			t.Fatalf("saved manifest kept a monolithic rootfs layer: %+v", saved.Blobs[index])
		}
	}
	if chunkCount == 0 {
		t.Fatal("saved manifest has no rootfs chunks")
	}
	if got := saved.Annotations[artifact.AnnotationChunking]; got != RootfsChunkingAlgorithm {
		t.Fatalf("chunking annotation = %q, want %q", got, RootfsChunkingAlgorithm)
	}
	savedDir := filepath.Join(t.TempDir(), "saved")
	if _, err := MaterializeStreamed(ctx, saved, "saved", savedDir, false, targetStore, nil); err != nil {
		t.Fatal(err)
	}
	savedImage, err := Load(savedDir)
	if err != nil {
		t.Fatal(err)
	}
	savedPaths, err := savedImage.RootfsLayers()
	if err != nil || len(savedPaths) != 1 {
		t.Fatalf("saved layers = %v, %v", savedPaths, err)
	}
	savedBytes, err := os.ReadFile(savedPaths[0])
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gunzipTest(t, savedBytes), gunzipTest(t, normalized.Bytes())) {
		t.Fatal("chunked save did not round-trip the normalized rootfs tar")
	}
}

func TestImportRootfsTarWindowsStoresLayer(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("streamed rootfs import is the Windows path")
	}
	home := t.TempDir()
	tarPath := filepath.Join(t.TempDir(), "rootfs.tar.gz")
	raw := makeTestTar(t, true, []testTarEntry{
		{name: "./tmp", mode: 0o1777, typeflag: tar.TypeDir},
		{name: "./etc/os-release", body: "Paca", mode: 0o644},
		{name: "./usr/bin/link", mode: 0o777, typeflag: tar.TypeSymlink, linkname: "/etc/os-release"},
	})
	if err := os.WriteFile(tarPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	img, err := Import(home, ImportOptions{Name: "alpine", OS: "linux", Arch: "amd64", RootfsTar: tarPath})
	if err != nil {
		t.Fatal(err)
	}
	layers, err := img.RootfsLayers()
	if err != nil || len(layers) != 1 {
		t.Fatalf("layers = %v, %v", layers, err)
	}
	if _, err := os.Stat(img.RootfsPath()); !os.IsNotExist(err) {
		t.Fatalf("rootfs tree was extracted on Windows: %v", err)
	}
	data, err := os.ReadFile(layers[0])
	if err != nil {
		t.Fatal(err)
	}
	headers := readTarEntries(t, data)
	if headers["etc/os-release"].Mode != 0o644 || headers["usr/bin/link"].Linkname != "/etc/os-release" {
		t.Fatalf("normalized layer lost metadata: %+v", headers)
	}
	if _, err := Import(home, ImportOptions{Name: "bad", OS: "linux", Arch: "amd64", RootfsDir: t.TempDir()}); err == nil {
		t.Fatal("rootfs directory import was accepted on Windows")
	}
}

func TestImportOptionsRootfsTarNormalizedJSON(t *testing.T) {
	// Keep a tiny sanity check that config metadata survives streamed
	// materialization regardless of platform.
	if runtime.GOOS != "windows" {
		t.Skip("Windows streamed path")
	}
	home := t.TempDir()
	tarPath := filepath.Join(t.TempDir(), "rootfs.tar")
	raw := makeTestTar(t, false, []testTarEntry{{name: "hello", body: "hi", mode: 0o644}})
	if err := os.WriteFile(tarPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	img, err := Import(home, ImportOptions{Name: "tiny", OS: "linux", Arch: "amd64", RootfsTar: tarPath})
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(img.Dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var config Config
	if err := json.Unmarshal(data, &config); err != nil || config.OS != "linux" || config.Boot != "rootfs" {
		t.Fatalf("config = %+v, %v", config, err)
	}
}
