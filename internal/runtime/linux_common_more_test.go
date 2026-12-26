//go:build linux || darwin

package runtime

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/run"
)

func TestLinuxCmdlineModes(t *testing.T) {
	for _, tc := range []struct {
		overlay, scratch bool
		network          string
		want             []string
	}{
		{true, false, "none", []string{"paca.overlay=1", "paca.scratch=0", "paca.net=0"}},
		{false, true, "nat", []string{"paca.overlay=0", "paca.scratch=1", "paca.net=1"}},
	} {
		got := linuxCmdline(tc.overlay, tc.scratch, tc.network)
		for _, want := range tc.want {
			if !strings.Contains(got, want) {
				t.Errorf("linuxCmdline(%v,%v,%q) = %q, missing %q", tc.overlay, tc.scratch, tc.network, got, want)
			}
		}
		if !strings.Contains(got, "paca.time=") || !strings.Contains(got, "paca.vsock_port=1024") || !strings.Contains(got, "paca.agent=1") {
			t.Errorf("linuxCmdline missing fixed fields: %q", got)
		}
	}
}

func TestEnsureAgentCases(t *testing.T) {
	if err := ensureAgent(image.Image{Name: "disk", Config: image.Config{OS: "linux", Boot: "disk", DiskFormat: "raw", Arch: runtime.GOARCH}}, RunOptions{}); err == nil {
		t.Fatal("disk image was accepted as a Linux rootfs")
	}
	dir := t.TempDir()
	img := image.Image{Name: "rootfs", Dir: dir, Config: image.Config{OS: "linux", Boot: "rootfs", DiskFormat: "rootfs", Arch: runtime.GOARCH}}
	if err := ensureAgent(img, RunOptions{AgentPath: filepath.Join(dir, "missing-agent")}); err == nil {
		t.Fatal("missing custom agent was accepted")
	}
	img.Agent = &image.AgentMarker{ProtocolVersion: 1, Port: image.LinuxAgentPort}
	if err := ensureAgent(img, RunOptions{}); err != nil {
		t.Fatalf("already-installed agent = %v", err)
	}
}

func TestCloneRootfsAndScratchErrors(t *testing.T) {
	source := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "file"), []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "copy")
	if err := cloneRootfs(source, dest); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(dest, "file")); err != nil || string(data) != "data" {
		t.Fatalf("cloned file = %q, %v", data, err)
	}
	if err := cloneRootfs(filepath.Join(source, "missing"), filepath.Join(t.TempDir(), "copy")); err == nil {
		t.Fatal("missing rootfs source was cloned")
	}
	t.Setenv("PACA_SCRATCH_TEMPLATE", filepath.Join(t.TempDir(), "missing.ext4"))
	if err := cloneScratch(t.TempDir(), filepath.Join(t.TempDir(), "scratch.ext4")); err == nil {
		t.Fatal("missing scratch template was accepted")
	}
	if err := prepareLinuxScratchDisk(t.TempDir(), filepath.Join(t.TempDir(), "scratch.ext4"), ^uint64(0)); err == nil {
		t.Fatal("oversized scratch disk was accepted")
	}
	if err := prepareLinuxScratchDisk(t.TempDir(), filepath.Join(t.TempDir(), "scratch.ext4"), defaultLinuxScratchDiskSize); err == nil {
		t.Fatal("missing default scratch template was accepted")
	}
}

func TestResolveInitramfsAndAssetBranches(t *testing.T) {
	homeDir := t.TempDir()
	dir := filepath.Join(homeDir, "assets", "linux")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(dir, "initramfs.cpio.gz")
	net := filepath.Join(dir, "initramfs-net.cpio.gz")
	flag := filepath.Join(t.TempDir(), "flag-initramfs")
	for _, path := range []string{base, net, flag} {
		if err := os.WriteFile(path, []byte("initramfs"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := resolveInitramfs("", "none", homeDir)
	if err != nil || got != base {
		t.Fatalf("base initramfs = %q, %v", got, err)
	}
	got, err = resolveInitramfs("", "nat", homeDir)
	if err != nil || got != net {
		t.Fatalf("net initramfs = %q, %v", got, err)
	}
	got, err = resolveInitramfs(flag, "none", homeDir)
	if err != nil || got != flag {
		t.Fatalf("flag initramfs = %q, %v", got, err)
	}
	t.Setenv("PACA_LINUX_INITRAMFS", flag)
	if got, err := resolveInitramfs("", "none", homeDir); err != nil || got != flag {
		t.Fatalf("env initramfs = %q, %v", got, err)
	}
	if _, err := resolveInitramfs(filepath.Join(dir, "missing"), "none", homeDir); err == nil {
		t.Fatal("missing initramfs flag accepted")
	}
	if _, err := resolveAsset("", "PACA_LINUX_INITRAMFS_UNSET", filepath.Join(dir, "missing")); err == nil {
		t.Fatal("missing resolved asset accepted")
	}
	if got, err := resolveAsset(flag, "", ""); err != nil || got != flag {
		t.Fatalf("resolveAsset flag = %q, %v", got, err)
	}
}

func TestWithSerialAndShareAndCopyOutHelpers(t *testing.T) {
	runDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(runDir, "serial.log"), []byte("boot output"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := withSerial(os.ErrDeadlineExceeded, runDir); err == nil || !strings.Contains(err.Error(), "boot output") {
		t.Fatalf("withSerial = %v", err)
	}
	if err := withSerial(os.ErrDeadlineExceeded, filepath.Join(runDir, "missing")); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("missing serial changed error: %v", err)
	}
	shares := []run.Share{
		{Tag: "paca-root", MountPoint: "/"},
		{Tag: "data", MountPoint: "/data"},
	}
	without := stateSharesWithoutRoot(shares)
	if len(without) != 1 || without[0].Tag != "data" {
		t.Fatalf("stateSharesWithoutRoot = %+v", without)
	}
	if _, _, err := copyOutDirectory(filepath.Join(t.TempDir(), "out.txt"), "", false); err == nil {
		t.Fatal("empty guest base was accepted")
	}
}

func TestValidateLimitsAndImagesAndParsing(t *testing.T) {
	if err := validateLinuxLimits(runtime.NumCPU()+1, 512); err == nil {
		t.Fatal("too many CPUs accepted")
	}
	if err := validateLinuxLimits(1, 64); err == nil {
		t.Fatal("low memory accepted")
	}
	if err := validateLinuxLimits(1, 512); err != nil {
		t.Fatalf("valid limits = %v", err)
	}
	if err := validateLinuxRootfsImage(image.Image{Name: "win", Config: image.Config{OS: "windows"}}); err == nil {
		t.Fatal("non-Linux image accepted")
	}
	if err := validateLinuxRootfsImage(image.Image{Name: "linux", Config: image.Config{OS: "linux", Boot: "rootfs", DiskFormat: "rootfs"}}); err == nil {
		t.Fatal("image without arch accepted")
	}
	if got := shellQuote("it's"); got != "'it'\\''s'" {
		t.Fatalf("shellQuote = %q", got)
	}
	if parseEnv(nil) != nil {
		t.Fatal("empty parseEnv should be nil")
	}
	env := parseEnv([]string{"A=1", "B=2=3", "BAD", "=x"})
	if env["A"] != "1" || env["B"] != "2=3" || len(env) != 2 {
		t.Fatalf("parseEnv = %v", env)
	}
	request := execRequest(image.Image{}, RunOptions{}, nil)
	if request.Command[0] != "/bin/sh" || request.Environment["PATH"] == "" {
		t.Fatalf("default execRequest = %+v", request)
	}
}

func TestEnsureLinuxGuestAssetsOverrides(t *testing.T) {
	dir := t.TempDir()
	kernel := filepath.Join(dir, "kernel")
	initramfs := filepath.Join(dir, "initramfs")
	if err := ensureLinuxGuestAssets(t.Context(), t.TempDir(), kernel, initramfs, nil); err != nil {
		t.Fatalf("explicit assets = %v", err)
	}
	t.Setenv("PACA_LINUX_KERNEL", kernel)
	t.Setenv("PACA_LINUX_INITRAMFS", initramfs)
	if err := ensureLinuxGuestAssets(t.Context(), t.TempDir(), "", "", nil); err != nil {
		t.Fatalf("env assets = %v", err)
	}
}

func TestLinuxRunAndLinuxRunPredicate(t *testing.T) {
	homeDir := t.TempDir()
	imgDir := filepath.Join(homeDir, "vms", "linux")
	if err := os.MkdirAll(imgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	config := `{"version":1,"os":"linux","arch":"` + runtime.GOARCH + `","boot":"rootfs","diskFormat":"rootfs"}`
	if err := os.WriteFile(filepath.Join(imgDir, "config.json"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	runDir := filepath.Join(homeDir, "runs", "job")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	state := run.NewState("job", "linux", imgDir, runDir, image.LinuxAgentPort)
	if err := state.Save(); err != nil {
		t.Fatal(err)
	}
	if !linuxRun(homeDir, "job") {
		t.Fatal("linuxRun did not recognize a Linux run")
	}
	if linuxRun(homeDir, "missing") {
		t.Fatal("linuxRun accepted a missing run")
	}
	_ = time.Second
}
