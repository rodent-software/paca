//go:build darwin

package runtime

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/run"
)

func writeTestMacOSSnapshotImage(t *testing.T, homeDir, name string) {
	t.Helper()
	dir := home.ImageDir(homeDir, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for file, data := range map[string]string{
		"config.json": `{"version":1,"os":"darwin","arch":"arm64","boot":"disk","diskFormat":"raw","cpuCount":2,"memorySize":4294967296,"macAddress":"02:00:00:00:00:01"}`,
		"agent.json":  `{"protocolVersion":1,"port":8080,"guestOS":"darwin"}`,
		"disk.img":    "disk",
		"nvram.bin":   "nvram",
	} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func writeTestMacOSSnapshot(t *testing.T, homeDir, imageName string, record MacOSSnapshotRecord) {
	t.Helper()
	if record.Version == 0 {
		record.Version = macOSSnapshotVersion
	}
	if record.Name == "" {
		record.Name = "base-snap"
	}
	if record.Image == "" {
		record.Image = imageName
	}
	if record.Fingerprint == "" {
		fingerprint, err := ImageFingerprint(home.ImageDir(homeDir, imageName))
		if err != nil {
			t.Fatal(err)
		}
		record.Fingerprint = fingerprint
	}
	if record.Host == "" {
		record.Host = hostIdentity()
	}
	if record.Network == "" {
		record.Network = "none"
	}
	if record.CPU == 0 {
		record.CPU = 2
	}
	if record.MemoryMiB == 0 {
		record.MemoryMiB = 4096
	}
	if record.CreatedAt == "" {
		record.CreatedAt = run.CreatedAtNow()
	}
	dir := macOSSnapshotDir(homeDir, record.Name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{
		macOSSnapshotStateName: []byte("state"),
		macOSSnapshotDiskName:  []byte("disk"),
		macOSSnapshotNVRAMName: []byte("nvram"),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	encoded, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, macOSSnapshotRecordName), encoded, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestMacOSSnapshotStoreLifecycleAndValidation(t *testing.T) {
	homeDir := t.TempDir()
	imageName := "tahoe-base"
	writeTestMacOSSnapshotImage(t, homeDir, imageName)
	writeTestMacOSSnapshot(t, homeDir, imageName, MacOSSnapshotRecord{Name: "base-snap"})

	record, err := MacOSSnapshotLoad(homeDir, "base-snap")
	if err != nil {
		t.Fatal(err)
	}
	if record.Image != imageName || record.CPU != 2 || record.MemoryMiB != 4096 || record.Network != "none" {
		t.Fatalf("record = %+v", record)
	}
	records, err := MacOSSnapshotList(homeDir)
	if err != nil || len(records) != 1 || records[0].Name != "base-snap" {
		t.Fatalf("list = %+v, %v", records, err)
	}
	if _, err := loadMacOSSnapshotForRestore(homeDir, "base-snap", imageName, 2, 4096); err != nil {
		t.Fatalf("valid restore rejected: %v", err)
	}
	for name, check := range map[string]func() error{
		"wrong image": func() error {
			_, err := loadMacOSSnapshotForRestore(homeDir, "base-snap", "other", 2, 4096)
			return err
		},
		"wrong cpu": func() error {
			_, err := loadMacOSSnapshotForRestore(homeDir, "base-snap", imageName, 4, 4096)
			return err
		},
		"wrong memory": func() error {
			_, err := loadMacOSSnapshotForRestore(homeDir, "base-snap", imageName, 2, 2048)
			return err
		},
		"missing snapshot": func() error {
			_, err := MacOSSnapshotLoad(homeDir, "missing")
			return err
		},
		"bad name": func() error {
			return validateMacOSSnapshotName("../escape")
		},
		"hidden name": func() error {
			return validateMacOSSnapshotName(".hidden")
		},
	} {
		if err := check(); err == nil {
			t.Fatalf("%s was accepted", name)
		}
	}

	runDir := home.RunDir(homeDir, "job")
	state := run.NewState("job", imageName, home.ImageDir(homeDir, imageName), runDir, 8080)
	state.Snapshot = "base-snap"
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := state.Save(); err != nil {
		t.Fatal(err)
	}
	if err := MacOSSnapshotRemove(homeDir, "base-snap"); err == nil || !strings.Contains(err.Error(), "in use") {
		t.Fatalf("snapshot removal while referenced = %v", err)
	}
	if _, err := os.Stat(macOSSnapshotDir(homeDir, "base-snap")); err != nil {
		t.Fatalf("in-use snapshot was removed: %v", err)
	}
	if err := os.RemoveAll(runDir); err != nil {
		t.Fatal(err)
	}
	if err := MacOSSnapshotRemove(homeDir, "base-snap"); err != nil {
		t.Fatal(err)
	}
	if _, err := MacOSSnapshotLoad(homeDir, "base-snap"); err == nil {
		t.Fatal("removed snapshot still loads")
	}
}

func TestMacOSSnapshotProfileInvalidation(t *testing.T) {
	homeDir := t.TempDir()
	imageName := "tahoe-base"
	writeTestMacOSSnapshotImage(t, homeDir, imageName)
	writeTestMacOSSnapshot(t, homeDir, imageName, MacOSSnapshotRecord{Name: "stale"})
	configPath := filepath.Join(home.ImageDir(homeDir, imageName), "config.json")
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, []byte(strings.Replace(string(data), `"cpuCount":2`, `"cpuCount":4`, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadMacOSSnapshotForRestore(homeDir, "stale", imageName, 2, 4096); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("stale snapshot was accepted: %v", err)
	}
	writeTestMacOSSnapshot(t, homeDir, imageName, MacOSSnapshotRecord{Name: "host-stale", Host: "Mac\x00other"})
	if _, err := loadMacOSSnapshotForRestore(homeDir, "host-stale", imageName, 2, 4096); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("host-stale snapshot was accepted: %v", err)
	}
}

func TestMacOSSnapshotCleanupOrphans(t *testing.T) {
	homeDir := t.TempDir()
	root := macOSSnapshotRoot(homeDir)
	makeStaging := func(name, owner string) string {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if owner != "" {
			if err := os.WriteFile(filepath.Join(dir, macOSSnapshotOwnerName), []byte(owner), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	dead := makeStaging(".tmp-dead-1", "999999999\n")
	noOwner := makeStaging(".tmp-noowner-1", "")
	live := makeStaging(".tmp-live-1", strconv.Itoa(os.Getpid())+"\n")
	if err := CleanupOrphanMacOSSnapshots(homeDir); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{dead, noOwner} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("orphan staging %s survived: %v", path, err)
		}
	}
	if _, err := os.Stat(live); err != nil {
		t.Fatalf("live staging was removed: %v", err)
	}
}

func TestMacOSSnapshotFlagsRejectedBeforeBoot(t *testing.T) {
	homeDir := t.TempDir()
	imageName := "tahoe-base"
	writeTestMacOSSnapshotImage(t, homeDir, imageName)
	shareHost := t.TempDir()
	for name, err := range map[string]error{
		"create nat": func() error {
			_, err := Create(homeDir, imageName, CreateOptions{Name: "job", Snapshot: "snap", Network: "nat"})
			return err
		}(),
		"create share": func() error {
			_, err := Create(homeDir, imageName, CreateOptions{Name: "job", Snapshot: "snap", Shares: []run.Share{{HostPath: shareHost, Tag: "x"}}})
			return err
		}(),
		"create publish": func() error {
			_, err := Create(homeDir, imageName, CreateOptions{Name: "job", Snapshot: "snap", Publish: []string{"8080:80"}})
			return err
		}(),
		"create secret": func() error {
			_, err := Create(homeDir, imageName, CreateOptions{Name: "job", Snapshot: "snap", Secrets: []run.SecretSpec{{ID: "x", Source: "file:/tmp/x"}}})
			return err
		}(),
		"run nat": func() error {
			_, err := Run(context.Background(), homeDir, imageName, RunOptions{Name: "job", Snapshot: "snap", Network: "nat"}, nil)
			return err
		}(),
	} {
		if err == nil || !strings.Contains(err.Error(), "snapshot") {
			t.Fatalf("%s error = %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(homeDir, "runs")); !os.IsNotExist(err) {
		t.Fatalf("rejected snapshot options created runs directory: %v", err)
	}
}

func TestMacOSSnapshotCloneRunDir(t *testing.T) {
	homeDir := t.TempDir()
	imageName := "tahoe-base"
	writeTestMacOSSnapshotImage(t, homeDir, imageName)
	writeTestMacOSSnapshot(t, homeDir, imageName, MacOSSnapshotRecord{Name: "base-snap"})
	runDir := home.RunDir(homeDir, "job")
	if err := cloneMacOSSnapshotRunDir(home.ImageDir(homeDir, imageName), macOSSnapshotDir(homeDir, "base-snap"), runDir); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"config.json", "agent.json", "disk.img", "nvram.bin"} {
		if _, err := os.Stat(filepath.Join(runDir, name)); err != nil {
			t.Fatalf("run dir missing %s: %v", name, err)
		}
	}
	disk, err := os.ReadFile(filepath.Join(runDir, "disk.img"))
	if err != nil || string(disk) != "disk" {
		t.Fatalf("restored disk = %q, %v", disk, err)
	}
}

func TestMacOSSnapshotCreateRejectedBeforeStoreOnUnsupportedHost(t *testing.T) {
	if runtime.GOARCH == "arm64" {
		t.Skip("live VZ snapshot creation is tested on Apple silicon")
	}
	homeDir := t.TempDir()
	writeTestMacOSSnapshotImage(t, homeDir, "tahoe-base")
	_, err := MacOSSnapshotCreate(context.Background(), homeDir, "tahoe-base", SnapshotCreateOptions{Name: "snap"})
	if err == nil || !strings.Contains(err.Error(), "Apple silicon") {
		t.Fatalf("MacOSSnapshotCreate = %v", err)
	}
	if _, statErr := os.Stat(macOSSnapshotRoot(homeDir)); !os.IsNotExist(statErr) {
		t.Fatalf("rejected snapshot create created snapshot root: %v", statErr)
	}
}
