//go:build windows

package build

import (
	"fmt"
	"os"
	"testing"

	"golang.org/x/sys/windows"
)

func hardenTestSecretFile(t *testing.T, path string) {
	t.Helper()
	current, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	sid := current.User.Sid.String()
	sd, err := windows.SecurityDescriptorFromString(fmt.Sprintf("O:%sD:P(A;;FA;;;%s)", sid, sid))
	if err != nil {
		t.Fatal(err)
	}
	absolute, err := sd.ToAbsolute()
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := absolute.DACL()
	if err != nil {
		t.Fatal(err)
	}
	owner, _, err := absolute.Owner()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		owner, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}
