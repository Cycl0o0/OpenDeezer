package main

import (
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/history"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/lastfm"
)

func TestLastfmPlay(t *testing.T) {
	song := deezer.Track{
		ID: "2", Name: "Second", AlbumName: "Album", DurationMS: 180_000,
		Artists: []deezer.Artist{{Name: "B"}, {Name: "C"}},
	}
	want := lastfm.Play{
		TrackID: "2", Artist: "B", Title: "Second", Album: "Album",
		DurationMS: 180_000, PositionMS: 5000, Playing: true, Preview: true,
	}
	if got := lastfmPlay(song, "", false, true, 5000, true); got != want {
		t.Fatalf("lastfmPlay = %+v, want %+v", got, want)
	}
	// Podcast episodes are never reported to Last.fm.
	if got := lastfmPlay(song, history.KindEpisode, false, true, 5000, false); got != (lastfm.Play{}) {
		t.Fatalf("episode: %+v, want the zero Play", got)
	}
	// Nor is playback routed to another device: that device scrobbles.
	if got := lastfmPlay(song, "", true, true, 5000, false); got != (lastfm.Play{}) {
		t.Fatalf("routed: %+v, want the zero Play", got)
	}
	// Nothing loaded.
	if got := lastfmPlay(deezer.Track{}, "", false, false, 0, false); got != (lastfm.Play{}) {
		t.Fatalf("no track: %+v, want the zero Play", got)
	}
}

func TestListeningOffBeforeLogin(t *testing.T) {
	if listening.Set(1, true) {
		t.Fatal("enabled sharing without a signed-in profile")
	}
}
