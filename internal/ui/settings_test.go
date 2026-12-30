package ui

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/audio"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/control"
	tea "github.com/charmbracelet/bubbletea"
)

func settingsModel(t *testing.T) *Model {
	t.Helper()
	m := pagesModel()
	m.player = &audio.Player{}
	openHomeRow(t, m, actSettings)
	if m.list.Title != "Settings" {
		t.Fatalf("Settings opens %q", m.list.Title)
	}
	return m
}

// savesEqualizer gives the test its own settings and lets it end once the
// equalizer is saved as wanted. The player saves half a second late, into the
// settings of whichever test runs by then.
func savesEqualizer(t *testing.T, want func(config.EQ) bool) {
	t.Helper()
	config.SetBaseDir(t.TempDir())
	t.Cleanup(func() {
		defer config.SetBaseDir("")
		for range 200 {
			if eq, ok := config.LoadEQ(); ok && want(eq) {
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Error("the equalizer is not saved")
	})
}

func typeKey(m *Model, s string) {
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)})
}

func TestSettingsRowsDoWhatTheirShortcutDoes(t *testing.T) {
	savesEqualizer(t, func(eq config.EQ) bool { return eq.Mono })
	m := settingsModel(t)
	for _, c := range []struct{ key, before, after string }{
		{"h", "Audio quality: Normal (MP3 128)", "Audio quality: High (MP3 320)"},
		{"M", "Mono downmix off", "Mono downmix on"},
		{"R", "ReplayGain off", "ReplayGain on (loudness normalization)"},
		{"ctrl+g", "Gapless off", "Gapless on"},
		{"x", "Crossfade off", "Crossfade 3s"},
		{"T", "Sleep timer off", "Sleep: pausing in 15 min"},
	} {
		selectRow(t, m, func(r row) bool { return r.key == c.key })
		if got := selected(t, m).title; got != c.before {
			t.Errorf("%s: starts as %q, want %q", c.key, got, c.before)
		}
		_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		if r := selected(t, m); r.key != c.key || r.title != c.after {
			t.Errorf("%s: enter shows %q (%s), want %q", c.key, r.title, r.key, c.after)
		}
	}
	if LoadQuality() != 1 || !LoadReplayGain() || !LoadGapless() || LoadCrossfadeMS() != 3000 {
		t.Error("a setting was not saved")
	}
	// The shortcut itself updates the page too.
	selectRow(t, m, func(r row) bool { return r.key == "x" })
	typeKey(m, "x")
	if got := selected(t, m).title; got != "Crossfade 6s" {
		t.Errorf("after x: %q", got)
	}
}

func TestStreamCacheSizeIsSaved(t *testing.T) {
	if err := config.SaveMedia(config.Media{MediaCacheMB: 300}); err != nil {
		t.Fatal(err)
	}
	m := settingsModel(t)
	selectRow(t, m, func(r row) bool { return r.action == actCacheSize })
	for _, want := range []int{512, 1024, 2048, 4096, 0, 256} {
		_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		if got := config.LoadMedia().MediaCacheMB; got != want {
			t.Fatalf("cache = %d MB, want %d", got, want)
		}
	}
	if got := selected(t, m).title; got != "Stream cache: 256 MB" {
		t.Errorf("the row says %q", got)
	}
}

func TestEqualizerBands(t *testing.T) {
	savesEqualizer(t, func(eq config.EQ) bool { return eq.Enabled && eq.PreampDB == -1 && eq.Preset == "custom" })
	m := settingsModel(t)
	selectRow(t, m, func(r row) bool { return r.action == actEqualizer })
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if n := len(m.list.Items()); n != 13 {
		t.Fatalf("%d rows, want on/off, preset, preamp and ten bands", n)
	}
	selectRow(t, m, func(r row) bool { return r.action == actEQBand && r.band == 1 })
	for range 14 {
		_, _ = m.Update(tea.KeyMsg{Type: tea.KeyRight})
	}
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyLeft})
	if g := m.player.EQGains()[1]; g != 11 || m.player.EQPreset() != "custom" {
		t.Errorf("gain %v, preset %q; want 11 (12 at most, then one less) and custom", g, m.player.EQPreset())
	}
	if r := selected(t, m); r.title != "63 Hz · +11.0 dB" || strings.Index(r.desc, "●") != 23*len("─") {
		t.Errorf("row %q, %q", r.title, r.desc)
	}
	if !strings.Contains(m.status, "E to enable") {
		t.Errorf("nothing says that the equalizer is off: %q", m.status)
	}
	selectRow(t, m, func(r row) bool { return r.action == actEQBand && r.band == -1 })
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyLeft})
	if db := m.player.EQPreampDB(); db != -1 {
		t.Errorf("preamp %v, want -1", db)
	}
	typeKey(m, "E")

	// Back to the settings, which show the change, then home.
	typeKey(m, ",")
	if r := selected(t, m); m.list.Title != "Settings" || r.title != "Equalizer on (custom)" {
		t.Errorf("back on %q, row %q", m.list.Title, r.title)
	}
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.screen != screenMenu {
		t.Errorf("esc from the settings: screen %v, want home", m.screen)
	}
}

func TestDownloadFolderFromTheSettings(t *testing.T) {
	t.Setenv("OPENDEEZER_DOWNLOAD_DIR", "")
	m := settingsModel(t)
	enter := func(dir string) {
		selectRow(t, m, func(r row) bool { return r.action == actDownloadDir })
		_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		m.search.SetValue(dir)
		_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	}
	m.search.CharLimit = 120 // as at startup
	dir := filepath.Join(t.TempDir(), strings.Repeat("long", 40))
	enter(dir)
	press(m, tea.KeyEnter)
	press(m, tea.KeyEnter) // saved again as it was
	if r := selected(t, m); m.screen != screenList || r.desc != dir || config.LoadDownloadDir() != dir {
		t.Errorf("screen %v, row %q, saved %q; want %q", m.screen, r.desc, config.LoadDownloadDir(), dir)
	}
	enter("content://somewhere")
	if m.screen != screenDownloadDir || m.status == "" || config.LoadDownloadDir() != dir {
		t.Errorf("a URI is not refused: screen %v, status %q", m.screen, m.status)
	}
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	enter("")
	if got := selected(t, m).desc; got != config.DefaultDownloadDir() {
		t.Errorf("empty gives %q, want the usual folder", got)
	}
}

func TestPodcastSpeedKey(t *testing.T) {
	config.SetBaseDir(t.TempDir())
	t.Cleanup(func() { config.SetBaseDir("") })
	m := settingsModel(t)
	for _, want := range []float64{1.25, 1.5, 1.75, 2, 0.5, 0.75, 1} {
		m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("S")})
		if got := m.player.EpisodeSpeed(); got != want {
			t.Fatalf("got %v, want %v", got, want)
		}
		if saved, ok := config.LoadEpisodeSpeed(); !ok || saved != want || m.status != "Podcast speed: "+speedText(want) {
			t.Fatal(saved, ok, m.status)
		}
	}
	if m.times() != "0:00 / 0:00" {
		t.Error("the speed shows without an episode:", m.times())
	}
}

func TestControlHearsASpeed(t *testing.T) {
	a := &control.State{State: "playing", PositionMS: 1000}
	if b := *a; controlStateChanged(a, &b) {
		t.Error("nothing changed")
	}
	if b := (control.State{State: "playing", PositionMS: 1000, Speed: 1.5}); !controlStateChanged(a, &b) {
		t.Error("a new speed was missed")
	}
	a.Speed = 2
	for ms, want := range map[int64]bool{3000: false, 6000: false, 8000: true, 500: true} {
		if b := (control.State{State: "playing", PositionMS: ms, Speed: 2}); controlStateChanged(a, &b) != want {
			t.Errorf("to %d ms: want %v", ms, want)
		}
	}
}
