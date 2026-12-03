//go:build windows

package keychain

import (
	"errors"
	"fmt"
	"syscall"
	"unsafe"
)

// The Windows Credential Manager, through the Win32 credential functions
// in advapi32.dll. They are called directly, so playship stays a static
// binary with no cgo.
//
// https://learn.microsoft.com/windows/win32/api/wincred/
var (
	advapi32       = syscall.NewLazyDLL("advapi32.dll")
	procCredWrite  = advapi32.NewProc("CredWriteW")
	procCredRead   = advapi32.NewProc("CredReadW")
	procCredDelete = advapi32.NewProc("CredDeleteW")
	procCredFree   = advapi32.NewProc("CredFree")
)

const (
	credTypeGeneric         = 1 // CRED_TYPE_GENERIC
	credPersistLocalMachine = 2 // CRED_PERSIST_LOCAL_MACHINE: kept across sign-ins, not roamed
	errorNotFound           = syscall.Errno(1168)
)

// credential mirrors the CREDENTIALW structure.
type credential struct {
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

// System returns the current user's Credential Manager.
//
// Items are encrypted with the user's Windows credentials. Any program
// running as the same user can read them, as with the macOS Keychain.
func System() Store { return splitStore{items: credentialManager{service: Service}} }

// credentialManager stores each item as a generic credential whose target
// name is "playship:<name>".
type credentialManager struct{ service string }

func (c credentialManager) target(name string) string { return c.service + ":" + name }

func (c credentialManager) setItem(name string, secret []byte) error {
	if err := writeCredential(c.target(name), name, secret); err != nil {
		return fmt.Errorf("store key in Credential Manager: %w", err)
	}
	return nil
}

func (c credentialManager) getItem(name string) ([]byte, error) {
	return readCredential(c.target(name))
}

func (c credentialManager) deleteItem(name string) error {
	return deleteCredential(c.target(name))
}

func writeCredential(target, user string, secret []byte) error {
	targetPtr, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	userPtr, err := syscall.UTF16PtrFromString(user)
	if err != nil {
		return err
	}
	cred := credential{
		Type:               credTypeGeneric,
		TargetName:         targetPtr,
		CredentialBlobSize: uint32(len(secret)),
		Persist:            credPersistLocalMachine,
		UserName:           userPtr,
	}
	if len(secret) > 0 {
		cred.CredentialBlob = &secret[0]
	}
	ok, _, callErr := procCredWrite.Call(uintptr(unsafe.Pointer(&cred)), 0)
	if ok == 0 {
		return fmt.Errorf("CredWrite: %w", callErr)
	}
	return nil
}

func readCredential(target string) ([]byte, error) {
	targetPtr, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		return nil, err
	}
	var cred *credential
	ok, _, callErr := procCredRead.Call(uintptr(unsafe.Pointer(targetPtr)), credTypeGeneric, 0, uintptr(unsafe.Pointer(&cred)))
	if ok == 0 {
		if errors.Is(callErr, errorNotFound) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("CredRead: %w", callErr)
	}
	defer procCredFree.Call(uintptr(unsafe.Pointer(cred)))
	// Copy the secret out before the system's buffer is freed.
	secret := make([]byte, cred.CredentialBlobSize)
	if cred.CredentialBlobSize > 0 {
		copy(secret, unsafe.Slice(cred.CredentialBlob, cred.CredentialBlobSize))
	}
	return secret, nil
}

func deleteCredential(target string) error {
	targetPtr, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	ok, _, callErr := procCredDelete.Call(uintptr(unsafe.Pointer(targetPtr)), credTypeGeneric, 0)
	if ok == 0 {
		if errors.Is(callErr, errorNotFound) {
			return ErrNotFound
		}
		return fmt.Errorf("CredDelete: %w", callErr)
	}
	return nil
}
