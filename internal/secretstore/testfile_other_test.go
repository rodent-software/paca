//go:build !windows

package secretstore

import (
	"os"
	"testing"
)

func writeTestSecretFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}
