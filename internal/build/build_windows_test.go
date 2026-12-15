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

func windowsPlan(steps []pacafile.Step) pacafile.Plan {
	return pacafile.Plan{
		Platform: pacafile.Platform{OS: "windows", Arch: runtime.GOARCH, Boot: "disk"},
		File: pacafile.File{
			Name:  "test",
			From:  "paca://local/base@sha256:0000000000000000000000000000000000000000000000000000000000000000",
			Build: pacafile.Build{Steps: steps},
		},
		Target:  "paca://local/test:latest",
		Backend: "windows-hcs",
	}
}

func TestValidateWindowsBuildRejectsUnsupportedBeforeBoot(t *testing.T) {
	run := "echo hi"
	plan := windowsPlan([]pacafile.Step{{Run: &run}})
	if err := validateWindowsBuild(plan, nil); err != nil {
		t.Fatalf("valid plan rejected: %v", err)
	}
	vtpmPlan := plan
	vtpmPlan.File.Build.VTPM = true
	if err := validateWindowsBuild(vtpmPlan, nil); err != nil {
		t.Fatalf("vtpm plan rejected: %v", err)
	}

	plan.File.Build.Network = "nat"
	if err := validateWindowsBuild(plan, nil); err != nil {
		t.Fatalf("nat network rejected: %v", err)
	}
	plan.File.Build.Network = "bridge"
	if err := validateWindowsBuild(plan, nil); err == nil || !strings.Contains(err.Error(), "build.network") {
		t.Fatalf("network error = %v", err)
	}
	plan.File.Build.Network = ""

	plan.File.Build.User = "admin"
	if err := validateWindowsBuild(plan, nil); err == nil || !strings.Contains(err.Error(), "user selection") {
		t.Fatalf("user error = %v", err)
	}
	plan.File.Build.User = ""

	stepUser := windowsPlan([]pacafile.Step{{Run: &run, User: "admin"}})
	if err := validateWindowsBuild(stepUser, nil); err == nil || !strings.Contains(err.Error(), "user selection") {
		t.Fatalf("step user error = %v", err)
	}

	copyMode := windowsPlan([]pacafile.Step{{Copy: &pacafile.CopyStep{From: "a", To: `C:\a`, Mode: "0755"}}})
	if err := validateWindowsBuild(copyMode, nil); err == nil || !strings.Contains(err.Error(), "copy.mode") {
		t.Fatalf("copy mode error = %v", err)
	}
	copyOwner := windowsPlan([]pacafile.Step{{Copy: &pacafile.CopyStep{From: "a", To: `C:\a`, Owner: "user"}}})
	if err := validateWindowsBuild(copyOwner, nil); err == nil || !strings.Contains(err.Error(), "copy.owner") {
		t.Fatalf("copy owner error = %v", err)
	}

	reboot := windowsPlan([]pacafile.Step{{Reboot: &pacafile.RebootStep{}}})
	if err := validateWindowsBuild(reboot, nil); err == nil || !strings.Contains(err.Error(), "reboot") {
		t.Fatalf("reboot error = %v", err)
	}

	secretPlan := windowsPlan([]pacafile.Step{{Run: &run, Secrets: []string{"token"}}})
	secretPlan.File.Build.Secrets = []pacafile.Secret{{ID: "token", Target: `C:\token`}}
	if err := validateWindowsBuild(secretPlan, nil); err == nil || !strings.Contains(err.Error(), "no --secret source") {
		t.Fatalf("missing secret source error = %v", err)
	}
	if err := validateWindowsBuild(secretPlan, map[string]string{"token": "env:PACA_TEST_MISSING_SECRET"}); err == nil || !strings.Contains(err.Error(), "unset") {
		t.Fatalf("unset secret error = %v", err)
	}
}

func TestExecuteRejectsUnsupportedBeforeCreatingState(t *testing.T) {
	homeDir := t.TempDir()
	plan := windowsPlan([]pacafile.Step{{Run: func() *string { s := "echo hi"; return &s }()}})
	plan.File.Build.Network = "bridge"
	if err := Execute(plan, homeDir, nil, filepath.Join(homeDir, "Pacafile.lock"), false, false, Options{}); err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("Execute error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(homeDir, "runs")); !os.IsNotExist(err) {
		t.Fatalf("rejected build created runs: %v", err)
	}
	if _, err := os.Stat(filepath.Join(homeDir, "vms")); !os.IsNotExist(err) {
		t.Fatalf("rejected build materialized base: %v", err)
	}
}
