package ui

import (
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/audio"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/charmbracelet/lipgloss"
)

// ansi256 returns the red, green and blue of an xterm palette entry from 16 up.
// The first 16 are whatever the user's terminal says, so palettes avoid them.
func ansi256(t *testing.T, code string) [3]float64 {
	t.Helper()
	n, err := strconv.Atoi(code)
	if err != nil || n < 16 || n > 255 {
		t.Fatalf("color %q is not an xterm palette entry from 16 to 255", code)
	}
	if n >= 232 {
		g := float64(8 + 10*(n-232))
		return [3]float64{g, g, g}
	}
	steps := [6]float64{0, 95, 135, 175, 215, 255}
	n -= 16
	return [3]float64{steps[n/36], steps[n/6%6], steps[n%6]}
}

func luminance(rgb [3]float64) float64 {
	weights := [3]float64{0.2126, 0.7152, 0.0722}
	sum := 0.0
	for i, c := range rgb {
		c /= 255
		if c <= 0.03928 {
			c /= 12.92
		} else {
			c = math.Pow((c+0.055)/1.055, 2.4)
		}
		sum += weights[i] * c
	}
	return sum
}

func contrast(a, b [3]float64) float64 {
	x, y := luminance(a), luminance(b)
	return (math.Max(x, y) + 0.05) / (math.Min(x, y) + 0.05)
}

func TestPalettesAreReadable(t *testing.T) {
	white, dark := [3]float64{255, 255, 255}, [3]float64{30, 30, 30}
	for _, p := range palettes {
		for role, c := range map[string]lipgloss.AdaptiveColor{
			"accent": p.accent, "dim": p.dim, "status": p.status,
		} {
			if got := contrast(ansi256(t, c.Light), white); got < 4.5 {
				t.Errorf("%s: light %s has contrast %.2f, want 4.5", p.name, role, got)
			}
			if got := contrast(ansi256(t, c.Dark), dark); got < 4.5 {
				t.Errorf("%s: dark %s has contrast %.2f, want 4.5", p.name, role, got)
			}
		}
	}
}

// The tests run without a terminal, so nothing below carries color: what they
// tell apart, a reader who cannot see the colors tells apart too.

func TestProgressBarReadsWithoutColor(t *testing.T) {
	m := interactionModel(screenList)
	m.player = &audio.Player{} // idle: nothing played yet
	if bar := m.progressBar(); strings.Contains(bar, "━") || !strings.Contains(bar, "─") {
		t.Errorf("nothing played, but the bar is %q", bar)
	}
}

func TestQueueShowsCursorAndPlayingTrackTogether(t *testing.T) {
	m := interactionModel(screenQueue)
	m.q.Set(testTracks(3), 1)
	for _, tt := range []struct {
		cursor int
		want   []string
	}{
		{0, []string{"›   1. Track a", " ▶  2. Track b"}},
		{1, []string{"›▶  2. Track b"}},
	} {
		m.queueSel = tt.cursor
		view := m.queueView(10)
		for _, want := range tt.want {
			if !strings.Contains(view, want) {
				t.Errorf("cursor on %d: no %q in\n%s", tt.cursor, want, view)
			}
		}
	}
}

func TestActiveLyricReadsWithoutColor(t *testing.T) {
	m := interactionModel(screenLyrics)
	m.player = &audio.Player{} // position 0
	m.q.Set(testTracks(1), 0)
	m.lyrics = &deezer.Lyrics{Synced: []deezer.LyricLine{{TimeMS: 0, Text: "one"}, {TimeMS: 5000, Text: "two"}}}
	view := m.lyricsView(10)
	if !strings.Contains(view, "▸ one") || !strings.Contains(view, "  two") || strings.Contains(view, "▸ two") {
		t.Errorf("the active line is not marked:\n%s", view)
	}
}
