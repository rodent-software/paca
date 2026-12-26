//go:build linux || darwin

package runtime

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/run"
)

func TestExecErrorsAndNetworkLogPath(t *testing.T) {
	homeDir := t.TempDir()
	if _, err := Exec(homeDir, "missing", ExecOptions{Command: []string{"true"}}); err == nil {
		t.Fatal("Exec accepted missing run")
	}
	// A dead run is not running.
	runDir := home.RunDir(homeDir, "dead")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	state := run.NewState("dead", "img", t.TempDir(), runDir, 1024)
	state.PID = 0
	if err := state.Save(); err != nil {
		t.Fatal(err)
	}
	if _, err := Exec(homeDir, "dead", ExecOptions{Command: []string{"true"}}); err == nil || !strings.Contains(err.Error(), "not running") {
		t.Fatalf("dead Exec = %v", err)
	}
	// An alive daemon that is not ready is still booting.
	state.PID = int32(os.Getpid())
	if err := state.Save(); err != nil {
		t.Fatal(err)
	}
	if _, err := Exec(homeDir, "dead", ExecOptions{Command: []string{"true"}}); err == nil || !strings.Contains(err.Error(), "still booting") {
		t.Fatalf("booting Exec = %v", err)
	}
	// Ready but no control socket gives the connection error.
	if err := os.WriteFile(state.ReadyPath(), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Exec(homeDir, "dead", ExecOptions{Command: []string{"true"}}); err == nil || !strings.Contains(err.Error(), "connect to run") {
		t.Fatalf("unconnected Exec = %v", err)
	}
	// NetworkLogPath: missing run, no log, explicit state log, and default file.
	if _, err := NetworkLogPath(homeDir, "missing"); err == nil {
		t.Fatal("NetworkLogPath accepted missing run")
	}
	if _, err := NetworkLogPath(homeDir, "dead"); err == nil || !strings.Contains(err.Error(), "has no network log") {
		t.Fatalf("NetworkLogPath no log = %v", err)
	}
	defaultLog := filepath.Join(runDir, networkLogName)
	if err := os.WriteFile(defaultLog, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := NetworkLogPath(homeDir, "dead"); err != nil || got != defaultLog {
		t.Fatalf("NetworkLogPath default = %q, %v", got, err)
	}
	explicit := filepath.Join(t.TempDir(), "custom.log")
	state.NetworkLog = explicit
	if err := state.Save(); err != nil {
		t.Fatal(err)
	}
	if got, err := NetworkLogPath(homeDir, "dead"); err != nil || got != explicit {
		t.Fatalf("NetworkLogPath explicit = %q, %v", got, err)
	}
	// splitRunPath edge cases.
	if _, _, ok := splitRunPath(homeDir, ":x"); ok {
		t.Fatal("splitRunPath accepted empty name")
	}
	if _, _, ok := splitRunPath(homeDir, "dead:"); ok {
		t.Fatal("splitRunPath accepted empty guest path")
	}
	if _, _, ok := splitRunPath(homeDir, "missing:/x"); ok {
		t.Fatal("splitRunPath accepted missing run")
	}
	if name, path, ok := splitRunPath(homeDir, "dead:/x"); !ok || name != "dead" || path != "/x" {
		t.Fatalf("splitRunPath = %q %q %v", name, path, ok)
	}
	// List/GC on an empty home and a dead run directory.
	empty := t.TempDir()
	if entries, states, err := List(empty); err != nil || len(entries) != 0 || len(states) != 0 {
		t.Fatalf("empty List = %v %v %v", entries, states, err)
	}
	if err := GC(empty, true); err != nil {
		t.Fatalf("empty GC = %v", err)
	}
	// GC removes an orphan directory with corrupt state? A valid dead state is
	// handled by the existing lifecycle test; make a corrupt run dir to ensure
	// run.List behavior doesn't panic.
	badHome := t.TempDir()
	badDir := home.RunDir(badHome, "corrupt")
	if err := os.MkdirAll(badDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(badDir, run.StateFile), []byte("{bad"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, _ = List(badHome)
}

func TestLinuxCommonHelpers(t *testing.T) {
	if p := stringPtr("x"); p == nil || *p != "x" {
		t.Fatalf("stringPtr = %v", p)
	}
	if a, b := randomSuffix(), randomSuffix(); a == "" || b == "" {
		t.Fatalf("randomSuffix = %q %q", a, b)
	}
	if got := stateSharesWithoutRoot([]run.Share{{Tag: "paca-root"}, {Tag: "other"}}); len(got) != 1 || got[0].Tag != "other" {
		t.Fatalf("stateSharesWithoutRoot = %+v", got)
	}
	// Scratch disk size resolution.
	img := image.Image{Config: image.Config{DiskSize: 16 << 30}}
	if got := linuxScratchDiskBytes(img, 0); got != 16<<30 {
		t.Fatalf("linuxScratchDiskBytes config = %d", got)
	}
	if got := linuxScratchDiskBytes(img, 32<<30); got != 32<<30 {
		t.Fatalf("linuxScratchDiskBytes explicit = %d", got)
	}
	if got := linuxScratchDiskBytes(image.Image{}, 0); got != defaultLinuxScratchDiskSize {
		t.Fatalf("linuxScratchDiskBytes default = %d", got)
	}
	// Custom scratch disk: sparse creation, too-large rejection, and directory error.
	dir := t.TempDir()
	scratch := filepath.Join(dir, "scratch.ext4")
	if err := prepareLinuxScratchDisk(dir, scratch, 1<<20); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(scratch)
	if err != nil || info.Size() != 1<<20 {
		t.Fatalf("scratch = %v, %v", info, err)
	}
	if err := prepareLinuxScratchDisk(dir, filepath.Join(dir, "too-big"), 1<<63); err == nil {
		t.Fatal("prepareLinuxScratchDisk accepted oversized disk")
	}
	if err := prepareLinuxScratchDisk(dir, filepath.Join(dir, "no-such", "disk"), 1<<20); err == nil {
		t.Fatal("prepareLinuxScratchDisk accepted missing parent")
	}
	// Default size uses the template and reports a missing template.
	t.Setenv("PACA_SCRATCH_TEMPLATE", filepath.Join(dir, "missing-template"))
	if err := prepareLinuxScratchDisk(dir, filepath.Join(dir, "default.ext4"), 0); err == nil || !strings.Contains(err.Error(), "scratch template") {
		t.Fatalf("missing scratch template = %v", err)
	}
	provider := filepath.Join(dir, "template")
	if err := os.WriteFile(provider, []byte("template-data"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PACA_SCRATCH_TEMPLATE", provider)
	cloned := filepath.Join(dir, "cloned.ext4")
	if err := prepareLinuxScratchDisk(dir, cloned, 0); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(cloned); err != nil || string(data) != "template-data" {
		t.Fatalf("cloned scratch = %q, %v", data, err)
	}

	// Asset resolution: flag, env, fallback, missing.
	asset := filepath.Join(dir, "vmlinuz")
	if err := os.WriteFile(asset, []byte("kernel"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := resolveLinuxKernel(asset, dir); err != nil || got != asset {
		t.Fatalf("resolveLinuxKernel flag = %q, %v", got, err)
	}
	t.Setenv("PACA_LINUX_KERNEL", asset)
	if got, err := resolveLinuxKernel("", dir); err != nil || got != asset {
		t.Fatalf("resolveLinuxKernel env = %q, %v", got, err)
	}
	t.Setenv("PACA_LINUX_KERNEL", "")
	if _, err := resolveLinuxKernel("", dir); err == nil {
		t.Fatal("resolveLinuxKernel found a kernel in an empty home")
	}
	if err := os.MkdirAll(filepath.Join(dir, "assets", "linux"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "assets", "linux", "vmlinuz"), []byte("k"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := resolveLinuxKernel("", dir); err != nil || filepath.Base(got) != "vmlinuz" {
		t.Fatalf("resolveLinuxKernel fallback = %q, %v", got, err)
	}
	if got, err := resolveInitramfs(asset, "none", dir); err != nil || got != asset {
		t.Fatalf("resolveInitramfs flag = %q, %v", got, err)
	}
	if _, err := resolveInitramfs("", "none", dir); err == nil {
		t.Fatal("resolveInitramfs found a missing initramfs")
	}
	if _, err := resolveAsset(filepath.Join(dir, "missing"), "", ""); err == nil {
		t.Fatal("resolveAsset accepted a missing path")
	}
	// withSerial appends serial.log and truncates old output.
	runDir := t.TempDir()
	baseErr := errors.New("boot failed")
	if got := withSerial(baseErr, runDir); !errors.Is(got, baseErr) {
		t.Fatalf("withSerial no log = %v", got)
	}
	if err := os.WriteFile(filepath.Join(runDir, "serial.log"), []byte("serial output\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := withSerial(baseErr, runDir); !errors.Is(got, baseErr) || !strings.Contains(got.Error(), "serial output") {
		t.Fatalf("withSerial = %v", got)
	}
	long := strings.Repeat("a", 5000)
	if err := os.WriteFile(filepath.Join(runDir, "serial.log"), []byte(long), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := withSerial(baseErr, runDir); len(got.Error()) > 4100 {
		t.Fatalf("withSerial did not bound serial tail: %d", len(got.Error()))
	}

	// Image and guest validation error paths.
	if _, err := ensureLinuxImage(t.TempDir(), "", RunOptions{}); err == nil {
		t.Fatal("ensureLinuxImage accepted empty target")
	}
	if img := (image.Image{Config: image.Config{OS: "windows", Arch: "amd64"}}); validateLinuxGuest(img) == nil || !strings.Contains(validateLinuxGuest(img).Error(), "windows") {
		t.Fatalf("validateLinuxGuest windows = %v", validateLinuxGuest(img))
	}
	if img := (image.Image{Config: image.Config{OS: "darwin", Arch: "arm64"}}); validateLinuxGuest(img) == nil || !strings.Contains(validateLinuxGuest(img).Error(), "darwin") && !strings.Contains(validateLinuxGuest(img).Error(), "macOS") {
		t.Fatalf("validateLinuxGuest darwin = %v", validateLinuxGuest(img))
	}
	if img := (image.Image{Name: "bad", Config: image.Config{OS: "linux", Arch: "amd64", Boot: "disk"}}); validateLinuxGuest(img) == nil {
		t.Fatal("validateLinuxGuest accepted a Linux disk image")
	}
	linuxImg := image.Image{Name: "linux", Dir: t.TempDir(), Config: image.Config{OS: "linux", Arch: "amd64", Boot: "rootfs", DiskFormat: "rootfs"}, Agent: &image.AgentMarker{Port: image.LinuxAgentPort}}
	if err := ensureAgent(linuxImg, RunOptions{}); err != nil {
		t.Fatalf("ensureAgent prepared = %v", err)
	}
	if err := ensureAgent(linuxImg, RunOptions{AgentPath: filepath.Join(t.TempDir(), "missing")}); err == nil {
		t.Fatal("ensureAgent accepted missing agent path")
	}
	if err := ensureAgent(image.Image{Name: "disk", Config: image.Config{OS: "linux", Arch: "amd64", Boot: "disk", DiskFormat: "raw"}}, RunOptions{}); err == nil {
		t.Fatal("ensureAgent accepted non-rootfs image")
	}

	// Guest network: policy gateway, unsupported acceptor, and a real listener.
	if _, err := newPolicyGateway("run", t.TempDir(), "", nil); err == nil {
		t.Fatal("newPolicyGateway accepted nil policy")
	}
	if _, err := startLinuxNetworkOnPort(context.Background(), nil, "run", t.TempDir(), nil, nil, 1025); err == nil || !strings.Contains(err.Error(), "cannot accept") {
		t.Fatalf("startLinuxNetworkOnPort unsupported = %v", err)
	}
	acceptor := &acceptingMachine{}
	net, err := startLinuxNetworkOnPort(context.Background(), acceptor, "run", t.TempDir(), nil, func(string) {}, 1025)
	if err != nil {
		t.Fatalf("startLinuxNetworkOnPort = %v", err)
	}
	if err := net.Close(); err != nil {
		t.Fatalf("network Close = %v", err)
	}
	var nilNet *linuxNetwork
	if err := nilNet.Close(); err != nil {
		t.Fatalf("nil network Close = %v", err)
	}
}

type acceptingMachine struct{}

func (*acceptingMachine) Start(context.Context) error { return nil }
func (*acceptingMachine) AgentConn(context.Context, uint32, time.Duration) (net.Conn, error) {
	return nil, errors.New("no agent")
}
func (*acceptingMachine) State() string              { return "running" }
func (*acceptingMachine) Stop(context.Context) error { return nil }
func (*acceptingMachine) Close() error               { return nil }
func (m *acceptingMachine) ListenGuest(context.Context, uint32) (net.Listener, error) {
	return net.Listen("tcp", "127.0.0.1:0")
}

func TestSecretHelperFunctions(t *testing.T) {
	runDir := t.TempDir()
	specs := []run.SecretSpec{{ID: "token", Source: "env:TOKEN", Target: "/run/secrets/token"}}
	if err := saveSecretSources(runDir, specs); err != nil {
		t.Fatal(err)
	}
	loaded, err := loadSecretSources(runDir, []run.SecretSpec{{ID: "token", Target: "/run/secrets/token"}})
	if err != nil || len(loaded) != 1 || loaded[0].Source != "env:TOKEN" {
		t.Fatalf("loadSecretSources = %+v, %v", loaded, err)
	}
	if _, err := loadSecretSources(runDir, []run.SecretSpec{{ID: "missing"}}); err == nil {
		t.Fatal("loadSecretSources accepted a missing source")
	}
	if err := saveSecretSources(runDir, []run.SecretSpec{{ID: "empty"}}); err == nil {
		t.Fatal("saveSecretSources accepted an empty source")
	}
	if list, err := loadSecretSources(runDir, nil); err != nil || len(list) != 0 {
		t.Fatalf("loadSecretSources nil = %v, %v", list, err)
	}
	if list := secretShareList(nil); len(list) != 0 {
		t.Fatalf("secretShareList nil = %v", list)
	}
	if got, err := validateSecretTarget("C:/ProgramData/Paca/Secrets/x", "windows"); err != nil || got != `C:\ProgramData\Paca\Secrets\x` {
		t.Fatalf("validateSecretTarget Windows slashes = %q, %v", got, err)
	}
	if got, err := validateSecretTarget("C:\\foo\\bar", "windows"); err != nil || got != `C:\foo\bar` {
		t.Fatalf("validateSecretTarget windows = %q, %v", got, err)
	}
	if _, err := validateSecretTarget("relative", "windows"); err == nil {
		t.Fatal("validateSecretTarget accepted relative Windows path")
	}
	if _, err := validateSecretTarget(`C:\foo\..\bar`, "windows"); err == nil {
		t.Fatal("validateSecretTarget accepted Windows traversal")
	}
	if _, err := validateSecretTarget(`C:\bar`, "windows"); err == nil {
		t.Fatal("validateSecretTarget accepted Windows drive-root child")
	}
	if _, err := validateSecretTarget("/proc/x", "linux"); err == nil {
		t.Fatal("validateSecretTarget accepted /proc target")
	}
	if _, err := validateSecretTarget("/run/secrets/../x", "linux"); err == nil {
		t.Fatal("validateSecretTarget accepted traversal")
	}
	if _, err := validateSecretTarget("/", "linux"); err == nil {
		t.Fatal("validateSecretTarget accepted /")
	}
	if _, err := validateSecretTarget("/paca/secrets/x", "linux"); err == nil {
		t.Fatal("validateSecretTarget accepted reserved POSIX secret root")
	}
	if _, err := validateSecretTarget("relative", "linux"); err == nil {
		t.Fatal("validateSecretTarget accepted relative POSIX path")
	}
	// The cleanup scripts mention the targets they remove.
	script := cleanupSecretTargetsScript([]run.SecretSpec{{Target: "/run/secrets/a"}})
	if !strings.Contains(script, "/run/secrets/a") {
		t.Fatalf("cleanupSecretTargetsScript = %q", script)
	}
	ps := cleanupSecretTargetsPowerShell([]run.SecretSpec{{Target: `C:\a\b`}})
	if !strings.Contains(ps, `C:\a\b`) {
		t.Fatalf("cleanupSecretTargetsPowerShell = %q", ps)
	}
}
