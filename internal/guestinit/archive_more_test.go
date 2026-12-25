//go:build linux

package guestinit

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

func TestExtractArchiveOpqHardlinkAndSpecialEntries(t *testing.T) {
	dir := t.TempDir()
	seed := makeArchive(t, false, []struct {
		name, body string
		mode       int64
		typeflag   byte
		linkname   string
	}{
		{name: "etc/keep", body: "keep"},
		{name: "etc/old", body: "old"},
	})
	if err := extractRootfsArchive(bytes.NewReader(seed), dir); err != nil {
		t.Fatal(err)
	}
	var buffer bytes.Buffer
	tw := tar.NewWriter(&buffer)
	write := func(name string, mode int64, typ byte, body, link string) {
		t.Helper()
		h := &tar.Header{Name: name, Mode: mode, Typeflag: typ, Linkname: link, Size: int64(len(body))}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if typ == tar.TypeReg && len(body) > 0 {
			if _, err := tw.Write([]byte(body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	write("etc/.wh..wh..opq", 0o644, tar.TypeReg, "", "")
	write("etc/new", 0o644, tar.TypeReg, "new", "")
	write("bin/tool", 0o755, tar.TypeReg, "tool", "")
	write("bin/tool-link", 0o644, tar.TypeLink, "", "bin/tool")
	write("dev/null", 0o666, tar.TypeChar, "", "")
	write("run/pipe", 0o644, tar.TypeFifo, "", "")
	write("ignored", 0o644, tar.TypeCont, "", "")
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := extractRootfsArchive(bytes.NewReader(buffer.Bytes()), dir); err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"etc/keep", "etc/old", "dev/null", "run/pipe"} {
		if _, err := os.Lstat(filepath.Join(dir, gone)); !os.IsNotExist(err) {
			t.Fatalf("%s should not exist after extraction: %v", gone, err)
		}
	}
	if data, err := os.ReadFile(filepath.Join(dir, "etc/new")); err != nil || string(data) != "new" {
		t.Fatalf("etc/new = %q, %v", data, err)
	}
	linked, err := os.Stat(filepath.Join(dir, "bin/tool-link"))
	if err != nil || !os.SameFile(mustStat(t, filepath.Join(dir, "bin/tool")), linked) {
		t.Fatalf("hardlink is not the same file: %v %v", linked, err)
	}
}

func mustStat(t *testing.T, path string) os.FileInfo {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info
}

func TestExtractRootfsArchiveFileAndReplacement(t *testing.T) {
	dir := t.TempDir()
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	tw := tar.NewWriter(zw)
	for _, h := range []*tar.Header{
		{Name: "a/b", Mode: 0o755, Typeflag: tar.TypeDir},
		{Name: "a/b/file", Mode: 0o644, Typeflag: tar.TypeReg, Size: 1},
	} {
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			if _, err := tw.Write([]byte("x")); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "rootfs.tar.gz")
	if err := os.WriteFile(archive, gz.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := extractRootfsArchiveFile(archive, dir); err != nil {
		t.Fatal(err)
	}
	// Replacing a directory with a regular file and a file with a directory both
	// remove what was there first.
	replace := makeArchive(t, false, []struct {
		name, body string
		mode       int64
		typeflag   byte
		linkname   string
	}{
		{name: "a/b", body: "now a file"},
		{name: "plain", body: "was a file"},
	})
	if err := extractRootfsArchive(bytes.NewReader(replace), dir); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "a/b")); err != nil || string(data) != "now a file" {
		t.Fatalf("a/b = %q, %v", data, err)
	}
	toDir := makeArchive(t, false, []struct {
		name, body string
		mode       int64
		typeflag   byte
		linkname   string
	}{
		{name: "plain", mode: 0o755, typeflag: tar.TypeDir},
	})
	if err := extractRootfsArchive(bytes.NewReader(toDir), dir); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(dir, "plain")); err != nil || !info.IsDir() {
		t.Fatalf("plain = %v, %v", info, err)
	}
	if err := extractRootfsArchiveFile(filepath.Join(t.TempDir(), "missing.tar"), dir); err == nil {
		t.Fatal("missing archive was accepted")
	}
}

func TestInstallArchivedAgentAndSecurePaths(t *testing.T) {
	root := t.TempDir()
	if err := installArchivedAgent(root); err == nil {
		t.Fatal("missing agent was accepted")
	}
	target := filepath.Join(root, "usr/local/bin/paca-agent")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := installArchivedAgent(root); err == nil {
		t.Fatal("non-executable rootfs agent was accepted")
	}
	if err := os.Chmod(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := installArchivedAgent(root); err != nil {
		t.Fatalf("executable rootfs agent: %v", err)
	}
	for input, want := range map[string]string{
		"./etc/os-release": "etc/os-release",
		"a\\b":             "a/b",
		".":                ".",
	} {
		if got, err := secureArchivePath(input); err != nil || got != want {
			t.Errorf("secureArchivePath(%q) = %q, %v; want %q", input, got, err, want)
		}
	}
	for _, bad := range []string{"/etc/passwd", "../escape", "a/../../escape"} {
		if _, err := secureArchivePath(bad); err == nil {
			t.Errorf("secureArchivePath(%q) was accepted", bad)
		}
	}
}
