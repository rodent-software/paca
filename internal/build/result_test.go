package build

import (
	"bytes"
	"strings"
	"testing"

	"rodent.software/paca/artifact"
)

func TestLocalBuildTargetDetectionAndName(t *testing.T) {
	for input, wantLocal := range map[string]bool{
		"paca://local/app:latest":             true,
		"paca://local/team/app:latest":        true,
		"paca://forge.example.com/app:latest": false,
		"app":                                 false,
	} {
		ref, err := artifact.ParseReference(input)
		if err != nil {
			t.Fatal(err)
		}
		if got := isLocalBuildTarget(ref); got != wantLocal {
			t.Fatalf("%s local = %v, want %v", input, got, wantLocal)
		}
	}
	ref, _ := artifact.ParseReference("paca://local/team/app:latest")
	if name := localTargetImageName(ref); name != "app" {
		t.Fatalf("local target name = %q, want app", name)
	}
}

func TestReportBuildResult(t *testing.T) {
	ref, _ := artifact.ParseReference("paca://local/app:latest")
	digest := artifact.FromBytes([]byte("built"))
	var out bytes.Buffer
	reportBuildResult(&out, ref, digest, "app")
	text := out.String()
	if !strings.Contains(text, "built paca://local/app:latest") || !strings.Contains(text, digest.String()) {
		t.Fatalf("report = %q", text)
	}
	if !strings.Contains(text, "paca run app --") {
		t.Fatalf("report lacks next command: %q", text)
	}
	out.Reset()
	reportBuildResult(&out, ref, digest, "")
	if strings.Contains(out.String(), "paca run") {
		t.Fatalf("remote report suggested a local run: %q", out.String())
	}
}
