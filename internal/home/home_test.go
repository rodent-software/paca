package home

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestDirUsesPacaHome(t *testing.T) {
	home := filepath.Join(t.TempDir(), "paca-home-test")
	t.Setenv("PACA_HOME", home)
	got, err := Dir()
	if err != nil {
		t.Fatal(err)
	}
	if got != filepath.Clean(home) {
		t.Fatalf("Dir() = %q, want %q", got, filepath.Clean(home))
	}
}

func TestDirResolvesRelativePacaHome(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("PACA_HOME", "relative-home")
	got, err := Dir()
	if err != nil {
		t.Fatal(err)
	}
	if got != filepath.Join(root, "relative-home") {
		t.Fatalf("Dir() = %q, want %q", got, filepath.Join(root, "relative-home"))
	}
}

func TestDirDefaultsToUserHome(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix HOME fallback")
	}
	temp := t.TempDir()
	t.Setenv("PACA_HOME", "")
	t.Setenv("HOME", temp)
	got, err := Dir()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(temp, ".paca"); got != want {
		t.Fatalf("Dir() = %q, want %q", got, want)
	}
}

func TestPathHelpers(t *testing.T) {
	t.Parallel()
	root := "/home/test/.paca"
	if got := VMs(root); got != filepath.Join(root, "vms") {
		t.Fatalf("VMs = %q", got)
	}
	if got := Runs(root); got != filepath.Join(root, "runs") {
		t.Fatalf("Runs = %q", got)
	}
	if got := AuditNetwork(root); got != filepath.Join(root, "audit", "network") {
		t.Fatalf("AuditNetwork = %q", got)
	}
	if got := ImageDir(root, "alpine"); got != filepath.Join(root, "vms", "alpine") {
		t.Fatalf("ImageDir = %q", got)
	}
	if got := RunDir(root, "build-1"); got != filepath.Join(root, "runs", "build-1") {
		t.Fatalf("RunDir = %q", got)
	}
	if _, err := os.Stat(root); err == nil {
		t.Fatal("path helper unexpectedly created a directory")
	}
}
