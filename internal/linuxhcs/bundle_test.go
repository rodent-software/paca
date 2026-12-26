package linuxhcs

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"rodent.software/paca/internal/agentbin"
)

func gzipBytes(t *testing.T, data []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	writer := gzip.NewWriter(&out)
	if _, err := writer.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// makeTarGz builds a gzipped tar with regular files in the given order.
func makeTarGz(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var out bytes.Buffer
	gz := gzip.NewWriter(&out)
	tw := tar.NewWriter(gz)
	for name, body := range entries {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), ModTime: time.Unix(1, 0)}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestAlpineRepoForArch(t *testing.T) {
	t.Setenv("PACA_ALPINE_MIRROR", "")
	t.Setenv("PACA_ALPINE_IMAGE", "")
	for arch, want := range map[string]string{
		"amd64": "https://dl-cdn.alpinelinux.org/alpine/v3.22/main/x86_64",
		"arm64": "https://dl-cdn.alpinelinux.org/alpine/v3.22/main/aarch64",
	} {
		got, err := alpineRepoForArch(arch)
		if err != nil || got != want {
			t.Errorf("alpineRepoForArch(%q) = %q, %v; want %q", arch, got, err, want)
		}
	}
	t.Setenv("PACA_ALPINE_MIRROR", "http://mirror.test/alpine/")
	t.Setenv("PACA_ALPINE_IMAGE", "alpine:3.21")
	got, err := alpineRepoForArch("amd64")
	if err != nil || got != "http://mirror.test/alpine/v3.21/main/x86_64" {
		t.Fatalf("custom repo = %q, %v", got, err)
	}
	t.Setenv("PACA_ALPINE_IMAGE", "alpine:v3.20")
	if got, err := alpineRepoForArch("arm64"); err != nil || !strings.HasSuffix(got, "/v3.20/main/aarch64") {
		t.Fatalf("versioned image repo = %q, %v", got, err)
	}
	t.Setenv("PACA_ALPINE_IMAGE", "alpine:edge")
	if got, err := alpineRepoForArch("amd64"); err != nil || !strings.HasSuffix(got, "/vedge/main/x86_64") {
		t.Fatalf("edge branch repo = %q, %v", got, err)
	}
	if _, err := alpineRepoForArch("riscv64"); err == nil {
		t.Fatal("unsupported arch was accepted")
	}
}

func TestAgentPlatformAndModuleSelection(t *testing.T) {
	if agentPlatform("amd64") != agentbin.LinuxAMD64 || agentPlatform("arm64") != agentbin.LinuxARM64 || agentPlatform("other") != agentbin.LinuxAMD64 {
		t.Fatal("agentPlatform mismatch")
	}
	amd := unionModules("amd64")
	seen := map[string]int{}
	for _, name := range amd {
		seen[name]++
	}
	if seen["hv_sock"] != 1 || seen["tun"] != 1 || seen["9p"] != 1 {
		t.Fatalf("amd64 unionModules = %v", amd)
	}
	arm := unionModules("arm64")
	armSeen := map[string]int{}
	for _, name := range arm {
		armSeen[name]++
	}
	if armSeen["tun"] != 1 || armSeen["virtio_mmio"] != 1 || armSeen["hv_sock"] != 0 {
		t.Fatalf("arm64 unionModules = %v", arm)
	}
	modules := []moduleFile{
		{guestPath: "/lib/modules/1/kernel/a.ko", data: []byte("a")},
		{guestPath: "/lib/modules/1/kernel/b.ko.gz", data: []byte("b")},
	}
	byName, err := modulesByName(modules)
	if err != nil {
		t.Fatal(err)
	}
	if byName["a"].guestPath != modules[0].guestPath || byName["b"].data[0] != 'b' {
		t.Fatalf("modulesByName = %+v", byName)
	}
	selected, err := selectModules(byName, []string{"a", "b"})
	if err != nil || len(selected) != 2 || selected[0].guestPath != modules[0].guestPath {
		t.Fatalf("selectModules = %+v, %v", selected, err)
	}
	if _, err := selectModules(byName, []string{"missing"}); err == nil || !strings.Contains(err.Error(), "missing kernel module") {
		t.Fatalf("missing module error = %v", err)
	}
}

func TestExtractArm64Image(t *testing.T) {
	payload := []byte("uncompressed-arm64-Image")
	wrapped := append([]byte("EFI-zboot-prefix"), gzipBytes(t, payload)...)
	got, err := extractArm64Image(wrapped)
	if err != nil || string(got) != string(payload) {
		t.Fatalf("extractArm64Image = %q, %v", got, err)
	}
	if _, err := extractArm64Image([]byte("no gzip payload")); err == nil {
		t.Fatal("missing gzip payload was accepted")
	}
	if _, err := extractArm64Image(gzipBytes(t, nil)); err == nil {
		t.Fatal("empty gzip payload was accepted")
	}
}

func TestWriteBundleArchiveAndAtomicFile(t *testing.T) {
	outDir := t.TempDir()
	files := map[string][]byte{
		"vmlinuz":        []byte("kernel"),
		"initramfs.cpio": []byte("initramfs"),
	}
	first := filepath.Join(outDir, "first.tar.gz")
	if err := writeBundleArchive(first, files); err != nil {
		t.Fatal(err)
	}
	second := filepath.Join(outDir, "second.tar.gz")
	if err := writeBundleArchive(second, files); err != nil {
		t.Fatal(err)
	}
	a, err := os.ReadFile(first)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(second)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Fatal("bundle archive is not deterministic")
	}
	gz, err := gzip.NewReader(bytes.NewReader(a))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	var names []string
	got := map[string]string{}
	for {
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, header.Name)
		body, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		got[header.Name] = string(body)
		if header.Typeflag == tar.TypeReg && !header.ModTime.Equal(time.Unix(0, 0)) {
			t.Fatalf("%s mtime = %v", header.Name, header.ModTime)
		}
	}
	wantNames := []string{"assets/", "assets/linux/", "assets/linux/initramfs.cpio", "assets/linux/vmlinuz"}
	if strings.Join(names, ",") != strings.Join(wantNames, ",") {
		t.Fatalf("archive names = %v, want %v", names, wantNames)
	}
	if got["assets/linux/vmlinuz"] != "kernel" || got["assets/linux/initramfs.cpio"] != "initramfs" {
		t.Fatalf("archive contents = %v", got)
	}
	// Replacing an existing bundle is atomic and leaves valid bytes.
	if err := writeBundleArchive(first, map[string][]byte{"vmlinuz": []byte("new")}); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(first); err != nil || bytes.Equal(data, a) {
		t.Fatalf("replacement bundle = %d bytes, %v", len(data), err)
	}
	regular := filepath.Join(outDir, "regular")
	if err := os.WriteFile(regular, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeBundleFileAtomic(filepath.Join(regular, "child"), []byte("x"), 0o644); err == nil {
		t.Fatal("atomic write under a regular file was accepted")
	}
}

func TestBuildBundleValidatesOptions(t *testing.T) {
	ctx := context.Background()
	if _, err := BuildBundle(ctx, BundleOptions{Arch: "riscv64", OutDir: t.TempDir(), ScratchPath: "x"}); err == nil {
		t.Fatal("unsupported arch was accepted")
	}
	if _, err := BuildBundle(ctx, BundleOptions{Arch: "amd64", ScratchPath: "x"}); err == nil {
		t.Fatal("missing output directory was accepted")
	}
	if _, err := BuildBundle(ctx, BundleOptions{Arch: "amd64", OutDir: t.TempDir()}); err == nil {
		t.Fatal("missing scratch path was accepted")
	}
}

func TestAssetHelpersAndResolve(t *testing.T) {
	if got := firstValue("", "second", "third"); got != "second" {
		t.Fatalf("firstValue = %q", got)
	}
	if got := firstValue("", ""); got != "" {
		t.Fatalf("empty firstValue = %q", got)
	}
	dir := t.TempDir()
	if err := requireAssetFile(filepath.Join(dir, "missing"), "kernel"); err == nil {
		t.Fatal("missing asset accepted")
	}
	empty := filepath.Join(dir, "empty")
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := requireAssetFile(empty, "kernel"); err == nil {
		t.Fatal("empty asset accepted")
	}
	if err := requireAssetFile(dir, "kernel"); err == nil {
		t.Fatal("directory asset accepted")
	}
	kernel := filepath.Join(dir, "vmlinuz")
	initramfs := filepath.Join(dir, "initramfs")
	if err := os.WriteFile(kernel, []byte("kernel"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(initramfs, []byte("initramfs"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := requireAssetFile(kernel, "kernel"); err != nil {
		t.Fatalf("valid kernel = %v", err)
	}
	resolved, err := Resolve(dir, kernel, initramfs)
	if err != nil || resolved.KernelPath != kernel || resolved.InitramfsPath != initramfs {
		t.Fatalf("Resolve = %+v, %v", resolved, err)
	}
	t.Setenv("PACA_LINUX_KERNEL", kernel)
	t.Setenv("PACA_LINUX_INITRAMFS", initramfs)
	resolved, err = Resolve(dir, "", "")
	if err != nil || resolved.KernelPath != kernel {
		t.Fatalf("Resolve from env = %+v, %v", resolved, err)
	}
	atomic := filepath.Join(dir, "file")
	if err := writeFileAtomic(atomic, []byte("one"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(atomic, []byte("two"), 0o640); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(atomic)
	data, readErr := os.ReadFile(atomic)
	if err != nil || readErr != nil || string(data) != "two" || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o640) {
		t.Fatalf("writeFileAtomic = %q, mode=%v, err=%v/%v", data, info.Mode(), err, readErr)
	}
	sum := sha256.Sum256([]byte("abc"))
	if got := hexSum([]byte("abc")); got != hex.EncodeToString(sum[:]) {
		t.Fatalf("hexSum = %q", got)
	}
	if err := writeFileAtomic(filepath.Join(dir, "missing", "file"), []byte("x"), 0o600); err == nil {
		t.Fatal("writeFileAtomic created a missing parent")
	}
}

func TestFetchPackageIndex(t *testing.T) {
	index := makeTarGz(t, map[string]string{"./APKINDEX": "P:linux-virt\nV:1.0-r0\n\n", "other": "x"})
	client := newTestHTTPClient(t, map[string][]byte{
		"http://example.test/APKINDEX.tar.gz": index,
	})
	got, err := fetchPackageIndex(context.Background(), client, "http://example.test")
	if err != nil || !strings.Contains(string(got), "P:linux-virt") {
		t.Fatalf("fetchPackageIndex = %q, %v", got, err)
	}
	if _, err := fetchPackageIndex(context.Background(), client, "http://example.test/missing"); err == nil || !strings.Contains(err.Error(), "HTTP 404") {
		t.Fatalf("missing index error = %v", err)
	}
	bad := newTestHTTPClient(t, map[string][]byte{"http://example.test/APKINDEX.tar.gz": []byte("not gzip")})
	if _, err := fetchPackageIndex(context.Background(), bad, "http://example.test"); err == nil || !strings.Contains(err.Error(), "decode Alpine package index") {
		t.Fatalf("bad gzip error = %v", err)
	}
	noEntry := newTestHTTPClient(t, map[string][]byte{"http://example.test/APKINDEX.tar.gz": makeTarGz(t, map[string]string{"other": "x"})})
	if _, err := fetchPackageIndex(context.Background(), noEntry, "http://example.test"); err == nil || !strings.Contains(err.Error(), "no APKINDEX") {
		t.Fatalf("missing APKINDEX error = %v", err)
	}
}

func TestFetchMkfsFilesSyntheticPackages(t *testing.T) {
	packages := mkfsPackagesForArch("arm64")
	var index strings.Builder
	responses := map[string][]byte{}
	for _, pkg := range packages {
		version := "1.0-r0"
		index.WriteString("P:" + pkg.name + "\nV:" + version + "\n\n")
		files := map[string]string{}
		for _, path := range pkg.paths {
			files[path] = pkg.name + ":" + path
		}
		responses["http://example.test/repo/"+pkg.name+"-"+version+".apk"] = makeTarGz(t, files)
	}
	client := newTestHTTPClient(t, responses)
	result, err := fetchMkfsFiles(context.Background(), client, "http://example.test/repo", []byte(index.String()), "arm64")
	if err != nil {
		t.Fatal(err)
	}
	for _, pkg := range packages {
		for _, path := range pkg.paths {
			file, ok := result[path]
			if !ok || string(file.data) != pkg.name+":"+path {
				t.Fatalf("result[%q] = %+v, ok=%v", path, file, ok)
			}
		}
	}
	// A package that lacks one of its required paths fails rather than
	// producing an initramfs with a dangling mke2fs.
	missing := map[string][]byte{}
	first := packages[0]
	missing["http://example.test/repo/"+first.name+"-1.0-r0.apk"] = makeTarGz(t, map[string]string{"unrelated": "x"})
	client = newTestHTTPClient(t, missing)
	if _, err := fetchMkfsFiles(context.Background(), client, "http://example.test/repo", []byte(index.String()), "arm64"); err == nil || !strings.Contains(err.Error(), "does not contain") {
		t.Fatalf("missing package path error = %v", err)
	}
	if _, err := fetchMkfsFiles(context.Background(), client, "http://example.test/repo", []byte("P:other\nV:1\n\n"), "arm64"); err == nil || !strings.Contains(err.Error(), "no e2fsprogs") {
		t.Fatalf("missing package version error = %v", err)
	}
}

func TestFetchLinuxVirtErrors(t *testing.T) {
	ctx := context.Background()
	httpClient := func(body []byte) *http.Client {
		return newTestHTTPClient(t, map[string][]byte{"http://example.test/pkg.apk": body})
	}
	if _, _, _, err := fetchLinuxVirt(ctx, httpClient(makeTarGz(t, map[string]string{".PKGINFO": "x"})), "http://example.test/pkg.apk", []string{"vsock"}); err == nil || !strings.Contains(err.Error(), "no boot/vmlinuz-virt") {
		t.Fatalf("missing kernel error = %v", err)
	}
	kernelOnly := makeTarGz(t, map[string]string{"boot/vmlinuz-virt": "kernel"})
	if _, _, _, err := fetchLinuxVirt(ctx, httpClient(kernelOnly), "http://example.test/pkg.apk", []string{"vsock"}); err == nil || !strings.Contains(err.Error(), "no kernel modules") {
		t.Fatalf("missing modules error = %v", err)
	}
	wrongModule := makeTarGz(t, map[string]string{
		"boot/vmlinuz-virt":               "kernel",
		"lib/modules/1.0/kernel/other.ko": "other",
	})
	if _, _, _, err := fetchLinuxVirt(ctx, httpClient(wrongModule), "http://example.test/pkg.apk", []string{"vsock"}); err == nil || !strings.Contains(err.Error(), "missing kernel module vsock") {
		t.Fatalf("missing module error = %v", err)
	}
	if _, err := parsePackageVersion([]byte("P:linux-virt\n\n"), "linux-virt"); err == nil {
		t.Fatal("package without version was accepted")
	}
}
