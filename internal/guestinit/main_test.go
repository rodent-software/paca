//go:build linux

package guestinit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRequireFileInRoot(t *testing.T) {
	root := t.TempDir()
	mustMkdirAll(t, filepath.Join(root, "bin"))
	mustMkdirAll(t, filepath.Join(root, "usr", "bin"))

	busybox := filepath.Join(root, "bin", "busybox")
	mustWriteFile(t, busybox, 0o755)
	mustSymlink(t, "/bin/busybox", filepath.Join(root, "usr", "bin", "env"))
	mustSymlink(t, "../../../bin/busybox", filepath.Join(root, "usr", "bin", "relative"))
	mustSymlink(t, "/bin/missing", filepath.Join(root, "usr", "bin", "dangling"))
	mustWriteFile(t, filepath.Join(root, "usr", "bin", "notexec"), 0o644)
	mustMkdirAll(t, filepath.Join(root, "usr", "bin", "dir"))

	// An absolute link to something outside the image must resolve inside the
	// image, not on the initramfs.
	outside := filepath.Join(t.TempDir(), "outside")
	mustWriteFile(t, outside, 0o755)
	mustSymlink(t, outside, filepath.Join(root, "usr", "bin", "outside"))

	for _, name := range []string{"usr/bin/env", "usr/bin/relative"} {
		if err := requireFileInRoot(root, name); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, name := range []string{"usr/bin/missing", "usr/bin/dangling", "usr/bin/outside", "usr/bin/notexec", "usr/bin/dir"} {
		if err := requireFileInRoot(root, name); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func mustMkdirAll(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

func mustWriteFile(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func mustSymlink(t *testing.T, target, path string) {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

func TestParseHostTime(t *testing.T) {
	seconds, ok := parseHostTime(" 1700000000 ")
	if !ok || seconds != 1700000000 {
		t.Fatalf("parseHostTime = %d, %v", seconds, ok)
	}
	for _, value := range []string{"", "0", "-1", "soon", "12x"} {
		if _, ok := parseHostTime(value); ok {
			t.Errorf("parseHostTime(%q) accepted", value)
		}
	}
}

func TestVirtio9PMountOptions(t *testing.T) {
	if !strings.Contains(virtio9PMountOptions, "version=9p2000.L") || !strings.Contains(virtio9PMountOptions, "msize=262144") {
		t.Fatalf("virtio9PMountOptions = %q", virtio9PMountOptions)
	}
}

func TestPlan9MountOptions(t *testing.T) {
	got := plan9MountOptions(7, "paca-root")
	want := "trans=fd,rfdno=7,wfdno=7,msize=65536,aname=paca-root"
	if got != want {
		t.Fatalf("plan9MountOptions = %q, want %q", got, want)
	}
}

func TestCleanGuestMountPoint(t *testing.T) {
	for _, good := range []string{"/workspace", "/data/three", "/cache/"} {
		if _, err := cleanGuestMountPoint(good); err != nil {
			t.Errorf("cleanGuestMountPoint(%q) = %v", good, err)
		}
	}
	if got, err := cleanGuestMountPoint("/cache/"); err != nil || got != "/cache" {
		t.Fatalf("cleaned /cache/ = %q, %v", got, err)
	}
	for _, bad := range []string{"", "relative", "/", "/proc/self", "/sys", "/dev/null", "/run/x", "/../etc"} {
		if _, err := cleanGuestMountPoint(bad); err == nil {
			t.Errorf("cleanGuestMountPoint(%q) was accepted", bad)
		}
	}
}
