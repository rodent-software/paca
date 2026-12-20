package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rodent.software/paca/pacafile"
)

func TestPrintBuildPlanEnumeratesStepsAndSettings(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "script.sh"), []byte("true"), 0o644); err != nil {
		t.Fatal(err)
	}
	command := "echo hello\nworld"
	plan := pacafile.Plan{
		Platform: pacafile.Platform{OS: "linux", Arch: "amd64", Boot: "rootfs"},
		Backend:  "linux-rootfs",
		HostOS:   "linux",
		HostArch: "amd64",
		Target:   "paca://local/demo:latest",
		File: pacafile.File{
			Name:    "demo",
			From:    "paca://local/base:latest",
			Context: pacafile.Context{Dir: dir},
			Image:   pacafile.Image{Policy: "closed"},
			Resources: pacafile.Resources{
				CPU:    2,
				Memory: "1GiB",
			},
			Build: pacafile.Build{
				Shell:   "/bin/sh -ec",
				Workdir: "/workspace",
				Network: "nat",
				Secrets: pacafile.Secrets{{ID: "token", Target: "/run/secrets/token"}},
				Caches:  pacafile.Caches{{ID: "go", Target: "/root/go"}},
				Steps: []pacafile.Step{
					{Run: &command},
					{Copy: &pacafile.CopyStep{From: "script.sh", To: "/tmp/script.sh"}, Cache: true, Caches: []string{"go"}},
				},
			},
		},
	}
	plan.File.Digest = pacafile.File{}.Digest
	var out bytes.Buffer
	if err := printBuildPlan(&out, plan, "sha256:base"); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{
		"base       sha256:base",
		"context    " + dir,
		"steps      2",
		"1. run    echo hello world",
		"2. copy   " + filepath.Join(dir, "script.sh") + " -> /tmp/script.sh",
		"[cache caches=go]",
		"secret     token -> /run/secrets/token",
		"cache      go -> /root/go",
		"warning    step 2 will not be cached because it references secrets or cache mounts",
		"target     paca://local/demo:latest",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("plan output missing %q:\n%s", want, text)
		}
	}
}

func TestPrintBuildPlanShowsMissingBase(t *testing.T) {
	command := "true"
	plan := pacafile.Plan{
		Platform: pacafile.Platform{OS: "linux", Arch: "amd64", Boot: "rootfs"},
		Backend:  "linux-rootfs",
		File: pacafile.File{
			Name:  "demo",
			From:  "paca://local/base:latest",
			Build: pacafile.Build{Shell: "/bin/sh -ec", Steps: []pacafile.Step{{Run: &command}}},
		},
	}
	var out bytes.Buffer
	if err := printBuildPlan(&out, plan, ""); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "base       (not in local store)") {
		t.Fatalf("plan output = %s", out.String())
	}
}
