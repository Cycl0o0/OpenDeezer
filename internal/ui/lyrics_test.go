package ui

import (
	"errors"
	"strings"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/control"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/i18n"
)

func TestLyricsFailureIsNotALoadingLine(t *testing.T) {
	m := interactionModel(screenLyrics)
	m.q.Set([]deezer.Track{{ID: "b", Name: "B"}}, 0)
	m.lyricsTrack = "b"
	m.lyricsGen = 2
	m.lyricsPhase = lyricsLoading

	stale, _ := m.Update(lyricsMsg{trackID: "a", gen: 1, err: errors.New("old")})
	got := stale.(*Model)
	if got.lyricsPhase != lyricsLoading {
		t.Fatal("a stale error replaced the track that is loading")
	}
	failed, _ := got.Update(lyricsMsg{trackID: "b", gen: 2, err: errors.New("down")})
	got = failed.(*Model)
	if got.lyricsPhase != lyricsFailed {
		t.Fatal("a failed fetch stayed on the loading phase")
	}
	if strings.Contains(got.status, "down") {
		t.Fatal("the raw engine error reached the status line")
	}
	if got.lyricsStatusLine() != i18n.T("(couldn't load lyrics)") {
		t.Fatalf("status line = %q", got.lyricsStatusLine())
	}
}

func TestOpenLyricsRefetchWhenTheTrackChanges(t *testing.T) {
	m := interactionModel(screenLyrics)
	m.lyricsTrack = "a"
	m.lyricsGen = 1
	m.lyricsPhase = lyricsReady
	m.lyrics = &deezer.Lyrics{Plain: "old"}
	if cmd := m.onTrackChanged(deezer.Track{ID: "b", Name: "B"}); cmd == nil {
		t.Fatal("lyrics that are open should request the new track")
	}
	if m.lyrics != nil || m.lyricsTrack != "b" || m.lyricsPhase != lyricsLoading || m.lyricsGen == 1 {
		t.Fatalf("track %q gen %d phase %v", m.lyricsTrack, m.lyricsGen, m.lyricsPhase)
	}

	m.screen = screenQueue
	m.lyricsPhase = lyricsReady
	m.lyrics = &deezer.Lyrics{Plain: "kept"}
	m.lyricsTrack = "b"
	gen := m.lyricsGen
	_ = m.onTrackChanged(deezer.Track{ID: "c", Name: "C"})
	if m.lyrics != nil || m.lyricsPhase != lyricsNone || m.lyricsTrack != "c" || m.lyricsGen == gen {
		t.Fatal("a track change off the lyrics screen should drop the old lines without loading")
	}
}

func TestRemoteSkipRefetchesOpenLyrics(t *testing.T) {
	m := interactionModel(screenLyrics)
	m.lyricsTrack = "a"
	m.lyricsGen = 1
	m.lyricsPhase = lyricsReady
	m.remoteState.Track = &control.Track{ID: "a", Title: "A"}
	updated, cmd := m.Update(remoteStateMsg{state: control.State{Track: &control.Track{ID: "b", Title: "B"}}})
	got := updated.(*Model)
	if cmd == nil || got.lyricsTrack != "b" || got.lyricsPhase != lyricsLoading || got.lyricsGen == 1 {
		t.Fatalf("track %q gen %d phase %v cmd %v", got.lyricsTrack, got.lyricsGen, got.lyricsPhase, cmd != nil)
	}
	late, _ := got.Update(lyricsMsg{trackID: "a", gen: 1, lyrics: &deezer.Lyrics{Plain: "stale"}})
	if late.(*Model).lyrics != nil {
		t.Fatal("a stale success painted the new track")
	}
}
