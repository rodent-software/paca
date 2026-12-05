//go:build darwin

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseShare(t *testing.T) {
	host := t.TempDir()
	share, err := parseShare(host+":cache:/cache:ro", 0)
	if err != nil {
		t.Fatal(err)
	}
	if share.HostPath != host || share.Tag != "cache" || share.MountPoint != "/cache" || !share.ReadOnly {
		t.Fatalf("share = %+v", share)
	}
	if _, err := parseShare("/does/not/exist", 0); err == nil {
		t.Fatal("missing share was accepted")
	}
	another := filepath.Join(host, "another")
	if err := os.Mkdir(another, 0o755); err != nil {
		t.Fatal(err)
	}
	share, err = parseShare(another, 1)
	if err != nil {
		t.Fatal(err)
	}
	if share.Tag != "another" || share.MountPoint != "/Volumes/paca/another" {
		t.Fatalf("default share = %+v", share)
	}
}
