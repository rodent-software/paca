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

func makeArchive(t *testing.T, gzipIt bool, entries []struct {
	name     string
	body     string
	mode     int64
	typeflag byte
	linkname string
}) []byte {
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
		mode := entry.mode
		if mode == 0 {
			mode = 0o644
		}
		typeflag := entry.typeflag
		if typeflag == 0 {
			typeflag = tar.TypeReg
		}
		header := &tar.Header{Name: entry.name, Mode: mode, Typeflag: typeflag, Linkname: entry.linkname, Size: int64(len(entry.body))}
		if err := tw.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if typeflag == tar.TypeReg {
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

func TestExtractRootfsArchiveKeepsModesAndSymlinks(t *testing.T) {
	entries := []struct {
		name     string
		body     string
		mode     int64
		typeflag byte
		linkname string
	}{
		{name: "./usr/bin/", mode: 0o755, typeflag: tar.TypeDir},
		{name: "./usr/bin/tool", body: "tool-body", mode: 0o755},
		{name: "./usr/bin/suid", body: "suid", mode: 0o4755},
		{name: "./usr/bin/link", mode: 0o777, typeflag: tar.TypeSymlink, linkname: "/usr/bin/tool"},
		{name: "./tmp", mode: 0o1777, typeflag: tar.TypeDir},
	}
	for _, gzipIt := range []bool{false, true} {
		dir := t.TempDir()
		if err := extractRootfsArchive(bytes.NewReader(makeArchive(t, gzipIt, entries)), dir); err != nil {
			t.Fatalf("gzip=%v: %v", gzipIt, err)
		}
		info, err := os.Stat(filepath.Join(dir, "usr/bin/tool"))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o755 {
			t.Fatalf("tool mode = %v", info.Mode())
		}
		suid, err := os.Stat(filepath.Join(dir, "usr/bin/suid"))
		if err != nil {
			t.Fatal(err)
		}
		if suid.Mode()&os.ModeSetuid == 0 {
			t.Fatalf("setuid bit lost: %v", suid.Mode())
		}
		link, err := os.Readlink(filepath.Join(dir, "usr/bin/link"))
		if err != nil || link != "/usr/bin/tool" {
			t.Fatalf("link = %q, %v", link, err)
		}
		tmpInfo, err := os.Stat(filepath.Join(dir, "tmp"))
		if err != nil || tmpInfo.Mode()&os.ModeSticky == 0 {
			t.Fatalf("tmp mode = %v, %v", tmpInfo, err)
		}
	}
}

func TestExtractRootfsArchiveWhiteoutAndEscape(t *testing.T) {
	dir := t.TempDir()
	entries := []struct {
		name     string
		body     string
		mode     int64
		typeflag byte
		linkname string
	}{
		{name: "etc/old", body: "old"},
	}
	if err := extractRootfsArchive(bytes.NewReader(makeArchive(t, false, entries)), dir); err != nil {
		t.Fatal(err)
	}
	whiteout := []struct {
		name     string
		body     string
		mode     int64
		typeflag byte
		linkname string
	}{
		{name: "etc/.wh.old", mode: 0o644},
		{name: "etc/new", body: "new"},
	}
	if err := extractRootfsArchive(bytes.NewReader(makeArchive(t, false, whiteout)), dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "etc/old")); !os.IsNotExist(err) {
		t.Fatalf("whiteout did not remove old file: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "etc/new")); err != nil || string(data) != "new" {
		t.Fatalf("new file = %q, %v", data, err)
	}
	escape := []struct {
		name     string
		body     string
		mode     int64
		typeflag byte
		linkname string
	}{
		{name: "../escape", body: "x"},
	}
	if err := extractRootfsArchive(bytes.NewReader(makeArchive(t, false, escape)), t.TempDir()); err == nil {
		t.Fatal("escaping archive entry was accepted")
	}
}
