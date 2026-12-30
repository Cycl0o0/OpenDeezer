package ui

import (
	"slices"

	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/i18n"
	odlog "github.com/Cycl0o0/OpenDeezer/v4/internal/log"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/recent"
)

// searchPageMsg carries the first results of every type.
type searchPageMsg struct {
	query string
	page  *deezer.SearchPage
}

// searchMoreMsg carries the results that take the place of the row from.
type searchMoreMsg struct {
	from row
	page *deezer.SearchPage
}

// resultSection returns the results of one type under their header.
func resultSection(kind string, p *deezer.SearchPage) []list.Item {
	switch kind {
	case deezer.KindTrack:
		return section(i18n.T("Tracks"), p.Tracks, trackRow)
	case deezer.KindArtist:
		return section(i18n.T("Artists"), p.Artists, artistRow)
	case deezer.KindAlbum:
		return section(i18n.T("Albums"), p.Albums, albumRow)
	case deezer.KindPlaylist:
		return section(i18n.T("Playlists"), p.Playlists, playlistRow)
	default:
		return section(i18n.T("Podcasts"), p.Podcasts, podcastRow)
	}
}

func searchPage(msg searchPageMsg) page {
	var items []list.Item
	for _, kind := range []string{deezer.KindTrack, deezer.KindArtist, deezer.KindAlbum, deezer.KindPlaylist, deezer.KindPodcast} {
		items = append(items, resultSection(kind, msg.page)...)
		if next, ok := msg.page.Next[kind]; ok {
			items = append(items, row{kind: rowMenu, action: actSearchAll, title: i18n.T("Show all"), key: kind, query: msg.query, next: next})
		}
	}
	if len(items) == 0 {
		items = []list.Item{row{kind: rowInfo, title: i18n.T("Nothing found.")}}
	}
	return page{title: i18n.Tf("Search: %s", msg.query), items: items, browse: msg.page.Tracks}
}

// openAllResults opens a page with the results of one type: those above the
// "Show all" row r at once, and the next ones when they arrive.
func (m *Model) openAllResults(r row) tea.Cmd {
	items := m.list.Items()
	end := slices.IndexFunc(items, func(it list.Item) bool { return it.(row).sameResults(r) })
	start := end
	for start > 0 && items[start].(row).kind != rowSection {
		start--
	}
	more := r
	more.action, more.title = actSearchMore, i18n.T("More results")
	p := page{title: m.list.Title, key: "all " + r.key, items: append(slices.Clone(items[start:end]), more)}
	if r.key == deezer.KindTrack {
		p.browse = m.browse
	}
	m.openPage(p)
	return m.searchMoreCmd(more)
}

func (m *Model) searchMoreCmd(from row) tea.Cmd {
	m.status = i18n.T("Loading…")
	m.loading = true
	return m.forListener(func() tea.Msg {
		p, err := m.client.SearchMore(from.query, from.key, from.next)
		if err != nil {
			return errMsg{err}
		}
		return searchMoreMsg{from: from, page: p}
	})
}

// showMoreResults puts results on the page that asked for them, whether it shows
// or lies below another one. When it was left they are dropped.
func (m *Model) showMoreResults(msg searchMoreMsg) tea.Cmd {
	m.loading = false
	m.status = ""
	for i := range m.trail {
		msg.addTo(&m.trail[i].items, &m.trail[i].browse)
	}
	if m.devSavedItems != nil { // a picker has borrowed the list
		msg.addTo(&m.devSavedItems, &m.browse)
		return nil
	}
	if items := m.list.Items(); msg.addTo(&items, &m.browse) {
		return m.list.SetItems(items)
	}
	return nil
}

// addTo replaces the "More results" row at the end of items with the new results,
// followed by such a row if there are still more. Deezer's pages overlap, so the
// ones already listed are left out. A list without that row stays as it is.
func (msg searchMoreMsg) addTo(rows *[]list.Item, tracks *[]deezer.Track) bool {
	last := len(*rows) - 1
	if last < 0 || !(*rows)[last].(row).sameResults(msg.from) {
		return false
	}
	items, browse := slices.Clone((*rows)[:last]), slices.Clone(*tracks)
	seen := map[string]bool{}
	for _, it := range items {
		seen[it.(row).resultID()] = true
	}
	for _, it := range resultSection(msg.from.key, msg.page) {
		r := it.(row)
		if r.kind == rowSection || seen[r.resultID()] {
			continue
		}
		items = append(items, r)
		if r.kind == rowTrack {
			browse = append(browse, r.track)
		}
	}
	if next, ok := msg.page.Next[msg.from.key]; ok {
		more := msg.from
		more.next = next
		items = append(items, more)
	}
	*rows, *tracks = items, browse
	return true
}

// sameResults reports whether two rows ask for the same results.
func (r row) sameResults(o row) bool {
	return r.action == o.action && r.key == o.key && r.query == o.query && r.next == o.next
}

// resultID tells the results of one type apart. A row carries one entry, so the
// other ids are empty.
func (r row) resultID() string {
	return r.track.ID + r.artist.ID + r.album.ID + r.playlist.ID + r.podcast.ID
}

// rememberSearch keeps q for the search screen. It works without that, so a
// failure is only logged.
func (m *Model) rememberSearch(q string) {
	if err := recent.Add(m.owner().Key(), q); err != nil {
		odlog.Warn("save recent search: %v", err)
	}
}

// loadRecentSearches reads the listener's searches for the search screen. The
// podcast search has none: the list would be of artists and songs.
func (m *Model) loadRecentSearches() {
	m.recents, m.recentSel = nil, -1
	if !m.searchPodcast {
		m.recents = recent.Searches(m.owner().Key())
	}
}

// recentKey handles the keys that choose a recent search. The list is there
// while nothing is typed; its last row clears it.
func (m *Model) recentKey(key string) (tea.Cmd, bool) {
	if m.search.Value() != "" {
		m.recentSel = -1
		return nil, false
	}
	if len(m.recents) == 0 {
		return nil, false
	}
	switch key {
	case "down":
		m.recentSel = min(m.recentSel+1, len(m.recents))
		return nil, true
	case "up":
		m.recentSel = max(m.recentSel-1, -1)
		return nil, true
	case "enter":
		if m.recentSel < 0 {
			return nil, false
		}
		if m.recentSel == len(m.recents) {
			if err := recent.Clear(m.owner().Key()); err != nil {
				m.status = i18n.Tf("Error: %s", err.Error())
				return nil, true
			}
			m.loadRecentSearches()
			return nil, true
		}
		m.search.SetValue(m.recents[m.recentSel])
		m.search.CursorEnd()
	}
	return nil, false
}

// recentLines draws the recent searches in at most rows lines.
func (m *Model) recentLines(rows int) []string {
	if len(m.recents) == 0 || m.search.Value() != "" || rows < 3 {
		return nil
	}
	entries := append(slices.Clone(m.recents), i18n.T("Clear recent searches"))
	visible := min(rows-2, len(entries))
	start := max(0, m.recentSel-visible+1)
	lines := []string{dim.Render(i18n.T("Recent searches"))}
	for i, e := range entries[start : start+visible] {
		switch {
		case start+i == m.recentSel:
			lines = append(lines, accent.Render("› "+e))
		case start+i == len(m.recents):
			lines = append(lines, dim.Render("  "+e))
		default:
			lines = append(lines, "  "+e)
		}
	}
	return append(lines, "")
}
