package config

import (
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// useTempConfigDir redirects the config dir (and the ~/.config fallback) into a
// fresh temp dir on every platform (darwin/linux/windows) and returns it.
func useTempConfigDir(t *testing.T) string {
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("USERPROFILE", tmp)
	t.Setenv("AppData", filepath.Join(tmp, "AppData"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, ".config"))
	return tmp
}

func TestIsLoopbackAddr(t *testing.T) {
	cases := []struct {
		addr string
		want bool
	}{
		{"127.0.0.1:7654", true},
		{"localhost:7654", true},
		{"[::1]:7654", true},
		{"192.168.1.5:7654", false},
		{":7654", false},
		{"0.0.0.0:7654", false},
	}
	for _, c := range cases {
		if got := isLoopbackAddr(c.addr); got != c.want {
			t.Errorf("isLoopbackAddr(%q) = %v, want %v", c.addr, got, c.want)
		}
	}
}

func TestLoadControlEnv(t *testing.T) {
	useTempConfigDir(t)
	t.Setenv("OPENDEEZER_CONTROL_SAMEACCOUNT", "")
	t.Setenv("OPENDEEZER_CONTROL", ":7654")
	t.Setenv("OPENDEEZER_CONTROL_TOKEN", "")
	t.Setenv("OPENDEEZER_CONTROL_SAMEACCOUNT", "")
	t.Setenv("OPENDEEZER_CONTROL_REQUIRE_PAIRING", "")
	c := LoadControl()
	if !c.Enabled || c.Addr != ":7654" {
		t.Fatalf("LoadControl = %+v", c)
	}
	if !c.SameAccount {
		t.Fatal("LAN bind without token should default to same-account auth")
	}

	t.Setenv("OPENDEEZER_CONTROL", "1")
	c = LoadControl()
	if !c.Enabled || c.Addr != "127.0.0.1:7654" || c.SameAccount {
		t.Fatalf("localhost LoadControl = %+v", c)
	}
}

func TestLoadControlDisableValues(t *testing.T) {
	useTempConfigDir(t)
	t.Setenv("OPENDEEZER_CONTROL_TOKEN", "")
	for _, v := range []string{"0", "off", "false", "no", "FALSE", "No"} {
		t.Setenv("OPENDEEZER_CONTROL", v)
		if c := LoadControl(); c.Enabled {
			t.Fatalf("OPENDEEZER_CONTROL=%q should disable, got %+v", v, c)
		}
	}
}

func TestNormalizePeer(t *testing.T) {
	cases := []struct {
		in, hostport string
	}{
		{"host", "host:7654"},
		{"host:9000", "host:9000"},
		{"http://host:9000", "host:9000"},
		{"192.168.1.5", "192.168.1.5:7654"},
		{"fd7a:115c:a1e0::42", "[fd7a:115c:a1e0::42]:7654"},
		{"[::1]", "[::1]:7654"},
		{"[::1]:7654", "[::1]:7654"},
		{"::1", "[::1]:7654"},
	}
	for _, c := range cases {
		base, hp := NormalizePeer(c.in)
		if hp != c.hostport || base != "http://"+c.hostport {
			t.Errorf("NormalizePeer(%q) = %q,%q want http://%s,%s", c.in, base, hp, c.hostport, c.hostport)
		}
	}
	if base, hp := NormalizePeer("  "); base != "" || hp != "" {
		t.Errorf("NormalizePeer(empty) = %q,%q want empty", base, hp)
	}
}

// TestMediaConfigRoundTrip verifies the media.json defaults, round-trip and the
// negative-size clamp on both save and load.
func TestMediaConfigRoundTrip(t *testing.T) {
	useTempConfigDir(t)

	if m := LoadMedia(); m.MediaCacheMB != 0 {
		t.Fatalf("default MediaCacheMB = %d, want 0 (cache disabled)", m.MediaCacheMB)
	}
	if err := SaveMedia(Media{MediaCacheMB: 512}); err != nil {
		t.Fatal(err)
	}
	if m := LoadMedia(); m.MediaCacheMB != 512 {
		t.Fatalf("MediaCacheMB after save = %d, want 512", m.MediaCacheMB)
	}
	if err := SaveMedia(Media{MediaCacheMB: -3}); err != nil {
		t.Fatal(err)
	}
	if m := LoadMedia(); m.MediaCacheMB != 0 {
		t.Fatalf("negative MediaCacheMB not clamped on save: %d", m.MediaCacheMB)
	}

	// A hand-edited negative value is clamped on load too.
	dir, err := Dir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "media.json"), []byte(`{"mediaCacheMB":-42}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if m := LoadMedia(); m.MediaCacheMB != 0 {
		t.Fatalf("negative MediaCacheMB not clamped on load: %d", m.MediaCacheMB)
	}
}

// TestEnsureMediaWritesDefaultsOnce verifies that the first launch creates an
// editable media.json holding the defaults, and that an existing file is kept.
func TestEnsureMediaWritesDefaultsOnce(t *testing.T) {
	useTempConfigDir(t)
	dir, err := Dir()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "media.json")

	if m := EnsureMedia(); m != (Media{}) {
		t.Fatalf("EnsureMedia on first launch = %+v, want the defaults", m)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("media.json not created on first launch: %v", err)
	}
	var onDisk map[string]any
	if err := json.Unmarshal(b, &onDisk); err != nil {
		t.Fatalf("generated media.json is not valid JSON: %v\n%s", err, b)
	}
	if v, ok := onDisk["mediaCacheMB"]; !ok || v != float64(0) {
		t.Fatalf("generated media.json = %s, want mediaCacheMB 0", b)
	}

	// The user's own file — even one that doesn't parse — is never rewritten.
	for _, contents := range []string{`{"mediaCacheMB":1024}`, `{not json`} {
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
		m := EnsureMedia()
		if b, _ := os.ReadFile(path); string(b) != contents {
			t.Fatalf("EnsureMedia rewrote media.json: got %q, want %q", b, contents)
		}
		if contents == `{"mediaCacheMB":1024}` && m.MediaCacheMB != 1024 {
			t.Fatalf("EnsureMedia = %+v, want the saved 1024 MB", m)
		}
	}
}

// TestEnsureMediaKeepsFallbackFile: a media.json that only exists in the
// ~/.config/opendeezer fallback must not get a default written in front of it
// in the primary config dir (which readFile would then prefer).
func TestEnsureMediaKeepsFallbackFile(t *testing.T) {
	tmp := useTempConfigDir(t)
	// Keep the primary dir apart from ~/.config on Linux too.
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, "xdg"))
	fallback := filepath.Join(tmp, ".config", "opendeezer")
	if err := os.MkdirAll(fallback, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fallback, "media.json"), []byte(`{"mediaCacheMB":256}`), 0o600); err != nil {
		t.Fatal(err)
	}

	if m := EnsureMedia(); m.MediaCacheMB != 256 {
		t.Fatalf("EnsureMedia = %+v, want the fallback file's 256 MB", m)
	}
	dir, err := Dir()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "media.json")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("EnsureMedia wrote a default in front of the fallback file (stat: %v)", err)
	}
}

// TestVolumeRoundTrip covers the persisted volume: nothing saved by default,
// clamping and rounding on save, clamping on load, and unreadable values.
func TestVolumeRoundTrip(t *testing.T) {
	useTempConfigDir(t)
	if v, ok := LoadVolume(); ok {
		t.Fatalf("LoadVolume in a fresh config dir = %v, want nothing saved", v)
	}
	for _, c := range []struct{ save, want float64 }{
		{0.35, 0.35},
		{0.25 + 0.05000001, 0.3}, // slider arithmetic is rounded to 0.001
		{-0.5, 0},
		{7, 1},
	} {
		if err := SaveVolume(c.save); err != nil {
			t.Fatal(err)
		}
		if v, ok := LoadVolume(); !ok || v != c.want {
			t.Fatalf("SaveVolume(%v) then LoadVolume = %v, %v; want %v, true", c.save, v, ok, c.want)
		}
	}
	if err := SaveVolume(math.NaN()); err == nil {
		t.Fatal("SaveVolume(NaN) succeeded")
	}

	dir, err := Dir()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "volume.txt")
	for _, bad := range []string{"loud", "NaN", "+Inf", ""} {
		if err := os.WriteFile(path, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if v, ok := LoadVolume(); ok {
			t.Fatalf("LoadVolume accepted %q as %v", bad, v)
		}
	}
	// A hand-edited out-of-range level is clamped on load.
	if err := os.WriteFile(path, []byte("1.5\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if v, ok := LoadVolume(); !ok || v != 1 {
		t.Fatalf("LoadVolume of 1.5 = %v, %v; want 1, true", v, ok)
	}
}

func TestLoadDiscordAppIDEnv(t *testing.T) {
	t.Setenv("OPENDEEZER_DISCORD_APP_ID", "12345")
	if LoadDiscordAppID() != "12345" {
		t.Fatal("env app id not read")
	}
}

// TestDownloadDirNormalization covers the download folder setting: "~" and
// relative paths resolve from the home folder, a URI (what the Android folder
// picker hands back) is refused without touching the saved value, and a stale
// URI already on disk falls back to the default instead of breaking downloads.
func TestDownloadDirNormalization(t *testing.T) {
	home := useTempConfigDir(t)
	t.Setenv("OPENDEEZER_DOWNLOAD_DIR", "")

	if got, want := LoadDownloadDir(), DefaultDownloadDir(); got != want {
		t.Fatalf("LoadDownloadDir with nothing saved = %q, want the default %q", got, want)
	}
	for _, c := range []struct{ save, want string }{
		{"~", home},
		{"~/Music/Deezer", filepath.Join(home, "Music", "Deezer")},
		{"Music/Deezer", filepath.Join(home, "Music", "Deezer")},
		{filepath.Join(home, "abs", "..", "abs"), filepath.Join(home, "abs")},
	} {
		if err := SaveDownloadDir(c.save); err != nil {
			t.Fatalf("SaveDownloadDir(%q): %v", c.save, err)
		}
		if got := LoadDownloadDir(); got != c.want {
			t.Fatalf("SaveDownloadDir(%q) then LoadDownloadDir = %q, want %q", c.save, got, c.want)
		}
	}

	kept := LoadDownloadDir()
	for _, uri := range []string{
		"content://com.android.externalstorage.documents/tree/primary%3AMusic",
		"file:///home/me/Music",
	} {
		if err := SaveDownloadDir(uri); !errors.Is(err, ErrNotLocalDir) {
			t.Fatalf("SaveDownloadDir(%q) = %v, want ErrNotLocalDir", uri, err)
		}
		if got := LoadDownloadDir(); got != kept {
			t.Fatalf("a refused URI changed the folder to %q, want %q kept", got, kept)
		}
	}

	// An older build stored a content:// URI verbatim: ignore it.
	dir, err := Dir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "download-dir.txt"), []byte("content://x/tree/primary%3AMusic\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, want := LoadDownloadDir(), DefaultDownloadDir(); got != want {
		t.Fatalf("LoadDownloadDir with a stale URI saved = %q, want the default %q", got, want)
	}

	if err := SaveDownloadDir(""); err != nil {
		t.Fatal(err)
	}
	if got, want := LoadDownloadDir(), DefaultDownloadDir(); got != want {
		t.Fatalf("after reset LoadDownloadDir = %q, want the default %q", got, want)
	}

	// The environment wins, and a relative value there means the working dir.
	t.Setenv("OPENDEEZER_DOWNLOAD_DIR", "out")
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := LoadDownloadDir(), filepath.Join(wd, "out"); got != want {
		t.Fatalf("LoadDownloadDir with OPENDEEZER_DOWNLOAD_DIR=out = %q, want %q", got, want)
	}
}

func TestAutoplayDefaultsOffUntilSaved(t *testing.T) {
	useTempConfigDir(t)
	SetBaseDir(t.TempDir())
	t.Cleanup(func() { SetBaseDir("") })

	enabled, offered := LoadAutoplay()
	if enabled || offered {
		t.Fatalf("missing files = enabled %v offered %v, want both false", enabled, offered)
	}
	if err := MarkAutoplayOffered(); err != nil {
		t.Fatal(err)
	}
	enabled, offered = LoadAutoplay()
	if enabled || !offered {
		t.Fatalf("after declining = enabled %v offered %v", enabled, offered)
	}
	if err := SaveAutoplay(true); err != nil {
		t.Fatal(err)
	}
	enabled, offered = LoadAutoplay()
	if !enabled || !offered {
		t.Fatalf("after enabling = enabled %v offered %v", enabled, offered)
	}
	if err := SaveAutoplay(false); err != nil {
		t.Fatal(err)
	}
	enabled, offered = LoadAutoplay()
	if enabled || !offered {
		t.Fatalf("after turning the switch off = enabled %v offered %v", enabled, offered)
	}
}
