//go:build linux || darwin

package build

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rodent.software/paca/artifact"
	"rodent.software/paca/internal/image"
	"rodent.software/paca/pacafile"
)

func TestBuildContextDigest(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "input")
	if err := os.WriteFile(file, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	plan := pacafile.Plan{File: pacafile.File{
		Context: pacafile.Context{Dir: dir},
		Build: pacafile.Build{Steps: []pacafile.Step{{
			Copy: &pacafile.CopyStep{From: "input", To: "/tmp/input"},
		}}},
	}}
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

	noContext := pacafile.Plan{File: pacafile.File{
		Build: pacafile.Build{Steps: []pacafile.Step{{
			Copy: &pacafile.CopyStep{From: "/absolute/input", To: "/tmp/input"},
		}}},
	}}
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
		{"linux-rootfs", "linux-rootfs", "linux-v3"},
		{"macos-vz", "macos-vz", "paca-macos-vz-v4"},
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
		artifact.AnnotationBuilderVersion: "linux-v3",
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

func TestBuildContextIncludesPolicyFile(t *testing.T) {
	dir := t.TempDir()
	policyPath := filepath.Join(dir, "policies", "agent.yaml")
	if err := os.MkdirAll(filepath.Dir(policyPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(policyPath, []byte("version: 1\ndefault: deny\nrules: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	plan := pacafile.Plan{File: pacafile.File{
		Context: pacafile.Context{Dir: dir},
		Image:   pacafile.Image{Policy: "policies/agent.yaml"},
		Build:   pacafile.Build{Steps: []pacafile.Step{}},
	}}
	first, err := buildContextDigest(plan, "")
	if err != nil {
		t.Fatal(err)
	}
	if first == "" {
		t.Fatal("policy file was not hashed into the context")
	}
	if err := os.WriteFile(policyPath, []byte("version: 1\ndefault: allow\nrules: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	second, err := buildContextDigest(plan, "")
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("policy change did not change the context digest")
	}
	if _, _, err := pacafile.ResolvePolicy(pacafile.File{Image: pacafile.Image{Policy: "missing.yaml"}}); err == nil {
		t.Fatal("missing policy file accepted")
	}
}

func TestStepProgressMessages(t *testing.T) {
	if got := stepPrefix(0, 3); got != "step 1/3" {
		t.Fatalf("stepPrefix = %q", got)
	}
	command := "echo hello\nworld"
	step := pacafile.Step{Run: &command}
	if got := describeStep(step); got != "run: echo hello world" {
		t.Fatalf("describeStep = %q", got)
	}
	var log strings.Builder
	logStepCacheDisabled(&log, 1, 3, "for a step with secrets or cache mounts")
	logStepCacheHit(&log, 1, 3, artifact.FromBytes([]byte("snap")))
	logStepCached(&log, 2, 3, artifact.FromBytes([]byte("snap")))
	text := log.String()
	for _, want := range []string{"step 2/3: caching disabled for a step with secrets or cache mounts", "step 2/3: cache hit", "step 3/3: cached"} {
		if !strings.Contains(text, want) {
			t.Fatalf("progress log = %q, missing %q", text, want)
		}
	}
}

func TestBuildContextDigestIgnoresUnrelatedContextFiles(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "input")
	if err := os.WriteFile(input, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitFile := filepath.Join(dir, ".git", "config")
	if err := os.WriteFile(gitFile, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	junk := filepath.Join(dir, "unrelated.log")
	if err := os.WriteFile(junk, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	plan := pacafile.Plan{File: pacafile.File{
		Context: pacafile.Context{Dir: dir},
		Build: pacafile.Build{Steps: []pacafile.Step{{
			Copy: &pacafile.CopyStep{From: "input", To: "/tmp/input"},
		}}},
	}}
	first, err := buildContextDigest(plan, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(gitFile, []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(junk, []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	second, err := buildContextDigest(plan, "")
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatalf("unrelated context files changed digest: %s != %s", first, second)
	}
	if err := os.WriteFile(input, []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	third, err := buildContextDigest(plan, "")
	if err != nil {
		t.Fatal(err)
	}
	if third == second {
		t.Fatal("referenced input change did not change digest")
	}
}

func TestWriteBuildLockLockedMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Pacafile.lock")
	lock := pacafile.Lock{
		APIVersion:     pacafile.APIVersion,
		Base:           "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		Output:         "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		Builder:        "linux-rootfs",
		BuilderVersion: "linux-v3",
		BuiltAt:        "2026-01-01T00:00:00Z",
	}
	if err := writeBuildLock(path, lock, true); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("missing locked lock error = %v", err)
	}
	if err := writeBuildLock(path, lock, false); err != nil {
		t.Fatal(err)
	}
	if err := writeBuildLock(path, lock, true); err != nil {
		t.Fatalf("matching locked lock error = %v", err)
	}
	changed := lock
	changed.Output = "sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	if err := writeBuildLock(path, changed, true); err == nil || !strings.Contains(err.Error(), "out of date") || !strings.Contains(err.Error(), "output:") {
		t.Fatalf("drifted locked lock error = %v", err)
	}
	stored, err := pacafile.ReadLock(path)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Output != lock.Output {
		t.Fatalf("locked mode rewrote lock: %+v", stored)
	}
	if err := writeBuildLock(path, changed, false); err != nil {
		t.Fatal(err)
	}
	stored, err = pacafile.ReadLock(path)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Output != changed.Output {
		t.Fatalf("unlocked update did not rewrite lock: %+v", stored)
	}
}

func TestCheckLockPrebuildRejectsMissingLockBeforeStore(t *testing.T) {
	command := "true"
	plan := pacafile.Plan{File: pacafile.File{
		From:  "paca://local/base:latest",
		Build: pacafile.Build{Steps: []pacafile.Step{{Run: &command}}},
	}}
	err := checkLockPrebuild(plan, t.TempDir(), filepath.Join(t.TempDir(), "Pacafile.lock"))
	if err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("missing lock error = %v", err)
	}
}
