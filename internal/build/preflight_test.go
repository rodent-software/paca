package build

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rodent.software/paca/pacafile"
)

func TestPreflightChecksFilesAndSecrets(t *testing.T) {
	dir := t.TempDir()
	command := "true"
	plan := pacafile.Plan{File: pacafile.File{
		Context: pacafile.Context{Dir: dir},
		Build: pacafile.Build{
			Steps: []pacafile.Step{{Copy: &pacafile.CopyStep{From: "missing", To: "/missing"}}},
		},
	}}
	if err := Preflight(plan, nil, t.TempDir()); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("missing copy preflight error = %v", err)
	}

	if err := os.WriteFile(filepath.Join(dir, "input"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	plan.File.Build.Steps = []pacafile.Step{{Run: &command}}
	plan.File.Build.Secrets = []pacafile.Secret{{ID: "token", Target: "/run/secrets/token"}}
	if err := Preflight(plan, map[string]string{"extra": "env:HOME"}, t.TempDir()); err == nil || !strings.Contains(err.Error(), "unknown --secret") {
		t.Fatalf("unknown secret error = %v", err)
	}
	if err := Preflight(plan, nil, t.TempDir()); err == nil || !strings.Contains(err.Error(), "no --secret source") {
		t.Fatalf("missing secret error = %v", err)
	}
	t.Setenv("PACA_PREFLIGHT_MISSING", "")
	if err := Preflight(plan, map[string]string{"token": "env:PACA_PREFLIGHT_UNSET"}, t.TempDir()); err == nil || !strings.Contains(err.Error(), "unset") {
		t.Fatalf("unset env secret error = %v", err)
	}
	if err := Preflight(plan, map[string]string{"token": "command:true"}, t.TempDir()); err != nil {
		t.Fatalf("valid preflight error = %v", err)
	}
}
