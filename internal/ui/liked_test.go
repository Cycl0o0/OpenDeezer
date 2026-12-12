package ui

import (
	"strings"
	"testing"
)

// #74: liked tracks carry a heart in track lists, the queue and the
// now-playing footer, and it follows the 'f' toggle.
func TestLikedTracksShowHeart(t *testing.T) {
	m := interactionModel(screenList)
	m.applyTheme(0) // installs the list delegate that draws the heart
	ts := testTracks(2)
	setTrackList(m, ts)
	m.likedIDs = map[string]bool{"b": true}

	view := m.list.View()
	if !strings.Contains(view, "Track b"+likedMark) {
		t.Fatalf("liked track b has no heart in the list:\n%s", view)
	}
	if strings.Contains(view, "Track a"+likedMark) {
		t.Fatalf("unliked track a shows a heart:\n%s", view)
	}

	keyRunes(m, 'f') // like the selected row, a
	if view := m.list.View(); !strings.Contains(view, "Track a"+likedMark) {
		t.Fatalf("the heart didn't follow the like toggle:\n%s", view)
	}

	m.q.Set(ts, 1)
	if q := m.queueView(10); !strings.Contains(q, "Track b"+likedMark) {
		t.Fatalf("queue view has no heart for liked track b:\n%s", q)
	}
	if m.likedSuffix("zzz") != "" || m.likedSuffix("") != "" {
		t.Fatal("likedSuffix marks a track that isn't liked")
	}
}
