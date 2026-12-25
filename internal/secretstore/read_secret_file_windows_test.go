//go:build windows

package secretstore

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func setTestDACL(t *testing.T, path, sddl string) {
	t.Helper()
	sd, err := windows.SecurityDescriptorFromString(sddl)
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
}

func TestReadFileWindowsACL(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "secret")
	if err := os.WriteFile(path, []byte("value"), 0o600); err != nil {
		t.Fatal(err)
	}
	current, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	setTestDACL(t, path, "O:"+current.User.Sid.String()+"D:P(A;;FA;;;"+current.User.Sid.String()+")")
	if data, err := ReadFile(path); err != nil || string(data) != "value" {
		t.Fatalf("valid owner-only file = %q, %v", data, err)
	}
	if _, err := ReadFile(filepath.Join(dir, "missing")); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("missing file error = %v", err)
	}
	if _, err := ReadFile(dir); err == nil || !strings.Contains(err.Error(), "regular file") {
		t.Fatalf("directory error = %v", err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(path, link); err == nil {
		if _, err := ReadFile(link); err == nil {
			t.Fatal("symlink accepted as secret file")
		}
	}
	setTestDACL(t, path, "O:"+current.User.Sid.String()+"D:P(A;;FA;;;"+current.User.Sid.String()+")")
	if data, err := ReadFile(path); err != nil || string(data) != "value" {
		t.Fatalf("explicit owner-only ACL = %q, %v", data, err)
	}
	setTestDACL(t, path, "O:"+current.User.Sid.String()+"D:P(A;;FA;;;WD)")
	if _, err := ReadFile(path); err == nil || !strings.Contains(err.Error(), "beyond the owner") {
		t.Fatalf("world-readable ACL error = %v", err)
	}
}
