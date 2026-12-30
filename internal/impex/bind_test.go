package impex

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
)

func TestPublishLikesChecksFormatBeforeTheAccount(t *testing.T) {
	called := false
	path := filepath.Join(t.TempDir(), "likes.csv")
	_, err := PublishLikes(path, "xml", "", "acct", func() ([]deezer.Track, error) {
		called = true
		return nil, nil
	}, func() string { return "acct" })
	if CodeOf(err) != "bad_format" || called {
		t.Fatalf("err %v called %v", err, called)
	}
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Fatal("a bad format created a file")
	}
}

func TestPublishLikesKeepsTheFileWhenTheAccountChanges(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "likes.m3u")
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	reads := 0
	current := func() string {
		reads++
		if reads > 1 {
			return "other"
		}
		return "acct"
	}
	_, err := PublishLikes(path, "m3u", "", "acct", func() ([]deezer.Track, error) {
		return []deezer.Track{track("42", "Song", "Ada", "Al")}, nil
	}, current)
	if CodeOf(err) != "profile" {
		t.Fatalf("err %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "original" {
		t.Fatalf("file %q err %v", got, err)
	}
}

func TestWriteLikesNamesAnEmptyTitle(t *testing.T) {
	var buf bytes.Buffer
	n, err := WriteLikes(&buf, "m3u", "  ", "acct", func() ([]deezer.Track, error) {
		return []deezer.Track{track("42", "Song", "Ada", "Al")}, nil
	}, func() string { return "acct" })
	if err != nil || n != 1 {
		t.Fatalf("n %d err %v", n, err)
	}
	name, rows, err := ParsePlaylist(&buf)
	if err != nil || name != "Liked Songs" || len(rows) != 1 || rows[0].ID != "42" {
		t.Fatalf("name %q rows %+v err %v", name, rows, err)
	}
}

func TestPublishBackupLeavesTheFileWhenThePageFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.json")
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := PublishBackup(path, "acct", func() (Backup, error) {
		return Backup{}, &deezerError{}
	}, func() string { return "acct" })
	if CodeOf(err) != "failed" || strings.Contains(err.Error(), "HTTP") {
		t.Fatalf("err %v", err)
	}
	got, readErr := os.ReadFile(path)
	if readErr != nil || string(got) != "original" {
		t.Fatalf("file %q err %v", got, readErr)
	}
}

type deezerError struct{}

func (deezerError) Error() string { return "deezer gw favorite_song.getList: HTTP 500" }

func TestBadFileDoesNotReplaceTheOtherSlot(t *testing.T) {
	imp := NewJob()
	rest := NewJob()
	gen := rest.BeginRestore(PlanRestore(Backup{
		Likes: []BackupTrack{{ID: "1", Title: "One"}},
	}), "acct")
	b := Binder{
		Import:  imp,
		Restore: rest,
		Client:  func() *deezer.Client { return nil },
		Token:   func(*deezer.Client) string { return "" },
	}
	if !strings.Contains(b.ImportPreview(filepath.Join(t.TempDir(), "missing.csv")), `"error":"bad_file"`) {
		t.Fatal(b.ImportPreview(filepath.Join(t.TempDir(), "missing.csv")))
	}
	if rest.Status().Gen != gen || rest.Status().Phase != "ready" {
		t.Fatalf("restore %+v", rest.Status())
	}
	path := filepath.Join(t.TempDir(), "mix.txt")
	if err := os.WriteFile(path, []byte("Ada - Song\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.ImportPreview(path), `"error":"not_ready"`) || imp.Status().Gen != 0 {
		t.Fatalf("logged out started %+v", imp.Status())
	}
	if !strings.Contains(b.ImportCommit("Mix", 1), `"error":"not_ready"`) {
		t.Fatal("nil client committed")
	}
}

func TestEmptyRestoreCommitsWithoutWriting(t *testing.T) {
	job := NewJob()
	gen := job.BeginRestore(PlanRestore(Backup{}), "acct")
	w := &fakeLibrary{}
	st, err := job.CommitRestore("acct", gen, w)
	if err != nil || st.Phase != "done" || len(w.favs) != 0 || len(w.created) != 0 {
		t.Fatalf("status %+v err %v favs %v created %v", st, err, w.favs, w.created)
	}
}

func TestCommitImportNoMatchDoesNotCreate(t *testing.T) {
	job := NewJob()
	gen := job.BeginImport([]Row{{Title: "Nope", Artist: "Ann"}}, "", "acct", &fakeResolver{})
	deadline := time.Now().Add(2 * time.Second)
	var st Status
	for {
		st = job.Status()
		if st.Gen == gen && st.Phase == "ready" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("status %+v", st)
		}
		time.Sleep(5 * time.Millisecond)
	}
	pc := &fakeCreator{}
	st, err := job.CommitImport("", "acct", gen, pc)
	if CodeOf(err) != "no_match" || st.Phase != "error" || pc.ids != nil || len(st.Misses) != 1 {
		t.Fatalf("status %+v err %v ids %v", st, err, pc.ids)
	}
}

func TestLoggedOutCommitLeavesAReadyImport(t *testing.T) {
	imp := NewJob()
	gen := imp.BeginImport([]Row{{Title: "Song", Artist: "Ada"}}, "Mix", "acct", &fakeResolver{
		bySearch: map[string][]deezer.Track{"Ada|Song": {track("9", "Song", "Ada", "")}},
	})
	deadline := time.Now().Add(2 * time.Second)
	for {
		st := imp.Status()
		if st.Gen == gen && st.Phase == "ready" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("status %+v", st)
		}
		time.Sleep(5 * time.Millisecond)
	}
	b := Binder{Import: imp, Client: func() *deezer.Client { return nil }}
	if !strings.Contains(b.ImportCommit("Mix", gen), `"error":"not_ready"`) {
		t.Fatal("nil client changed the commit answer")
	}
	if imp.Status().Phase != "ready" || imp.Status().Matched != 1 {
		t.Fatalf("preview %+v", imp.Status())
	}
}

// A file that somebody asked for before the listener changed is not written.
func TestExportForItsListener(t *testing.T) {
	now := "parent"
	b := Binder{
		Client: func() *deezer.Client { return nil },
		Token:  func(*deezer.Client) string { return now },
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "likes.csv")
	if err := os.WriteFile(path, []byte("mine"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := b.ExportLikesFor("parent", path, "csv", ""); got != ErrorJSON("not_ready") {
		t.Errorf("own likes went as far as %s", got)
	}
	now = "kid"
	if got := b.ExportLikesFor("parent", path, "csv", ""); got != ErrorJSON("profile") {
		t.Errorf("likes: %s", got)
	}
	if got := b.ExportBackupFor("parent", path); got != ErrorJSON("profile") {
		t.Errorf("backup: %s", got)
	}
	if left, _ := os.ReadFile(path); string(left) != "mine" {
		t.Errorf("the file is now %q", left)
	}
}
