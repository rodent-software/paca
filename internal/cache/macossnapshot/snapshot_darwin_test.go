//go:build darwin

package macossnapshot

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"rodent.software/paca/internal/artifact"
)

func TestMacSnapshotterRoundTrip(t *testing.T) {
	ctx := context.Background()
	store, err := artifact.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	runDir := filepath.Join(t.TempDir(), "build-run")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	configData, err := json.Marshal(artifact.Config{
		Version:       1,
		OS:            "darwin",
		Arch:          "arm64",
		Boot:          "disk",
		DiskFormat:    "raw",
		CPUCount:      2,
		MemorySize:    4 << 30,
		MACAddress:    "02:00:00:00:00:99",
		HardwareModel: "model",
		ECID:          "ecid",
	})
	if err != nil {
		t.Fatal(err)
	}
	disk := bytes.Repeat([]byte("disk-state-"), 512)
	nvram := bytes.Repeat([]byte("nvram-state-"), 64)
	state := []byte(`{"name":"build-run","runDirectory":"` + runDir + `"}`)
	for name, data := range map[string][]byte{
		"config.json": configData,
		"disk.img":    disk,
		"nvram.bin":   nvram,
		"agent.json":  []byte(`{"protocolVersion":1,"port":1024}`),
		"run.json":    state,
	} {
		if err := os.WriteFile(filepath.Join(runDir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	stops, starts := 0, 0
	snapshotter := &Snapshotter{
		Store:   store,
		HomeDir: filepath.Dir(runDir),
		Stop: func(string) error {
			stops++
			return nil
		},
		Start: func(string) error {
			starts++
			return nil
		},
	}
	digest, err := snapshotter.Snapshot(ctx, runDir)
	if err != nil {
		t.Fatal(err)
	}
	if stops != 1 || starts != 1 {
		t.Fatalf("snapshot lifecycle = %d stops, %d starts", stops, starts)
	}
	manifest, err := store.GetManifest(ctx, digest)
	if err != nil {
		t.Fatal(err)
	}
	roles := map[artifact.MediaType]int{}
	for _, descriptor := range manifest.Blobs {
		roles[descriptor.MediaType]++
	}
	if roles[artifact.MediaTypeDiskChunk] == 0 || roles[artifact.MediaTypeNVRAM] != 1 {
		t.Fatalf("snapshot blobs = %+v", roles)
	}
	if roles[artifact.MediaTypeAgent] != 1 {
		t.Fatalf("snapshot did not preserve the agent marker: %+v", roles)
	}
	savedConfig, err := artifact.ReadAll(ctx, store, manifest.Config.Digest, manifest.Config.Size)
	if err != nil {
		t.Fatal(err)
	}
	var config artifact.Config
	if err := json.Unmarshal(savedConfig, &config); err != nil {
		t.Fatal(err)
	}
	if config.MACAddress != "" {
		t.Fatalf("snapshot kept the run MAC address %q", config.MACAddress)
	}

	if err := os.WriteFile(filepath.Join(runDir, "disk.img"), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(runDir, "nvram.bin")); err != nil {
		t.Fatal(err)
	}
	if err := snapshotter.Restore(ctx, digest, runDir); err != nil {
		t.Fatal(err)
	}
	if stops != 2 || starts != 2 {
		t.Fatalf("restore lifecycle = %d stops, %d starts", stops, starts)
	}
	restoredDisk, err := os.ReadFile(filepath.Join(runDir, "disk.img"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(restoredDisk, disk) {
		t.Fatal("restored disk does not match the snapshot")
	}
	restoredNVRAM, err := os.ReadFile(filepath.Join(runDir, "nvram.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(restoredNVRAM, nvram) {
		t.Fatal("restored NVRAM does not match the snapshot")
	}
	restoredState, err := os.ReadFile(filepath.Join(runDir, "run.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(restoredState, state) {
		t.Fatal("restore replaced the run state")
	}
}

func TestMacSnapshotterIgnoresRunMAC(t *testing.T) {
	ctx := context.Background()
	store, err := artifact.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	snapshot := func(name, mac string) artifact.Digest {
		runDir := filepath.Join(root, name)
		if err := os.MkdirAll(runDir, 0o755); err != nil {
			t.Fatal(err)
		}
		configData, err := json.Marshal(artifact.Config{
			Version: 1, OS: "darwin", Arch: "arm64", Boot: "disk",
			DiskFormat: "raw", MACAddress: mac,
		})
		if err != nil {
			t.Fatal(err)
		}
		for file, data := range map[string][]byte{
			"config.json": configData,
			"disk.img":    []byte("same disk"),
			"nvram.bin":   []byte("same nvram"),
		} {
			if err := os.WriteFile(filepath.Join(runDir, file), data, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		snapshotter := &Snapshotter{
			Store:   store,
			HomeDir: root,
			Stop:    func(string) error { return nil },
			Start:   func(string) error { return nil },
		}
		digest, err := snapshotter.Snapshot(ctx, runDir)
		if err != nil {
			t.Fatal(err)
		}
		return digest
	}
	first := snapshot("run-a", "02:00:00:00:00:01")
	second := snapshot("run-b", "02:00:00:00:00:02")
	if first != second {
		t.Fatalf("snapshots differ only by run MAC: %s != %s", first, second)
	}
}
