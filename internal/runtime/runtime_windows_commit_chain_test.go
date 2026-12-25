//go:build windows

package runtime

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/run"
)

func TestCommitPreservesWindowsDiskChain(t *testing.T) {
	homeDir := t.TempDir()
	baseDir := home.ImageDir(homeDir, ".paca-base-windows-test")
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		t.Fatal(err)
	}
	configData, err := json.Marshal(image.Config{OS: "windows", Arch: "amd64", Boot: "disk", DiskFormat: "vhdx"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, "config.json"), configData, 0o644); err != nil {
		t.Fatal(err)
	}
	baseDisk := filepath.Join(baseDir, "disk.vhdx")
	if err := os.WriteFile(baseDisk, []byte("base"), 0o644); err != nil {
		t.Fatal(err)
	}
	agentData, err := json.Marshal(image.AgentMarker{ProtocolVersion: 1, Port: 1024, GuestOS: "windows", AgentPath: `C:\paca-agent.exe`})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, "agent.json"), agentData, 0o644); err != nil {
		t.Fatal(err)
	}
	runDir := home.RunDir(homeDir, "build-chain")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runDir, "disk.vhdx"), []byte("child-diff"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"config.json", "agent.json"} {
		data, err := os.ReadFile(filepath.Join(baseDir, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(runDir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	state := run.NewState("build-chain", ".paca-base-windows-test", baseDir, runDir, 1024)
	state.DiskParents = []string{baseDisk}
	if err := state.Save(); err != nil {
		t.Fatal(err)
	}
	if err := Commit(homeDir, "build-chain", "built-chain", true); err != nil {
		t.Fatal(err)
	}
	img, err := image.Load(home.ImageDir(homeDir, "built-chain"))
	if err != nil {
		t.Fatal(err)
	}
	if len(img.Chain.Parents) != 1 || img.Chain.Parents[0] != baseDisk {
		t.Fatalf("committed chain = %+v", img.Chain)
	}
	data, err := os.ReadFile(img.DiskPath())
	if err != nil || string(data) != "child-diff" {
		t.Fatalf("committed disk = %q, %v", data, err)
	}
	// The run disk remains usable after a non-destructive commit.
	if data, err := os.ReadFile(filepath.Join(runDir, "disk.vhdx")); err != nil || string(data) != "child-diff" {
		t.Fatalf("run disk = %q, %v", data, err)
	}
}

func TestCommitBuildMovesRunDisk(t *testing.T) {
	homeDir := t.TempDir()
	baseDir := home.ImageDir(homeDir, ".paca-base-windows-test")
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		t.Fatal(err)
	}
	configData, err := json.Marshal(image.Config{OS: "windows", Arch: "amd64", Boot: "disk", DiskFormat: "vhdx"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, "config.json"), configData, 0o644); err != nil {
		t.Fatal(err)
	}
	baseDisk := filepath.Join(baseDir, "disk.vhdx")
	if err := os.WriteFile(baseDisk, []byte("base"), 0o644); err != nil {
		t.Fatal(err)
	}
	agentData, err := json.Marshal(image.AgentMarker{ProtocolVersion: 1, Port: 1024, GuestOS: "windows", AgentPath: `C:\paca-agent.exe`})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, "agent.json"), agentData, 0o644); err != nil {
		t.Fatal(err)
	}
	runDir := home.RunDir(homeDir, "build-move")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	childDisk := filepath.Join(runDir, "disk.vhdx")
	if err := os.WriteFile(childDisk, []byte("child-diff"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"config.json", "agent.json"} {
		data, err := os.ReadFile(filepath.Join(baseDir, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(runDir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	state := run.NewState("build-move", ".paca-base-windows-test", baseDir, runDir, 1024)
	state.DiskParents = []string{baseDisk}
	if err := state.Save(); err != nil {
		t.Fatal(err)
	}
	if err := CommitBuild(homeDir, "build-move", "built-move", true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(childDisk); !os.IsNotExist(err) {
		t.Fatalf("run disk still exists after CommitBuild: %v", err)
	}
	img, err := image.Load(home.ImageDir(homeDir, "built-move"))
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(img.DiskPath()); err != nil || string(data) != "child-diff" {
		t.Fatalf("committed disk = %q, %v", data, err)
	}
	if len(img.Chain.Parents) != 1 || img.Chain.Parents[0] != baseDisk {
		t.Fatalf("committed chain = %+v", img.Chain)
	}
}
