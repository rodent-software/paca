package build

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"rodent.software/paca/artifact"
	"rodent.software/paca/pacafile"
)

func TestCheckLockPrebuildFullAndErrors(t *testing.T) {
	dir := t.TempDir()
	lockPath := filepath.Join(dir, "Pacafile.lock")
	command := "true"
	plan := pacafile.Plan{
		File: pacafile.File{
			Context: pacafile.Context{Dir: dir},
			Build:   pacafile.Build{Steps: []pacafile.Step{{Run: &command}}},
		},
		ScratchDigest: artifact.Digest("sha256:" + strings.Repeat("a", 64)),
	}
	// Missing lock.
	if err := checkLockPrebuild(plan, dir, lockPath); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("missing lock = %v", err)
	}
	// Invalid lock YAML.
	if err := os.WriteFile(lockPath, []byte("apiVersion: [\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkLockPrebuild(plan, dir, lockPath); err == nil {
		t.Fatal("invalid lock accepted")
	}
	// Missing scratch digest.
	if err := os.WriteFile(lockPath, []byte("apiVersion: v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	noDigest := plan
	noDigest.ScratchDigest = ""
	if err := checkLockPrebuild(noDigest, dir, lockPath); err == nil || !strings.Contains(err.Error(), "no bootstrap digest") {
		t.Fatalf("missing digest = %v", err)
	}
	// Build the exact matching lock and verify it passes.
	contextDigest, err := buildContextDigest(plan, lockPath)
	if err != nil {
		t.Fatal(err)
	}
	builder, builderVersion := builderProvenance(plan)
	lock := pacafile.Lock{
		APIVersion: pacafile.APIVersion, Base: lockBase(plan.ScratchDigest),
		Builder: builder, BuilderVersion: builderVersion, Context: contextDigest.String(),
	}
	if err := pacafile.WriteLock(lockPath, lock); err != nil {
		t.Fatal(err)
	}
	if err := checkLockPrebuild(plan, dir, lockPath); err != nil {
		t.Fatalf("matching lock = %v", err)
	}
	// Policy file included in the lock; changing it invalidates the lock.
	policyDir := filepath.Join(dir, "policies")
	if err := os.MkdirAll(policyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	policyPath := filepath.Join(policyDir, "network.yaml")
	if err := os.WriteFile(policyPath, []byte("version: 1\ndefault: deny\nrules: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	plan.File.Image.Policy = "policies/network.yaml"
	if err := checkLockPrebuild(plan, dir, lockPath); err == nil || !strings.Contains(err.Error(), "out of date") {
		t.Fatalf("policy change lock = %v", err)
	}
	// Resolve the policy digest and write a matching policy lock.
	contextDigest, err = buildContextDigest(plan, lockPath)
	if err != nil {
		t.Fatal(err)
	}
	data, _, err := pacafile.ResolvePolicy(plan.File)
	if err != nil {
		t.Fatal(err)
	}
	lock.Policy = "sha256:" + func() string {
		sum := sha256.Sum256(data)
		return hex.EncodeToString(sum[:])
	}()
	lock.Context = contextDigest.String()
	if err := pacafile.WriteLock(lockPath, lock); err != nil {
		t.Fatal(err)
	}
	if err := checkLockPrebuild(plan, dir, lockPath); err != nil {
		t.Fatalf("matching policy lock = %v", err)
	}
	// Missing policy file is an error.
	plan.File.Image.Policy = "policies/missing.yaml"
	if err := checkLockPrebuild(plan, dir, lockPath); err == nil {
		t.Fatal("missing policy accepted")
	}
}

func testRootfsArchive(t *testing.T) (string, string) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	write := func(name, body string, mode int64) {
		t.Helper()
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: mode, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.WriteHeader(&tar.Header{Name: "bin/", Mode: 0o755, Typeflag: tar.TypeDir}); err != nil {
		t.Fatal(err)
	}
	write("bin/sh", "#!/bin/sh\n", 0o755)
	write("usr/bin/env", "#!/bin/sh\n", 0o755)
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "rootfs.tar.gz")
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(buf.Bytes())
	return path, hex.EncodeToString(sum[:])
}

func TestScratchLinuxBaseErrorAndImportPaths(t *testing.T) {
	dir := t.TempDir()
	plan := pacafile.Plan{Platform: pacafile.Platform{OS: "linux", Arch: runtime.GOARCH}}
	if _, err := scratchLinuxBase(context.Background(), plan, dir, "x", nil); err == nil || !strings.Contains(err.Error(), "no bootstrap") {
		t.Fatalf("no bootstrap = %v", err)
	}
	plan.File.Bootstrap = &pacafile.Bootstrap{Catalog: "no-such-catalog"}
	if _, err := scratchLinuxBase(context.Background(), plan, dir, "x", nil); err == nil || !strings.Contains(err.Error(), "unknown catalog") {
		t.Fatalf("bad catalog = %v", err)
	}
	archive, digest := testRootfsArchive(t)
	urlPath := filepath.ToSlash(archive)
	if !strings.HasPrefix(urlPath, "/") {
		urlPath = "/" + urlPath
	}
	plan.File.Bootstrap = &pacafile.Bootstrap{URL: "file://" + urlPath, SHA256: digest}
	plan.ScratchDigest = artifact.Digest("sha256:" + strings.Repeat("b", 64))
	base, err := scratchLinuxBase(context.Background(), plan, dir, "test", nil)
	if err != nil {
		// Agent is not embedded in a plain test build on Unix; the cleanup path
		// must remove the scratch image directory.
		if strings.Contains(err.Error(), "embedded Linux agent") {
			if _, statErr := os.Stat(filepath.Join(dir, "vms", ".paca-scratch-test")); !os.IsNotExist(statErr) {
				t.Fatalf("failed scratch left image behind: %v", statErr)
			}
			return
		}
		t.Fatalf("scratchLinuxBase = %v", err)
	}
	if base.Name != ".paca-scratch-test" || base.Digest != plan.ScratchDigest {
		t.Fatalf("scratch base = %+v", base)
	}
	if _, err := os.Stat(base.Dir); err != nil {
		t.Fatalf("scratch dir missing: %v", err)
	}
	base.Cleanup()
	if _, err := os.Stat(base.Dir); !os.IsNotExist(err) {
		t.Fatalf("scratch cleanup left dir: %v", err)
	}
	_ = time.Now
}
