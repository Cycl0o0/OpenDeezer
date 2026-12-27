package config

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestTightenPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no POSIX modes")
	}
	root := t.TempDir()
	dir := filepath.Join(root, "opendeezer")
	SetBaseDir(dir)
	t.Cleanup(func() { SetBaseDir("") })
	TightenPermissions() // nothing there yet: no error, nothing created
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("directory was created: %v", err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(path string, perm os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, []byte("x"), perm); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, perm); err != nil {
			t.Fatal(err)
		}
	}
	arl, token := filepath.Join(dir, "arl.txt"), filepath.Join(dir, "control-token.txt")
	sess := filepath.Join(dir, "session-abcdef-42.json")
	hist := filepath.Join(dir, "history.jsonl")
	legacy := filepath.Join(dir, "resume.json")
	cache := filepath.Join(dir, "mediacache")
	write(arl, 0o644)
	write(token, 0o400)
	write(sess, 0o644)
	write(hist, 0o644)
	write(legacy, 0o644)
	if err := os.Mkdir(cache, 0o755); err != nil {
		t.Fatal(err)
	}
	cached := filepath.Join(cache, "index.json")
	write(cached, 0o644)
	// A symlinked credential points at a file this program does not manage.
	target := filepath.Join(root, "elsewhere")
	write(target, 0o644)
	if err := os.Symlink(target, filepath.Join(dir, "peer-sessions.json")); err != nil {
		t.Fatal(err)
	}
	TightenPermissions()
	for path, want := range map[string]os.FileMode{
		dir: 0o700, arl: 0o600, token: 0o400, sess: 0o600, target: 0o644,
		hist: 0o600, legacy: 0o600, cache: 0o700, cached: 0o600,
	} {
		if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != want {
			t.Errorf("%s: %v %v, want %v", path, fi.Mode().Perm(), err, want)
		}
	}
}

func TestRequirePairingSetting(t *testing.T) {
	SetBaseDir(t.TempDir())
	t.Cleanup(func() { SetBaseDir("") })
	t.Setenv("OPENDEEZER_CONTROL_REQUIRE_PAIRING", "")
	if LoadControl().RequirePairing {
		t.Fatal("must be off by default")
	}
	for _, on := range []bool{true, false} {
		if err := SaveRequirePairing(on); err != nil {
			t.Fatal(err)
		}
		if LoadControl().RequirePairing != on {
			t.Fatalf("saved %v, loaded %v", on, !on)
		}
	}
	t.Setenv("OPENDEEZER_CONTROL_REQUIRE_PAIRING", "on")
	if !LoadControl().RequirePairing {
		t.Fatal("the environment must win")
	}
}

// The KDE and macOS apps keep arl.txt in ~/.config whatever the platform says.
func TestTightenPermissionsCoversDotConfig(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no POSIX modes")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg"))
	arl := filepath.Join(home, ".config", "opendeezer", "arl.txt")
	if err := os.MkdirAll(filepath.Dir(arl), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(arl, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	TightenPermissions()
	if fi, err := os.Stat(arl); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v, %v", fi.Mode().Perm(), err)
	}
}
