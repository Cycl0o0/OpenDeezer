package ui

import (
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/lastfm"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/queue"
)

func TestLastfmPlayDescribesTheCurrentSong(t *testing.T) {
	m := &Model{q: queue.New()}
	if got := m.lastfmPlay(true, 5000, false); got != (lastfm.Play{}) {
		t.Fatalf("empty queue: %+v, want the zero Play", got)
	}
	m.q.Set([]deezer.Track{
		{ID: "1", Name: "First", DurationMS: 200_000, Artists: []deezer.Artist{{Name: "A"}}},
		{ID: "2", Name: "Second", AlbumName: "Album", DurationMS: 180_000, Artists: []deezer.Artist{{Name: "B"}, {Name: "C"}}},
	}, 1)
	want := lastfm.Play{
		TrackID: "2", Artist: "B", Title: "Second", Album: "Album",
		DurationMS: 180_000, PositionMS: 5000, Playing: true, Preview: true,
	}
	if got := m.lastfmPlay(true, 5000, true); got != want {
		t.Fatalf("lastfmPlay = %+v, want %+v", got, want)
	}
}

// Podcast episodes are never reported to Last.fm.
func TestLastfmPlaySkipsEpisodes(t *testing.T) {
	m := &Model{q: queue.New(), episodeMode: true}
	m.q.Set([]deezer.Track{{ID: "9", Name: "Episode", DurationMS: 1_800_000, Artists: []deezer.Artist{{Name: "Show"}}}}, 0)
	if got := m.lastfmPlay(true, 600_000, false); got != (lastfm.Play{}) {
		t.Fatalf("episode: %+v, want the zero Play", got)
	}
}

// A Model that never called StartListening (the default, and every test) has no
// scrobbler: the tick hook and shutdown's Close must both be harmless.
func TestLastfmIsOffUntilStarted(t *testing.T) {
	m := &Model{}
	if m.scrobbler != nil {
		t.Fatal("a new Model has a scrobbler")
	}
	m.observeListening()
	m.scrobbler.Close()
}

func TestPrivateSessionLeavesProvidersStopped(t *testing.T) {
	config.SetBaseDir(t.TempDir())
	defer config.SetBaseDir("")
	if err := config.WriteFile("listenbrainz.json", `{"enabled":true,"token":"fake-local-only"}`); err != nil {
		t.Fatal(err)
	}
	if config.ListenBrainzToken() == "" {
		t.Fatal("missing test config")
	}
	m := &Model{privateListening: true}
	m.StartListening()
	defer m.listenBrainz.Close()
	defer m.scrobbler.Close()
	m.observeListening()
	if m.listenBrainz != nil || m.scrobbler != nil {
		t.Fatal("private session started scrobbling")
	}
}
