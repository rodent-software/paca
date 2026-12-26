package image

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestInstallLinuxAgentAndGuestPlatform(t *testing.T) {
	if err := InstallLinuxAgent(t.TempDir(), []byte("agent"), 1024); err == nil {
		t.Fatal("image without rootfs accepted agent")
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "rootfs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := InstallLinuxAgent(dir, nil, 1024); err == nil {
		t.Fatal("empty agent accepted")
	}
	if err := InstallLinuxAgent(dir, []byte("agent-bytes"), 0); err != nil {
		t.Fatal(err)
	}
	agent, err := os.ReadFile(filepath.Join(dir, "rootfs", "usr/local/bin/paca-agent"))
	if err != nil || string(agent) != "agent-bytes" {
		t.Fatalf("installed agent = %q, %v", agent, err)
	}
	info, err := os.Stat(filepath.Join(dir, "rootfs", "usr/local/bin/paca-agent"))
	if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o755) {
		t.Fatalf("agent mode = %v, %v", info.Mode(), err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "agent.json"))
	if err != nil {
		t.Fatal(err)
	}
	var marker AgentMarker
	if err := json.Unmarshal(data, &marker); err != nil {
		t.Fatal(err)
	}
	if marker.Port != LinuxAgentPort || marker.User != "root" || marker.GuestOS != "linux" || marker.AgentPath != "/usr/local/bin/paca-agent" || marker.InstalledAt == "" {
		t.Fatalf("marker = %+v", marker)
	}
	platform := Image{Config: Config{OS: "linux", Arch: "arm64"}}.GuestPlatform()
	if platform.OS != "linux" || platform.Arch != "arm64" {
		t.Fatalf("GuestPlatform = %+v", platform)
	}
}

func TestTreeSizeAndAgeFallbacks(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("1234"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "sub", "b"), []byte("123456"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := treeSize(root); got != 10 {
		t.Fatalf("treeSize = %d, want 10", got)
	}
	if got := treeSize(filepath.Join(root, "missing")); got != 0 {
		t.Fatalf("missing treeSize = %d", got)
	}
	diskPath := filepath.Join(root, "disk.img")
	if err := os.WriteFile(diskPath, []byte("disk"), 0o644); err != nil {
		t.Fatal(err)
	}
	img := Image{Dir: root}
	diskInfo, err := os.Stat(diskPath)
	if err != nil {
		t.Fatal(err)
	}
	age, err := img.Age()
	if err != nil || !age.Equal(diskInfo.ModTime()) {
		t.Fatalf("Age = %v, %v; want %v", age, err, diskInfo.ModTime())
	}
	rootfs := filepath.Join(root, "rootfs")
	if err := os.MkdirAll(rootfs, 0o755); err != nil {
		t.Fatal(err)
	}
	layer := filepath.Join(root, "rootfs.tar")
	if err := os.WriteFile(layer, []byte("tar"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A rootfs image with a layer reports the newest layer time.
	rootfsImg := Image{Dir: root, Config: Config{OS: "linux", Boot: "rootfs", DiskFormat: "rootfs"}}
	if age, err := rootfsImg.Age(); err != nil || age.IsZero() {
		t.Fatalf("rootfs Age = %v, %v", age, err)
	}
}

func TestBuiltAtAndDirectorySize(t *testing.T) {
	builtTime := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC).Format(time.RFC3339)
	assembled := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC).Format(time.RFC3339)
	if got := builtAt(Image{Source: &Source{BuiltAt: builtTime}}); !got.Equal(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)) {
		t.Fatalf("builtAt BuiltAt = %v", got)
	}
	if got := builtAt(Image{Source: &Source{BuiltAt: "bad", AssembledAt: assembled}}); !got.Equal(time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)) {
		t.Fatalf("builtAt AssembledAt = %v", got)
	}
	dir := t.TempDir()
	if got := builtAt(Image{Dir: dir, Source: &Source{BuiltAt: "bad", AssembledAt: "bad"}}); got.IsZero() {
		t.Fatal("builtAt directory fallback returned zero")
	}
	if got := builtAt(Image{Dir: filepath.Join(dir, "missing")}); !got.IsZero() {
		t.Fatalf("builtAt missing dir = %v", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "file"), []byte("12345"), 0o644); err != nil {
		t.Fatal(err)
	}
	if size, err := directorySize(dir); err != nil || size != 5 {
		t.Fatalf("directorySize = %d, %v", size, err)
	}
	if size, err := directorySize(filepath.Join(dir, "missing")); err != nil || size != 0 {
		t.Fatalf("missing directorySize = %d, %v", size, err)
	}
	if got := built(Image{}); got {
		t.Fatal("empty image considered built")
	}
	if !built(Image{Source: &Source{Definition: "Pacafile"}}) {
		t.Fatal("source definition not considered built")
	}
}

func TestMoveTreeAndFileFallbacks(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "file")
	if err := os.WriteFile(source, []byte("body"), 0o644); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "target")
	if err := moveTree(source, target); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "body" {
		t.Fatalf("moveTree file = %q, %v", data, err)
	}
	if err := moveTree(filepath.Join(dir, "missing"), filepath.Join(dir, "out")); err == nil {
		t.Fatal("moveTree missing accepted")
	}
	if err := moveFile(filepath.Join(dir, "missing"), filepath.Join(dir, "out")); err == nil {
		t.Fatal("moveFile missing accepted")
	}
	// A directory move across the same filesystem succeeds via rename.
	treeSource := filepath.Join(dir, "tree")
	if err := os.MkdirAll(filepath.Join(treeSource, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(treeSource, "sub", "file"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	treeTarget := filepath.Join(dir, "tree-target")
	if err := moveTree(treeSource, treeTarget); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(treeTarget, "sub", "file")); err != nil {
		t.Fatalf("moved tree = %v", err)
	}
}
