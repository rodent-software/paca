package image

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func tarRootfs(t *testing.T, gzipIt bool) string {
	t.Helper()
	var buffer bytes.Buffer
	var writer *tar.Writer
	var gz *gzip.Writer
	if gzipIt {
		gz = gzip.NewWriter(&buffer)
		writer = tar.NewWriter(gz)
	} else {
		writer = tar.NewWriter(&buffer)
	}
	write := func(header *tar.Header, body string) {
		t.Helper()
		header.Size = int64(len(body))
		if err := writer.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	write(&tar.Header{Name: "./tmp", Typeflag: tar.TypeDir, Mode: 0o1777}, "")
	write(&tar.Header{Name: "./usr/bin/tool", Typeflag: tar.TypeReg, Mode: 0o755}, "#!/bin/sh\n")
	write(&tar.Header{Name: "./usr/bin/suid", Typeflag: tar.TypeReg, Mode: 0o4755}, "#!/bin/sh\n")
	if err := writer.WriteHeader(&tar.Header{Name: "./usr/bin/tool-link", Typeflag: tar.TypeSymlink, Linkname: "tool", Mode: 0o777}); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if gz != nil {
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
	}
	name := "rootfs.tar"
	if gzipIt {
		name += ".gz"
	}
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, buffer.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestImportRootfsTarKeepsModes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX modes and symlinks are not available to a non-privileged Windows process")
	}
	for _, gzipIt := range []bool{false, true} {
		name := "plain"
		if gzipIt {
			name = "gzip"
		}
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			img, err := Import(home, ImportOptions{
				Name:      "base",
				OS:        "linux",
				Arch:      "amd64",
				RootfsTar: tarRootfs(t, gzipIt),
			})
			if err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(filepath.Join(img.RootfsPath(), "tmp"))
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode() != os.ModeDir|os.ModeSticky|0o777 {
				t.Fatalf("tmp mode = %v, want dir|sticky|0777", info.Mode())
			}
			suid, err := os.Stat(filepath.Join(img.RootfsPath(), "usr", "bin", "suid"))
			if err != nil {
				t.Fatal(err)
			}
			if suid.Mode()&os.ModeSetuid != 0 {
				t.Fatalf("imported setuid bit = %v", suid.Mode())
			}
			link, err := os.Readlink(filepath.Join(img.RootfsPath(), "usr", "bin", "tool-link"))
			if err != nil || link != "tool" {
				t.Fatalf("link = %q, %v", link, err)
			}
			body, err := os.ReadFile(filepath.Join(img.RootfsPath(), "usr", "bin", "tool"))
			if err != nil || string(body) != "#!/bin/sh\n" {
				t.Fatalf("tool = %q, %v", body, err)
			}
		})
	}
}

func TestImportRootfsTarRejectsEscapingPath(t *testing.T) {
	var buffer bytes.Buffer
	writer := tar.NewWriter(&buffer)
	if err := writer.WriteHeader(&tar.Header{Name: "../escape", Typeflag: tar.TypeReg, Mode: 0o644, Size: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	tarPath := filepath.Join(t.TempDir(), "rootfs.tar")
	if err := os.WriteFile(tarPath, buffer.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Import(t.TempDir(), ImportOptions{
		Name: "base", OS: "linux", Arch: "amd64", RootfsTar: tarPath,
	}); err == nil {
		t.Fatal("an escaping tar entry was accepted")
	}
}

func TestImportRootfsDirRestoresModes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX modes and sticky bits are not available on Windows")
	}
	home := t.TempDir()
	source := filepath.Join(t.TempDir(), "rootfs")
	if err := os.MkdirAll(filepath.Join(source, "tmp"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(source, "tmp"), os.ModeSticky|0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "hello"), []byte("hi"), 0o755); err != nil {
		t.Fatal(err)
	}
	img, err := Import(home, ImportOptions{
		Name: "base", OS: "linux", Arch: "amd64", RootfsDir: source,
	})
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.Stat(filepath.Join(img.RootfsPath(), "tmp"))
	if err != nil {
		t.Fatal(err)
	}
	if dir.Mode() != os.ModeDir|os.ModeSticky|0o777 {
		t.Fatalf("tmp mode = %v, want dir|sticky|0777", dir.Mode())
	}
	file, err := os.Stat(filepath.Join(img.RootfsPath(), "hello"))
	if err != nil {
		t.Fatal(err)
	}
	if file.Mode().Perm() != 0o755 {
		t.Fatalf("hello mode = %v, want 0755", file.Mode())
	}
}
