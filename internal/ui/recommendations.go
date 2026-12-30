package ui

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/i18n"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type recommendationPanel struct {
	source               *deezer.FlowSession
	tab                  deezer.RecommendationTab
	page                 deezer.RecommendationPage
	index                int
	busy, asking, failed bool
	notice               string
	seen                 map[string]bool
}

type recommendationMsg struct {
	panel *recommendationPanel
	page  deezer.RecommendationPage
	write bool
	err   error
}

func (m *Model) openRecommendations() tea.Cmd {
	if m.loading || m.client == nil {
		return nil
	}
	return m.readRecommendations(m.client.NewFlowSession(), deezer.IncludedArtists, "", nil, "")
}

// Every read replaces the panel, so a reply for a closed tab cannot replace
// the current selection even if the listener has returned to the same tab.
func (m *Model) readRecommendations(source *deezer.FlowSession, tab deezer.RecommendationTab, cursor string, seen map[string]bool, notice string) tea.Cmd {
	if seen == nil {
		seen = make(map[string]bool)
	}
	seen[cursor] = true
	p := &recommendationPanel{source: source, tab: tab, busy: true, seen: seen, notice: notice}
	m.recommendations = p
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		page, err := source.Recommendations(ctx, tab, cursor)
		return recommendationMsg{panel: p, page: page, err: err}
	}
}

func (m *Model) finishRecommendation(msg recommendationMsg) tea.Cmd {
	p := msg.panel
	if p == nil || p != m.recommendations || !p.busy {
		return nil
	}
	if m.screen != screenMenu || !p.source.Current() {
		m.recommendations = nil
		return nil
	}
	if msg.write {
		notice := i18n.T("Recommendation settings saved.")
		if msg.err != nil {
			notice = i18n.T("Change unconfirmed. Check the list again.")
		}
		return m.readRecommendations(p.source, p.tab, "", nil, notice)
	}
	p.busy = false
	p.failed = msg.err != nil || msg.page.Next != "" && p.seen[msg.page.Next]
	if !p.failed {
		p.page = msg.page
	}
	return nil
}

func (m *Model) recommendationKey(key string) tea.Cmd {
	p := m.recommendations
	if !p.source.Current() {
		m.recommendations = nil
		return nil
	}
	if p.asking {
		if p.busy {
			return nil
		}
		switch key {
		case "n", "esc":
			p.asking = false
		case "y":
			item := p.page.Items[p.index]
			ban, ok := p.page.ChangeFor(p.tab, item.ID)
			if !ok || lipgloss.Height(m.recommendationQuestion()) > availableBodyHeight(m.height, m.footer()) {
				return nil
			}
			p.busy = true
			return func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				var err error
				if p.tab == deezer.ExcludedTracks {
					err = p.source.SetTrackBanned(ctx, item.ID, ban)
				} else {
					err = p.source.SetArtistBanned(ctx, item.ID, ban)
				}
				return recommendationMsg{panel: p, write: true, err: err}
			}
		}
		return nil
	}
	switch key {
	case "esc", "backspace":
		m.recommendations = nil
	case "tab", "right", "shift+tab", "left":
		step := 1
		if key == "left" || key == "shift+tab" {
			step = 2
		}
		return m.readRecommendations(p.source, (p.tab+deezer.RecommendationTab(step))%3, "", nil, "")
	case "r":
		if !p.busy {
			return m.readRecommendations(p.source, p.tab, "", nil, "")
		}
	case "up", "k":
		p.index = max(0, p.index-1)
	case "down", "j":
		last := len(p.page.Items) - 1
		if p.page.Next != "" {
			last++
		}
		p.index = min(p.index+1, max(0, last))
	case "enter":
		if p.busy || p.failed {
			return nil
		}
		if p.index == len(p.page.Items) {
			if p.page.Next != "" {
				return m.readRecommendations(p.source, p.tab, p.page.Next, p.seen, "")
			}
		} else if p.actionable(p.page.Items[p.index]) {
			p.asking = true
		}
	}
	return nil
}

func recommendationLabel(item deezer.RecommendationItem) string {
	parts := []string{item.Name}
	for _, v := range []string{item.Artist, item.Album, item.FavoritedAt} {
		if v != "" {
			parts = append(parts, v)
		}
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.Join(parts, " · "))
}

func (p *recommendationPanel) actionable(item deezer.RecommendationItem) bool {
	_, ok := p.page.ChangeFor(p.tab, item.ID)
	return ok
}

func (m *Model) recommendationQuestion() string {
	p := m.recommendations
	item := p.page.Items[p.index]
	question := i18n.T("Block this artist from recommendations?")
	if p.tab == deezer.ExcludedTracks {
		question = i18n.T("Allow this track in recommendations again?")
	} else if *item.Banned {
		question = i18n.T("Allow this artist in recommendations again?")
	}

	width := max(1, m.width)
	return lipgloss.NewStyle().Width(width).Render(accent.Render(recommendationLabel(item)) + "\n" + question + "  y / n")
}

func (m *Model) recommendationsView(rows int) string {
	p := m.recommendations
	if !p.source.Current() {
		return ""
	}
	width := max(1, m.width)
	style := lipgloss.NewStyle().MaxWidth(width).MaxHeight(max(1, rows))
	if p.asking {
		item := p.page.Items[p.index]
		label := recommendationLabel(item)
		if p.busy {
			return style.Render(label + "\n" + i18n.T("Saving…"))
		}
		return style.Render(m.recommendationQuestion())

	}
	tabs := []string{i18n.T("Included artists"), i18n.T("Excluded artists"), i18n.T("Excluded tracks")}
	heading := tabs[p.tab]
	if p.page.EstimatedCount != nil {
		heading += fmt.Sprintf("  ≈%d", *p.page.EstimatedCount)
	}
	lines := []string{accent.Render(heading)}
	if p.notice != "" {
		lines = append(lines, p.notice)
	}
	hint := i18n.T("tab switch · ↑/↓ select · enter review · r reload · esc back")
	switch {
	case p.busy:
		lines = append(lines, i18n.T("Loading…"))
	case p.failed:
		lines = append(lines, i18n.T("Could not load recommendations."))
	case len(p.page.Items) == 0 && p.page.Next == "":
		lines = append(lines, i18n.T("Nothing here yet"))
	default:
		count := len(p.page.Items)
		if p.page.Next != "" {
			count++
		}
		visible := max(1, rows-len(lines)-1)
		start := max(0, p.index-visible+1)
		for i := start; i < min(count, start+visible); i++ {
			label := i18n.T("Load more")
			if i < len(p.page.Items) {
				item := p.page.Items[i]
				label = recommendationLabel(item)
				if !p.actionable(item) {
					label += " · ?"
				} else if *item.Banned {
					label += " · " + i18n.T("Excluded")
				}
			}
			if i == p.index {
				label = accent.Render("> " + label)
			} else {
				label = "  " + label
			}
			lines = append(lines, lipgloss.NewStyle().MaxWidth(width).MaxHeight(1).Render(label))
		}
	}
	return style.Render(strings.Join(append(lines, dim.Render(hint)), "\n"))
}
