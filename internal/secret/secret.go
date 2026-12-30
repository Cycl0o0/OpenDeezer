// Package secret keeps small credentials in the operating system's secret
// store: the Keychain on macOS, the Secret Service (GNOME Keyring, KWallet) on
// Linux and the Credential Manager on Windows. Other platforms have none, and
// every call there fails with ErrUnavailable.
//
// Nothing in this package logs, and no error it returns carries a stored value.
package secret

import "errors"

// service names every entry this app saves, so they are easy to find in the
// system's own password manager.
const service = "opendeezer"

var (
	// ErrNotFound means the store works and holds nothing under that key.
	ErrNotFound = errors.New("secret: not found")

	// ErrUnavailable means there is no usable secret store: none on this
	// platform, none running, or one that did not answer.
	ErrUnavailable = errors.New("secret: no secret store available")

	// ErrLocked means the store is locked and only the user can unlock it. A
	// store from Quiet returns it where it would otherwise have asked.
	ErrLocked = errors.New("secret: the secret store is locked")
)

// Store saves values under short keys.
type Store interface {
	// Get returns the value saved under key, or ErrNotFound.
	Get(key string) (string, error)
	// Set saves value under key, replacing an earlier one.
	Set(key, value string) error
	// Delete removes key. A key that is not there is not an error.
	Delete(key string) error
}

// OS returns the secret store of the system the program runs on.
func OS() Store { return osStore() }

// Quieter is a store that may ask the user to unlock it, and can also be used
// without asking.
type Quieter interface {
	// Quiet returns a view of the store that never shows a prompt: where one
	// would be needed, the view fails with ErrLocked.
	Quiet() Store
}

// Quiet returns a view of s that never asks the user for anything. It is for
// work nobody asked for, such as copying an old file into the store at
// startup. A store that cannot prompt is returned as it is.
func Quiet(s Store) Store {
	if q, ok := s.(Quieter); ok {
		return q.Quiet()
	}
	return s
}

// unavailable is the store of a platform that has none.
type unavailable struct{}

func (unavailable) Get(string) (string, error) { return "", ErrUnavailable }
func (unavailable) Set(string, string) error   { return ErrUnavailable }
func (unavailable) Delete(string) error        { return ErrUnavailable }

// None returns a store that holds nothing and fails every call with
// ErrUnavailable, as the store of an unsupported platform does.
func None() Store { return unavailable{} }
