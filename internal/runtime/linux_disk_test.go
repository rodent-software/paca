//go:build linux || darwin

package runtime

import (
	"os"
	"path/filepath"
	"testing"

	"rodent.software/paca/internal/image"
)

func TestLinuxScratchDiskBytes(t *testing.T) {
	img := image.Image{Config: image.Config{OS: "linux", DiskSize: 24 << 30}}
	if got := linuxScratchDiskBytes(img, 0); got != 24<<30 {
		t.Fatalf("image default = %d, want 24GiB", got)
	}
	if got := linuxScratchDiskBytes(img, 16<<30); got != 16<<30 {
		t.Fatalf("override = %d, want 16GiB", got)
	}
	if got := linuxScratchDiskBytes(image.Image{}, 0); got != defaultLinuxScratchDiskSize {
		t.Fatalf("fallback = %d, want default", got)
	}
}

func TestPrepareLinuxScratchDiskCustomSize(t *testing.T) {
	home := t.TempDir()
	destination := filepath.Join(t.TempDir(), "scratch.ext4")
	if err := prepareLinuxScratchDisk(home, destination, 16<<30); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(destination)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != 16<<30 {
		t.Fatalf("scratch size = %d, want 16GiB", info.Size())
	}
}

func TestPrepareLinuxScratchDiskDefaultUsesTemplate(t *testing.T) {
	home := t.TempDir()
	assetDir := filepath.Join(home, "assets", "linux")
	if err := os.MkdirAll(assetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	template := filepath.Join(assetDir, "scratch.ext4")
	if err := os.WriteFile(template, []byte("template"), 0o644); err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(t.TempDir(), "scratch.ext4")
	if err := prepareLinuxScratchDisk(home, destination, defaultLinuxScratchDiskSize); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(destination)
	if err != nil || string(data) != "template" {
		t.Fatalf("default scratch = %q, %v", data, err)
	}
}
