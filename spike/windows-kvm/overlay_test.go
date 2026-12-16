//go:build linux && amd64

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestOverlayDiskReadWriteCommit(t *testing.T) {
	dir := t.TempDir()
	baseData := make([]byte, 3*4096)
	for i := range baseData {
		baseData[i] = byte(i)
	}
	copy(baseData[0:], "BASE-CLUSTER-0")
	copy(baseData[4096:], "BASE-CLUSTER-1")
	copy(baseData[8192:], "BASE-CLUSTER-2")
	basePath := filepath.Join(dir, "base.img")
	if err := os.WriteFile(basePath, baseData, 0o644); err != nil {
		t.Fatal(err)
	}
	baseFile, err := os.Open(basePath)
	if err != nil {
		t.Fatal(err)
	}
	defer baseFile.Close()
	base, err := newFileBlockDisk(baseFile)
	if err != nil {
		t.Fatal(err)
	}
	overlayPath := filepath.Join(dir, "overlay.img")
	ov, err := newOverlayDisk(base, overlayPath, 4096)
	if err != nil {
		t.Fatal(err)
	}
	defer ov.Close()

	// Unmodified reads come from the base.
	got := make([]byte, 4096)
	if _, err := ov.ReadAt(got, 4096); err != nil {
		t.Fatal(err)
	}
	if string(got[:len("BASE-CLUSTER-1")]) != "BASE-CLUSTER-1" {
		t.Fatalf("base read = %q", got[:20])
	}
	if ov.DirtyClusters() != 0 {
		t.Fatalf("dirty = %d, want 0", ov.DirtyClusters())
	}

	// Partial write in cluster 1 must preserve the rest of that cluster.
	updated := []byte("OVERLAY-WRITE")
	if _, err := ov.WriteAt(updated, 4096+100); err != nil {
		t.Fatal(err)
	}
	if ov.DirtyClusters() != 1 {
		t.Fatalf("dirty = %d, want 1", ov.DirtyClusters())
	}
	if _, err := ov.ReadAt(got, 4096); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got[100:100+len(updated)], updated) {
		t.Fatalf("overlay write not visible")
	}
	if string(got[:len("BASE-CLUSTER-1")]) != "BASE-CLUSTER-1" {
		t.Fatalf("partial overlay write clobbered base prefix: %q", got[:20])
	}
	// Base remains unchanged.
	baseCheck := make([]byte, len(updated))
	if _, err := base.ReadAt(baseCheck, 4096+100); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(baseCheck, baseData[4096+100:4096+100+len(updated)]) {
		t.Fatalf("base changed by overlay write")
	}

	// Write spanning a cluster boundary allocates two clusters and preserves
	// bytes outside the write.
	span := bytes.Repeat([]byte{0x5a}, 32)
	if _, err := ov.WriteAt(span, 4096-16); err != nil {
		t.Fatal(err)
	}
	if ov.DirtyClusters() != 2 {
		t.Fatalf("dirty = %d, want 2", ov.DirtyClusters())
	}
	if _, err := ov.ReadAt(got, 4096-16); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got[:32], span) {
		t.Fatalf("spanning write not visible")
	}
	// Read across the boundary from base cluster 0 into overlay cluster 1.
	cross := make([]byte, 32)
	if _, err := ov.ReadAt(cross, 4096-16); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(cross, span) {
		t.Fatalf("cross read = % x", cross)
	}

	if err := ov.Sync(); err != nil {
		t.Fatal(err)
	}
	commitPath := filepath.Join(dir, "commit.img")
	if err := ov.Commit(commitPath); err != nil {
		t.Fatal(err)
	}
	committed, err := os.ReadFile(commitPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(committed) != len(baseData) {
		t.Fatalf("commit size = %d, want %d", len(committed), len(baseData))
	}
	want := append([]byte(nil), baseData...)
	copy(want[4096+100:], updated)
	copy(want[4096-16:], span)
	if !bytes.Equal(committed, want) {
		t.Fatalf("commit differs from expected merged disk")
	}
	// Base and overlay are untouched by Commit.
	afterBase, _ := os.ReadFile(basePath)
	if !bytes.Equal(afterBase, baseData) {
		t.Fatalf("base changed after commit")
	}
}

func TestOverlayDiskValidateRange(t *testing.T) {
	baseData := make([]byte, 8192)
	basePath := filepath.Join(t.TempDir(), "base.img")
	if err := os.WriteFile(basePath, baseData, 0o644); err != nil {
		t.Fatal(err)
	}
	baseFile, err := os.Open(basePath)
	if err != nil {
		t.Fatal(err)
	}
	defer baseFile.Close()
	base, err := newFileBlockDisk(baseFile)
	if err != nil {
		t.Fatal(err)
	}
	ov, err := newOverlayDisk(base, filepath.Join(t.TempDir(), "ovl"), 4096)
	if err != nil {
		t.Fatal(err)
	}
	defer ov.Close()
	buf := make([]byte, 16)
	if _, err := ov.ReadAt(buf, 8192); err == nil {
		t.Fatal("read past end succeeded")
	}
	if _, err := ov.WriteAt(buf, 8192); err == nil {
		t.Fatal("write past end succeeded")
	}
}
