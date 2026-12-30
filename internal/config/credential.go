package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	odlog "github.com/Cycl0o0/OpenDeezer/v4/internal/log"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/secret"
)

const arlFile = "arl.txt"

// arlKey is what the login is called in the system's secret store.
const arlKey = "arl"

// credentials is the system's secret store. A test must never see it: it holds the
// login of whoever runs the test.
var credentials = func() secret.Store {
	if testing.Testing() {
		return secret.None()
	}
	return secret.OS()
}()

// loginMu lets one call after the other at the login. Each is several steps, and in one
// of them the store may wait for a password: a login saved or deleted meanwhile must
// not meet a load that is still moving the old one.
var loginMu sync.Mutex

// loginStore is where the login is kept. An app with a folder of its own keeps it
// there.
func loginStore() secret.Store {
	baseDirMu.RLock()
	defer baseDirMu.RUnlock()
	if baseDirOverride != "" {
		return secret.None()
	}
	return credentials
}

// LoadARL returns the Deezer login (the ARL cookie): $DEEZER_ARL, else the one
// saved last. "" means that there is none. The system may ask the user to unlock
// its secret store first, and LoadARL waits for that.
//
// A file comes before the store: saving in the store deletes the files, so one that
// is there was written later, by an older version, by hand, or while there was no
// store. It moves into the store if that takes no question to the user.
func LoadARL() string {
	arl, _ := FindARL()
	return arl
}

// FindARL is LoadARL for a caller that says why it asks for a login. refused means that
// the secret store did not answer whether it has one: it stayed locked, or failed.
func FindARL() (arl string, refused bool) {
	if v := strings.TrimSpace(os.Getenv("DEEZER_ARL")); v != "" {
		return v, false
	}
	loginMu.Lock()
	defer loginMu.Unlock()
	store := loginStore()
	if arl, path := arlFromFile(); arl != "" {
		if err := storeARL(secret.Quiet(store), arl); err == nil {
			// The newest goes last: an older one that stays would be the login next time.
			if len(removeARLFiles(path)) == 0 {
				_ = os.Remove(path)
			}
		} else if !errors.Is(err, secret.ErrUnavailable) && !errors.Is(err, secret.ErrLocked) {
			odlog.Warn("login: still in a file, not in the secret store: %v", err)
		}
		return arl, false
	}
	arl, err := store.Get(arlKey)
	if err != nil {
		if !errors.Is(err, secret.ErrNotFound) && !errors.Is(err, secret.ErrUnavailable) {
			odlog.Warn("login: %v", err)
			return "", true
		}
		return "", false
	}
	return arl, false
}

// arlFromFile returns the login of the newest file that has one, and its path.
//
// The apps did not always save it in the same folder: on macOS the terminal app
// used Application Support and the Mac app ~/.config. So every folder is looked
// at, and the newest file wins: an expired login left in one of them must not
// come before the one that works.
func arlFromFile() (arl, from string) {
	var saved time.Time
	for _, path := range arlPaths() {
		fi, err := os.Stat(path)
		if err != nil || (arl != "" && !fi.ModTime().After(saved)) {
			continue
		}
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		if s := strings.Map(printable, string(b)); s != "" {
			arl, from, saved = s, path, fi.ModTime()
		}
	}
	return arl, from
}

// storeARL puts the login in the store and reads it back: the file is deleted on
// its word.
func storeARL(store secret.Store, arl string) error {
	if err := store.Set(arlKey, arl); err != nil {
		return err
	}
	got, err := store.Get(arlKey)
	if err == nil && got != arl {
		err = errors.New("the secret store gave back another login")
	}
	return err
}

// printable drops what an editor puts around an ARL, which is plain ASCII: line
// ends, and the byte order mark and zero bytes of Notepad and PowerShell.
func printable(r rune) rune {
	if r <= ' ' || r > '~' {
		return -1
	}
	return r
}

// SaveARL keeps the login for the next launch of every app: in the system's secret
// store, or where there is none in a file only the current user can read. The system
// may ask the user to unlock the store first, and SaveARL waits for that. Files left
// from before are deleted: they are older logins.
func SaveARL(arl string) error {
	arl = strings.TrimSpace(arl)
	if arl == "" {
		return errors.New("empty ARL")
	}
	loginMu.Lock()
	defer loginMu.Unlock()
	err := storeARL(loginStore(), arl)
	if err == nil && len(removeARLFiles("")) == 0 {
		return nil
	}
	if err != nil && !errors.Is(err, secret.ErrUnavailable) {
		odlog.Warn("login: saved in a file, not in the secret store: %v", err)
	}
	// Also when an older file could not be deleted: LoadARL takes the newest.
	if err := writeFile(arlFile, arl+"\n"); err != nil {
		return err
	}
	for _, path := range arlPaths()[1:] { // the first is the one just written
		_ = os.Remove(path)
	}
	return nil
}

// ForgetARL deletes the saved login from the store and from every folder. It returns
// what could not be deleted, the path of a file or "Keychain" for a store that
// refused: each of them signs the listener in again at the next launch. $DEEZER_ARL
// is out of its reach.
func ForgetARL() (left []string) {
	loginMu.Lock()
	defer loginMu.Unlock()
	left = removeARLFiles("")
	if err := loginStore().Delete(arlKey); err != nil && !errors.Is(err, secret.ErrUnavailable) {
		odlog.Warn("login: %v", err)
		left = append(left, "Keychain")
	}
	return left
}

// removeARLFiles deletes every file with a login except one, and returns those that
// could not be deleted.
func removeARLFiles(except string) (left []string) {
	for _, path := range arlPaths() {
		if path == except {
			continue
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			left = append(left, path)
		}
	}
	return left
}

// arlPaths lists the files that may hold a login, the one to write first.
func arlPaths() []string {
	var paths []string
	for _, dir := range configDirs() {
		if path := filepath.Join(dir, arlFile); !slices.Contains(paths, path) {
			paths = append(paths, path)
		}
	}
	return paths
}
