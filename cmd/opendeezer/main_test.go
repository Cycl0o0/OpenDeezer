package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
)

type exportTransport func(*http.Request) (string, error)

func (f exportTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	body, err := f(r)
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func mockExport(t *testing.T, page func(*http.Request) (string, error)) {
	t.Helper()
	t.Setenv("DEEZER_ARL", "dummy")
	config.SetBaseDir(t.TempDir())
	t.Cleanup(func() { config.SetBaseDir("") })
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	http.DefaultTransport = exportTransport(func(r *http.Request) (string, error) {
		switch r.URL.Query().Get("method") {
		case "deezer.getUserData":
			return `{"error":{},"results":{"checkForm":"token","USER":{"USER_ID":"1"}}}`, nil
		case "playlist.getSongs":
			return page(r)
		default:
			return `{"error":{},"results":{}}`, nil
		}
	})
}

func TestExportInvalidFormatPreservesFile(t *testing.T) {
	mockExport(t, func(*http.Request) (string, error) {
		return `{"error":{},"results":{"data":[]}}`, nil
	})
	path := filepath.Join(t.TempDir(), "backup.json")
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runExportPlaylist("42", "jsn", path); err == nil || !strings.Contains(err.Error(), "unknown -format") {
		t.Fatalf("unexpected format error: %v", err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "original" {
		t.Fatalf("backup = %q, err = %v", got, err)
	}
}

func TestExportReplacesFile(t *testing.T) {
	mockExport(t, func(*http.Request) (string, error) {
		return `{"error":{},"results":{"data":[{"SNG_ID":"7","SNG_TITLE":"Song"}]}}`, nil
	})
	for _, format := range []string{"csv", "m3u", "json"} {
		path := filepath.Join(t.TempDir(), "backup."+format)
		if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := runExportPlaylist("42", format, path); err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(path); err != nil || !strings.Contains(string(got), "Song") {
			t.Fatalf("%s export = %q, err = %v", format, got, err)
		}
	}
}

func TestExportMissingPagePreservesFile(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		err  error
	}{
		{"failed", "", errors.New("page two failed")},
		{"missing data", `{"error":{},"results":{}}`, nil},
		{"null row", `{"error":{},"results":{"data":[null]}}`, nil},
		{"empty row", `{"error":{},"results":{"data":[{"SNG_ID":"9"},{}]}}`, nil},
		{"zero id", `{"error":{},"results":{"data":[{"SNG_ID":0}]}}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pages := 0
			mockExport(t, func(*http.Request) (string, error) {
				pages++
				if pages == 1 {
					return `{"error":{},"results":{"data":[` + strings.Repeat(`{"SNG_ID":"7"},`, 199) + `{"SNG_ID":"8"}]}}`, nil
				}
				return tc.body, tc.err
			})
			path := filepath.Join(t.TempDir(), "backup.json")
			if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := runExportPlaylist("42", "json", path); err == nil || pages != 2 {
				t.Fatalf("pages = %d, err = %v", pages, err)
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != "original" {
				t.Fatalf("backup = %q, err = %v", got, err)
			}
		})
	}
}

// With the saved Family profile refused, an import would create the playlist in the
// library of the account's default profile. An export only reads, so it goes on.
func TestImportStopsWithoutItsProfile(t *testing.T) {
	mockExport(t, func(*http.Request) (string, error) {
		return `{"error":{},"results":{"data":[{"SNG_ID":"7","SNG_TITLE":"Song"}]}}`, nil
	})
	base, created := http.DefaultTransport, false // mockExport restores it
	http.DefaultTransport = exportTransport(func(r *http.Request) (string, error) {
		switch method := r.URL.Query().Get("method"); {
		case method == "user.loginMulti":
			return `{"error":{"PERMISSION":"denied"},"results":{}}`, nil
		case method == "playlist.create":
			created = true
			return `{"error":{},"results":99}`, nil
		case r.URL.Host == "api.deezer.com":
			return `{"id":7,"title":"Song","data":[{"id":7,"title":"Song"}]}`, nil
		}
		resp, err := base.RoundTrip(r)
		if err != nil {
			return "", err
		}
		b, err := io.ReadAll(resp.Body)
		return string(b), err
	})
	path := filepath.Join(t.TempDir(), "list.csv")
	if err := os.WriteFile(path, []byte("Track Name,Artist Name(s),ISRC\nSong,Band,FR0000000001\n"), 0600); err != nil {
		t.Fatal(err)
	}

	if err := runImportPlaylist(path, "Mine"); err != nil || !created {
		t.Fatalf("import without a profile: created = %v, err = %v", created, err)
	}
	created = false
	if err := config.SaveProfileID("2"); err != nil {
		t.Fatal(err)
	}
	if err := runImportPlaylist(path, "Mine"); !errors.Is(err, deezer.ErrProfileUnavailable) || created {
		t.Fatalf("import with the profile refused: created = %v, err = %v", created, err)
	}
	if err := runExportPlaylist("42", "json", filepath.Join(t.TempDir(), "out.json")); err != nil {
		t.Fatalf("export with the profile refused: %v", err)
	}
}

func TestCountImpexActions(t *testing.T) {
	if countImpexActions("1", "", "", "", false) != 1 || countImpexActions("", "", "", "", true) != 1 {
		t.Fatal("one action")
	}
	if countImpexActions("1", "2", "", "", false) != 2 || countImpexActions("", "", "a", "b", true) != 3 {
		t.Fatal("several actions")
	}
}

func TestExportLikesRejectsFormatBeforeLogin(t *testing.T) {
	t.Setenv("DEEZER_ARL", "")
	err := runExportLikes("nope", filepath.Join(t.TempDir(), "likes.csv"))
	if err == nil || err.Error() != "That format is not csv, m3u, or json." {
		t.Fatalf("%v", err)
	}
}

func mockAccount(t *testing.T, page func(*http.Request) (string, error)) {
	t.Helper()
	t.Setenv("DEEZER_ARL", "dummy")
	config.SetBaseDir(t.TempDir())
	t.Cleanup(func() { config.SetBaseDir("") })
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	http.DefaultTransport = exportTransport(func(r *http.Request) (string, error) {
		switch r.URL.Query().Get("method") {
		case "deezer.getUserData":
			return `{"error":{},"results":{"checkForm":"token","USER":{"USER_ID":"1"}}}`, nil
		default:
			return page(r)
		}
	})
}

func TestExportLikesMissingPagePreservesFile(t *testing.T) {
	pages := 0
	mockAccount(t, func(r *http.Request) (string, error) {
		if r.URL.Query().Get("method") != "favorite_song.getList" {
			return "", errors.New("unexpected " + r.URL.Query().Get("method"))
		}
		pages++
		if pages == 1 {
			return `{"error":{},"results":{"data":[` + strings.Repeat(`{"SNG_ID":"7","SNG_TITLE":"Song"},`, 199) + `{"SNG_ID":"8","SNG_TITLE":"Last"}]}}`, nil
		}
		return "", errors.New("page two failed")
	})
	path := filepath.Join(t.TempDir(), "likes.json")
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	err := runExportLikes("json", path)
	if err == nil || err.Error() != "That could not be written." || pages != 2 {
		t.Fatalf("pages = %d, err = %v", pages, err)
	}
	if strings.Contains(err.Error(), "page two") || strings.Contains(err.Error(), "deezer") {
		t.Fatalf("raw error: %v", err)
	}
	if got, readErr := os.ReadFile(path); readErr != nil || string(got) != "original" {
		t.Fatalf("likes = %q, err = %v", got, readErr)
	}
}

func TestExportLikesStdoutIsTheDocument(t *testing.T) {
	mockAccount(t, func(r *http.Request) (string, error) {
		if r.URL.Query().Get("method") != "favorite_song.getList" {
			return "", errors.New("unexpected " + r.URL.Query().Get("method"))
		}
		return `{"error":{},"results":{"data":[{"SNG_ID":"7","SNG_TITLE":"Song","ART_NAME":"Ada"}]}}`, nil
	})
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldOut, oldErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = outW, errW
	runErr := runExportLikes("json", "")
	_ = outW.Close()
	_ = errW.Close()
	os.Stdout, os.Stderr = oldOut, oldErr
	got, readErr := io.ReadAll(outR)
	note, noteErr := io.ReadAll(errR)
	_ = outR.Close()
	_ = errR.Close()
	if runErr != nil || readErr != nil || noteErr != nil {
		t.Fatalf("run %v read %v note %v", runErr, readErr, noteErr)
	}
	if strings.Contains(string(got), "Exported") {
		t.Fatalf("stdout %q", got)
	}
	var doc struct {
		Name   string `json:"name"`
		Tracks []struct {
			ID string `json:"id"`
		} `json:"tracks"`
	}
	if err := json.Unmarshal(got, &doc); err != nil || doc.Name != "Liked Songs" || len(doc.Tracks) != 1 || doc.Tracks[0].ID != "7" {
		t.Fatalf("doc %+v err %v raw %q", doc, err, got)
	}
	if string(note) != "Exported 1 liked songs.\n" {
		t.Fatalf("stderr %q", note)
	}
}

func TestExportLikesWritesTheFile(t *testing.T) {
	mockAccount(t, func(r *http.Request) (string, error) {
		if r.URL.Query().Get("method") != "favorite_song.getList" {
			return "", errors.New("unexpected " + r.URL.Query().Get("method"))
		}
		return `{"error":{},"results":{"data":[{"SNG_ID":"7","SNG_TITLE":"Song","ART_NAME":"Ada"}]}}`, nil
	})
	path := filepath.Join(t.TempDir(), "likes.json")
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runExportLikes("json", path); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(got), `"id": "7"`) || !strings.Contains(string(got), "Liked Songs") {
		t.Fatalf("likes = %q, err = %v", got, err)
	}
}

func TestBackupMissingPlaylistPagePreservesFile(t *testing.T) {
	songs := 0
	mockAccount(t, func(r *http.Request) (string, error) {
		switch r.URL.Query().Get("method") {
		case "favorite_song.getList":
			return `{"error":{},"results":{"data":[{"SNG_ID":"7","SNG_TITLE":"Song"}]}}`, nil
		case "deezer.pageProfile":
			return `{"error":{},"results":{"TAB":{"playlists":{"data":[{"PLAYLIST_ID":"9","TITLE":"Mix","NB_SONG":1}]}}}}`, nil
		case "playlist.getSongs":
			songs++
			return "", errors.New("page failed")
		default:
			return "", errors.New("unexpected " + r.URL.Query().Get("method"))
		}
	})
	path := filepath.Join(t.TempDir(), "library.json")
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	err := runBackup(path)
	if err == nil || err.Error() != "That could not be written." || songs != 1 {
		t.Fatalf("songs = %d, err = %v", songs, err)
	}
	if got, readErr := os.ReadFile(path); readErr != nil || string(got) != "original" {
		t.Fatalf("library = %q, err = %v", got, readErr)
	}
}

func TestImportPlaylistRefusesABackupBeforeLogin(t *testing.T) {
	t.Setenv("DEEZER_ARL", "")
	path := filepath.Join(t.TempDir(), "library.json")
	if err := os.WriteFile(path, []byte(`{"likes":[],"playlists":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	err := runImportPlaylist(path, "")
	if err == nil || !strings.Contains(err.Error(), "library backup") {
		t.Fatalf("%v", err)
	}
}

func TestImportPlaylistKeepsTheParseError(t *testing.T) {
	t.Setenv("DEEZER_ARL", "")
	path := filepath.Join(t.TempDir(), "empty.txt")
	if err := os.WriteFile(path, []byte("\n"), 0600); err != nil {
		t.Fatal(err)
	}
	err := runImportPlaylist(path, "")
	if err == nil || !strings.Contains(err.Error(), "no tracks found") {
		t.Fatalf("%v", err)
	}
}

func TestRestoreRejectsAPlaylistFile(t *testing.T) {
	t.Setenv("DEEZER_ARL", "")
	path := filepath.Join(t.TempDir(), "mix.json")
	if err := os.WriteFile(path, []byte(`{"name":"Mix","tracks":[{"id":"1","title":"Song"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	err := runRestore(path)
	if err == nil || err.Error() != "That file could not be read." {
		t.Fatalf("%v", err)
	}
}

// TestExportKeepsPermissionsAndSymlink: replacing the file through a temporary
// one must look like writing it in place. A backup other accounts could read
// stays readable, a new one gets the permissions any created file gets, and an
// output path that is a symlink updates the file it points to.
func TestExportKeepsPermissionsAndSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permissions and unprivileged symlinks")
	}
	mockExport(t, func(*http.Request) (string, error) {
		return `{"error":{},"results":{"data":[{"SNG_ID":"7","SNG_TITLE":"Song"}]}}`, nil
	})
	dir := t.TempDir()
	mode := func(path string) os.FileMode {
		t.Helper()
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		return info.Mode()
	}

	existing := filepath.Join(dir, "shared.json")
	if err := os.WriteFile(existing, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(existing, 0644); err != nil {
		t.Fatal(err)
	}
	if err := runExportPlaylist("42", "json", existing); err != nil {
		t.Fatal(err)
	}
	if got := mode(existing).Perm(); got != 0644 {
		t.Errorf("existing file: permissions = %o, want 0644 kept", got)
	}

	// A new file: whatever os.Create gives here (0666 less the umask).
	probe := filepath.Join(dir, "probe")
	pf, err := os.Create(probe)
	if err != nil {
		t.Fatal(err)
	}
	_ = pf.Close()
	fresh := filepath.Join(dir, "fresh.json")
	if err := runExportPlaylist("42", "json", fresh); err != nil {
		t.Fatal(err)
	}
	if got, want := mode(fresh).Perm(), mode(probe).Perm(); got != want {
		t.Errorf("new file: permissions = %o, want %o", got, want)
	}

	target := filepath.Join(dir, "real", "backup.json")
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := runExportPlaylist("42", "json", link); err != nil {
		t.Fatal(err)
	}
	if mode(link)&os.ModeSymlink == 0 {
		t.Error("the output symlink was replaced by a file")
	}
	if got, err := os.ReadFile(target); err != nil || !strings.Contains(string(got), "Song") {
		t.Errorf("symlink target = %q, err = %v; want the new export", got, err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*", ".opendeezer-*")); len(left) != 0 {
		t.Errorf("temporary files left behind: %v", left)
	}
}
