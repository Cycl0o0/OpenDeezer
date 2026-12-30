//go:build windows

package secret

import (
	"errors"
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The Credential Manager, through the Win32 credential functions. The values
// are stored as generic credentials, which Windows encrypts for the signed-in
// user and lists under "Windows Credentials".
var (
	advapi32       = windows.NewLazySystemDLL("advapi32.dll")
	procCredRead   = advapi32.NewProc("CredReadW")
	procCredWrite  = advapi32.NewProc("CredWriteW")
	procCredDelete = advapi32.NewProc("CredDeleteW")
	procCredFree   = advapi32.NewProc("CredFree")
)

const (
	credTypeGeneric         = 1 // CRED_TYPE_GENERIC
	credPersistLocalMachine = 2 // CRED_PERSIST_LOCAL_MACHINE: kept for this user on this PC, not roamed
	credMaxBlob             = 5 * 512
)

// credential is the Win32 CREDENTIALW structure.
type credential struct {
	Flags              uint32
	Type               uint32
	TargetName         *uint16
	Comment            *uint16
	LastWritten        windows.Filetime
	CredentialBlobSize uint32
	CredentialBlob     *byte
	Persist            uint32
	AttributeCount     uint32
	Attributes         uintptr
	TargetAlias        *uint16
	UserName           *uint16
}

// credentialManager stores one generic credential per key.
type credentialManager struct{ service string }

func osStore() Store { return credentialManager{service: service} }

// target is the name the credential is listed under, such as "opendeezer:arl".
func (c credentialManager) target(key string) (*uint16, error) {
	return windows.UTF16PtrFromString(c.service + ":" + key)
}

func (c credentialManager) Get(key string) (string, error) {
	target, err := c.target(key)
	if err != nil {
		return "", errors.New("secret: invalid key")
	}
	var cred *credential
	ok, _, callErr := procCredRead.Call(
		uintptr(unsafe.Pointer(target)), credTypeGeneric, 0, uintptr(unsafe.Pointer(&cred)))
	if ok == 0 {
		return "", credError("read", callErr)
	}
	defer func() { _, _, _ = procCredFree.Call(uintptr(unsafe.Pointer(cred))) }()
	if cred.CredentialBlob == nil || cred.CredentialBlobSize == 0 {
		return "", nil
	}
	// The conversion copies the bytes out before CredFree releases them.
	return string(unsafe.Slice(cred.CredentialBlob, cred.CredentialBlobSize)), nil
}

func (c credentialManager) Set(key, value string) error {
	target, err := c.target(key)
	if err != nil {
		return errors.New("secret: invalid key")
	}
	user, err := windows.UTF16PtrFromString(key)
	if err != nil {
		return errors.New("secret: invalid key")
	}
	blob := []byte(value) // UTF-8
	if len(blob) == 0 || len(blob) > credMaxBlob {
		return errors.New("secret: the value does not fit a Windows credential")
	}
	cred := credential{
		Type:               credTypeGeneric,
		TargetName:         target,
		CredentialBlobSize: uint32(len(blob)),
		CredentialBlob:     &blob[0],
		Persist:            credPersistLocalMachine,
		UserName:           user,
	}
	ok, _, callErr := procCredWrite.Call(uintptr(unsafe.Pointer(&cred)), 0)
	runtime.KeepAlive(blob)
	runtime.KeepAlive(target)
	runtime.KeepAlive(user)
	if ok == 0 {
		return credError("write", callErr)
	}
	return nil
}

func (c credentialManager) Delete(key string) error {
	target, err := c.target(key)
	if err != nil {
		return errors.New("secret: invalid key")
	}
	ok, _, callErr := procCredDelete.Call(uintptr(unsafe.Pointer(target)), credTypeGeneric, 0)
	if ok == 0 {
		if err := credError("delete", callErr); !errors.Is(err, ErrNotFound) {
			return err
		}
	}
	return nil
}

// credError turns the last Win32 error of a failed call into a package error.
func credError(step string, err error) error {
	switch {
	case errors.Is(err, windows.ERROR_NOT_FOUND):
		return ErrNotFound
	case errors.Is(err, windows.ERROR_NO_SUCH_LOGON_SESSION):
		// A session without a credential set, such as some service accounts.
		return fmt.Errorf("%w: this session has no credential manager", ErrUnavailable)
	}
	return fmt.Errorf("secret: credential manager %s failed: %w", step, err)
}
