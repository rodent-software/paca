package image

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rodent.software/paca/artifact"
)

func TestDiskChainValidate(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "first.vhdx")
	second := filepath.Join(dir, "second.vhdx")
	for _, path := range []string{first, second} {
		if err := os.WriteFile(path, []byte("vhd"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	disk := filepath.Join(dir, "disk.vhdx")
	chain := DiskChain{Version: DiskChainVersion, Parents: []string{first, second}}
	if err := chain.Validate(disk, true); err != nil {
		t.Fatalf("valid chain rejected: %v", err)
	}
	for name, mutate := range map[string]func() DiskChain{
		"empty":     func() DiskChain { return DiskChain{Version: DiskChainVersion, Parents: []string{""}} },
		"duplicate": func() DiskChain { return DiskChain{Version: DiskChainVersion, Parents: []string{first, first}} },
		"self":      func() DiskChain { return DiskChain{Version: DiskChainVersion, Parents: []string{disk}} },
		"missing": func() DiskChain {
			return DiskChain{Version: DiskChainVersion, Parents: []string{filepath.Join(dir, "missing.vhdx")}}
		},
		"bad version": func() DiskChain { return DiskChain{Version: 99, Parents: []string{first}} },
	} {
		if err := mutate().Validate(disk, true); err == nil {
			t.Fatalf("invalid chain %s was accepted", name)
		}
	}
}

func TestLoadDiskChainMissingAndMalformed(t *testing.T) {
	dir := t.TempDir()
	chain, err := LoadDiskChain(dir)
	if err != nil || chain.Version != 0 || len(chain.Parents) != 0 {
		t.Fatalf("missing chain = %+v, %v", chain, err)
	}
	if err := os.WriteFile(filepath.Join(dir, DiskChainFile), []byte("not-json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadDiskChain(dir); err == nil {
		t.Fatal("malformed chain loaded")
	}
	if err := os.WriteFile(filepath.Join(dir, DiskChainFile), []byte(`{"version":99,"parents":["x"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadDiskChain(dir); err == nil || !strings.Contains(err.Error(), "unsupported") {
		t.Fatalf("unsupported version error = %v", err)
	}
}

func chainBuiltImage(t *testing.T, parentDisk string) (string, Image) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "disk.vhdx"), []byte("child"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteDiskChain(dir, DiskChain{Version: DiskChainVersion, Parents: []string{parentDisk}}); err != nil {
		t.Fatal(err)
	}
	configData, err := json.Marshal(Config{OS: "windows", Arch: "amd64", Boot: "disk", DiskFormat: "vhdx", CPUCount: 2, MemorySize: 1 << 30, MACAddress: "02:00:00:00:00:01"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), configData, 0o644); err != nil {
		t.Fatal(err)
	}
	agentData, err := json.Marshal(AgentMarker{ProtocolVersion: 1, Port: 1024, GuestOS: "windows", AgentPath: `C:\paca-agent.exe`})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "agent.json"), agentData, 0o644); err != nil {
		t.Fatal(err)
	}
	built, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return dir, built
}

func TestPublishPreservesDiskChainAndRefusesToBreakDependents(t *testing.T) {
	home := t.TempDir()
	parentDir := t.TempDir()
	parentDisk := filepath.Join(parentDir, "disk.vhdx")
	if err := os.WriteFile(parentDisk, []byte("parent"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, built := chainBuiltImage(t, parentDisk)
	source := Source{Name: "child", Definition: "child.Pacafile", DefinitionDigest: artifact.FromBytes([]byte("child")).String()}
	published, _, err := Publish(home, built, PublishOptions{Source: source})
	if err != nil {
		t.Fatal(err)
	}
	if len(published.Chain.Parents) != 1 || published.Chain.Parents[0] != parentDisk {
		t.Fatalf("published chain = %+v", published.Chain)
	}
	data, err := os.ReadFile(filepath.Join(published.Dir, DiskChainFile))
	if err != nil {
		t.Fatal(err)
	}
	var stored DiskChain
	if err := json.Unmarshal(data, &stored); err != nil || len(stored.Parents) != 1 || stored.Parents[0] != parentDisk {
		t.Fatalf("chain file = %q (%+v), %v", data, stored, err)
	}

	// The published image is now a possible parent; replacing or pruning it is
	// refused while a descendant still points at its disk.
	childParent := published.DiskPath()
	_, grandchild := chainBuiltImage(t, childParent)
	grandchildSource := Source{Name: "grandchild", Definition: "grandchild.Pacafile", DefinitionDigest: artifact.FromBytes([]byte("grandchild")).String()}
	if _, _, err := Publish(home, grandchild, PublishOptions{Source: grandchildSource}); err != nil {
		t.Fatal(err)
	}
	_, replacement := chainBuiltImage(t, parentDisk)
	replacementSource := source
	if _, _, err := Publish(home, replacement, PublishOptions{Source: replacementSource}); err == nil || !strings.Contains(err.Error(), "disk parent") {
		t.Fatalf("replacing a referenced parent error = %v", err)
	}
	for _, name := range []string{"child", "grandchild"} {
		img, err := Load(filepath.Join(home, "vms", name))
		if err != nil {
			t.Fatal(err)
		}
		if img.Source == nil {
			t.Fatalf("image %s has no source", name)
		}
		img.Source.BuiltAt = "2020-01-01T00:00:00Z"
		data, err := json.MarshalIndent(img.Source, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(img.Dir, "source.json"), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	result, err := Prune(context.Background(), home, PruneOptions{Images: true, Age: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, "vms", "child")); err != nil {
		t.Fatalf("referenced parent image was pruned: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "vms", "grandchild")); !os.IsNotExist(err) {
		t.Fatalf("unreferenced leaf image survived prune: %v", err)
	}
	if len(result.Images) != 1 || result.Images[0] != "grandchild" {
		t.Fatalf("pruned = %+v", result.Images)
	}
}
