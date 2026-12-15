//go:build windows

package runtime

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/run"
)

func TestRunRejectsUnsupportedNetworkBeforeBoot(t *testing.T) {
	homeDir := t.TempDir()
	_, err := Run(context.Background(), homeDir, "missing", RunOptions{Network: "nat"}, nil)
	if err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("Run = %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(homeDir, "runs")); !os.IsNotExist(statErr) {
		t.Fatalf("rejected run created runs directory: %v", statErr)
	}
}

func TestCreateRejectsUnsupportedFlagsBeforeBoot(t *testing.T) {
	homeDir := t.TempDir()
	if _, err := Create(homeDir, "missing", CreateOptions{Network: "nat"}); err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("Create network = %v", err)
	}
	if _, err := Create(homeDir, "missing", CreateOptions{Shares: []run.Share{{HostPath: `C:\tmp`, Tag: "x"}}}); err == nil || !strings.Contains(err.Error(), "shares") {
		t.Fatalf("Create shares = %v", err)
	}
	if _, err := Create(homeDir, "missing", CreateOptions{Kernel: "/kernel"}); err == nil || !strings.Contains(err.Error(), "Linux VMM") {
		t.Fatalf("Create kernel = %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(homeDir, "runs")); !os.IsNotExist(statErr) {
		t.Fatalf("rejected create created runs directory: %v", statErr)
	}
}

func TestWindowsExecRequestDefaultsAndEnv(t *testing.T) {
	img := image.Image{Config: image.Config{Process: &image.Process{
		Entrypoint: []string{"cmd.exe", "/c"},
		Cmd:        []string{"echo default"},
		WorkingDir: `C:\work`,
		Env:        []string{"A=1"},
	}}}
	request := windowsExecRequest(img, RunOptions{Env: []string{"B=2", "A=3"}}, nil)
	if got := strings.Join(request.Command, " "); got != "cmd.exe /c echo default" {
		t.Fatalf("command = %q", got)
	}
	if request.Cwd != `C:\work` {
		t.Fatalf("cwd = %q", request.Cwd)
	}
	if request.Environment["A"] != "3" || request.Environment["B"] != "2" {
		t.Fatalf("environment = %#v", request.Environment)
	}
	empty := windowsExecRequest(image.Image{}, RunOptions{}, nil)
	if len(empty.Command) == 0 || empty.Command[0] != "cmd.exe" {
		t.Fatalf("default command = %#v", empty.Command)
	}
}

func TestWindowsPSQuote(t *testing.T) {
	if got := windowsPSQuote(`C:\it's here`); got != `C:\it''s here` {
		t.Fatalf("quote = %q", got)
	}
}

func TestCommitRejectsMissingRun(t *testing.T) {
	homeDir := t.TempDir()
	if err := Commit(homeDir, "missing", "out", false); err == nil {
		t.Fatal("Commit accepted a missing run")
	}
}

func TestWindowsProcessAlive(t *testing.T) {
	if !windowsProcessAlive(int32(os.Getpid())) {
		t.Fatal("current process reported dead")
	}
	if windowsProcessAlive(0) {
		t.Fatal("pid 0 reported alive")
	}
}

func TestWindowsPublishValidationBeforeBoot(t *testing.T) {
	homeDir := t.TempDir()
	_, err := Run(context.Background(), homeDir, "missing", RunOptions{Publish: []string{"not-a-mapping"}}, nil)
	if err == nil || !strings.Contains(err.Error(), "invalid publish") {
		t.Fatalf("Run publish error = %v", err)
	}
	_, err = Create(homeDir, "missing", CreateOptions{Publish: []string{"8080:99999"}})
	if err == nil || !strings.Contains(err.Error(), "invalid publish") {
		t.Fatalf("Create publish error = %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(homeDir, "runs")); !os.IsNotExist(statErr) {
		t.Fatalf("rejected publish created runs directory: %v", statErr)
	}
}
