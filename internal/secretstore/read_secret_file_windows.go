//go:build windows

package secretstore

import (
	"errors"
	"fmt"
	"io"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// readSecretFile opens the path with reparse points exposed as the opened
// object instead of followed, validates the handle, and reads from that same
// handle so validation and reading cannot diverge.
func readSecretFile(path string) ([]byte, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(
		name,
		windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS,
		0,
	)
	if err != nil {
		if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND) {
			return nil, errors.New("secret file does not exist")
		}
		return nil, fmt.Errorf("open secret file: %w", err)
	}
	file := os.NewFile(uintptr(handle), path)
	defer file.Close()

	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return nil, fmt.Errorf("stat secret file: %w", err)
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return nil, errors.New("secret file must not be a symlink or reparse point")
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0 {
		return nil, errors.New("secret file must be a regular file")
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_DEVICE != 0 {
		return nil, errors.New("secret file must be a regular file")
	}
	fileType, err := windows.GetFileType(handle)
	if err != nil {
		return nil, fmt.Errorf("stat secret file: %w", err)
	}
	if fileType != windows.FILE_TYPE_DISK {
		return nil, errors.New("secret file must be a regular file")
	}
	if err := validateSecretACL(handle); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return nil, fmt.Errorf("read secret file: %w", err)
	}
	return data, nil
}

// validateSecretACL requires the file to be owned by the current user and its
// DACL to grant access only to the owner (plus the operating system's own
// LocalSystem and Administrators principals). A null or missing DACL is fully
// permissive and is rejected.
func validateSecretACL(handle windows.Handle) error {
	current, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return fmt.Errorf("inspect current user for secret file ACL: %w", err)
	}
	sd, err := windows.GetSecurityInfo(handle, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("inspect secret file ACL: %w", err)
	}
	absolute, err := sd.ToAbsolute()
	if err != nil {
		return fmt.Errorf("inspect secret file ACL: %w", err)
	}
	owner, _, err := absolute.Owner()
	if err != nil || owner == nil {
		return errors.New("secret file ACL has no owner")
	}
	systemSID, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		return fmt.Errorf("inspect secret file ACL: %w", err)
	}
	adminsSID, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return fmt.Errorf("inspect secret file ACL: %w", err)
	}
	// An elevated Administrator process creates files owned by the
	// Administrators group by default. That owner is part of the trusted set
	// the DACL check below permits, so accept it alongside the token user;
	// any other owner is still refused.
	if !windows.EqualSid(owner, current.User.Sid) &&
		!windows.EqualSid(owner, systemSID) &&
		!windows.EqualSid(owner, adminsSID) {
		return errors.New("secret file must be owned by the current user")
	}
	dacl, _, err := absolute.DACL()
	if err != nil {
		if errors.Is(err, windows.ERROR_OBJECT_NOT_FOUND) {
			return errors.New("secret file has no DACL")
		}
		return fmt.Errorf("inspect secret file ACL: %w", err)
	}
	if dacl == nil {
		return errors.New("secret file ACL grants everyone access")
	}
	for index := 0; index < int(dacl.AceCount); index++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, uint32(index), &ace); err != nil {
			return fmt.Errorf("inspect secret file ACL: %w", err)
		}
		switch ace.Header.AceType {
		case windows.ACCESS_ALLOWED_ACE_TYPE:
			sid := (*windows.SID)(unsafe.Add(unsafe.Pointer(ace), 8))
			if !windows.EqualSid(sid, current.User.Sid) &&
				!windows.EqualSid(sid, systemSID) &&
				!windows.EqualSid(sid, adminsSID) {
				return errors.New("secret file ACL allows access beyond the owner")
			}
		case windows.ACCESS_DENIED_ACE_TYPE, 2, 3, 6, 7, 10, 14, 17:
			// Deny and audit-only ACEs do not grant access.
		default:
			return errors.New("secret file ACL contains an unsupported access entry")
		}
	}
	return nil
}
