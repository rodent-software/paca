//go:build windows

package runtime

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/run"
)

func writeTestWindowsSnapshot(t *testing.T, homeDir, imageName string, record WindowsSnapshotRecord) {
	t.Helper()
	if record.Version == 0 {
		record.Version = windowsSnapshotVersion
	}
	if record.Name == "" {
		record.Name = "base-snap"
	}
	if record.Image == "" {
		record.Image = imageName
	}
	if record.Fingerprint == "" {
		fingerprint, err := PoolFingerprint(home.ImageDir(homeDir, imageName))
		if err != nil {
			t.Fatal(err)
		}
		record.Fingerprint = fingerprint
	}
	if record.Host == "" {
		record.Host = poolHostIdentity()
	}
	if record.Network == "" {
		record.Network = "none"
	}
	if record.CPU == 0 {
		record.CPU = 2
	}
	if record.MemoryMiB == 0 {
		record.MemoryMiB = 2048
	}
	if record.CreatedAt == "" {
		record.CreatedAt = run.CreatedAtNow()
	}
	dir := windowsSnapshotDir(homeDir, record.Name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{
		windowsSnapshotStateName: []byte("state"),
		windowsSnapshotDiskName:  []byte("disk"),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	encoded, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, windowsSnapshotRecordName), encoded, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestWindowsSnapshotStoreLifecycleAndValidation(t *testing.T) {
	homeDir := t.TempDir()
	imageName := "win-base"
	writePoolWindowsImage(t, homeDir, imageName)
	writeTestWindowsSnapshot(t, homeDir, imageName, WindowsSnapshotRecord{Name: "base-snap"})

	record, err := WindowsSnapshotLoad(homeDir, "base-snap")
	if err != nil {
		t.Fatal(err)
	}
	if record.Image != imageName || record.CPU != 2 || record.MemoryMiB != 2048 || record.Network != "none" {
		t.Fatalf("record = %+v", record)
	}
	records, err := WindowsSnapshotList(homeDir)
	if err != nil || len(records) != 1 || records[0].Name != "base-snap" {
		t.Fatalf("list = %+v, %v", records, err)
	}
	if _, err := loadWindowsSnapshotForRestore(homeDir, "base-snap", imageName, 2, 2048); err != nil {
		t.Fatalf("valid restore rejected: %v", err)
	}
	for name, check := range map[string]func() error{
		"wrong image": func() error {
			_, err := loadWindowsSnapshotForRestore(homeDir, "base-snap", "other", 2, 2048)
			return err
		},
		"wrong cpu": func() error {
			_, err := loadWindowsSnapshotForRestore(homeDir, "base-snap", imageName, 4, 2048)
			return err
		},
		"wrong memory": func() error {
			_, err := loadWindowsSnapshotForRestore(homeDir, "base-snap", imageName, 2, 4096)
			return err
		},
		"missing snapshot": func() error {
			_, err := WindowsSnapshotLoad(homeDir, "missing")
			return err
		},
		"bad name": func() error {
			return validateWindowsSnapshotName("../escape")
		},
		"hidden name": func() error {
			return validateWindowsSnapshotName(".hidden")
		},
	} {
		if err := check(); err == nil {
			t.Fatalf("%s was accepted", name)
		}
	}

	runDir := home.RunDir(homeDir, "restored")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	state := run.NewState("restored", imageName, home.ImageDir(homeDir, imageName), runDir, 8080)
	state.Snapshot = "base-snap"
	if err := state.Save(); err != nil {
		t.Fatal(err)
	}
	if err := WindowsSnapshotRemove(homeDir, "base-snap"); err == nil || !strings.Contains(err.Error(), "in use") {
		t.Fatalf("snapshot removal while referenced = %v", err)
	}
	if _, err := os.Stat(windowsSnapshotDir(homeDir, "base-snap")); err != nil {
		t.Fatalf("in-use snapshot was removed: %v", err)
	}
	if err := os.RemoveAll(runDir); err != nil {
		t.Fatal(err)
	}
	if err := WindowsSnapshotRemove(homeDir, "base-snap"); err != nil {
		t.Fatal(err)
	}
	if _, err := WindowsSnapshotLoad(homeDir, "base-snap"); err == nil {
		t.Fatal("removed snapshot still loads")
	}
}

func TestWindowsSnapshotProfileInvalidation(t *testing.T) {
	homeDir := t.TempDir()
	imageName := "win-base"
	writePoolWindowsImage(t, homeDir, imageName)
	writeTestWindowsSnapshot(t, homeDir, imageName, WindowsSnapshotRecord{Name: "stale"})

	// Changing the image disk invalidates the snapshot profile.
	if err := os.WriteFile(filepath.Join(home.ImageDir(homeDir, imageName), "disk.vhdx"), []byte("changed-disk"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadWindowsSnapshotForRestore(homeDir, "stale", imageName, 2, 2048); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("stale snapshot was accepted: %v", err)
	}
	// A host profile mismatch is rejected too.
	writeTestWindowsSnapshot(t, homeDir, imageName, WindowsSnapshotRecord{Name: "host-stale", Host: "windows\x00other"})
	if _, err := loadWindowsSnapshotForRestore(homeDir, "host-stale", imageName, 2, 2048); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("host-stale snapshot was accepted: %v", err)
	}
}

func TestWindowsSnapshotCleanupOrphans(t *testing.T) {
	homeDir := t.TempDir()
	root := windowsSnapshotRoot(homeDir)
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	makeStaging := func(name, owner string) string {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if owner != "" {
			if err := os.WriteFile(filepath.Join(dir, windowsSnapshotOwnerName), []byte(owner), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	dead := makeStaging(".tmp-dead-1", "999999999\n")
	noOwner := makeStaging(".tmp-noowner-1", "")
	live := makeStaging(".tmp-live-1", strconv.Itoa(os.Getpid())+"\n")
	if err := CleanupOrphanWindowsSnapshots(homeDir); err != nil {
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

func TestSnapshotFlagsRejectedBeforeBoot(t *testing.T) {
	homeDir := t.TempDir()
	shareHost := t.TempDir()
	for name, err := range map[string]error{
		"run nat": func() error {
			_, err := Run(context.Background(), homeDir, "missing", RunOptions{Snapshot: "snap", Network: "nat"}, nil)
			return err
		}(),
		"run share": func() error {
			_, err := Run(context.Background(), homeDir, "missing", RunOptions{Snapshot: "snap", Shares: []run.Share{{HostPath: shareHost, Tag: "x"}}}, nil)
			return err
		}(),
		"create nat": func() error {
			_, err := Create(homeDir, "missing", CreateOptions{Snapshot: "snap", Network: "nat"})
			return err
		}(),
		"create share": func() error {
			_, err := Create(homeDir, "missing", CreateOptions{Snapshot: "snap", Shares: []run.Share{{HostPath: shareHost, Tag: "x"}}})
			return err
		}(),
		"create pool": func() error {
			_, err := Create(homeDir, "missing", CreateOptions{Snapshot: "snap", Pool: true})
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

func TestCacheSnapshotRestoreRejectedBeforeBoot(t *testing.T) {
	homeDir := t.TempDir()
	files := t.TempDir()
	disk := filepath.Join(files, "disk.vhdx")
	state := filepath.Join(files, "state.vmrs")
	other := filepath.Join(files, "other.vhdx")
	for _, path := range []string{disk, state, other} {
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	shareHost := t.TempDir()
	tests := map[string]CreateOptions{
		"nat": {
			SnapshotDiskPath: disk, SnapshotStatePath: state, SnapshotDisks: []string{disk}, Network: "nat",
		},
		"pool": {
			SnapshotDiskPath: disk, SnapshotStatePath: state, SnapshotDisks: []string{disk}, Pool: true,
		},
		"share": {
			SnapshotDiskPath: disk, SnapshotStatePath: state, SnapshotDisks: []string{disk},
			Shares: []run.Share{{HostPath: shareHost, Tag: "x"}},
		},
		"missing disk": {
			SnapshotDiskPath: filepath.Join(files, "missing.vhdx"), SnapshotStatePath: state,
			SnapshotDisks: []string{filepath.Join(files, "missing.vhdx")},
		},
		"missing state": {
			SnapshotDiskPath: disk, SnapshotStatePath: filepath.Join(files, "missing.vmrs"), SnapshotDisks: []string{disk},
		},
		"empty chain": {
			SnapshotDiskPath: disk, SnapshotStatePath: state,
		},
		"wrong chain end": {
			SnapshotDiskPath: disk, SnapshotStatePath: state, SnapshotDisks: []string{other},
		},
		"named conflict": {
			Snapshot: "named", SnapshotDiskPath: disk, SnapshotStatePath: state, SnapshotDisks: []string{disk},
		},
		"state without disk": {
			SnapshotStatePath: state, SnapshotDisks: []string{disk},
		},
	}
	for name, options := range tests {
		if _, err := Create(homeDir, "missing", options); err == nil || !strings.Contains(err.Error(), "snapshot") {
			t.Fatalf("%s error = %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(homeDir, "runs")); !os.IsNotExist(err) {
		t.Fatalf("rejected snapshot restore created runs directory: %v", err)
	}
}
