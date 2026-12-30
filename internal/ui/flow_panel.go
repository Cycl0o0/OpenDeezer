package ui

import (
	"context"
	"strings"
	"time"
	"unicode"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/i18n"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// Keep the initiating mix and selected row together while the list is covered.
// A late reply cannot supply permission for a replacement panel.
type flowPanel struct {
	source                  *deezer.FlowSession
	tuner                   *deezer.FlowTuner
	trackID, title          string
	ban, asking, busy, done bool
	offset, maxOffset       int
	lines                   []string
	resettable              bool
}

type flowPanelMsg struct {
	panel    *flowPanel
	settings deezer.FlowSettings
	write    bool
	err      error
}

func (m *Model) flowSelection() (row, bool) {
	if m.screen != screenList || m.browseFlow == nil || !m.browseFlow.Current() {
		return row{}, false
	}
	it, ok := m.list.SelectedItem().(row)
	return it, ok
}

func (m *Model) openFlowPanel(key string) tea.Cmd {
	it, ok := m.flowSelection()
	if !ok || m.loading || m.flowPanel != nil {
		return nil
	}
	p := &flowPanel{source: m.browseFlow, title: strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, it.title)}
	if key == "v" && it.tuner != nil {
		p.tuner = it.tuner
		p.busy = true
		m.flowPanel = p
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			settings, err := p.tuner.Settings(ctx)
			return flowPanelMsg{panel: p, settings: settings, err: err}
		}
	}
	if (key == "b" || key == "B") && it.kind == rowTrack && m.findInBrowse(it.track.ID) >= 0 {
		p.trackID, p.ban, p.asking = it.track.ID, key == "b", true
		m.flowPanel = p
	}
	return nil
}

func (m *Model) flowPanelKey(key string) tea.Cmd {
	p := m.flowPanel
	it, ok := m.flowSelection()
	if !ok || p.source != m.browseFlow || (p.tuner != nil && it.tuner != p.tuner) ||
		(p.tuner == nil && (it.kind != rowTrack || it.track.ID != p.trackID)) {
		m.flowPanel = nil
		return nil
	}
	if p.busy && p.asking {
		// A submitted write cannot be cancelled by closing the prompt.
		return nil
	}
	if key == "esc" || key == "backspace" || key == "n" || key == "N" {
		m.flowPanel = nil
		return nil
	}
	if p.busy || p.done {
		return nil
	}
	if p.asking {
		if (key != "y" && key != "Y") || lipgloss.Height(m.flowQuestion()) > availableBodyHeight(m.height, m.footer()) {
			return nil
		}
		p.busy = true
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			var err error
			if p.tuner != nil {
				err = p.tuner.Reset(ctx)
			} else {
				err = p.source.SetTrackBanned(ctx, p.trackID, p.ban)
			}
			return flowPanelMsg{panel: p, write: true, err: err}
		}
	}
	switch key {
	case "r":
		if p.resettable {
			p.asking = true
		}
	case "down", "j":
		p.offset = min(p.maxOffset, p.offset+1)
	case "up", "k":
		p.offset = max(0, p.offset-1)
	case "pgdown":
		p.offset = min(p.maxOffset, p.offset+max(1, m.height/2))
	case "pgup":
		p.offset = max(0, p.offset-max(1, m.height/2))
	case "home", "g":
		p.offset = 0
	case "end", "G":
		p.offset = p.maxOffset
	}
	return nil
}

func (m *Model) finishFlowPanel(msg flowPanelMsg) {
	p := msg.panel
	if p == nil || p != m.flowPanel || !p.busy {
		return
	}
	if m.screen != screenList || p.source != m.browseFlow || !p.source.Current() {
		m.flowPanel = nil
		return
	}
	p.busy, p.asking = false, false
	if msg.write {
		p.done = true
		p.resettable = false
		p.lines = []string{i18n.T("Flow preferences saved.")}
		if msg.err != nil {
			p.lines = []string{i18n.T("Could not confirm the Flow change.")}
		}
		return
	}
	if msg.err != nil {
		p.lines = []string{i18n.T("Could not load Flow settings.")}
		return
	}
	if !msg.settings.Customizable {
		p.lines = []string{i18n.T("This mix has no adjustable groups.")}
		return
	}
	add := func(label string, groups []deezer.FlowCluster) {
		p.lines = append(p.lines, accent.Render(label))
		if len(groups) == 0 {
			p.lines = append(p.lines, i18n.T("Nothing here yet"))
		}
		for _, group := range groups {
			name := group.Title
			if !group.Enabled {
				name += " · " + i18n.T("off")
			}
			if group.Edited {
				p.resettable = true
				name += " · " + i18n.T("Edited")
			}
			p.lines = append(p.lines, name)
		}
	}
	add(i18n.T("Used by Flow"), msg.settings.Considered)
	add(i18n.T("Outside this mix"), msg.settings.Excluded)
}

func (m *Model) flowPanelView(rows int) string {
	p := m.flowPanel
	if !p.source.Current() || m.browseFlow != p.source {
		return ""
	}
	lines := p.lines
	hint := "esc " + i18n.T("Back")
	switch {
	case p.busy:
		lines = []string{i18n.T("Loading…")}
		if p.asking {
			lines = []string{i18n.T("Saving…")}
			hint = ""
		}
	case p.asking:
		return lipgloss.NewStyle().MaxHeight(rows).Render(m.flowQuestion())
	case p.resettable && !p.done:
		hint = i18n.T("r reset groups · ↑/↓ scroll · esc back")
	}
	visible := max(1, rows-2)
	p.maxOffset = max(0, len(lines)-visible)
	start := min(p.offset, p.maxOffset)
	out := []string{accent.Render(p.title)}
	out = append(out, lines[start:min(start+visible, len(lines))]...)
	out = append(out, dim.Render(hint))
	return lipgloss.NewStyle().MaxWidth(max(1, m.width)).MaxHeight(rows).Render(strings.Join(out, "\n"))
}

// Wrap the full question before accepting approval. Reserve one line for
// the selected track or mix, even if its display name is unusually long.
func (m *Model) flowQuestion() string {
	p := m.flowPanel
	question := i18n.T("Block this track from recommendations?")
	if p.tuner != nil {
		question = i18n.T("Reset all group changes for this mix?")
	} else if !p.ban {
		question = i18n.T("Allow this track in recommendations again?")
	}
	width := max(1, m.width)
	label := lipgloss.NewStyle().MaxWidth(width).MaxHeight(1).Render(p.title)
	return accent.Render(label) + "\n" + lipgloss.NewStyle().Width(width).Render(question+"  y / n")
}
