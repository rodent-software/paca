//go:build !windows

package build

import "testing"

func hardenTestSecretFile(t *testing.T, path string) {
	t.Helper()
}
