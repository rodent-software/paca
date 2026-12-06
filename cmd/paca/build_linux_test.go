//go:build linux

package main

import (
	"os"
	"path/filepath"
	"testing"

	"rodent.software/paca/internal/artifact"
	"rodent.software/paca/internal/pacafile"
)

func TestLinuxStepKeyChangesWithContext(t *testing.T) {
	contextDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(contextDir, "input"), []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	plan := pacafile.Plan{File: pacafile.File{Spec: pacafile.Spec{
		Platform: pacafile.Platform{OS: "linux", Arch: "amd64"},
		Context:  pacafile.Context{Dir: contextDir},
		Build:    pacafile.Build{Shell: "/bin/sh -euc"},
	}}}
	step := pacafile.Step{Copy: &pacafile.CopyStep{From: "input", To: "/input"}}
	parent := artifact.FromBytes([]byte("parent"))
	first, err := linuxStepKey(parent, step, plan)
	if err != nil {
		t.Fatal(err)
	}
	again, err := linuxStepKey(parent, step, plan)
	if err != nil {
		t.Fatal(err)
	}
	if first.Step != again.Step {
		t.Fatal("step key is not deterministic")
	}
	if err := os.WriteFile(filepath.Join(contextDir, "input"), []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	changed, err := linuxStepKey(parent, step, plan)
	if err != nil {
		t.Fatal(err)
	}
	firstDigest, _ := first.Digest()
	changedDigest, _ := changed.Digest()
	if firstDigest == changedDigest {
		t.Fatal("context change did not change the cache key")
	}
}
