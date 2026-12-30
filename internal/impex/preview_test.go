package impex

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
)

func TestResolveRowsDoesNotCreate(t *testing.T) {
	pc := &fakeCreator{}
	prev, err := ResolveRows(context.Background(), &fakeResolver{}, []Row{
		{Title: "No Such Song", Artist: "Nobody"},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(prev.Unmatched) != 1 || len(prev.Matched) != 0 {
		t.Fatalf("preview = %+v", prev)
	}
	if pc.ids != nil || pc.title != "" {
		t.Fatal("resolve created a playlist")
	}
}

func TestStoredIDSkipsSearch(t *testing.T) {
	res := &fakeResolver{searches: 0, byISRC: map[string]deezer.Track{
		"ABC": track("99", "Other", "Other", ""),
	}}
	prev, err := ResolveRows(context.Background(), res, []Row{
		{ID: "42", Title: "Kept", Artist: "Ada", ISRC: "ABC"},
		{ID: "nope", Title: "Bad", NoSearch: true},
		{Title: "Missing", Artist: "Ann", NoSearch: true},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.searches != 0 {
		t.Fatalf("searches = %d, want 0", res.searches)
	}
	if len(prev.Matched) != 1 || prev.Matched[0].ID != "42" || prev.Matched[0].Name != "Kept" {
		t.Fatalf("matched = %+v", prev.Matched)
	}
	if len(prev.Unmatched) != 2 {
		t.Fatalf("unmatched = %+v", prev.Unmatched)
	}
}

func TestParseJSONUsesIDAndRefusesBackup(t *testing.T) {
	name, rows, err := ParsePlaylist(strings.NewReader(`{"name":"Mix","tracks":[{"id":"7","title":"Song","artists":["Ada"],"album":"Al"},{"title":"No Id","artists":["Bea"]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if name != "Mix" || len(rows) != 2 || rows[0].ID != "7" || !rows[0].NoSearch || rows[1].ID != "" || !rows[1].NoSearch {
		t.Fatalf("name %q rows %+v", name, rows)
	}
	res := &fakeResolver{}
	prev, err := ResolveRows(context.Background(), res, rows, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.searches != 0 || len(prev.Matched) != 1 || prev.Matched[0].ID != "7" || len(prev.Unmatched) != 1 {
		t.Fatalf("searches %d matched %+v unmatched %+v", res.searches, prev.Matched, prev.Unmatched)
	}
	if _, _, err := ParsePlaylist(strings.NewReader(`{"likes":[],"playlists":[]}`)); err == nil {
		t.Fatal("a backup was accepted as a playlist")
	}
}

func TestParseM3UKeepsTrackID(t *testing.T) {
	in := "#EXTM3U\n#PLAYLIST:Mix\n#EXTINF:200,Ada - Song\nhttps://www.deezer.com/track/42\n"
	name, rows, err := ParsePlaylist(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	if name != "Mix" || len(rows) != 1 || rows[0].ID != "42" || rows[0].Title != "Song" || rows[0].Artist != "Ada" {
		t.Fatalf("name %q rows %+v", name, rows)
	}
	res := &fakeResolver{}
	prev, err := ResolveRows(context.Background(), res, rows, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.searches != 0 || len(prev.Matched) != 1 || prev.Matched[0].ID != "42" {
		t.Fatalf("searches %d matched %+v", res.searches, prev.Matched)
	}
}

func TestBackupRoundTripAndPlan(t *testing.T) {
	b := Backup{
		Likes: []BackupTrack{{ID: "1", Title: "One", Artist: "Ada"}},
		Playlists: []BackupPlaylist{{
			Name:   "",
			Tracks: []BackupTrack{{ID: "2", Title: "Two"}, {Title: "No Id", Artist: "Bea"}},
		}},
	}
	var buf bytes.Buffer
	if err := WriteBackup(&buf, b); err != nil {
		t.Fatal(err)
	}
	got, err := ReadBackup(&buf)
	if err != nil {
		t.Fatal(err)
	}
	plan := PlanRestore(got)
	if len(plan.Likes) != 1 || plan.Likes[0].ID != "1" {
		t.Fatalf("likes %+v", plan.Likes)
	}
	if len(plan.Playlists) != 1 || plan.Playlists[0].Name != "Playlist" || len(plan.Playlists[0].Tracks) != 1 {
		t.Fatalf("playlists %+v", plan.Playlists)
	}
	if len(plan.Unmatched) != 1 || plan.Unmatched[0].Title != "No Id" {
		t.Fatalf("unmatched %+v", plan.Unmatched)
	}
}

type fakeLibrary struct {
	likes     []deezer.Track
	lists     []deezer.Playlist
	tracks    map[string][]deezer.Track
	tracksErr string
	favs      []string
	favErr    string
	created   []string
}

func (f *fakeLibrary) FavoritesStrict() ([]deezer.Track, error) { return f.likes, nil }
func (f *fakeLibrary) Playlists() ([]deezer.Playlist, error)    { return f.lists, nil }
func (f *fakeLibrary) PlaylistTracksStrict(id string) ([]deezer.Track, error) {
	if id == f.tracksErr {
		return nil, errors.New("page failed")
	}
	return f.tracks[id], nil
}
func (f *fakeLibrary) AddFavoriteTrack(id string) error {
	if id == f.favErr {
		return errors.New("gw favorite_song.add: no")
	}
	f.favs = append(f.favs, id)
	return nil
}
func (f *fakeLibrary) CreatePlaylist(title string, ids []string) (string, error) {
	f.created = append(f.created, title+":"+strings.Join(ids, ","))
	return "pl", nil
}

func TestCollectBackupStopsBeforeAShortFile(t *testing.T) {
	src := &fakeLibrary{
		likes:     []deezer.Track{track("1", "One", "Ada", "")},
		lists:     []deezer.Playlist{{ID: "p", Name: "Mix"}},
		tracksErr: "p",
	}
	if _, err := CollectBackup(src); err == nil {
		t.Fatal("a failed playlist page produced a backup")
	}
}

func TestCommitRestoreResumes(t *testing.T) {
	plan := PlanRestore(Backup{
		Likes: []BackupTrack{{ID: "1", Title: "One"}, {ID: "1", Title: "One"}, {ID: "2", Title: "Two"}},
		Playlists: []BackupPlaylist{{
			Name:   "Mix",
			Tracks: []BackupTrack{{ID: "3", Title: "Three"}},
		}},
	})
	w := &fakeLibrary{favErr: "2"}
	likeAt, plAt, err := CommitRestore(w, plan, 0, 0)
	if err == nil || CodeOf(err) != "failed" || likeAt != 2 || plAt != 0 {
		t.Fatalf("at %d,%d err %v", likeAt, plAt, err)
	}
	if strings.Join(w.favs, ",") != "1" {
		t.Fatalf("favs %v", w.favs)
	}
	w.favErr = ""
	likeAt, plAt, err = CommitRestore(w, plan, likeAt, plAt)
	if err != nil || likeAt != 3 || plAt != 1 {
		t.Fatalf("resume at %d,%d err %v", likeAt, plAt, err)
	}
	if strings.Join(w.favs, ",") != "1,2" {
		t.Fatalf("favs after resume %v", w.favs)
	}
	if len(w.created) != 1 || w.created[0] != "Mix:3" {
		t.Fatalf("created %v", w.created)
	}
}

func TestWriteAtomicKeepsTheOldFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "likes.csv")
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	err := WriteAtomic(path, func(w io.Writer) error {
		return &Error{Code: "bad_format"}
	})
	if CodeOf(err) != "bad_format" {
		t.Fatalf("err %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "original" {
		t.Fatalf("file %q err %v", got, err)
	}
	if err := WriteAtomic(path, func(w io.Writer) error {
		_, err := w.Write([]byte("fresh"))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	got, err = os.ReadFile(path)
	if err != nil || string(got) != "fresh" {
		t.Fatalf("replaced %q err %v", got, err)
	}
}

type gateResolver struct {
	entered chan struct{}
	release chan struct{}
	track   deezer.Track
}

func (g *gateResolver) ByISRC(string) (deezer.Track, error) {
	return deezer.Track{}, errors.New("no")
}
func (g *gateResolver) Search(string, string) ([]deezer.Track, error) {
	select {
	case <-g.entered:
	default:
		close(g.entered)
	}
	<-g.release
	if g.track.ID == "" {
		return nil, nil
	}
	return []deezer.Track{g.track}, nil
}

func TestStaleResolveDoesNotWrite(t *testing.T) {
	first := &gateResolver{entered: make(chan struct{}), release: make(chan struct{})}
	job := NewJob()
	gen1 := job.BeginImport([]Row{{Title: "Old", Artist: "Ann"}}, "Old", "acct", first)
	select {
	case <-first.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("first resolve did not start")
	}
	second := &fakeResolver{bySearch: map[string][]deezer.Track{
		"Bea|New": {track("8", "New", "Bea", "")},
	}}
	gen2 := job.BeginImport([]Row{{Title: "New", Artist: "Bea"}}, "New", "acct", second)
	close(first.release)
	deadline := time.Now().Add(2 * time.Second)
	var st Status
	for {
		st = job.Status()
		if st.Gen == gen2 && st.Phase == "ready" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("status %+v", st)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if st.Matched != 1 || len(st.Rows) != 1 || st.Rows[0].ID != "8" {
		t.Fatalf("rows %+v", st.Rows)
	}
	pc := &fakeCreator{}
	if _, err := job.CommitImport("Old", "acct", gen1, pc); CodeOf(err) != "not_ready" || pc.ids != nil {
		t.Fatalf("stale commit err %v ids %v", err, pc.ids)
	}
	if _, err := job.CommitImport("New", "other", gen2, pc); CodeOf(err) != "profile" || pc.ids != nil {
		t.Fatalf("profile commit err %v ids %v", err, pc.ids)
	}
	got, err := job.CommitImport("New", "acct", gen2, pc)
	if err != nil || got.Phase != "done" || got.PlaylistID != "pl123" || len(pc.ids) != 1 || pc.ids[0] != "8" {
		t.Fatalf("commit %+v err %v ids %v", got, err, pc.ids)
	}
	if _, err := job.CommitImport("New", "acct", gen2, pc); CodeOf(err) != "not_ready" || len(pc.ids) != 1 {
		t.Fatalf("second commit wrote again: %v ids %v", err, pc.ids)
	}
}

func TestCommitBeforeReadyDoesNotCreate(t *testing.T) {
	first := &gateResolver{entered: make(chan struct{}), release: make(chan struct{})}
	job := NewJob()
	gen := job.BeginImport([]Row{{Title: "Old", Artist: "Ann"}}, "", "acct", first)
	select {
	case <-first.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("resolve did not start")
	}
	pc := &fakeCreator{}
	st, err := job.CommitImport("T", "acct", gen, pc)
	if CodeOf(err) != "not_ready" || pc.ids != nil {
		t.Fatalf("err %v ids %v", err, pc.ids)
	}
	if CommitJSON(st, err) == "" || !strings.Contains(CommitJSON(st, err), `"error":"not_ready"`) {
		t.Fatalf("commit json %s", CommitJSON(st, err))
	}
	close(first.release)
}

func TestRestoreCommitRetriesTheFailedLike(t *testing.T) {
	job := NewJob()
	gen := job.BeginRestore(PlanRestore(Backup{
		Likes: []BackupTrack{{ID: "5", Title: "Five"}, {ID: "6", Title: "Six"}},
	}), "acct")
	w := &fakeLibrary{favErr: "6"}
	st, err := job.CommitRestore("acct", gen, w)
	if CodeOf(err) != "failed" || st.Phase != "error" || len(st.Rows) != 2 {
		t.Fatalf("status %+v err %v", st, err)
	}
	if strings.Join(w.favs, ",") != "5" {
		t.Fatalf("favs %v", w.favs)
	}
	w.favErr = ""
	st, err = job.CommitRestore("acct", gen, w)
	if err != nil || st.Phase != "done" || strings.Join(w.favs, ",") != "5,6" {
		t.Fatalf("retry %+v err %v favs %v", st, err, w.favs)
	}
}

func TestCodeOfHidesAGatewayMessage(t *testing.T) {
	if CodeOf(errors.New("deezer gw favorite_song.add: HTTP 500")) != "failed" {
		t.Fatal("raw gateway text became the code")
	}
	if CodeOf(&Error{Code: "bad_file"}) != "bad_file" {
		t.Fatal("code was dropped")
	}
}
