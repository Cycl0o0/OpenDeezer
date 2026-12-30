package config

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/secret"
)

// loginDirs gives the three folders a login may be in, each one apart.
func loginDirs(t *testing.T) (own, dotConfig, legacy string) {
	t.Helper()
	tmp := useTempConfigDir(t)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, "xdg"))
	t.Setenv("DEEZER_ARL", "")
	own, err := Dir()
	if err != nil {
		t.Fatal(err)
	}
	return own, filepath.Join(tmp, ".config", "opendeezer"), filepath.Join(tmp, ".config", "deezertui")
}

func putLogin(t *testing.T, dir, arl string, age time.Duration) string {
	t.Helper()
	path := filepath.Join(dir, "arl.txt")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(arl), 0o600); err != nil {
		t.Fatal(err)
	}
	when := time.Now().Add(-age)
	if err := os.Chtimes(path, when, when); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadARLTakesTheOneSavedLast(t *testing.T) {
	own, dotConfig, legacy := loginDirs(t)
	if got := LoadARL(); got != "" {
		t.Fatalf("LoadARL with nothing saved = %q", got)
	}
	putLogin(t, legacy, "legacy\n", 72*time.Hour)
	if got := LoadARL(); got != "legacy" {
		t.Fatalf("LoadARL = %q, want the login of the oldest version", got)
	}
	putLogin(t, own, "old", 48*time.Hour)
	putLogin(t, dotConfig, "  new\n", time.Hour)
	if got := LoadARL(); got != "new" {
		t.Fatalf("LoadARL = %q, want the login saved last", got)
	}
	putLogin(t, own, " \n", 0)
	if got := LoadARL(); got != "new" {
		t.Fatalf("LoadARL = %q, want the empty file skipped", got)
	}
	t.Setenv("DEEZER_ARL", " env ")
	if got := LoadARL(); got != "env" {
		t.Fatalf("LoadARL = %q, want $DEEZER_ARL first", got)
	}
}

func TestLoadARLWrittenByHand(t *testing.T) {
	own, _, _ := loginDirs(t)
	for name, text := range map[string]string{
		"Notepad":    "\xef\xbb\xbfab12\r\n",
		"PowerShell": "\xff\xfea\x00b\x001\x002\x00\r\x00\n\x00",
	} {
		putLogin(t, own, text, 0)
		if got := LoadARL(); got != "ab12" {
			t.Errorf("%s: LoadARL = %q", name, got)
		}
	}
}

func TestSaveARLLeavesOneCopy(t *testing.T) {
	own, dotConfig, legacy := loginDirs(t)
	others := []string{putLogin(t, dotConfig, "a", 0), putLogin(t, legacy, "b", 0)}
	// A clock that was ahead must not make an older login win.
	ahead := time.Now().Add(time.Hour)
	if err := os.Chtimes(others[0], ahead, ahead); err != nil {
		t.Fatal(err)
	}
	if err := SaveARL(" \n"); err == nil || LoadARL() != "a" {
		t.Fatalf("SaveARL of nothing = %v, and LoadARL = %q; want an error and the login kept", err, LoadARL())
	}
	if err := SaveARL(" fresh\n"); err != nil {
		t.Fatal(err)
	}
	if got := LoadARL(); got != "fresh" {
		t.Fatalf("LoadARL = %q", got)
	}
	for _, path := range others {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Errorf("%s is still there (%v)", path, err)
		}
	}
	if fi, err := os.Stat(filepath.Join(own, "arl.txt")); err != nil {
		t.Error(err)
	} else if os.PathSeparator == '/' && fi.Mode().Perm() != 0o600 {
		t.Errorf("arl.txt has mode %v", fi.Mode().Perm())
	}
}

func TestForgetARL(t *testing.T) {
	own, dotConfig, legacy := loginDirs(t)
	if left := ForgetARL(); left != nil {
		t.Fatalf("ForgetARL with nothing saved leaves %v", left)
	}
	for _, dir := range []string{own, dotConfig, legacy} {
		putLogin(t, dir, "x", 0)
	}
	if left := ForgetARL(); left != nil || LoadARL() != "" {
		t.Fatalf("ForgetARL leaves %v, and LoadARL = %q", left, LoadARL())
	}

	// What cannot be deleted is named, once. A folder that is not empty stands in
	// for a file in a folder one may not write to.
	stuck := filepath.Join(dotConfig, "arl.txt")
	if err := os.MkdirAll(filepath.Join(stuck, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	if left := ForgetARL(); !slices.Equal(left, []string{stuck}) {
		t.Fatalf("ForgetARL leaves %v, want %v", left, stuck)
	}
}

// On a phone the app has one folder, and the user's ~/.config is not looked at.
func TestLoadARLWithABaseDir(t *testing.T) {
	_, dotConfig, _ := loginDirs(t)
	putLogin(t, dotConfig, "other", 0)
	SetBaseDir(t.TempDir())
	defer SetBaseDir("")
	if got := LoadARL(); got != "" {
		t.Fatalf("LoadARL = %q", got)
	}
}

// fakeStore stands in for the system's secret store. While it is locked it asks the
// user, who opens it; its quiet view fails instead.
type fakeStore struct {
	arl    string
	locked bool
	asked  int
	broken error // what saving and deleting return
	shut   error // what reading returns
	lies   bool  // it says that it saved, and did not

	asks, answer chan struct{} // the first Get closes asks and waits for answer
}

type quietStore struct{ *fakeStore }

// useStore makes f the store of the system, until the test ends.
func useStore(t *testing.T, f *fakeStore) {
	t.Helper()
	before := credentials
	credentials = f
	t.Cleanup(func() { credentials = before })
}

func (f *fakeStore) Quiet() secret.Store { return quietStore{f} }

func (f *fakeStore) unlock() {
	if f.locked {
		f.locked = false
		f.asked++
	}
}

func (f *fakeStore) Get(string) (string, error) {
	f.unlock()
	if asks := f.asks; asks != nil {
		f.asks = nil
		close(asks)
		<-f.answer
	}
	if f.shut != nil {
		return "", f.shut
	}
	if f.arl == "" {
		return "", secret.ErrNotFound
	}
	return f.arl, nil
}

func (f *fakeStore) Set(_, value string) error {
	f.unlock()
	if f.broken == nil && !f.lies {
		f.arl = value
	}
	return f.broken
}

func (f *fakeStore) Delete(string) error {
	f.unlock()
	if f.broken == nil {
		f.arl = ""
	}
	return f.broken
}

func (q quietStore) Get(key string) (string, error) {
	if q.locked {
		return "", secret.ErrLocked
	}
	return q.fakeStore.Get(key)
}

func (q quietStore) Set(key, value string) error {
	if q.locked {
		return secret.ErrLocked
	}
	return q.fakeStore.Set(key, value)
}

func gone(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("%s is still there (%v)", path, err)
	}
}

func TestNoTestSeesTheRealStore(t *testing.T) {
	if credentials != secret.None() {
		t.Fatalf("the login is kept in %T during tests", credentials)
	}
}

func TestLoginMovesIntoTheStoreOnce(t *testing.T) {
	own, dotConfig, _ := loginDirs(t)
	store := &fakeStore{arl: "older"}
	useStore(t, store)
	files := []string{putLogin(t, own, "old", time.Hour), putLogin(t, dotConfig, "new\n", 0)}

	for range 2 {
		if got := LoadARL(); got != "new" || store.arl != "new" {
			t.Fatalf("LoadARL = %q, and the store has %q", got, store.arl)
		}
		for _, path := range files {
			gone(t, path)
		}
	}
	t.Setenv("DEEZER_ARL", "env")
	if got := LoadARL(); got != "env" {
		t.Fatalf("LoadARL = %q, want $DEEZER_ARL first", got)
	}
}

// Without the store's word that it has the login, the file is the only copy.
func TestLoginStaysInTheFile(t *testing.T) {
	for name, store := range map[string]*fakeStore{
		"locked":       {locked: true},
		"none":         {broken: secret.ErrUnavailable},
		"broken":       {broken: errors.New("no")},
		"not kept":     {lies: true},
		"kept another": {arl: "older", lies: true},
	} {
		own, _, _ := loginDirs(t)
		useStore(t, store)
		path := putLogin(t, own, "ab12\n", 0)
		if got := LoadARL(); got != "ab12" || store.asked != 0 {
			t.Errorf("%s: LoadARL = %q, and the user was asked %d times", name, got, store.asked)
		}
		if b, err := os.ReadFile(path); string(b) != "ab12\n" {
			t.Errorf("%s: the file holds %q (%v)", name, b, err)
		}
	}
}

// The user is asked to unlock the store when the login is nowhere else.
func TestLoadARLUnlocksTheStore(t *testing.T) {
	loginDirs(t)
	store := &fakeStore{arl: "ab12", locked: true}
	useStore(t, store)
	if got := LoadARL(); got != "ab12" || store.asked != 1 {
		t.Fatalf("LoadARL = %q, and the user was asked %d times", got, store.asked)
	}
}

// Only a store that did not answer is a reason to give for asking again.
func TestFindARLSaysThatTheStoreRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		shut error
		want bool
	}{
		"empty":        {nil, false},
		"none":         {secret.ErrUnavailable, false},
		"stays locked": {secret.ErrLocked, true},
		"fails":        {errors.New("no"), true},
	} {
		loginDirs(t)
		useStore(t, &fakeStore{shut: tc.shut})
		if arl, refused := FindARL(); arl != "" || refused != tc.want {
			t.Errorf("%s: FindARL = %q, %v", name, arl, refused)
		}
	}
}

func TestSaveARLInTheStore(t *testing.T) {
	own, dotConfig, legacy := loginDirs(t)
	store := &fakeStore{arl: "older"}
	useStore(t, store)
	files := []string{putLogin(t, own, "a", 0), putLogin(t, dotConfig, "b", 0), putLogin(t, legacy, "c", 0)}
	if err := SaveARL(" fresh\n"); err != nil || store.arl != "fresh" {
		t.Fatalf("SaveARL = %v, and the store has %q", err, store.arl)
	}
	for _, path := range files {
		gone(t, path)
	}
}

// The store still has an older login, and must not win over the file.
func TestSaveARLWithoutTheStore(t *testing.T) {
	for name, store := range map[string]*fakeStore{
		"none":     {arl: "older", broken: secret.ErrUnavailable},
		"not kept": {arl: "older", lies: true},
	} {
		own, _, _ := loginDirs(t)
		useStore(t, store)
		if err := SaveARL("fresh"); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if b, err := os.ReadFile(filepath.Join(own, "arl.txt")); string(b) != "fresh\n" {
			t.Errorf("%s: the file holds %q (%v)", name, b, err)
		}
		if got := LoadARL(); got != "fresh" {
			t.Errorf("%s: LoadARL = %q", name, got)
		}
	}
}

// A file that cannot be deleted would come before the login in the store.
func TestSaveARLOverAFileThatStays(t *testing.T) {
	if os.Getuid() <= 0 {
		t.Skip("needs a folder this user may not write to")
	}
	_, dotConfig, _ := loginDirs(t)
	store := &fakeStore{}
	useStore(t, store)
	putLogin(t, dotConfig, "old", time.Hour)
	if err := os.Chmod(dotConfig, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dotConfig, 0o700) })
	if err := SaveARL("fresh"); err != nil {
		t.Fatal(err)
	}
	for launch := range 2 {
		if got := LoadARL(); got != "fresh" {
			t.Fatalf("LoadARL = %q at launch %d", got, launch+1)
		}
	}
}

func TestForgetARLInTheStore(t *testing.T) {
	own, _, _ := loginDirs(t)
	store := &fakeStore{arl: "x"}
	useStore(t, store)
	path := putLogin(t, own, "y", 0)
	if left := ForgetARL(); left != nil || store.arl != "" {
		t.Fatalf("ForgetARL leaves %v, and the store has %q", left, store.arl)
	}
	gone(t, path)
	store.broken = errors.New("no")
	if left := ForgetARL(); !slices.Equal(left, []string{"Keychain"}) {
		t.Fatalf("ForgetARL leaves %v, want the store named", left)
	}
}

// An app loads the login on one thread while it saves or deletes one on another, and
// the store may wait for a password meanwhile. What came last must count.
func TestLoginCallsKeepTheirOrder(t *testing.T) {
	for name, tc := range map[string]struct {
		later func()
		want  string
	}{
		"save":   {func() { _ = SaveARL("new") }, "new"},
		"forget": {func() { ForgetARL() }, ""},
	} {
		loginDirs(t)
		asks := make(chan struct{})
		store := &fakeStore{arl: "old", asks: asks, answer: make(chan struct{})}
		useStore(t, store)
		loaded, done := make(chan string, 1), make(chan struct{})
		go func() { loaded <- LoadARL() }()
		<-asks
		go func() { tc.later(); close(done) }()
		select {
		case <-done:
			t.Errorf("%s: did not wait for the load before it", name)
		case <-time.After(50 * time.Millisecond):
		}
		close(store.answer)
		if got := <-loaded; got != "old" {
			t.Errorf("%s: the load before it = %q", name, got)
		}
		<-done
		if store.arl != tc.want {
			t.Errorf("%s: the store has %q, want %q", name, store.arl, tc.want)
		}
	}
}

// The folder of a phone's app, or of a program that uses the library, is its own.
func TestABaseDirKeepsItsLogin(t *testing.T) {
	loginDirs(t)
	store := &fakeStore{arl: "other"}
	useStore(t, store)
	dir := t.TempDir()
	SetBaseDir(dir)
	defer SetBaseDir("")
	if got := LoadARL(); got != "" {
		t.Fatalf("LoadARL = %q", got)
	}
	if err := SaveARL("own"); err != nil || LoadARL() != "own" || store.arl != "other" {
		t.Fatalf("SaveARL = %v, LoadARL = %q, and the store has %q", err, LoadARL(), store.arl)
	}
	if left := ForgetARL(); left != nil || store.arl != "other" {
		t.Fatalf("ForgetARL leaves %v, and the store has %q", left, store.arl)
	}
}
