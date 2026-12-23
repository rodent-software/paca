//go:build linux || darwin

package runtime

import (
	"strings"
	"testing"

	"rodent.software/paca/internal/run"
)

func TestCommitRootfsArchiveExcludesSecretMounts(t *testing.T) {
	command := commitRootfsArchive(run.State{
		Shares:  []run.Share{{Tag: "paca-root", MountPoint: "/"}, {Tag: "work", MountPoint: "/workspace"}},
		Secrets: []run.SecretSpec{{ID: "token", Source: "env:T", Target: "/run/secrets/token"}},
	})
	for _, want := range []string{"./paca/secrets", "./run/secrets/token", "./workspace"} {
		if !strings.Contains(command, want) {
			t.Fatalf("commit archive missing exclude %q: %s", want, command)
		}
	}
}
