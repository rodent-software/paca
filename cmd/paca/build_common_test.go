//go:build linux || darwin

package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"rodent.software/paca/internal/artifact"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/internal/pacafile"
)

func TestBuildContextDigest(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "input")
	if err := os.WriteFile(file, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	plan := pacafile.Plan{File: pacafile.File{Spec: pacafile.Spec{
		Context: pacafile.Context{Dir: dir},
		Build: pacafile.Build{Steps: []pacafile.Step{{
			Copy: &pacafile.CopyStep{From: "input", To: "/tmp/input"},
		}}},
	}}}
	first, err := buildContextDigest(plan, "")
	if err != nil {
		t.Fatal(err)
	}
	if first == "" {
		t.Fatal("context digest is empty")
	}
	if err := os.WriteFile(file, []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	second, err := buildContextDigest(plan, "")
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("context change did not change the digest")
	}
	lockPath := filepath.Join(dir, "Pacafile.lock")
	if err := os.WriteFile(lockPath, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	withLock, err := buildContextDigest(plan, lockPath)
	if err != nil {
		t.Fatal(err)
	}
	if withLock != second {
		t.Fatalf("lockfile changed context digest: %s != %s", withLock, second)
	}
	if err := os.WriteFile(lockPath, []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	withChangedLock, err := buildContextDigest(plan, lockPath)
	if err != nil {
		t.Fatal(err)
	}
	if withChangedLock != withLock {
		t.Fatal("lockfile contents changed the context digest")
	}

	noContext := pacafile.Plan{File: pacafile.File{Spec: pacafile.Spec{
		Build: pacafile.Build{Steps: []pacafile.Step{{
			Copy: &pacafile.CopyStep{From: "/absolute/input", To: "/tmp/input"},
		}}},
	}}}
	digest, err := buildContextDigest(noContext, "")
	if err != nil {
		t.Fatal(err)
	}
	if digest != "" {
		t.Fatalf("unused context digest = %s", digest)
	}
}

func TestBuilderProvenance(t *testing.T) {
	for _, test := range []struct {
		backend string
		name    string
		version string
	}{
		{"linux-rootfs", "linux-rootfs", "linux-v1"},
		{"macos-vz", "macos-vz", "paca-macos-vz-v2"},
		{"windows-hcs", "windows-hcs", "windows-hcs-v1"},
	} {
		name, version := builderProvenance(pacafile.Plan{Backend: test.backend})
		if name != test.name || version != test.version {
			t.Fatalf("%s = %s/%s, want %s/%s", test.backend, name, version, test.name, test.version)
		}
	}
}

func TestBuildAnnotations(t *testing.T) {
	plan := pacafile.Plan{
		Backend: "linux-rootfs",
		File:    pacafile.File{Digest: artifact.FromBytes([]byte("pacafile"))},
	}
	base := artifact.FromBytes([]byte("base"))
	context := artifact.FromBytes([]byte("context"))
	annotations := buildAnnotations(plan, base, context)
	for key, want := range map[string]string{
		artifact.AnnotationPacafile:       plan.File.Digest.String(),
		artifact.AnnotationBuilder:        "linux-rootfs",
		artifact.AnnotationBuilderVersion: "linux-v1",
		artifact.AnnotationBase:           base.String(),
		artifact.AnnotationContext:        context.String(),
	} {
		if annotations[key] != want {
			t.Fatalf("%s = %q, want %q", key, annotations[key], want)
		}
	}
	if _, ok := buildAnnotations(plan, base, "")[artifact.AnnotationContext]; ok {
		t.Fatal("empty context was annotated")
	}
}

func TestOutputAgentClearsInstallTime(t *testing.T) {
	marker := image.AgentMarker{ProtocolVersion: 1, Port: 1024, InstalledAt: "2026-12-07T00:00:00Z"}
	output := outputAgent(image.Image{Agent: &marker})
	if output == nil || output.InstalledAt != "" {
		t.Fatalf("output agent = %+v", output)
	}
	if marker.InstalledAt == "" {
		t.Fatal("output normalization mutated the input marker")
	}
	if outputAgent(image.Image{}) != nil {
		t.Fatal("image without an agent got one")
	}
}

func TestPushBuildOutputRejectsLocalReference(t *testing.T) {
	ref, _ := artifact.ParseReference("paca://local/base:latest")
	if _, err := pushBuildOutput(context.Background(), t.TempDir(), image.Image{}, ref, image.SaveOptions{}); err == nil {
		t.Fatal("push accepted a local reference")
	}
}
