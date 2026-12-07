//go:build darwin

package runtime

import (
	"os"
	"path/filepath"
	"testing"

	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/run"
)

func TestClaimPoolSlotAdoptsABootedGuest(t *testing.T) {
	homeDir := t.TempDir()
	imageName := "tahoe-base"
	writePoolImage(t, homeDir, imageName)
	profile, err := poolProfileFor(homeDir, imageName, CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	slotDir := home.RunDir(homeDir, "pool-test-0")
	writeBootedSlot(t, slotDir, "pool-test-0", home.ImageDir(homeDir, imageName))
	if err := withPoolLock(homeDir, func() error {
		return writePoolSlotLocked(homeDir, PoolSlot{
			Slot: "pool-test-0", Profile: profile, State: poolStateIdle,
			RunDirectory: slotDir, CreatedAt: run.CreatedAtNow(),
		})
	}); err != nil {
		t.Fatal(err)
	}

	state, ok, err := ClaimPoolSlot(homeDir, imageName, "vole-job-1", CreateOptions{Pool: true})
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("idle slot was not claimed")
	}
	if state.Name != "vole-job-1" || state.PoolSlot != "pool-test-0" || state.RunDirectory != slotDir {
		t.Fatalf("claimed state = %+v", state)
	}
	alias := home.RunDir(homeDir, "vole-job-1")
	aliasState, err := run.Load(alias)
	if err != nil {
		t.Fatalf("alias state: %v", err)
	}
	if aliasState.Name != "vole-job-1" || aliasState.RunDirectory != slotDir {
		t.Fatalf("alias = %+v", aliasState)
	}
	slots, err := PoolStatus(homeDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(slots) != 1 || slots[0].State != poolStateLeased || slots[0].Lease != "vole-job-1" {
		t.Fatalf("pool status = %+v", slots)
	}

	ReleasePoolSlot(homeDir, "vole-job-1", aliasState)
	if _, err := os.Stat(alias); !os.IsNotExist(err) {
		t.Fatalf("alias not removed: %v", err)
	}
	slots, err = PoolStatus(homeDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(slots) != 0 {
		t.Fatalf("lease record survived release: %+v", slots)
	}
}

func TestClaimPoolSlotDiscardsADeadSlot(t *testing.T) {
	homeDir := t.TempDir()
	imageName := "tahoe-base"
	writePoolImage(t, homeDir, imageName)
	profile, err := poolProfileFor(homeDir, imageName, CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	slotDir := home.RunDir(homeDir, "pool-dead-0")
	state := run.NewState("pool-dead-0", imageName, home.ImageDir(homeDir, imageName), slotDir, 1024)
	state.PID = 1 << 30 // no such process
	if err := os.MkdirAll(slotDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := state.Save(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(slotDir, run.ReadyName), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := withPoolLock(homeDir, func() error {
		return writePoolSlotLocked(homeDir, PoolSlot{
			Slot: "pool-dead-0", Profile: profile, State: poolStateIdle,
			RunDirectory: slotDir, CreatedAt: run.CreatedAtNow(),
		})
	}); err != nil {
		t.Fatal(err)
	}

	_, ok, err := ClaimPoolSlot(homeDir, imageName, "vole-job-2", CreateOptions{Pool: true})
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("dead slot was claimed")
	}
	if _, err := os.Stat(slotDir); !os.IsNotExist(err) {
		t.Fatalf("dead slot directory survived: %v", err)
	}
}

func TestClaimPoolSlotRejectsAMismatchedImage(t *testing.T) {
	homeDir := t.TempDir()
	writePoolImage(t, homeDir, "tahoe-base")
	profile, err := poolProfileFor(homeDir, "tahoe-base", CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	slotDir := home.RunDir(homeDir, "pool-test-0")
	writeBootedSlot(t, slotDir, "pool-test-0", home.ImageDir(homeDir, "tahoe-base"))
	if err := withPoolLock(homeDir, func() error {
		return writePoolSlotLocked(homeDir, PoolSlot{
			Slot: "pool-test-0", Profile: profile, State: poolStateIdle,
			RunDirectory: slotDir, CreatedAt: run.CreatedAtNow(),
		})
	}); err != nil {
		t.Fatal(err)
	}

	writePoolImage(t, homeDir, "other-image")
	_, ok, err := ClaimPoolSlot(homeDir, "other-image", "vole-job-3", CreateOptions{Pool: true})
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("slot with a different image profile was claimed")
	}
}

func writePoolImage(t *testing.T, homeDir, name string) {
	t.Helper()
	dir := home.ImageDir(homeDir, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for file, data := range map[string]string{
		"config.json": `{"version":1,"os":"darwin","arch":"arm64","cpuCount":2,"memorySize":4294967296,"macAddress":"02:00:00:00:00:01","diskFormat":"raw"}`,
		"agent.json":  `{"protocolVersion":1,"port":1024,"guestOS":"darwin"}`,
		"disk.img":    "disk",
		"nvram.bin":   "nvram",
	} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func writeBootedSlot(t *testing.T, slotDir, slot, imageDir string) {
	t.Helper()
	if err := os.MkdirAll(slotDir, 0o755); err != nil {
		t.Fatal(err)
	}
	state := run.NewState(slot, filepath.Base(imageDir), imageDir, slotDir, 1024)
	state.PID = int32(os.Getpid())
	state.PoolSlot = slot
	if err := state.Save(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(slotDir, run.ReadyName), nil, 0o644); err != nil {
		t.Fatal(err)
	}
}
