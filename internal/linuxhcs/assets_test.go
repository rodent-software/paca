package linuxhcs

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestParsePackageVersion(t *testing.T) {
	index := "P:other\nV:1.0-r0\n\nP:linux-virt\nV:6.12.122-r0\nA:x86_64\n\n"
	version, err := parsePackageVersion([]byte(index), "linux-virt")
	if err != nil {
		t.Fatal(err)
	}
	if version != "6.12.122-r0" {
		t.Fatalf("version = %q", version)
	}
	if _, err := parsePackageVersion([]byte(index), "missing"); err == nil {
		t.Fatal("missing package was accepted")
	}
}

func testModule(version, name string) moduleFile {
	return moduleFile{
		guestPath: "/lib/modules/" + version + "/kernel/test/" + name + ".ko",
		data:      []byte("module-" + name),
	}
}

func TestBuildInitramfsIsValidCpioGzip(t *testing.T) {
	data, err := buildInitramfs([]byte("init-binary"), []byte("agent-binary"), []byte("net-binary"), "6.12.122-0-virt", []moduleFile{
		testModule("6.12.122-0-virt", "vsock"),
		testModule("6.12.122-0-virt", "hv_sock"),
	}, map[string]apkFile{
		"sbin/mke2fs":            {path: "sbin/mke2fs", mode: 0100755, data: []byte("mkfs-binary")},
		"usr/lib/libext2fs.so.2": {path: "usr/lib/libext2fs.so.2", mode: 0100644, data: []byte("libext2fs")},
	})
	if err != nil {
		t.Fatal(err)
	}
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(gz)
	gz.Close()
	if err != nil {
		t.Fatal(err)
	}
	entries := map[string]struct {
		mode uint32
		data string
	}{}
	for offset := 0; offset+110 <= len(raw); {
		if string(raw[offset:offset+6]) != "070701" {
			t.Fatalf("bad cpio magic at %d: %q", offset, raw[offset:offset+6])
		}
		field := func(index int) uint32 {
			var value uint32
			for _, c := range raw[offset+6+index*8 : offset+6+(index+1)*8] {
				var digit uint32
				switch {
				case c >= '0' && c <= '9':
					digit = uint32(c - '0')
				case c >= 'A' && c <= 'F':
					digit = uint32(c-'A') + 10
				default:
					t.Fatalf("invalid cpio field byte %q", c)
				}
				value = value*16 + digit
			}
			return value
		}
		mode, size, namesize := field(1), field(6), field(11)
		name := string(raw[offset+110 : offset+110+int(namesize)-1])
		header := 110 + int(namesize)
		headerPadded := (header + 3) &^ 3
		contentStart := offset + headerPadded
		content := raw[contentStart : contentStart+int(size)]
		if name == "TRAILER!!!" {
			break
		}
		entries[name] = struct {
			mode uint32
			data string
		}{mode: mode, data: string(content)}
		offset = contentStart + (int(size)+3)&^3
	}
	for name, want := range map[string]string{
		"init":             "init-binary",
		"paca-agent":       "agent-binary",
		"paca-net":         "net-binary",
		"etc/paca-modules": "/lib/modules/6.12.122-0-virt/kernel/test/vsock.ko\n/lib/modules/6.12.122-0-virt/kernel/test/hv_sock.ko\n",
		"lib/modules/6.12.122-0-virt/kernel/test/vsock.ko":   "module-vsock",
		"lib/modules/6.12.122-0-virt/kernel/test/hv_sock.ko": "module-hv_sock",
		"sbin/mke2fs":            "mkfs-binary",
		"usr/lib/libext2fs.so.2": "libext2fs",
	} {
		entry, ok := entries[name]
		if !ok {
			t.Fatalf("initramfs missing %s; entries=%v", name, entries)
		}
		if entry.data != want {
			t.Fatalf("%s data = %q, want %q", name, entry.data, want)
		}
	}
	if entries["init"].mode != 0100755 {
		t.Fatalf("init mode = %#o", entries["init"].mode)
	}
	if entries["paca-net"].mode != 0100755 {
		t.Fatalf("paca-net mode = %#o", entries["paca-net"].mode)
	}
	if entries["sbin/mke2fs"].mode != 0100755 {
		t.Fatalf("mke2fs mode = %#o", entries["sbin/mke2fs"].mode)
	}
}

func TestFetchAPKFilesResolvesSymlink(t *testing.T) {
	var apk bytes.Buffer
	gz := gzip.NewWriter(&apk)
	archive := tar.NewWriter(gz)
	if err := archive.WriteHeader(&tar.Header{Name: "usr/lib/libblkid.so.1", Typeflag: tar.TypeSymlink, Linkname: "libblkid.so.1.1.0", Mode: 0o777}); err != nil {
		t.Fatal(err)
	}
	body := "blkid-bytes"
	if err := archive.WriteHeader(&tar.Header{Name: "usr/lib/libblkid.so.1.1.0", Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(body)), ModTime: time.Unix(1, 0)}); err != nil {
		t.Fatal(err)
	}
	if _, err := archive.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	client := newTestHTTPClient(t, map[string][]byte{"http://example.test/pkg.apk": apk.Bytes()})
	result := map[string]apkFile{}
	if err := fetchAPKFiles(t.Context(), client, "http://example.test/pkg.apk", []string{"usr/lib/libblkid.so.1"}, result); err != nil {
		t.Fatal(err)
	}
	if string(result["usr/lib/libblkid.so.1"].data) != body {
		t.Fatalf("resolved file = %+v", result["usr/lib/libblkid.so.1"])
	}
}

func TestFetchLinuxVirtFromSyntheticAPK(t *testing.T) {
	var apk bytes.Buffer
	gz := gzip.NewWriter(&apk)
	archive := tar.NewWriter(gz)
	write := func(name string, body string) {
		t.Helper()
		if err := archive.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), ModTime: time.Unix(1, 0)}); err != nil {
			t.Fatal(err)
		}
		if _, err := archive.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	write(".PKGINFO", "pkgname = linux-virt")
	write("boot/vmlinuz-virt", "kernel-bytes")
	write("lib/modules/1.2.3-virt/kernel/net/vmw_vsock/vsock.ko.gz", func() string {
		var buf bytes.Buffer
		w := gzip.NewWriter(&buf)
		_, _ = w.Write([]byte("vsock-module"))
		_ = w.Close()
		return buf.String()
	}())
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	client := newTestHTTPClient(t, map[string][]byte{
		"http://example.test/linux-virt-1.2.3-r0.apk": apk.Bytes(),
	})
	kernel, kernelVersion, modules, err := fetchLinuxVirt(t.Context(), client, "http://example.test/linux-virt-1.2.3-r0.apk", []string{"vsock"})
	if err != nil {
		t.Fatal(err)
	}
	if string(kernel) != "kernel-bytes" || kernelVersion != "1.2.3-virt" {
		t.Fatalf("kernel = %q, version = %q", kernel, kernelVersion)
	}
	if len(modules) != 1 || modules[0].guestPath != "/lib/modules/1.2.3-virt/kernel/net/vmw_vsock/vsock.ko" || string(modules[0].data) != "vsock-module" {
		t.Fatalf("modules = %+v", modules)
	}
}

func TestResolveMissingAssetsMessage(t *testing.T) {
	_, err := Resolve(t.TempDir(), "", "")
	if err == nil || !strings.Contains(err.Error(), "assets install-linux") {
		t.Fatalf("error = %v", err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) { return f(request) }

func newTestHTTPClient(t *testing.T, responses map[string][]byte) *http.Client {
	t.Helper()
	return &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		body, ok := responses[request.URL.String()]
		if !ok {
			return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader("not found")), Request: request}, nil
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(body)), Request: request, ContentLength: int64(len(body))}, nil
	})}
}

func TestMkfsPackagesChooseLoaderForArch(t *testing.T) {
	for arch, want := range map[string]string{"amd64": "lib/ld-musl-x86_64.so.1", "arm64": "lib/ld-musl-aarch64.so.1"} {
		found := false
		for _, pkg := range mkfsPackagesForArch(arch) {
			if pkg.name == "musl" && len(pkg.paths) == 1 && pkg.paths[0] == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s mkfs packages do not include %s", arch, want)
		}
	}
}
