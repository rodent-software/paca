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

func writeRun(t *testing.T, runDir string, disk, nvram []byte) {
	t.Helper()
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
	for name, data := range map[string][]byte{
		"config.json": configData,
		"disk.img":    disk,
		"nvram.bin":   nvram,
		"agent.json":  []byte(`{"protocolVersion":1,"port":1024}`),
		"run.json":    []byte(`{"name":"build-run"}`),
	} {
		if err := os.WriteFile(filepath.Join(runDir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func testSnapshotter(t *testing.T) (*Snapshotter, *int, *int) {
	t.Helper()
	stops, starts := 0, 0
	return &Snapshotter{
		Root: filepath.Join(t.TempDir(), "snapshots"),
		Log:  func(message string) { t.Log(message) },
		Stop: func(string) error {
			stops++
			return nil
		},
		Start: func(string) error {
			starts++
			return nil
		},
	}, &stops, &starts
}

func TestSnapshotterRoundTrip(t *testing.T) {
	ctx := context.Background()
	snapshotter, stops, starts := testSnapshotter(t)
	runDir := filepath.Join(t.TempDir(), "build-run")
	disk := bytes.Repeat([]byte("disk-state-"), 512)
	nvram := bytes.Repeat([]byte("nvram-state-"), 64)
	writeRun(t, runDir, disk, nvram)
	state, err := os.ReadFile(filepath.Join(runDir, "run.json"))
	if err != nil {
		t.Fatal(err)
	}
	parent := artifact.FromBytes([]byte("parent"))
	digest, err := snapshotter.SnapshotChild(ctx, runDir, parent)
	if err != nil {
		t.Fatal(err)
	}
	if *stops != 1 || *starts != 1 {
		t.Fatalf("snapshot lifecycle = %d stops, %d starts", *stops, *starts)
	}
	snapshotDir := filepath.Join(snapshotter.Root, digest.Hex())
	if info, err := os.Stat(snapshotDir); err != nil || !info.IsDir() {
		t.Fatalf("snapshot directory %s: %v", snapshotDir, err)
	}
	recordData, err := os.ReadFile(filepath.Join(snapshotDir, metadataName))
	if err != nil {
		t.Fatal(err)
	}
	var record metadata
	if err := json.Unmarshal(recordData, &record); err != nil {
		t.Fatal(err)
	}
	if record.Parent != parent || record.Kind != "macos-native" {
		t.Fatalf("snapshot metadata = %+v", record)
	}
	if record.Clone != "apfs-clone" && record.Clone != "copy" {
		t.Fatalf("snapshot clone kind = %q", record.Clone)
	}
	if record.ConfigDigest == "" || record.AgentDigest == "" {
		t.Fatalf("snapshot did not fingerprint guest identity: %+v", record)
	}
	snapshotDisk, err := os.ReadFile(filepath.Join(snapshotDir, "disk.img"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(snapshotDisk, disk) {
		t.Fatal("snapshot disk does not match the run disk")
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
	if *stops != 2 || *starts != 2 {
		t.Fatalf("restore lifecycle = %d stops, %d starts", *stops, *starts)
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

func TestSnapshotterCopyFallback(t *testing.T) {
	ctx := context.Background()
	snapshotter, _, _ := testSnapshotter(t)
	snapshotter.Clone = func(source, target string) (string, error) {
		if err := copyFile(source, target); err != nil {
			return "", err
		}
		return "copy", nil
	}
	runDir := filepath.Join(t.TempDir(), "build-run")
	writeRun(t, runDir, []byte("disk"), []byte("nvram"))
	digest, err := snapshotter.SnapshotChild(ctx, runDir, "")
	if err != nil {
		t.Fatal(err)
	}
	recordData, err := os.ReadFile(filepath.Join(snapshotter.Root, digest.Hex(), metadataName))
	if err != nil {
		t.Fatal(err)
	}
	var record metadata
	if err := json.Unmarshal(recordData, &record); err != nil {
		t.Fatal(err)
	}
	if record.Clone != "copy" {
		t.Fatalf("clone kind = %q", record.Clone)
	}
}

func TestRestoreMissingSnapshotLeavesRun(t *testing.T) {
	snapshotter, stops, starts := testSnapshotter(t)
	runDir := filepath.Join(t.TempDir(), "build-run")
	writeRun(t, runDir, []byte("disk"), []byte("nvram"))
	err := snapshotter.Restore(context.Background(), artifact.FromBytes([]byte("missing")), runDir)
	if err == nil {
		t.Fatal("missing snapshot was accepted")
	}
	if *stops != 0 || *starts != 0 {
		t.Fatalf("missing snapshot lifecycle = %d stops, %d starts", *stops, *starts)
	}
	if data, err := os.ReadFile(filepath.Join(runDir, "disk.img")); err != nil || string(data) != "disk" {
		t.Fatalf("run disk changed: %q, %v", data, err)
	}
}

func TestRestoreRejectsDifferentBase(t *testing.T) {
	ctx := context.Background()
	snapshotter, stops, starts := testSnapshotter(t)
	runDir := filepath.Join(t.TempDir(), "build-run")
	writeRun(t, runDir, []byte("disk"), []byte("nvram"))
	digest, err := snapshotter.SnapshotChild(ctx, runDir, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runDir, "config.json"), []byte(`{"version":1,"os":"darwin","arch":"arm64","boot":"disk","diskFormat":"raw","ecid":"other"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := snapshotter.Restore(ctx, digest, runDir); err == nil {
		t.Fatal("snapshot was restored over a different base config")
	}
	if *stops != 1 || *starts != 1 {
		t.Fatalf("rejected restore lifecycle = %d stops, %d starts", *stops, *starts)
	}
}

func TestRestoreAcceptsDifferentRunMAC(t *testing.T) {
	ctx := context.Background()
	snapshotter, _, _ := testSnapshotter(t)
	runDir := filepath.Join(t.TempDir(), "build-run")
	writeRun(t, runDir, []byte("disk"), []byte("nvram"))
	digest, err := snapshotter.SnapshotChild(ctx, runDir, "")
	if err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(runDir, "config.json")
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var config artifact.Config
	if err := json.Unmarshal(data, &config); err != nil {
		t.Fatal(err)
	}
	config.MACAddress = "02:00:00:00:00:42"
	data, err = json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := snapshotter.Restore(ctx, digest, runDir); err != nil {
		t.Fatalf("restore rejected a different run MAC: %v", err)
	}
}
