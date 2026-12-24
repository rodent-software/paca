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
		Target:   "demo",
		File: pacafile.File{
			Name:      "demo",
			Bootstrap: &pacafile.Bootstrap{Linux: &pacafile.LinuxBootstrap{Rootfs: pacafile.Source{Catalog: "ubuntu-24.04.5-amd64"}}},
			Context:   pacafile.Context{Dir: dir},
			Image:     pacafile.Image{Policy: "closed"},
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
	plan.File.Digest = "sha256:test"
	var out bytes.Buffer
	if err := printBuildPlan(&out, plan, "sha256:base"); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{
		"bootstrap  linux rootfs ubuntu-24.04.5-amd64",
		"base       scratch (sha256:base)",
		"context    " + dir,
		"steps      2",
		"1. run    echo hello world",
		"2. copy   " + filepath.Join(dir, "script.sh") + " -> /tmp/script.sh",
		"[cache caches=go]",
		"secret     token -> /run/secrets/token",
		"cache      go -> /root/go",
		"warning    step 2 will not be cached because it references secrets or cache mounts",
		"target     demo",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("plan output missing %q:\n%s", want, text)
		}
	}
}

func TestPrintBuildPlanShowsBootstrap(t *testing.T) {
	command := "true"
	plan := pacafile.Plan{
		Platform: pacafile.Platform{OS: "linux", Arch: "amd64", Boot: "rootfs"},
		Backend:  "linux-rootfs",
		File: pacafile.File{
			Name: "demo",
			Bootstrap: &pacafile.Bootstrap{Linux: &pacafile.LinuxBootstrap{Rootfs: pacafile.Source{
				URL: "https://example.test/rootfs.tar.gz", SHA256: strings.Repeat("a", 64),
			}}},
			Build: pacafile.Build{Shell: "/bin/sh -ec", Steps: []pacafile.Step{{Run: &command}}},
		},
	}
	var out bytes.Buffer
	if err := printBuildPlan(&out, plan, ""); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{
		"bootstrap  linux rootfs https://example.test/rootfs.tar.gz (sha256:" + strings.Repeat("a", 64) + ")",
		"base       scratch",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("plan output missing %q:\n%s", want, text)
		}
	}
}
