//go:build windows

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseShareWindows(t *testing.T) {
	host := t.TempDir()
	second := filepath.Join(host, "second")
	if err := os.Mkdir(second, 0o755); err != nil {
		t.Fatal(err)
	}
	share, err := parseShare(host, 0)
	if err != nil {
		t.Fatal(err)
	}
	if share.HostPath != host || share.Tag != filepath.Base(host) || share.MountPoint != `C:\workspace` || share.ReadOnly {
		t.Fatalf("default share = %+v", share)
	}
	share, err = parseShare(host+`:cache:C:\cache:ro`, 0)
	if err != nil {
		t.Fatal(err)
	}
	if share.Tag != "cache" || share.MountPoint != `C:\cache` || !share.ReadOnly {
		t.Fatalf("explicit share = %+v", share)
	}
	share, err = parseShare(host+`:C:\onlymount`, 1)
	if err != nil {
		t.Fatal(err)
	}
	if share.Tag != filepath.Base(host) || share.MountPoint != `C:\onlymount` || share.ReadOnly {
		t.Fatalf("mount-only share = %+v", share)
	}
	share, err = parseShare(second, 1)
	if err != nil {
		t.Fatal(err)
	}
	if share.MountPoint != `C:\paca\second` {
		t.Fatalf("second default mount = %q", share.MountPoint)
	}
	share, err = parseShare(host+`:ro`, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !share.ReadOnly || share.Tag != filepath.Base(host) || share.MountPoint != `C:\workspace` {
		t.Fatalf("read-only default share = %+v", share)
	}
	share, err = parseShare(host+`:cache:/cache:ro`, 0)
	if err != nil {
		t.Fatal(err)
	}
	if share.Tag != "cache" || share.MountPoint != "/cache" || !share.ReadOnly {
		t.Fatalf("Linux guest path share = %+v", share)
	}
	share, err = parseShare(host+`:tag:/workspace/data`, 0)
	if err != nil {
		t.Fatal(err)
	}
	if share.Tag != "tag" || share.MountPoint != "/workspace/data" {
		t.Fatalf("POSIX guest path share = %+v", share)
	}
	for _, value := range []string{
		"",
		`relative\dir`,
		filepath.Join(host, "missing"),
		host + `:bad/tag:C:\x`,
		host + `:C:\`,
		host + `:tag:extra:more`,
	} {
		if _, err := parseShare(value, 0); err == nil {
			t.Fatalf("parseShare(%q) was accepted", value)
		}
	}
}
