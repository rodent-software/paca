//go:build windows

package secretstore

import (
	"errors"
	"fmt"
	"syscall"
	"unsafe"
)

const (
	credTypeGeneric         = 1
	credPersistLocalMachine = 2
)

var (
	advapi32        = syscall.NewLazyDLL("advapi32.dll")
	procCredReadW   = advapi32.NewProc("CredReadW")
	procCredWriteW  = advapi32.NewProc("CredWriteW")
	procCredDeleteW = advapi32.NewProc("CredDeleteW")
	procCredFree    = advapi32.NewProc("CredFree")
)

type winCredential struct {
	Flags              uint32
	Type               uint32
	TargetName         *uint16
	Comment            *uint16
	LastWritten        syscall.Filetime
	CredentialBlobSize uint32
	CredentialBlob     *byte
	Persist            uint32
	AttributeCount     uint32
	Attributes         uintptr
	TargetAlias        *uint16
	UserName           *uint16
}

func credentialTarget(name string) string {
	return "paca:secret:" + name
}

func newCredentialManagerStore(homeDir string) Store {
	if err := procCredReadW.Find(); err != nil {
		return nil
	}
	return newIndexedStore(homeDir, &credentialManagerStore{})
}

type credentialManagerStore struct{}

func (s *credentialManagerStore) Get(name string) (string, error) {
	if err := ValidateName(name); err != nil {
		return "", err
	}
	target, err := syscall.UTF16PtrFromString(credentialTarget(name))
	if err != nil {
		return "", err
	}
	var cred *winCredential
	r1, _, callErr := procCredReadW.Call(uintptr(unsafe.Pointer(target)), credTypeGeneric, 0, uintptr(unsafe.Pointer(&cred)))
	if r1 == 0 {
		return "", fmt.Errorf("secret %q is not in Windows Credential Manager: %v", name, callErr)
	}
	defer procCredFree.Call(uintptr(unsafe.Pointer(cred)))
	if cred.CredentialBlobSize == 0 {
		return "", nil
	}
	return string(unsafe.Slice(cred.CredentialBlob, cred.CredentialBlobSize)), nil
}

func (s *credentialManagerStore) Set(name, value string) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	target, err := syscall.UTF16PtrFromString(credentialTarget(name))
	if err != nil {
		return err
	}
	blob := []byte(value)
	cred := winCredential{
		Type:               credTypeGeneric,
		TargetName:         target,
		CredentialBlobSize: uint32(len(blob)),
		Persist:            credPersistLocalMachine,
	}
	if len(blob) > 0 {
		cred.CredentialBlob = &blob[0]
	}
	r1, _, callErr := procCredWriteW.Call(uintptr(unsafe.Pointer(&cred)), 0)
	if r1 == 0 {
		return fmt.Errorf("write secret %q to Windows Credential Manager: %v", name, callErr)
	}
	return nil
}

func (s *credentialManagerStore) Delete(name string) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	target, err := syscall.UTF16PtrFromString(credentialTarget(name))
	if err != nil {
		return err
	}
	r1, _, callErr := procCredDeleteW.Call(uintptr(unsafe.Pointer(target)), credTypeGeneric, 0)
	if r1 == 0 && !errors.Is(callErr, syscall.ERROR_NOT_FOUND) {
		return fmt.Errorf("delete secret %q from Windows Credential Manager: %v", name, callErr)
	}
	return nil
}
