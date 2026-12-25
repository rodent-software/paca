//go:build windows

package build

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"rodent.software/paca/pacafile"
)

func linuxPlan(steps []pacafile.Step) pacafile.Plan {
	return pacafile.Plan{
		Platform: pacafile.Platform{OS: "linux", Arch: runtime.GOARCH, Boot: "rootfs"},
		File: pacafile.File{
			Name: "linux-test",
			From: "paca://local/base@sha256:0000000000000000000000000000000000000000000000000000000000000000",
			Build: pacafile.Build{
				Network: "none",
				Steps:   steps,
			},
		},
		Target:   "paca://local/linux-test:latest",
		Backend:  "linux-rootfs",
		HostOS:   "windows",
		HostArch: runtime.GOARCH,
	}
}

func TestValidateLinuxBuildWindows(t *testing.T) {
	run := "echo hi"
	copyStep := &pacafile.CopyStep{From: "hello.txt", To: "/etc/hello.txt", Mode: "0644"}
	plan := linuxPlan([]pacafile.Step{{Run: &run}, {Copy: copyStep}})
	if err := validateLinuxBuildWindows(plan, nil); err != nil {
		t.Fatalf("valid Linux plan rejected: %v", err)
	}

	network := plan
	network.File.Build.Network = "nat"
	if err := validateLinuxBuildWindows(network, nil); err == nil || !strings.Contains(err.Error(), "build.network") {
		t.Fatalf("network error = %v", err)
	}
	caches := plan
	caches.File.Build.Caches = pacafile.Caches{{ID: "go", Target: "/cache/go"}}
	if err := validateLinuxBuildWindows(caches, nil); err != nil {
		t.Fatalf("valid cache rejected: %v", err)
	}
	badCacheTarget := plan
	badCacheTarget.File.Build.Caches = pacafile.Caches{{ID: "go", Target: "relative"}}
	if err := validateLinuxBuildWindows(badCacheTarget, nil); err == nil || !strings.Contains(err.Error(), "absolute Linux path") {
		t.Fatalf("relative cache target error = %v", err)
	}
	badCacheReserved := plan
	badCacheReserved.File.Build.Caches = pacafile.Caches{{ID: "go", Target: "/proc/cache"}}
	if err := validateLinuxBuildWindows(badCacheReserved, nil); err == nil || !strings.Contains(err.Error(), "reserved") {
		t.Fatalf("reserved cache target error = %v", err)
	}
	badCacheID := plan
	badCacheID.File.Build.Caches = pacafile.Caches{{ID: "bad/id", Target: "/cache/go"}}
	if err := validateLinuxBuildWindows(badCacheID, nil); err == nil || !strings.Contains(err.Error(), "cache id") {
		t.Fatalf("bad cache id error = %v", err)
	}
	dupCache := plan
	dupCache.File.Build.Caches = pacafile.Caches{{ID: "go", Target: "/cache/go"}, {ID: "go", Target: "/cache/other"}}
	if err := validateLinuxBuildWindows(dupCache, nil); err == nil || !strings.Contains(err.Error(), "duplicate cache") {
		t.Fatalf("duplicate cache error = %v", err)
	}
	vtpm := plan
	vtpm.File.Build.VTPM = true
	if err := validateLinuxBuildWindows(vtpm, nil); err == nil || !strings.Contains(err.Error(), "build.vtpm") {
		t.Fatalf("vtpm error = %v", err)
	}
	badMode := linuxPlan([]pacafile.Step{{Copy: &pacafile.CopyStep{From: "a", To: "/a", Mode: "not-a-mode"}}})
	if err := validateLinuxBuildWindows(badMode, nil); err == nil {
		t.Fatal("invalid copy.mode was accepted")
	}
	secretPlan := linuxPlan([]pacafile.Step{{Run: &run, Secrets: []string{"token"}}})
	secretPlan.File.Build.Secrets = pacafile.Secrets{{ID: "token", Target: "/token"}}
	if err := validateLinuxBuildWindows(secretPlan, nil); err == nil || !strings.Contains(err.Error(), "no --secret source") {
		t.Fatalf("missing secret source error = %v", err)
	}
	if err := validateLinuxBuildWindows(secretPlan, map[string]string{"token": "env:PACA_TEST_MISSING_LINUX_SECRET_UNSET"}); err == nil || !strings.Contains(err.Error(), "unset") {
		t.Fatalf("unset secret error = %v", err)
	}
	input := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(input, []byte("value"), 0o600); err != nil {
		t.Fatal(err)
	}
	hardenTestSecretFile(t, input)
	if err := validateLinuxBuildWindows(secretPlan, map[string]string{"token": "file:" + input}); err != nil {
		t.Fatalf("valid secret rejected: %v", err)
	}
	unknown := linuxPlan([]pacafile.Step{{Run: &run, Secrets: []string{"other"}}})
	if err := validateLinuxBuildWindows(unknown, map[string]string{"other": "x"}); err == nil || !strings.Contains(err.Error(), "unknown secret") {
		t.Fatalf("unknown step secret error = %v", err)
	}
	reboot := linuxPlan([]pacafile.Step{{Reboot: &pacafile.RebootStep{}}})
	if err := validateLinuxBuildWindows(reboot, nil); err == nil || !strings.Contains(err.Error(), "reboot") {
		t.Fatalf("reboot error = %v", err)
	}
}

func TestExecuteLinuxBuildRejectsBeforeCreatingState(t *testing.T) {
	homeDir := t.TempDir()
	plan := linuxPlan([]pacafile.Step{{Run: func() *string { s := "echo hi"; return &s }()}})
	plan.File.Build.Network = "nat"
	if err := Execute(plan, homeDir, nil, filepath.Join(homeDir, "Pacafile.lock"), false, Options{}); err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("Execute error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(homeDir, "runs")); !os.IsNotExist(err) {
		t.Fatalf("rejected Linux build created runs: %v", err)
	}
	if _, err := os.Stat(filepath.Join(homeDir, "vms")); !os.IsNotExist(err) {
		t.Fatalf("rejected Linux build materialized base: %v", err)
	}
}

func TestBuilderProvenanceWindowsLinux(t *testing.T) {
	plan := linuxPlan(nil)
	name, version := builderProvenance(plan)
	if name != "linux-rootfs" || version != windowsHCSLinuxBuilderVersion {
		t.Fatalf("provenance = %s %s", name, version)
	}
	plan.HostOS = "linux"
	if _, version := builderProvenance(plan); version != linuxBuilderVersion {
		t.Fatalf("Linux host version = %s", version)
	}
}

func TestLinuxWindowsStepKeyIgnoresCacheFlagAndTracksParent(t *testing.T) {
	command := "echo hi"
	step := pacafile.Step{Run: &command}
	plan := linuxPlan([]pacafile.Step{step})
	one, err := linuxWindowsStepKey("sha256:1111111111111111111111111111111111111111111111111111111111111111", step, plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	cached := step
	cached.Cache = true
	two, err := linuxWindowsStepKey("sha256:1111111111111111111111111111111111111111111111111111111111111111", cached, plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	digestOne, err := one.Digest()
	if err != nil {
		t.Fatal(err)
	}
	digestTwo, err := two.Digest()
	if err != nil {
		t.Fatal(err)
	}
	if digestOne != digestTwo {
		t.Fatalf("cache flag changed step key: %s != %s", digestOne, digestTwo)
	}
	three, err := linuxWindowsStepKey("sha256:2222222222222222222222222222222222222222222222222222222222222222", step, plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	digestThree, err := three.Digest()
	if err != nil {
		t.Fatal(err)
	}
	if digestThree == digestOne {
		t.Fatalf("parent change did not change step key: %s", digestOne)
	}
	if one.Platform != "linux/"+runtime.GOARCH || one.Builder != windowsHCSLinuxBuilderVersion {
		t.Fatalf("key platform/builder = %s/%s", one.Platform, one.Builder)
	}
}
