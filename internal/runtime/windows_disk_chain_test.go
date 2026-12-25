package runtime

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rodent.software/paca/internal/image"
)

func writeDiskFile(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("vhd"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestWindowsRunDiskParents(t *testing.T) {
	dir := t.TempDir()
	parent := writeDiskFile(t, dir, "parent.vhdx")
	imgDir := filepath.Join(dir, "image")
	if err := os.MkdirAll(imgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	imgDisk := writeDiskFile(t, imgDir, "disk.vhdx")
	img := image.Image{
		Name:   "child",
		Dir:    imgDir,
		Config: image.Config{OS: "windows", Arch: "amd64", Boot: "disk", DiskFormat: "vhdx"},
		Chain:  image.DiskChain{Version: image.DiskChainVersion, Parents: []string{parent}},
	}

	parents, err := windowsRunDiskParents(img, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(parents) != 2 || parents[0] != parent || parents[1] != imgDisk {
		t.Fatalf("plain parents = %v", parents)
	}
	if last, err := windowsRunDiskParent(parents); err != nil || last != imgDisk {
		t.Fatalf("last parent = %q, %v", last, err)
	}

	snapshot := writeDiskFile(t, dir, "snapshot.vhdx")
	parents, err = windowsRunDiskParents(img, snapshot, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(parents) != 3 || parents[2] != snapshot {
		t.Fatalf("named snapshot parents = %v", parents)
	}

	snap1 := writeDiskFile(t, dir, "snap1.vhdx")
	snap2 := writeDiskFile(t, dir, "snap2.vhdx")
	parents, err = windowsRunDiskParents(img, snap2, []string{snap1, snap2})
	if err != nil {
		t.Fatal(err)
	}
	if len(parents) != 4 || parents[0] != parent || parents[1] != imgDisk || parents[2] != snap1 || parents[3] != snap2 {
		t.Fatalf("cache snapshot parents = %v", parents)
	}
	if _, err := windowsRunDiskParents(img, snap1, []string{snap1, snap2}); err == nil {
		t.Fatal("accepted a cache snapshot chain with the wrong final disk")
	}

	if err := os.Remove(parent); err != nil {
		t.Fatal(err)
	}
	if _, err := windowsRunDiskParents(img, "", nil); err == nil || !strings.Contains(err.Error(), "disk chain parent") {
		t.Fatalf("missing parent error = %v", err)
	}
}
