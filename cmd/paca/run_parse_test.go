//go:build linux || darwin

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rodent.software/paca/internal/run"
)

func TestParseRunArgsAllOptions(t *testing.T) {
	home := t.TempDir()
	secretFile := filepath.Join(home, "secrets")
	if err := os.WriteFile(secretFile, []byte("file-secret=env:FSECRET,target=/run/secrets/file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	share := t.TempDir()
	args := []string{
		"alpine",
		"--name", "demo", "--name=renamed",
		"--kernel", "/k", "--kernel=/k2",
		"--initramfs", "/i", "--initramfs=/i2",
		"--agent", "/a", "--agent=/a2",
		"--rootfs", "disk", "--rootfs=copy",
		"--user", "1000", "--user=1001",
		"--cwd", "/work", "--cwd=/work2",
		"--env", "A=1", "--env=B=2=3",
		"--cpu", "4", "--cpu=3",
		"--memory", "512", "--memory=1024",
		"--network", "nat", "--network=none",
		"--policy", "closed", "--policy=other",
		"--no-image-policy", "--no-image-policy=false",
		"--secret", "token=env:TOKEN,target=/run/secrets/token",
		"--secret=other=env:OTHER",
		"--secret-file", secretFile, "--secret-file=" + secretFile,
		"--share=" + share + ":tag:/mnt/data:ro",
		"--share", share,
		"--publish=8080:80", "--publish", "9090:90",
		"--vtpm", "--vtpm=false",
		"--snapshot", "snap", "--snapshot=snap2",
		"--timeout", "30", "--timeout=45",
		"--boot-timeout", "60", "--boot-timeout=75",
		"--keep", "--timing",
		"--home=" + home,
		"--", "echo", "hi",
	}
	target, flagHome, options, command, err := parseRunArgs(args)
	if err != nil {
		t.Fatal(err)
	}
	if target != "alpine" || flagHome != home || strings.Join(command, " ") != "echo hi" {
		t.Fatalf("target/home/command = %q %q %v", target, flagHome, command)
	}
	if options.Name != "renamed" || options.Kernel != "/k2" || options.Initramfs != "/i2" || options.AgentPath != "/a2" ||
		options.RootfsMode != "copy" || options.User != "1001" || options.Cwd != "/work2" ||
		options.CPUCount != 3 || options.MemoryMiB != 1024 || options.Network != "none" ||
		options.NoImagePolicy || options.VTPM || options.Snapshot != "snap2" ||
		options.Timeout != 45*time.Second || options.BootTimeout != 75*time.Second ||
		!options.Keep || !options.Timing {
		t.Fatalf("options = %+v", options)
	}
	if len(options.Policies) != 2 || options.Policies[0] != "closed" || options.Policies[1] != "other" {
		t.Fatalf("policies = %v", options.Policies)
	}
	if len(options.Secrets) != 4 || options.Secrets[0].ID != "token" || options.Secrets[1].ID != "other" {
		t.Fatalf("secrets = %+v", options.Secrets)
	}
	if len(options.Shares) != 2 || options.Shares[0].ReadOnly != true || options.Shares[1].Tag == "" {
		t.Fatalf("shares = %+v", options.Shares)
	}
	if len(options.Publish) != 2 || options.Publish[0] != "8080:80" || options.Publish[1] != "9090:90" {
		t.Fatalf("publish = %v", options.Publish)
	}
}

func TestParseRunArgsLegacySingleForms(t *testing.T) {
	// Each separate-value option is also accepted without its "=" form.
	target, flagHome, options, command, err := parseRunArgs([]string{
		"alpine", "--name", "n", "--kernel", "/k", "--initramfs", "/i", "--agent", "/a",
		"--rootfs", "memory", "--user", "u", "--cwd", "/c", "--env", "A=1",
		"--cpu", "2", "--memory", "256", "--network", "nat", "--policy", "p",
		"--secret", "id=env:X", "--publish", "1234:80", "--snapshot", "s",
		"--timeout", "5", "--boot-timeout", "6", "--home", "/h", "--", "/bin/true",
	})
	if err != nil {
		t.Fatal(err)
	}
	if target != "alpine" || flagHome != "/h" || strings.Join(command, " ") != "/bin/true" {
		t.Fatalf("basic parse = %q %q %v", target, flagHome, command)
	}
	if options.Name != "n" || options.Kernel != "/k" || options.Initramfs != "/i" || options.AgentPath != "/a" ||
		options.RootfsMode != "memory" || options.User != "u" || options.Cwd != "/c" || len(options.Env) != 1 ||
		options.CPUCount != 2 || options.MemoryMiB != 256 || options.Network != "nat" || len(options.Policies) != 1 ||
		len(options.Secrets) != 1 || len(options.Publish) != 1 || options.Snapshot != "s" ||
		options.Timeout != 5*time.Second || options.BootTimeout != 6*time.Second {
		t.Fatalf("options = %+v", options)
	}
}

func TestParseRunArgsErrors(t *testing.T) {
	home := t.TempDir()
	secretFile := filepath.Join(home, "secrets")
	if err := os.WriteFile(secretFile, []byte("ok=env:OK\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := map[string][]string{
		"missing image":       {},
		"extra image":         {"one", "two"},
		"unknown short":       {"img", "--unknown"},
		"name missing":        {"img", "--name"},
		"kernel missing":      {"img", "--kernel"},
		"initramfs missing":   {"img", "--initramfs"},
		"agent missing":       {"img", "--agent"},
		"rootfs missing":      {"img", "--rootfs"},
		"user missing":        {"img", "--user"},
		"cwd missing":         {"img", "--cwd"},
		"env missing":         {"img", "--env"},
		"cpu missing":         {"img", "--cpu"},
		"memory missing":      {"img", "--memory"},
		"network missing":     {"img", "--network"},
		"policy missing":      {"img", "--policy"},
		"secret missing":      {"img", "--secret"},
		"secretfile missing":  {"img", "--secret-file"},
		"share missing":       {"img", "--share"},
		"publish missing":     {"img", "--publish"},
		"snapshot missing":    {"img", "--snapshot"},
		"timeout missing":     {"img", "--timeout"},
		"boot missing":        {"img", "--boot-timeout"},
		"home missing":        {"img", "--home"},
		"cpu invalid":         {"img", "--cpu=x"},
		"memory invalid":      {"img", "--memory=x"},
		"timeout invalid":     {"img", "--timeout=x"},
		"boot invalid":        {"img", "--boot-timeout=x"},
		"cpu invalid equals":  {"img", "--cpu=x"},
		"policy bool invalid": {"img", "--no-image-policy=maybe"},
		"vtpm bool invalid":   {"img", "--vtpm=maybe"},
		"secret invalid":      {"img", "--secret=bad"},
		"secret file missing": {"img", "--secret-file", filepath.Join(home, "missing")},
		"share invalid":       {"img", "--share=relative"},
	}
	for name, args := range cases {
		if _, _, _, _, err := parseRunArgs(args); err == nil {
			t.Errorf("%s: parseRunArgs(%v) unexpectedly succeeded", name, args)
		}
	}
	// Both invalid equals forms are covered separately because the parser has
	// distinct branches for each.
	for _, args := range [][]string{{"img", "--memory=x"}, {"img", "--timeout=x"}, {"img", "--boot-timeout=x"}} {
		if _, _, _, _, err := parseRunArgs(args); err == nil {
			t.Errorf("invalid numeric equals %v accepted", args)
		}
	}
	// A secret file with a malformed line names the file in its error.
	badFile := filepath.Join(home, "bad-secrets")
	if err := os.WriteFile(badFile, []byte("badline\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, _, _, err := parseRunArgs([]string{"img", "--secret-file=" + badFile}); err == nil || !strings.Contains(err.Error(), "secret file") {
		t.Fatalf("bad secret file error = %v", err)
	}
}

func TestParseRuntimeSecretAndFile(t *testing.T) {
	spec, err := parseRuntimeSecret("token=env:TOKEN,target=/run/secrets/token")
	if err != nil || spec.ID != "token" || spec.Source != "env:TOKEN" || spec.Target != "/run/secrets/token" {
		t.Fatalf("parseRuntimeSecret = %+v, %v", spec, err)
	}
	if _, err := parseRuntimeSecret("bad"); err == nil {
		t.Fatal("malformed secret accepted")
	}
	file := filepath.Join(t.TempDir(), "specs")
	if err := os.WriteFile(file, []byte("\ntext=file:/tmp/secret,target=/run/secrets/text\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	specs, err := appendRuntimeSecretFile(file, []run.SecretSpec{{ID: "existing"}})
	if err != nil || len(specs) != 2 || specs[0].ID != "existing" || specs[1].ID != "text" {
		t.Fatalf("appendRuntimeSecretFile = %+v, %v", specs, err)
	}
}
