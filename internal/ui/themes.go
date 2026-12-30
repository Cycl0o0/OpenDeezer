package ui

import (
	"github.com/charmbracelet/bubbles/list"
	"github.com/charmbracelet/lipgloss"
)

// palette is a named color scheme for the TUI. Every color has a tone for light
// and one for dark terminals; lipgloss asks the terminal which it is.
type palette struct {
	name   string
	accent lipgloss.AdaptiveColor // titles, progress fill, now-playing
	dim    lipgloss.AdaptiveColor // secondary text
	empty  lipgloss.AdaptiveColor // progress remainder
	border lipgloss.AdaptiveColor // footer border
	status lipgloss.AdaptiveColor // status line
}

func adaptive(light, dark string) lipgloss.AdaptiveColor {
	return lipgloss.AdaptiveColor{Light: light, Dark: dark}
}

// palettes are cycled with the "t" key; the first is the default. The text
// colors (accent, dim, status) keep 4.5:1 on white and on dark gray, which
// TestPalettesAreReadable checks.
var palettes = []palette{
	{"deezer", adaptive("92", "141"), adaptive("241", "246"), adaptive("250", "239"), adaptive("250", "239"), adaptive("94", "220")},
	{"ocean", adaptive("25", "39"), adaptive("241", "246"), adaptive("250", "239"), adaptive("67", "24"), adaptive("24", "51")},
	{"sunset", adaptive("130", "208"), adaptive("241", "246"), adaptive("250", "239"), adaptive("166", "166"), adaptive("94", "214")},
	{"mono", adaptive("236", "252"), adaptive("241", "246"), adaptive("250", "239"), adaptive("250", "240"), adaptive("238", "250")},
	{"matrix", adaptive("28", "46"), adaptive("241", "246"), adaptive("250", "239"), adaptive("250", "239"), adaptive("22", "82")},
}

var themeIndex int

// The shared styles, set from the current palette.
var accent, dim, barFill, barEmpty, footerBox, statusSty lipgloss.Style

func init() { setStyles(palettes[0]) }

func setStyles(p palette) {
	accent = lipgloss.NewStyle().Foreground(p.accent).Bold(true)
	dim = lipgloss.NewStyle().Foreground(p.dim)
	barFill = lipgloss.NewStyle().Foreground(p.accent)
	barEmpty = lipgloss.NewStyle().Foreground(p.empty)
	footerBox = lipgloss.NewStyle().Border(lipgloss.NormalBorder(), true, false, false, false).
		BorderForeground(p.border)
	statusSty = lipgloss.NewStyle().Foreground(p.status)
}

// applyTheme restyles the shared style vars and the list delegate for palette i.
func (m *Model) applyTheme(i int) {
	if i < 0 || i >= len(palettes) {
		i = 0
	}
	themeIndex = i
	p := palettes[i]
	setStyles(p)

	d := list.NewDefaultDelegate()
	d.Styles.SelectedTitle = d.Styles.SelectedTitle.Foreground(p.accent).BorderForeground(p.accent)
	d.Styles.SelectedDesc = d.Styles.SelectedDesc.Foreground(p.dim).BorderForeground(p.accent)
	m.list.SetDelegate(likedDelegate{DefaultDelegate: d, liked: m.isLiked})
}

// applyThemeByName applies a saved theme name (no-op fallback to default).
func (m *Model) applyThemeByName(name string) {
	for i, p := range palettes {
		if p.name == name {
			m.applyTheme(i)
			return
		}
	}
	m.applyTheme(0)
}

// cycleTheme advances to the next palette, persists it, and returns its name.
func (m *Model) cycleTheme() string {
	next := (themeIndex + 1) % len(palettes)
	m.applyTheme(next)
	name := palettes[next].name
	_ = SaveTheme(name)
	return name
}
