//go:build linux || darwin

package runtime

import (
	"os"
	"path/filepath"
	"testing"

	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/run"
)

func TestCommitCopiesAHostVisibleRootfs(t *testing.T) {
	homeDir := t.TempDir()
	rootfs := filepath.Join(homeDir, "build-rootfs")
	if err := os.MkdirAll(filepath.Join(rootfs, "etc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootfs, "etc", "os-release"), []byte("Paca"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(rootfs, "tmp"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(rootfs, "tmp"), os.ModeSticky|0o777); err != nil {
		t.Fatal(err)
	}
	runDir := filepath.Join(home.Runs(homeDir), "build")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	config := `{"version":1,"os":"linux","arch":"amd64","boot":"rootfs","cpuCount":2,"memorySize":2147483648,"macAddress":"02:00:00:00:00:01","diskFormat":"rootfs"}`
	if err := os.WriteFile(filepath.Join(runDir, "config.json"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	agent := `{"protocolVersion":1,"port":1024,"user":"root","guestOS":"linux"}`
	if err := os.WriteFile(filepath.Join(runDir, "agent.json"), []byte(agent), 0o644); err != nil {
		t.Fatal(err)
	}
	state := run.State{
		Name:         "build",
		RunDirectory: runDir,
		Shares: []run.Share{{
			HostPath: rootfs, Tag: "paca-root", MountPoint: "/",
		}},
	}
	if err := state.Save(); err != nil {
		t.Fatal(err)
	}

	if err := Commit(homeDir, "build", "committed", true); err != nil {
		t.Fatal(err)
	}
	img, err := image.Load(filepath.Join(homeDir, "vms", "committed"))
	if err != nil {
		t.Fatal(err)
	}
	if !img.IsRootfs() || img.Config.Boot != "rootfs" || img.Agent == nil {
		t.Fatalf("committed image = %+v", img)
	}
	if data, err := os.ReadFile(filepath.Join(img.RootfsPath(), "etc", "os-release")); err != nil || string(data) != "Paca" {
		t.Fatalf("rootfs = %q, %v", data, err)
	}
	info, err := os.Stat(filepath.Join(img.RootfsPath(), "tmp"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode() != os.ModeDir|os.ModeSticky|0o777 {
		t.Fatalf("tmp mode = %v, want dir|sticky|0777", info.Mode())
	}
}

func TestCommitRefusesAStoppedGuestRootfs(t *testing.T) {
	homeDir := t.TempDir()
	runDir := filepath.Join(home.Runs(homeDir), "build")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	config := `{"version":1,"os":"linux","arch":"amd64","boot":"rootfs","diskFormat":"rootfs"}`
	if err := os.WriteFile(filepath.Join(runDir, "config.json"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := (&run.State{Name: "build", RunDirectory: runDir}).Save(); err != nil {
		t.Fatal(err)
	}
	err := Commit(homeDir, "build", "committed", true)
	if err == nil {
		t.Fatal("a stopped guest rootfs was committed")
	}
}
