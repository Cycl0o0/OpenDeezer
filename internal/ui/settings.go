package ui

import (
	"fmt"
	"math"
	"strings"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/i18n"
	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"
)

// Keys of the two pages, which are redrawn after every key press.
const (
	settingsPage  = "settings"
	equalizerPage = "equalizer"
)

// cacheSizes are the offered sizes of the stream cache, in MB (0 = off).
var cacheSizes = []int{0, 256, 512, 1024, 2048, 4096}

func (m *Model) openSettings() {
	if m.screen == screenList && m.pageKey == equalizerPage {
		m.back() // it was opened from the settings
		return
	}
	m.openPage(page{title: i18n.T("Settings"), key: settingsPage, items: m.settingsRows()})
}

// settingsRows lists every setting with its value. Each has a shortcut that works
// on all pages too, so a row says which one and enter does the same.
func (m *Model) settingsRows() []list.Item {
	setting := func(title, desc, key string) row {
		return row{kind: rowMenu, action: actKey, title: title, desc: key + " · " + i18n.T(desc), key: key}
	}
	either := func(on bool, yes, no string) string {
		if on {
			return i18n.T(yes)
		}
		return i18n.T(no)
	}
	p := m.player
	quality := []string{"Audio quality: Normal (MP3 128)", "Audio quality: High (MP3 320)", "Audio quality: HiFi (FLAC)"}
	crossfade := i18n.T("Crossfade off")
	if ms := p.CrossfadeMS(); ms > 0 {
		crossfade = i18n.Tf("Crossfade %ds", ms/1000)
	}
	cache := i18n.T("Stream cache off")
	if mb := config.LoadMedia().MediaCacheMB; mb > 0 {
		cache = i18n.Tf("Stream cache: %d MB", mb)
	}
	items := []list.Item{
		sectionRow(i18n.T("Sound")),
		setting(i18n.T(quality[min(max(0, m.client.Quality()), 2)]), "cycle quality (Normal → High → HiFi)", "h"),
		row{kind: rowMenu, action: actEqualizer, title: m.equalizerState(), desc: i18n.T("ten bands, presets and preamp")},
		setting(either(p.MonoDownmix(), "Mono downmix on", "Mono downmix off"), "toggle mono downmix", "M"),
		setting(either(p.ReplayGain(), "ReplayGain on (loudness normalization)", "ReplayGain off"), "toggle ReplayGain (loudness normalization)", "R"),
		setting(either(p.Gapless(), "Gapless on", "Gapless off"), "toggle gapless", "ctrl+g"),
		setting(crossfade, "cycle crossfade (off/3/6/12s)", "x"),
		setting(i18n.Tf("Podcast speed: %s", speedText(p.EpisodeSpeed())), "cycle the speed of podcast episodes (0.5× to 2×)", "S"),
		setting(i18n.T("Output device"), "choose output device", "d"),
		sectionRow(i18n.T("Other")),
		setting(sleepStatus(p), "sleep timer (off → 15/30/45/60m → end of track)", "T"),
		setting(i18n.Tf("Theme: %s", palettes[themeIndex].name), "cycle theme", "t"),
		row{kind: rowMenu, action: actDownloadDir, title: i18n.T("Download folder"), desc: config.LoadDownloadDir()},
		row{kind: rowMenu, action: actCacheSize, title: cache, desc: i18n.T("keeps streamed songs on disk; a new size applies at the next start")},
	}
	if !m.acct.Premium {
		items = append(items, setting(either(m.client.AdsDisabled(),
			"Ads off — plays no longer reported (at your own risk: breaks Deezer's terms, denies artists their play count)",
			"Ads on — plays reported to Deezer (supports artists)"), "toggle ads / play-reporting (free accounts)", "A"))
	}
	return items
}

func (m *Model) equalizerState() string {
	if m.player.EQEnabled() {
		return i18n.Tf("Equalizer on (%s)", m.player.EQPreset())
	}
	return i18n.T("Equalizer off")
}

func (m *Model) equalizerRows() []list.Item {
	p := m.player
	band := func(name string, i int, db float64) row {
		gain := "0 dB"
		if db != 0 {
			gain = fmt.Sprintf("%+.1f dB", db)
		}
		return row{kind: rowMenu, action: actEQBand, band: i, title: name + " · " + gain, desc: bandLine(db)}
	}
	items := []list.Item{
		row{kind: rowMenu, action: actKey, key: "E", title: m.equalizerState(), desc: "E · " + i18n.T("← and → change the selected band")},
		row{kind: rowMenu, action: actKey, key: "ctrl+e", title: i18n.Tf("EQ preset: %s", p.EQPreset()), desc: "ctrl+e · " + i18n.T("next preset; flat resets the bands")},
		band(i18n.T("Preamp"), -1, p.EQPreampDB()),
	}
	gains := p.EQGains()
	for i, hz := range p.EQBands() {
		name := fmt.Sprintf("%g Hz", hz)
		if hz >= 1000 {
			name = fmt.Sprintf("%g kHz", hz/1000)
		}
		items = append(items, band(name, i, gains[i]))
	}
	return items
}

// bandLine draws a gain between -12 and +12 dB, one step per dB.
func bandLine(db float64) string {
	at := min(max(0, int(math.Round(db))+12), 24)
	return strings.Repeat("─", at) + "●" + strings.Repeat("─", 24-at)
}

// changeBand moves the selected band of the equalizer page by db. It reports
// false elsewhere, where ← and → seek.
func (m *Model) changeBand(db float64) bool {
	it, ok := m.list.SelectedItem().(row)
	if !ok || it.action != actEQBand || m.screen != screenList || m.pageKey != equalizerPage {
		return false
	}
	if it.band < 0 {
		m.player.SetEQPreamp(m.player.EQPreampDB() + db)
	} else {
		_ = m.player.SetEQGain(it.band, m.player.EQGains()[it.band]+db)
	}
	m.status = ""
	if !m.player.EQEnabled() {
		m.status = i18n.Tf("EQ preset: %s (equalizer off — E to enable)", m.player.EQPreset())
	}
	return true
}

// pressSetting does what the shortcut of a row does.
func (m *Model) pressSetting(key string) (tea.Model, tea.Cmd) {
	msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)}
	switch key {
	case "ctrl+g":
		msg = tea.KeyMsg{Type: tea.KeyCtrlG}
	case "ctrl+e":
		msg = tea.KeyMsg{Type: tea.KeyCtrlE}
	}
	_, cmd := m.handleKey(msg)
	return m, tea.Batch(cmd, m.refreshSettings())
}

func (m *Model) nextCacheSize() {
	media := config.LoadMedia()
	next := cacheSizes[0]
	for _, mb := range cacheSizes {
		if mb > media.MediaCacheMB { // also from a size written by hand
			next = mb
			break
		}
	}
	media.MediaCacheMB = next
	if err := config.SaveMedia(media); err != nil {
		m.status = i18n.Tf("Error: %s", err)
	}
}

func (m *Model) askDownloadDir() {
	m.search.CharLimit = 0 // a path may be longer than a search
	m.search.SetValue(config.LoadDownloadDir())
	m.search.Focus()
	m.screen = screenDownloadDir
	m.status = ""
}

// saveDownloadDir keeps the prompt open when dir is not a folder path.
func (m *Model) saveDownloadDir(dir string) tea.Cmd {
	if err := config.SaveDownloadDir(dir); err != nil {
		m.status = i18n.Tf("Error: %s", i18n.T(err.Error()))
		return nil
	}
	m.search.Blur()
	m.screen, m.status = screenList, ""
	return m.refreshSettings()
}

// refreshSettings shows the new values after a key or a click.
func (m *Model) refreshSettings() tea.Cmd {
	if m.screen != screenList || m.list.SettingFilter() {
		return nil
	}
	var items []list.Item
	switch m.pageKey {
	case settingsPage:
		items = m.settingsRows()
	case equalizerPage:
		items = m.equalizerRows()
	default:
		return nil
	}
	at := m.list.Index()
	cmd := m.list.SetItems(items)
	m.list.Select(at)
	return cmd
}
