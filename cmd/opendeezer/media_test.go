package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/audio"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
)

func TestMediaArguments(t *testing.T) {
	config.SetBaseDir(t.TempDir())
	t.Cleanup(func() { config.SetBaseDir("") })
	t.Setenv("OPENDEEZER_DOWNLOAD_DIR", t.TempDir())
	for _, args := range [][]string{
		{"download", "--quality", "flac", "--folder", "store", "deezer:album:5"},
		{"download", "https://www.deezer.com/fr/album/5?x=y", "--folder=store", "--quality=flac"},
	} {
		cmd, err := parseMedia(t.Context(), args, io.Discard)
		want, _ := filepath.Abs("store")
		if err != nil || cmd.link.Kind != "album" || cmd.link.ID != "5" || cmd.folder != want || cmd.options.Quality == nil || *cmd.options.Quality != deezer.QualityLossless || !cmd.options.SkipExisting || cmd.options.FetchMetadata || cmd.options.IncludeLyrics {
			t.Fatalf("%+v %v", cmd, err)
		}
	}
	cmd, err := parseMedia(t.Context(), []string{"download", "--metadata", "--lyrics", "--replace", "--pattern", "{album}/{title}", "deezer:playlist:7"}, io.Discard)
	if err != nil || cmd.link.Kind != "playlist" || cmd.options.SkipExisting || !cmd.options.FetchMetadata || !cmd.options.IncludeLyrics || cmd.options.Pattern != "{album}/{title}" || cmd.options.Quality != nil {
		t.Fatalf("%+v %v", cmd, err)
	}
	for _, args := range [][]string{
		{"download"}, {"download", "--quality", "0", "deezer:track:1"},
		{"download", "--folder=", "deezer:track:1"}, {"download", "--replace=secret", "deezer:track:1"},
		{"search", " "}, {"play", "deezer:artist:2"}, {"play", "deezer:track:1", "deezer:track:2"},
		{"play", "https://example.invalid/track/1?secret"}, {"play", "--save-arl", "secret"},
	} {
		var diag bytes.Buffer
		if status := mediaMain(args, io.Discard, &diag); status != 2 || strings.Contains(diag.String(), "secret") {
			t.Fatalf("%v: %d %q", args, status, diag.String())
		}
	}
	var help bytes.Buffer
	if status := mediaMain([]string{"download", "--help"}, io.Discard, &help); status != 0 || !strings.Contains(help.String(), "folder") {
		t.Fatal(status, help.String())
	}
}

func TestMediaDownloadKeepsQuotedFolder(t *testing.T) {
	// Trimming either end can redirect --replace to an unrelated folder.
	for _, folder := range []string{" Music", "Music ", " ~/Music", "  "} {
		cmd, err := parseMedia(t.Context(), []string{"download", "--replace", "--folder", folder, "deezer:track:7"}, io.Discard)
		want, absErr := filepath.Abs(folder)
		if absErr != nil {
			// Windows has no folder whose name is spaces alone: it must be refused.
			if err == nil {
				t.Fatalf("folder %q was accepted as %q (%v)", folder, cmd.folder, absErr)
			}
			continue
		}
		if err != nil || cmd.folder != want {
			t.Fatalf("folder %q resolved to %q, want %q (%v, %v)", folder, cmd.folder, want, err, absErr)
		}
	}
}

func TestMediaSearch(t *testing.T) {
	mockExport(t, func(*http.Request) (string, error) { return "", errors.New("unexpected request") })
	login := http.DefaultTransport
	http.DefaultTransport = exportTransport(func(r *http.Request) (string, error) {
		if r.URL.Query().Get("method") != "" {
			return login.(exportTransport)(r)
		}
		if r.URL.Query().Get("q") != "green light" {
			return "", errors.New("wrong query")
		}
		if r.URL.Path == "/search" {
			return `{"data":[{"id":91,"title":"one\ntwo\t\u001b[1m","artist":{"id":7,"name":"Abc"}}]}`, nil
		}
		return `{"data":[]}`, nil
	})
	var out, diag bytes.Buffer
	if code := mediaMain([]string{"search", "green", "light"}, &out, &diag); code != 0 || out.String() != "deezer:track:91\tone two  [1m\tAbc\n" || diag.Len() != 0 {
		t.Fatalf("search: %d, %q, %q", code, out.String(), diag.String())
	}
	out.Reset()
	results := &deezer.SearchResults{
		Albums:    []deezer.Album{{ID: "3", Name: "B"}},
		Artists:   []deezer.ArtistInfo{{ID: "8", Name: "A"}},
		Playlists: []deezer.Playlist{{ID: "5", Name: "P", Owner: "O"}, {ID: "5\nsecret", Name: "invalid"}},
	}
	if err := writeResults(&out, results); err != nil || out.String() != "deezer:album:3\tB\t\ndeezer:playlist:5\tP\tO\ndeezer:artist:8\tA\t\n" {
		t.Fatal(err, out.String())
	}
}

type fakeJobs []deezer.DownloadJob

func (q *fakeJobs) Snapshot() ([]deezer.DownloadJob, <-chan struct{}) {
	if len(*q) == 0 {
		return nil, nil
	}
	j := (*q)[0]
	*q = (*q)[1:]
	changed := make(chan struct{})
	close(changed)
	return []deezer.DownloadJob{{ID: 1, State: "completed"}, j}, changed
}

func TestMediaDownloadWaitsForPublication(t *testing.T) {
	first := deezer.DownloadRow{State: "completed", Path: "/tmp/first"}
	second := deezer.DownloadRow{State: "completed", Path: "/tmp/second"}
	for _, tc := range []struct {
		state   string
		rows    []deezer.DownloadRow
		want    string
		success bool
	}{
		{"completed", []deezer.DownloadRow{first, second}, "/tmp/first\n/tmp/second\n", true},
		{"failed", []deezer.DownloadRow{first, {State: "failed", Err: errors.New("secret")}}, "/tmp/first\n", false},
		{"canceled", []deezer.DownloadRow{first, {State: "canceled"}}, "/tmp/first\n", false},
		{"completed", nil, "", false},
	} {
		q := fakeJobs{{ID: 7, State: "queued"}, {ID: 7, State: "running", Rows: []deezer.DownloadRow{{State: "running"}, second}}, {ID: 7, State: tc.state, Rows: tc.rows}}
		var out, diag bytes.Buffer
		err := waitDownload(&q, 7, false, &out, &diag)
		if (err == nil) != tc.success || out.String() != tc.want || strings.Contains(fmt.Sprint(err)+diag.String(), "secret") || len(q) != 0 {
			t.Fatal(tc.state, err, out.String(), diag.String())
		}
	}
}

type fakePlayback struct {
	finish func(audio.Finish)
	play   func()
}

func (p *fakePlayback) State() audio.State                   { return audio.Playing }
func (p *fakePlayback) OutputLatency() time.Duration         { return 0 }
func (p *fakePlayback) SetOnFinish(f func(audio.Finish))     { p.finish = f }
func (p *fakePlayback) Play(*deezer.StreamPlan, int64) error { p.play(); return nil }

func TestMediaForegroundPlayback(t *testing.T) {
	tracks := []deezer.Track{{ID: "1"}, {ID: "1"}, {ID: "2"}}
	var order []string
	resolve := func(id string) (*deezer.StreamPlan, error) {
		order = append(order, id)
		return &deezer.StreamPlan{}, nil
	}
	player := new(fakePlayback)
	player.play = func() { player.finish(audio.Finish{}) }
	ctx, stop := context.WithTimeout(t.Context(), time.Second)
	defer stop()
	if err := playTracks(ctx, tracks, resolve, player, io.Discard); err != nil || strings.Join(order, ",") != "1,1,2" || player.finish != nil {
		t.Fatal(order, err)
	}
	order = nil
	player.play = func() { player.finish(audio.Finish{Err: "secret"}) }
	if err := playTracks(ctx, tracks, resolve, player, io.Discard); err == nil || strings.Contains(err.Error(), "secret") || len(order) != 1 {
		t.Fatal(order, err)
	}
	order = nil
	player.play = stop
	if err := playTracks(ctx, tracks, resolve, player, io.Discard); !errors.Is(err, context.Canceled) || len(order) != 1 || player.finish != nil {
		t.Fatal(order, err)
	}
}

func TestMediaMalformedProfileDoesNotLogIn(t *testing.T) {
	mockExport(t, func(*http.Request) (string, error) { return "", errors.New("unexpected request") })
	if err := config.SaveProfileID("malformed"); err != nil {
		t.Fatal(err)
	}
	http.DefaultTransport = exportTransport(func(*http.Request) (string, error) {
		t.Error("used a different profile")
		return "", errors.New("secret")
	})
	var diag bytes.Buffer
	if code := mediaMain([]string{"play", "deezer:track:1"}, io.Discard, &diag); code != 1 || strings.Contains(diag.String(), "secret") {
		t.Fatal(code, diag.String())
	}
}

func TestMediaPathsAndPartialFailure(t *testing.T) {
	path := "/store/name\u200fwith\nnewline"
	q := fakeJobs{{ID: 7, State: "failed", Err: deezer.ErrPreviewOnly, Rows: []deezer.DownloadRow{
		{State: "completed", Path: path}, {State: "failed", Err: deezer.ErrPreviewOnly},
	}}}
	var out bytes.Buffer
	err := waitDownload(&q, 7, true, &out, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "1 file") || out.String() != path+"\x00" {
		t.Fatal(err, out.String())
	}
}

type lostOutput struct{ fakePlayback }

func (*lostOutput) State() audio.State { return audio.Errored }

func TestMediaDeviceLossWithoutFinish(t *testing.T) {
	tick := make(chan time.Time, 1)
	tick <- time.Now()
	ctx, stop := context.WithTimeout(t.Context(), time.Second)
	defer stop()
	_, err := waitFinish(ctx, &lostOutput{}, make(chan audio.Finish), tick)
	if err == nil || ctx.Err() != nil {
		t.Fatal(err)
	}
}

func TestMediaContinueAfterUnavailableOrInterruptedSong(t *testing.T) {
	list := []deezer.Track{{ID: "1"}, {ID: "2"}, {ID: "3"}}
	var played []string
	resolve := func(id string) (*deezer.StreamPlan, error) {
		if id == "1" {
			return nil, deezer.ErrUnavailable
		}
		played = append(played, id)
		return &deezer.StreamPlan{}, nil
	}
	player := new(fakePlayback)
	player.play = func() {
		if len(played) == 1 {
			player.finish(audio.Finish{Err: "secret", PlayedMS: 5000})
			return
		}
		player.finish(audio.Finish{})
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	var diag bytes.Buffer
	err := playTracks(ctx, list, resolve, player, &diag)
	if err == nil || strings.Join(played, ",") != "2,3" || strings.Contains(diag.String(), "secret") || ctx.Err() != nil {
		t.Fatal(played, diag.String(), err)
	}
}

func TestMediaDownloadHomeAndFreePlan(t *testing.T) {
	mockExport(t, func(*http.Request) (string, error) { return "", errors.New("unexpected collection read") })
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	args := []string{"download", "--folder=~/Music", "deezer:album:9"}
	command, err := parseMedia(t.Context(), args, io.Discard)
	if err != nil || command.folder != filepath.Join(home, "Music") {
		t.Fatal(command.folder, err)
	}
	var out, diag bytes.Buffer
	if n := mediaMain(args, &out, &diag); n != 1 || out.Len() != 0 || !strings.Contains(diag.String(), deezer.ErrPremiumRequired.Error()) {
		t.Fatal(n, out.String(), diag.String())
	}
}

func TestMediaExpiredSession(t *testing.T) {
	mockExport(t, func(*http.Request) (string, error) { return "", errors.New("unexpected request") })
	http.DefaultTransport = exportTransport(func(*http.Request) (string, error) {
		return `{"error":{},"results":{"USER":{"USER_ID":"0"}}}`, nil
	})
	var diag bytes.Buffer
	if status := mediaMain([]string{"search", "words"}, io.Discard, &diag); status != 1 || !strings.Contains(diag.String(), "-save-arl") {
		t.Fatal(status, diag.String())
	}
}
