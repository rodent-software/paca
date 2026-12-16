package image

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestImportRootfs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows keeps rootfs layers unextracted; see TestImportRootfsTarWindows")
	}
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

func TestImportDiskVTPM(t *testing.T) {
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
		VTPM: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !img.Config.VTPM || !img.Summary().VTPM {
		t.Fatalf("vtpm not recorded: config=%+v summary=%+v", img.Config, img.Summary())
	}
	if _, err := Import(t.TempDir(), ImportOptions{
		Name: "linux", OS: "linux", Arch: "amd64",
		RootfsDir: func() string {
			dir := t.TempDir()
			if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
				t.Fatal(err)
			}
			return dir
		}(),
		VTPM: true,
	}); err == nil || !strings.Contains(err.Error(), "Windows") {
		t.Fatalf("linux vTPM import error = %v", err)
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

func TestImportWindowsRawDiskWithEFIVars(t *testing.T) {
	home := t.TempDir()
	dir := t.TempDir()
	disk := filepath.Join(dir, "windows.raw")
	nvram := filepath.Join(dir, "efivars.bin")
	if err := os.WriteFile(disk, []byte("raw-disk"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(nvram, []byte("efi-vars"), 0o644); err != nil {
		t.Fatal(err)
	}
	img, err := Import(home, ImportOptions{
		Name:       "win-arm",
		OS:         "windows",
		Arch:       "arm64",
		Disk:       disk,
		DiskFormat: "raw",
		NVRAM:      nvram,
	})
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(img.DiskPath()) != "disk.img" {
		t.Fatalf("disk = %s", img.DiskPath())
	}
	if img.Config.DiskFormat != "raw" || img.Config.Arch != "arm64" {
		t.Fatalf("config = %+v", img.Config)
	}
	if _, err := os.Stat(filepath.Join(img.Dir, "nvram.bin")); err != nil {
		t.Fatalf("efi variable store was not imported: %v", err)
	}
	if _, err := Import(t.TempDir(), ImportOptions{
		Name: "bad", OS: "windows", Arch: "arm64", Disk: disk, DiskFormat: "qcow2",
	}); err == nil || !strings.Contains(err.Error(), "raw or vhdx") {
		t.Fatalf("unsupported disk format error = %v", err)
	}
}
