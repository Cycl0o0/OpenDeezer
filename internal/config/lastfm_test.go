package config

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// clearLastfmEnv keeps a developer's own Last.fm environment out of the tests.
func clearLastfmEnv(t *testing.T) {
	t.Helper()
	t.Setenv("OPENDEEZER_LASTFM", "")
	t.Setenv("OPENDEEZER_LASTFM_API_KEY", "")
	t.Setenv("OPENDEEZER_LASTFM_API_SECRET", "")
}

func TestLastfmOffByDefault(t *testing.T) {
	useTempConfigDir(t)
	clearLastfmEnv(t)
	if l := LoadLastfm(); l.Enabled || l.HasKey() {
		t.Fatalf("LoadLastfm with no config = %+v, want the zero value", l)
	}
}

func TestLastfmFileAndEnv(t *testing.T) {
	useTempConfigDir(t)
	clearLastfmEnv(t)
	if err := writeFile(lastfmFile, `{"enabled": true, "apiKey": " key ", "apiSecret": "secret"}`); err != nil {
		t.Fatal(err)
	}
	l := LoadLastfm()
	if !l.Enabled || l.APIKey != "key" || l.APISecret != "secret" || !l.HasKey() {
		t.Fatalf("LoadLastfm = %+v", l)
	}

	// The environment wins, field by field.
	t.Setenv("OPENDEEZER_LASTFM", "0")
	t.Setenv("OPENDEEZER_LASTFM_API_KEY", "envkey")
	l = LoadLastfm()
	if l.Enabled || l.APIKey != "envkey" || l.APISecret != "secret" {
		t.Fatalf("LoadLastfm with env = %+v", l)
	}
	t.Setenv("OPENDEEZER_LASTFM", "on")
	if !LoadLastfm().Enabled {
		t.Fatal("OPENDEEZER_LASTFM=on must enable scrobbling")
	}
}

// A key without the switch is not consent: scrobbling stays off.
func TestLastfmKeyAloneDoesNotEnable(t *testing.T) {
	useTempConfigDir(t)
	clearLastfmEnv(t)
	t.Setenv("OPENDEEZER_LASTFM_API_KEY", "key")
	t.Setenv("OPENDEEZER_LASTFM_API_SECRET", "secret")
	if l := LoadLastfm(); l.Enabled || !l.HasKey() {
		t.Fatalf("LoadLastfm = %+v, want a key and Enabled=false", l)
	}
}

func TestSaveLastfmEnabledKeepsTheKey(t *testing.T) {
	dir := t.TempDir()
	SetBaseDir(dir)
	t.Cleanup(func() { SetBaseDir("") })
	clearLastfmEnv(t)
	t.Setenv("OPENDEEZER_LASTFM_API_KEY", "envkey")
	if err := writeFile(lastfmFile, `{"apiKey":"key","apiSecret":"secret"}`); err != nil {
		t.Fatal(err)
	}
	if err := SaveLastfmEnabled(true); err != nil {
		t.Fatal(err)
	}
	onDisk, err := loadLastfmFile()
	if err != nil {
		t.Fatal(err)
	}
	// The key from the environment must not have been copied into the file.
	if want := (Lastfm{Enabled: true, APIKey: "key", APISecret: "secret"}); onDisk != want {
		t.Fatalf("lastfm.json = %+v, want %+v", onDisk, want)
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(filepath.Join(dir, lastfmFile))
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("lastfm.json: mode %v, %v; want 0600", fi.Mode().Perm(), err)
		}
	}
	if err := SaveLastfmEnabled(false); err != nil {
		t.Fatal(err)
	}
	if onDisk, _ := loadLastfmFile(); onDisk.Enabled || onDisk.APIKey != "key" {
		t.Fatalf("after disabling: %+v", onDisk)
	}
}

func TestSaveLastfmEnabledRefusesABrokenFile(t *testing.T) {
	SetBaseDir(t.TempDir())
	t.Cleanup(func() { SetBaseDir("") })
	clearLastfmEnv(t)
	const broken = `{"apiKey": "key",`
	if err := writeFile(lastfmFile, broken); err != nil {
		t.Fatal(err)
	}
	if err := SaveLastfmEnabled(true); !errors.Is(err, ErrLastfmConfig) {
		t.Fatalf("SaveLastfmEnabled on a broken file: %v, want ErrLastfmConfig", err)
	}
	if got := readFile(lastfmFile); got != broken {
		t.Fatalf("broken file was rewritten: %q", got)
	}
	if LoadLastfm().Enabled {
		t.Fatal("a broken file must leave scrobbling off")
	}
}

// A hand-made lastfm.json, the session key and the pending queue are all
// restricted to the owner at startup.
func TestTightenPermissionsCoversLastfm(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no POSIX modes")
	}
	dir := filepath.Join(t.TempDir(), "opendeezer")
	SetBaseDir(dir)
	t.Cleanup(func() { SetBaseDir("") })
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	names := []string{lastfmFile, "lastfm-session.json", "lastfm-queue.json"}
	for _, name := range names {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	TightenPermissions()
	for _, name := range names {
		if fi, err := os.Stat(filepath.Join(dir, name)); err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: mode %v, %v; want 0600", name, fi.Mode().Perm(), err)
		}
	}
}
