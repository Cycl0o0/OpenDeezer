package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
)

// #72: a queue track Deezer can't serve is skipped, so playback carries on
// with the next one instead of stopping.
func TestStreamFailedSkipsUnavailableTrack(t *testing.T) {
	m := interactionModel(screenList)
	ts := testTracks(3)
	m.q.Set(ts, 0)
	gone := fmt.Errorf("resolve: %w", deezer.ErrUnavailable)

	_, cmd := m.Update(streamFailedMsg{track: ts[0], err: gone})
	if cur, _ := m.q.Current(); cur.ID != "b" {
		t.Fatalf("after an unavailable track the queue is on %q, want b", cur.ID)
	}
	if cmd == nil {
		t.Fatal("skipping should start resolving the next track")
	}
	if !strings.Contains(m.status, "Track a") {
		t.Fatalf("status %q should name the skipped track", m.status)
	}

	// A stale failure (the user already picked another track) is ignored.
	_, _ = m.Update(streamFailedMsg{track: ts[0], err: gone})
	if cur, _ := m.q.Current(); cur.ID != "b" {
		t.Fatalf("a stale failure moved the queue to %q", cur.ID)
	}

	// The last track is unavailable too: stop there, nothing left to skip to.
	_, _ = m.Update(streamFailedMsg{seq: m.playSeq, track: ts[1], err: gone})
	_, cmd = m.Update(streamFailedMsg{seq: m.playSeq, track: ts[2], err: gone})
	if cur, _ := m.q.Current(); cur.ID != "c" || cmd != nil {
		t.Fatalf("end of queue: on %q with cmd %v, want to stay on c with nothing queued", cur.ID, cmd)
	}
	if m.skippedInRow != 0 {
		t.Fatalf("skippedInRow = %d after giving up, want it reset", m.skippedInRow)
	}
}

// A network failure isn't the track's fault: the queue must not race through
// every track; the error is shown instead.
func TestStreamFailedStopsOnOtherErrors(t *testing.T) {
	m := interactionModel(screenList)
	ts := testTracks(3)
	m.q.Set(ts, 0)
	_, _ = m.Update(streamFailedMsg{track: ts[0], err: errFake})
	if cur, _ := m.q.Current(); cur.ID != "a" {
		t.Fatalf("a non-availability error moved the queue to %q", cur.ID)
	}
	if !strings.Contains(m.status, "fake failure") {
		t.Fatalf("status %q should carry the error", m.status)
	}
}
