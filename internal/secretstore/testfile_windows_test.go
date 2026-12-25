//go:build windows

package secretstore

import (
	"os"
	"testing"

	"golang.org/x/sys/windows"
)

func writeTestSecretFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	current, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	setTestDACL(t, path, "O:"+current.User.Sid.String()+"D:P(A;;FA;;;"+current.User.Sid.String()+")")
}
