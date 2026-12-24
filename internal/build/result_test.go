package build

import (
	"bytes"
	"strings"
	"testing"

	"rodent.software/paca/artifact"
)

func TestReportBuildResult(t *testing.T) {
	digest := artifact.FromBytes([]byte("built"))
	var out bytes.Buffer
	reportBuildResult(&out, "app", digest)
	text := out.String()
	if !strings.Contains(text, "built app") || !strings.Contains(text, digest.String()) {
		t.Fatalf("report = %q", text)
	}
	if !strings.Contains(text, "paca run app --") {
		t.Fatalf("report lacks next command: %q", text)
	}
}
