package linuxassets

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

func testScratchSparse(t *testing.T) []byte {
	t.Helper()
	raw := make([]byte, 3*scratchBlockSize)
	copy(raw[scratchBlockSize+7:], []byte("ext4-metadata"))
	path := filepath.Join(t.TempDir(), "scratch.ext4")
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	data, err := EncodeSparseFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func testArchive(t *testing.T, arch string, sparseScratch bool) ([]byte, map[string][]byte) {
	t.Helper()
	files := map[string][]byte{
		KernelVmlinuz: []byte("kernel"),
		Initramfs:     []byte("base-initramfs"),
		InitramfsNet:  []byte("net-initramfs"),
		Scratch:       []byte("scratch-template"),
	}
	if sparseScratch {
		delete(files, Scratch)
		files[ScratchSparse] = testScratchSparse(t)
	}
	if arch == "arm64" {
		files[KernelImage] = []byte("arm64-image")
	} else {
		files[InitramfsHCS] = []byte("hcs-initramfs")
	}
	var buffer bytes.Buffer
	gz, err := gzip.NewWriterLevel(&buffer, gzip.BestCompression)
	if err != nil {
		t.Fatal(err)
	}
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "assets/", Typeflag: tar.TypeDir, Mode: 0o755}); err != nil {
		t.Fatal(err)
	}
	if err := tw.WriteHeader(&tar.Header{Name: "assets/linux/", Typeflag: tar.TypeDir, Mode: 0o755}); err != nil {
		t.Fatal(err)
	}
	for name, data := range files {
		if err := tw.WriteHeader(&tar.Header{Name: "assets/linux/" + name, Mode: 0o644, Size: int64(len(data)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes(), files
}

func testServer(t *testing.T, basePath, arch string, archive []byte, sums string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var requests atomic.Int32
	prefix := strings.TrimRight(basePath, "/") + "/"
	if sums == "" {
		sum := sha256.Sum256(archive)
		sums = hex.EncodeToString(sum[:]) + "  " + BundleName(arch) + "\n"
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch r.URL.Path {
		case prefix + "SHA256SUMS":
			if _, err := io.WriteString(w, sums); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
			}
		case prefix + BundleName(arch):
			if _, err := w.Write(archive); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server, &requests
}

func TestInstallChannelArchiveIsIdempotentAndForceable(t *testing.T) {
	archive, files := testArchive(t, "amd64", true)
	server, requests := testServer(t, "/channels/stable", "amd64", archive, "")
	home := t.TempDir()
	result, err := Install(context.Background(), home, Options{
		Channel: "stable",
		Arch:    "amd64",
		BaseURL: server.URL,
		GoOS:    "linux",
		Client:  server.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Changed || result.Manifest.Channel != "stable" || result.Manifest.Version != "" || result.Manifest.Arch != "amd64" {
		t.Fatalf("result = %+v", result)
	}
	for _, name := range []string{KernelVmlinuz, Initramfs, InitramfsNet, InitramfsHCS, Scratch, ManifestName} {
		info, err := os.Stat(filepath.Join(result.Dir, name))
		if err != nil || info.Size() == 0 {
			t.Fatalf("%s: %v", name, err)
		}
	}
	raw, err := os.ReadFile(filepath.Join(result.Dir, Scratch))
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) != 3*scratchBlockSize || string(raw[scratchBlockSize+7:scratchBlockSize+7+len("ext4-metadata")]) != "ext4-metadata" {
		t.Fatalf("scratch size/content = %d bytes", len(raw))
	}
	before := requests.Load()
	again, err := Install(context.Background(), home, Options{
		Channel: "stable",
		Arch:    "amd64",
		BaseURL: server.URL,
		GoOS:    "linux",
		Client:  server.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if again.Changed || requests.Load() != before {
		t.Fatalf("repeat install changed=%v requests %d -> %d", again.Changed, before, requests.Load())
	}
	forced, err := Install(context.Background(), home, Options{
		Channel: "stable",
		Arch:    "amd64",
		BaseURL: server.URL,
		Force:   true,
		GoOS:    "linux",
		Client:  server.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !forced.Changed || requests.Load() == before {
		t.Fatalf("force install did not download again")
	}
	_ = files
}

func TestInstallOldSparseScratchArchive(t *testing.T) {
	archive, files := testArchive(t, "amd64", false)
	server, _ := testServer(t, "/channels/stable", "amd64", archive, "")
	home := t.TempDir()
	result, err := Install(context.Background(), home, Options{
		Arch:    "amd64",
		BaseURL: server.URL,
		GoOS:    "linux",
		Client:  server.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(result.Dir, Scratch))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, files[Scratch]) {
		t.Fatalf("scratch = %q", got)
	}
}

func TestInstallVersionURL(t *testing.T) {
	archive, _ := testArchive(t, "amd64", true)
	server, _ := testServer(t, "/releases/v1.2.3/artifacts", "amd64", archive, "")
	home := t.TempDir()
	result, err := Install(context.Background(), home, Options{
		Version: "v1.2.3",
		Arch:    "amd64",
		BaseURL: server.URL,
		GoOS:    "linux",
		Client:  server.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Manifest.Version != "1.2.3" || result.Manifest.Channel != "" {
		t.Fatalf("manifest = %+v", result.Manifest)
	}
}

func TestInstallChecksumMismatchWritesNothing(t *testing.T) {
	archive, _ := testArchive(t, "amd64", false)
	server, _ := testServer(t, "/channels/stable", "amd64", archive, strings.Repeat("0", 64)+"  "+BundleName("amd64")+"\n")
	home := t.TempDir()
	_, err := Install(context.Background(), home, Options{
		Arch:    "amd64",
		BaseURL: server.URL,
		GoOS:    "linux",
		Client:  server.Client(),
	})
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("error = %v", err)
	}
	if _, statErr := os.Stat(AssetDir(home)); !os.IsNotExist(statErr) {
		t.Fatalf("failed install wrote assets: %v", statErr)
	}
}

func TestExtractRejectsUnsafeEntry(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	data := []byte("bad")
	if err := tw.WriteHeader(&tar.Header{Name: "../outside", Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(data))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(data); err != nil {
		t.Fatal(err)
	}
	_ = tw.Close()
	_ = gz.Close()
	path := filepath.Join(t.TempDir(), "bad.tar.gz")
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := extractArchive(path, t.TempDir(), "linux"); err == nil || !strings.Contains(err.Error(), "unexpected entry") {
		t.Fatalf("error = %v", err)
	}
}

func TestInstallArm64AndWindowsBundleLayouts(t *testing.T) {
	armArchive, _ := testArchive(t, "arm64", true)
	armServer, _ := testServer(t, "/channels/stable", "arm64", armArchive, "")
	armHome := t.TempDir()
	armResult, err := Install(context.Background(), armHome, Options{
		Arch:    "arm64",
		BaseURL: armServer.URL,
		GoOS:    "darwin",
		Client:  armServer.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(armResult.Dir, KernelImage)); err != nil || info.Size() == 0 {
		t.Fatalf("arm64 Image: %v", err)
	}
	winArchive, _ := testArchive(t, "amd64", true)
	winServer, _ := testServer(t, "/channels/stable", "amd64", winArchive, "")
	winHome := t.TempDir()
	winResult, err := Install(context.Background(), winHome, Options{
		Arch:    "amd64",
		BaseURL: winServer.URL,
		GoOS:    "windows",
		Client:  winServer.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range RequiredFiles("windows", "amd64") {
		if info, err := os.Stat(filepath.Join(winResult.Dir, name)); err != nil || info.Size() == 0 {
			t.Fatalf("windows %s: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(winResult.Dir, Scratch)); !os.IsNotExist(err) {
		t.Fatalf("windows install wrote scratch template: %v", err)
	}
}

func TestEnsureLegacyAndOffline(t *testing.T) {
	previousVersion, previousRelease := hostVersion, hostRelease
	t.Cleanup(func() { hostVersion, hostRelease = previousVersion, previousRelease })
	SetHostVersion("1.2.3", true)
	t.Setenv(EnvOffline, "offline")
	home := t.TempDir()
	err := Ensure(context.Background(), home, EnsureOptions{Arch: "amd64"})
	if err == nil || !strings.Contains(err.Error(), "assets install-linux") {
		t.Fatalf("missing offline error = %v", err)
	}
	dir := AssetDir(home)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range RequiredFiles(runtime.GOOS, "amd64") {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := Ensure(context.Background(), home, EnsureOptions{Arch: "amd64"}); err != nil {
		t.Fatalf("legacy manual assets rejected: %v", err)
	}
}

func TestEnsureFetchesStaleRelease(t *testing.T) {
	previousVersion, previousRelease := hostVersion, hostRelease
	t.Cleanup(func() { hostVersion, hostRelease = previousVersion, previousRelease })
	t.Setenv(EnvOffline, "")
	home := t.TempDir()
	oldArchive, _ := testArchive(t, "amd64", true)
	oldServer, _ := testServer(t, "/releases/v1.0.0/artifacts", "amd64", oldArchive, "")
	if _, err := Install(context.Background(), home, Options{Version: "1.0.0", Arch: "amd64", BaseURL: oldServer.URL, GoOS: "linux", Client: oldServer.Client()}); err != nil {
		t.Fatal(err)
	}
	newArchive, _ := testArchive(t, "amd64", true)
	newServer, newRequests := testServer(t, "/releases/v1.2.3/artifacts", "amd64", newArchive, "")
	SetHostVersion("1.2.3", true)
	t.Setenv(EnvBaseURL, newServer.URL)
	var logs []string
	if err := Ensure(context.Background(), home, EnsureOptions{
		Arch:   "amd64",
		Client: newServer.Client(),
		Log:    func(message string) { logs = append(logs, message) },
	}); err != nil {
		t.Fatal(err)
	}
	manifest, err := loadManifest(AssetDir(home))
	if err != nil || manifest == nil || manifest.Version != "1.2.3" {
		t.Fatalf("manifest = %+v, %v", manifest, err)
	}
	if len(logs) == 0 || !strings.Contains(logs[0], "fetching Linux guest assets 1.2.3") {
		t.Fatalf("logs = %v", logs)
	}
	if newRequests.Load() == 0 {
		t.Fatal("stale release did not fetch new assets")
	}
}

func TestScratchSparseRoundTrip(t *testing.T) {
	raw := make([]byte, 5*scratchBlockSize)
	copy(raw[2*scratchBlockSize+3:], []byte("middle"))
	raw[len(raw)-4] = 1
	source := filepath.Join(t.TempDir(), "source")
	if err := os.WriteFile(source, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	encoded, err := EncodeSparseFile(source)
	if err != nil {
		t.Fatal(err)
	}
	if len(encoded) >= len(raw) {
		t.Fatalf("sparse encoding is not smaller: %d >= %d", len(encoded), len(raw))
	}
	destination := filepath.Join(t.TempDir(), "decoded")
	if err := DecodeSparseFile(encoded, destination); err != nil {
		t.Fatal(err)
	}
	decoded, err := os.ReadFile(destination)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(decoded, raw) {
		t.Fatal("decoded scratch differs from source")
	}
}
