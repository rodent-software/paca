//go:build linux

package runtime

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rodent.software/paca/internal/home"
	"rodent.software/paca/internal/run"
)

func TestExecOptionsEnvironment(t *testing.T) {
	options := ExecOptions{Env: []string{"FOO=one", "BAR=two=three", "IGNORED"}}
	env := options.Environment()
	if env["FOO"] != "one" || env["BAR"] != "two=three" {
		t.Fatalf("env = %v", env)
	}
	if _, ok := env["IGNORED"]; ok {
		t.Fatalf("invalid entry accepted: %v", env)
	}
}

func TestSplitRunPath(t *testing.T) {
	homeDir := t.TempDir()
	runDir := home.RunDir(homeDir, "job")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	state := run.NewState("job", "image", "/image", runDir, 1024)
	if err := state.Save(); err != nil {
		t.Fatal(err)
	}
	name, path, ok := splitRunPath(homeDir, "job:/etc/os-release")
	if !ok || name != "job" || path != "/etc/os-release" {
		t.Fatalf("split = %q %q %v", name, path, ok)
	}
	if _, _, ok := splitRunPath(homeDir, "missing:/etc/os-release"); ok {
		t.Fatal("missing run was accepted")
	}
	if _, _, ok := splitRunPath(homeDir, "/host/path"); ok {
		t.Fatal("host path was accepted as a guest path")
	}
}

func TestCopyImageMetadata(t *testing.T) {
	source := t.TempDir()
	destination := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "config.json"), []byte(`{"os":"linux"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "agent.json"), []byte(`{"port":1024}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := copyImageMetadata(source, destination); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(destination, "config.json"))
	if err != nil || !strings.Contains(string(data), "linux") {
		t.Fatalf("config = %q, %v", data, err)
	}
}

func TestHostTar(t *testing.T) {
	path, err := hostTar()
	if err != nil || path == "" {
		t.Fatalf("hostTar = %q, %v", path, err)
	}
}

func TestGuestEnvironmentHasPath(t *testing.T) {
	if env := guestEnvironment(); !strings.Contains(env["PATH"], "/bin") {
		t.Fatalf("env = %v", env)
	}
}

func TestCreateRejectsWindowsGuestBeforeBoot(t *testing.T) {
	homeDir := t.TempDir()
	imageDir := home.ImageDir(homeDir, "win")
	if err := os.MkdirAll(imageDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(imageDir, "config.json"), []byte(`{"version":1,"os":"windows","arch":"amd64","boot":"disk","diskFormat":"raw","cpuCount":2,"memorySize":2147483648}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Create(homeDir, "win", CreateOptions{Name: "job"}); err == nil || !strings.Contains(err.Error(), "not supported on Linux") {
		t.Fatalf("Create = %v", err)
	}
	if _, err := Run(context.Background(), homeDir, "win", RunOptions{}, []string{"cmd.exe", "/c", "ver"}); err == nil || !strings.Contains(err.Error(), "not supported on Linux") {
		t.Fatalf("Run = %v", err)
	}
	if _, err := os.Stat(home.RunDir(homeDir, "job")); !os.IsNotExist(err) {
		t.Fatalf("rejected Windows run left a run directory: %v", err)
	}
}
