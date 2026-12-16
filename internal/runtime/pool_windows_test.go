//go:build windows

package runtime

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/run"
)

func TestClaimPoolSlotAdoptsABootedWindowsGuest(t *testing.T) {
	homeDir := t.TempDir()
	imageName := "win-base"
	writePoolWindowsImage(t, homeDir, imageName)
	profile, err := poolProfileFor(homeDir, imageName, CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if profile.Network != "none" {
		t.Fatalf("profile network = %q, want none", profile.Network)
	}
	slotDir := home.RunDir(homeDir, "pool-test-0")
	writeBootedWindowsSlot(t, slotDir, "pool-test-0", home.ImageDir(homeDir, imageName))
	if err := withPoolLock(homeDir, func() error {
		return writePoolSlotLocked(homeDir, PoolSlot{
			Slot: "pool-test-0", Profile: profile, State: poolStateIdle,
			RunDirectory: slotDir, CreatedAt: run.CreatedAtNow(),
		})
	}); err != nil {
		t.Fatal(err)
	}

	state, ok, err := ClaimPoolSlot(homeDir, imageName, "job-1", CreateOptions{Pool: true})
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("idle slot was not claimed")
	}
	if state.Name != "job-1" || state.PoolSlot != "pool-test-0" || state.RunDirectory != slotDir {
		t.Fatalf("claimed state = %+v", state)
	}
	alias := home.RunDir(homeDir, "job-1")
	aliasState, err := run.Load(alias)
	if err != nil {
		t.Fatalf("alias state: %v", err)
	}
	if aliasState.Name != "job-1" || aliasState.RunDirectory != slotDir {
		t.Fatalf("alias = %+v", aliasState)
	}
	slots, err := PoolStatus(homeDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(slots) != 1 || slots[0].State != poolStateLeased || slots[0].Lease != "job-1" {
		t.Fatalf("pool status = %+v", slots)
	}

	ReleasePoolSlot(homeDir, "job-1", aliasState)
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

func TestClaimPoolSlotDiscardsADeadWindowsSlot(t *testing.T) {
	homeDir := t.TempDir()
	imageName := "win-base"
	writePoolWindowsImage(t, homeDir, imageName)
	profile, err := poolProfileFor(homeDir, imageName, CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	slotDir := home.RunDir(homeDir, "pool-dead-0")
	state := run.NewState("pool-dead-0", imageName, home.ImageDir(homeDir, imageName), slotDir, 8080)
	state.PID = 1 << 30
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

	_, ok, err := ClaimPoolSlot(homeDir, imageName, "job-2", CreateOptions{Pool: true})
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

func TestPoolEligibilityWindows(t *testing.T) {
	if !poolEligible(CreateOptions{Network: "none"}) {
		t.Fatal("none network should be pool eligible")
	}
	if poolEligible(CreateOptions{Network: "nat"}) {
		t.Fatal("nat network should not be pool eligible")
	}
	if poolEligible(CreateOptions{Network: "none", Publish: []string{"8080:80"}}) {
		t.Fatal("publish should not be pool eligible")
	}
}

func writePoolWindowsImage(t *testing.T, homeDir, name string) {
	t.Helper()
	dir := home.ImageDir(homeDir, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for file, data := range map[string]string{
		"config.json": `{"version":1,"os":"windows","arch":"amd64","cpuCount":2,"memorySize":4294967296,"diskFormat":"vhdx","boot":"disk"}`,
		"agent.json":  `{"protocolVersion":1,"port":8080,"guestOS":"windows"}`,
		"disk.vhdx":   "disk",
	} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func writeBootedWindowsSlot(t *testing.T, slotDir, slot, imageDir string) {
	t.Helper()
	if err := os.MkdirAll(slotDir, 0o755); err != nil {
		t.Fatal(err)
	}
	state := run.NewState(slot, filepath.Base(imageDir), imageDir, slotDir, 8080)
	state.PID = int32(os.Getpid())
	state.PoolSlot = slot
	if err := state.Save(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(slotDir, run.ReadyName), nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPoolRejectsVTPMImageBeforeBoot(t *testing.T) {
	homeDir := t.TempDir()
	imageName := "win-vtpm-pool"
	writePoolWindowsImage(t, homeDir, imageName)
	configPath := filepath.Join(home.ImageDir(homeDir, imageName), "config.json")
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, []byte(strings.Replace(string(data), `"diskFormat":"vhdx"`, `"diskFormat":"vhdx","vtpm":true`, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := PoolFill(homeDir, imageName, CreateOptions{}, 1); err == nil || !strings.Contains(err.Error(), "--vtpm") {
		t.Fatalf("PoolFill vTPM image = %v", err)
	}
	if _, err := os.Stat(poolRoot(homeDir)); !os.IsNotExist(err) {
		t.Fatalf("rejected pool fill created pool root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(homeDir, "runs")); !os.IsNotExist(err) {
		t.Fatalf("rejected pool fill created runs directory: %v", err)
	}
	writePoolWindowsImage(t, homeDir, "win-normal")
	if err := PoolFill(homeDir, "win-normal", CreateOptions{VTPM: true}, 1); err == nil || !strings.Contains(err.Error(), "--vtpm") {
		t.Fatalf("PoolFill VTPM option = %v", err)
	}
}

func TestPoolDrainMarkerBlocksFill(t *testing.T) {
	homeDir := t.TempDir()
	writePoolWindowsImage(t, homeDir, "win-base")
	if err := os.MkdirAll(poolRoot(homeDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(poolRoot(homeDir), poolDrainName), []byte("test"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := PoolFill(homeDir, "win-base", CreateOptions{}, 1); err == nil || !strings.Contains(err.Error(), "draining") {
		t.Fatalf("PoolFill while draining = %v", err)
	}
	if removed, err := PoolDrain(homeDir); err != nil || removed != 0 {
		t.Fatalf("PoolDrain empty = %d, %v", removed, err)
	}
	if _, err := os.Stat(filepath.Join(poolRoot(homeDir), poolDrainName)); !os.IsNotExist(err) {
		t.Fatalf("drain marker survived: %v", err)
	}
}

func TestPoolProfileForLinuxRootfsImage(t *testing.T) {
	homeDir := t.TempDir()
	writeStreamedLinuxImage(t, homeDir, "alpine", 2)
	profile, err := poolProfileFor(homeDir, "alpine", CreateOptions{})
	if err != nil {
		t.Fatalf("poolProfileFor Linux image: %v", err)
	}
	if profile.Image != "alpine" || profile.Fingerprint == "" || profile.Network != "none" || profile.RootfsMode != "" {
		t.Fatalf("profile = %+v", profile)
	}
	diskProfile, err := poolProfileFor(homeDir, "alpine", CreateOptions{RootfsMode: "disk"})
	if err != nil {
		t.Fatalf("poolProfileFor disk: %v", err)
	}
	if diskProfile.RootfsMode != "disk" || diskProfile.matches(PoolSlot{Profile: profile}) || profile.matches(PoolSlot{Profile: diskProfile}) {
		t.Fatalf("rootfs modes must not match: memory=%+v disk=%+v", profile, diskProfile)
	}
	layer := filepath.Join(home.ImageDir(homeDir, "alpine"), image.RootfsLayersDirectory, "0000.tar.gz")
	if err := os.WriteFile(layer, []byte("changed-layer"), 0o644); err != nil {
		t.Fatal(err)
	}
	changed, err := poolProfileFor(homeDir, "alpine", CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if changed.Fingerprint == profile.Fingerprint {
		t.Fatal("Linux rootfs layer change did not change the pool fingerprint")
	}
}
