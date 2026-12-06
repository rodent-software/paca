package image

import (
	"os"
	"path/filepath"
	"testing"
)

func TestImportRootfs(t *testing.T) {
	home := t.TempDir()
	source := filepath.Join(t.TempDir(), "rootfs")
	if err := os.MkdirAll(filepath.Join(source, "etc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "etc", "os-release"), []byte("Paca"), 0o644); err != nil {
		t.Fatal(err)
	}
	img, err := Import(home, ImportOptions{
		Name:      "base",
		OS:        "linux",
		Arch:      "amd64",
		RootfsDir: source,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !img.IsRootfs() || img.Config.Boot != "rootfs" {
		t.Fatalf("image = %+v", img.Config)
	}
	data, err := os.ReadFile(filepath.Join(img.RootfsPath(), "etc", "os-release"))
	if err != nil || string(data) != "Paca" {
		t.Fatalf("rootfs = %q, %v", data, err)
	}
}

func TestImportDisk(t *testing.T) {
	home := t.TempDir()
	disk := filepath.Join(t.TempDir(), "disk.vhdx")
	if err := os.WriteFile(disk, []byte("vhdx"), 0o644); err != nil {
		t.Fatal(err)
	}
	img, err := Import(home, ImportOptions{
		Name: "win",
		OS:   "windows",
		Arch: "amd64",
		Disk: disk,
	})
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(img.DiskPath()) != "disk.vhdx" {
		t.Fatalf("disk = %s", img.DiskPath())
	}
}
