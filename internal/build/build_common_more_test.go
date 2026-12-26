package build

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"rodent.software/paca/artifact"
	"rodent.software/paca/pacafile"
)

func TestLockPrebuildDifferencesAndWriteLock(t *testing.T) {
	existing := pacafile.Lock{APIVersion: "v1", Base: "base", Policy: "p", Builder: "b", BuilderVersion: "v", Context: "c"}
	if diffs := lockPrebuildDifferences(existing, existing); len(diffs) != 0 {
		t.Fatalf("identical lock differences = %v", diffs)
	}
	desired := existing
	desired.Base = "other"
	desired.Context = "new"
	diffs := lockPrebuildDifferences(existing, desired)
	if len(diffs) != 2 || !strings.Contains(strings.Join(diffs, ";"), "base") || !strings.Contains(strings.Join(diffs, ";"), "context") {
		t.Fatalf("lock differences = %v", diffs)
	}
	lockPath := t.TempDir() + "/Pacafile.lock"
	if err := writeBuildLock(lockPath, desired, true); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("locked missing write = %v", err)
	}
	if err := pacafile.WriteLock(lockPath, existing); err != nil {
		t.Fatal(err)
	}
	if err := writeBuildLock(lockPath, existing, true); err != nil {
		t.Fatalf("locked matching write = %v", err)
	}
	if err := writeBuildLock(lockPath, desired, true); err == nil || !strings.Contains(err.Error(), "out of date") {
		t.Fatalf("locked changed write = %v", err)
	}
	if err := writeBuildLock(lockPath, desired, false); err != nil {
		t.Fatalf("unlocked write = %v", err)
	}
	if got, err := pacafile.ReadLock(lockPath); err != nil || got.Base != desired.Base {
		t.Fatalf("written lock = %+v, %v", got, err)
	}
}

func TestBuildProgressHelpersAndStepErrors(t *testing.T) {
	if got := stepTotal(pacafile.Plan{File: pacafile.File{Build: pacafile.Build{Steps: make([]pacafile.Step, 2)}}}, 5); got != 6 {
		t.Fatalf("stepTotal past end = %d", got)
	}
	if got := summarizeStepText("a  b\n c d", 5); got != "a ..." {
		t.Fatalf("summarizeStepText limited = %q", got)
	}
	if got := summarizeStepText("a b", 0); got != "a b" {
		t.Fatalf("summarizeStepText unlimited = %q", got)
	}
	for _, tc := range []struct {
		step pacafile.Step
		want string
	}{
		{pacafile.Step{Copy: &pacafile.CopyStep{From: "src", To: "/dst", Mode: "0755", Owner: "1000:1000"}}, "copy: src -> /dst (mode 0755) (owner 1000:1000)"},
		{pacafile.Step{Reboot: &pacafile.RebootStep{Timeout: "30s"}}, "reboot (timeout 30s)"},
		{pacafile.Step{Reboot: &pacafile.RebootStep{}}, "reboot"},
		{pacafile.Step{}, "unknown step"},
	} {
		if got := describeStep(tc.step); got != tc.want {
			t.Errorf("describeStep(%+v) = %q, want %q", tc.step, got, tc.want)
		}
	}
	var log bytes.Buffer
	run := " echo hi "
	plan := pacafile.Plan{File: pacafile.File{Build: pacafile.Build{Steps: []pacafile.Step{{Run: &run}}}}}
	start := logStepStart(&log, plan, 0, plan.File.Build.Steps[0])
	if start.IsZero() {
		t.Fatal("logStepStart returned zero time")
	}
	logStepDone(&log, 0, 1, time.Millisecond)
	logStepCacheMiss(&log, 0, 1)
	logBuildSummary(&log, 1, 0, 1, time.Millisecond)
	for _, want := range []string{"==> [1/1] run: echo hi", "done in", "cache miss", "1 steps: 0 cache hit(s), 1 executed"} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("build log missing %q: %s", want, log.String())
		}
	}
	if status := (&Options{}).logWriter(); status == nil {
		t.Fatal("nil logWriter")
	}
	if status := (&Options{}).outputWriter(); status == nil {
		t.Fatal("nil outputWriter")
	}

	envPairsOut := envPairs(map[string]string{"A": "1"}, map[string]string{"A": "2", "B": "3"})
	if len(envPairsOut) != 2 || !strings.Contains(strings.Join(envPairsOut, " "), "A=2") || !strings.Contains(strings.Join(envPairsOut, " "), "B=3") {
		t.Fatalf("envPairs = %v", envPairsOut)
	}
	plan = pacafile.Plan{File: pacafile.File{Build: pacafile.Build{
		Secrets: []pacafile.Secret{{ID: "ok", Target: "/run/secrets/ok"}, {ID: "no-target"}},
	}}}
	if specs, err := buildSecretSpecs(plan, map[string]string{"ok": "env:X", "no-target": "env:Y"}); err == nil || !strings.Contains(err.Error(), "no target") {
		t.Fatalf("missing target = %v, %v", specs, err)
	}
	if _, err := buildSecretSpecs(plan, nil); err == nil || !strings.Contains(err.Error(), "no --secret source") {
		t.Fatalf("missing source = %v", err)
	}
	if cleanup, err := stageSecrets("", "", []string{"unknown"}, map[string]string{}, map[string]string{}, &log); err == nil || cleanup != nil {
		t.Fatalf("stageSecrets unknown: cleanupNil=%v, err=%v", cleanup == nil, err)
	}
	if cleanup, err := stageSecrets("", "", []string{"id"}, map[string]string{"id": "/t"}, map[string]string{}, &log); err == nil || cleanup != nil {
		t.Fatalf("stageSecrets missing source: cleanupNil=%v, err=%v", cleanup == nil, err)
	}
	if cleanup, err := stageSecrets("", "", []string{"id"}, map[string]string{"id": "/t"}, map[string]string{"id": "env:X"}, &log); err != nil || cleanup != nil {
		t.Fatalf("stageSecrets valid: cleanupNil=%v, err=%v", cleanup == nil, err)
	}
	home := t.TempDir()
	if err := runBuildStep(home, "missing", plan, pacafile.Step{Run: &run, Timeout: "not-a-duration"}, 0, 1, &log); err == nil || !strings.Contains(err.Error(), "invalid") {
		t.Fatalf("bad timeout error = %v", err)
	}
	if err := runBuildStep(home, "missing", plan, pacafile.Step{Reboot: &pacafile.RebootStep{}}, 0, 1, &log); err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("reboot error = %v", err)
	}
	if err := runBuildStep(home, "missing", plan, pacafile.Step{}, 0, 1, &log); err == nil || !strings.Contains(err.Error(), "no action") {
		t.Fatalf("empty step error = %v", err)
	}
	if err := execInBuild(home, "missing", []string{"true"}, time.Second, &log); err == nil {
		t.Fatal("execInBuild on missing run succeeded")
	}
	_ = artifact.FromBytes(nil)
}
