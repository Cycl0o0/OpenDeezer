package ui

import (
	"slices"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/podcasts"
	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"
)

// Every browse list shares one list widget. A page is one such list, together
// with what the keys act on while it shows. Opening a page keeps the one below
// it on m.trail, so esc goes back to it with its cursor where it was.
type page struct {
	screen screen // screenList when left zero
	title  string
	key    string // what it shows, where the title is not enough: an artist and an album can share one
	items  []list.Item
	cursor int

	browse       []deezer.Track      // what playing a row puts in the queue
	flow         *deezer.FlowSession // the mix browse is the start of
	ownPlaylists bool                // the user's playlists: N, R and X work
	openPlaylist deezer.Playlist     // an owned playlist: its tracks can be removed
	orderPage    *playlistPage       // an owned playlist: its tracks can be moved
	pageArtist   deezer.ArtistInfo   // artist page: the seed for 'm'
}

// atHome reports whether the shared list holds the home menu, under any overlay.
func (m *Model) atHome() bool {
	return m.pageScreen != screenList && m.pageScreen != screenRemote
}

func (m *Model) currentPage() page {
	return page{
		screen: m.pageScreen, title: m.list.Title, key: m.pageKey, items: m.list.Items(), cursor: m.list.GlobalIndex(),
		browse: m.browse, flow: m.browseFlow, ownPlaylists: m.ownPlaylists, openPlaylist: m.openPlaylist, orderPage: m.orderPage, pageArtist: m.pageArtist,
	}
}

// openPage shows p and remembers the page it was opened from. A page with the
// title and key of the current one is the same page loaded again, and replaces it.
func (m *Model) openPage(p page) {
	m.restoreList() // a picker may have borrowed the list
	m.closeExports()
	m.leaveSaved()
	if p.screen == 0 {
		p.screen = screenList
	}
	switch under := m.currentPage(); {
	case m.atHome():
		m.trail = nil
	case under.screen != p.screen || under.title != p.title || under.key != p.key:
		m.trail = append(m.trail, under)
	case p.ownPlaylists:
		p.cursor = under.cursor // reloaded after an edit
	}
	m.showPage(p)
	m.loading = false
	m.status = ""
}

func (m *Model) showPage(p page) {
	m.retireMove()
	m.orderPage = p.orderPage
	m.browse, m.ownPlaylists, m.openPlaylist, m.pageArtist = p.browse, p.ownPlaylists, p.openPlaylist, p.pageArtist
	m.browseFlow, m.podcastOwner = p.flow, podcasts.For(m.client)
	m.pageKey = p.key
	m.list.ResetFilter() // it would hide the rows of the new list
	m.list.Title = p.title
	m.list.SetItems(p.items)
	m.list.Select(max(0, min(p.cursor, len(p.items)-1)))
	m.skipHeader(true)
	m.pageScreen, m.screen = p.screen, p.screen
}

// back shows the page the current one was opened from, or the home menu.
func (m *Model) back() tea.Cmd {
	m.orderAsked = nil
	if len(m.trail) == 0 {
		m.returnToMenu()
		return nil
	}
	p := m.trail[len(m.trail)-1]
	m.trail = m.trail[:len(m.trail)-1]
	m.showPage(p)
	if p.ownPlaylists && m.playlistsStale {
		return m.reloadPlaylistsCmd()
	}
	return nil
}

// returnToMenu shows the home menu, with the cursor on the row that was opened
// from it. Every screen that ends at home must go through here: the list may
// hold the rows of another page.
func (m *Model) returnToMenu() {
	rows := m.menuRows()
	m.trail = nil
	m.forgetOrder()
	m.browse, m.ownPlaylists, m.openPlaylist, m.pageArtist = nil, false, deezer.Playlist{}, deezer.ArtistInfo{}
	m.browseFlow = nil
	m.devSavedItems = nil
	m.list.ResetFilter()
	m.list.Title = "OpenDeezer"
	m.list.SetItems(rows)
	m.list.Select(max(0, slices.IndexFunc(rows, func(it list.Item) bool {
		r, ok := it.(row)
		return ok && m.homeAction != actNone && r.action == m.homeAction
	})))
	m.pageScreen, m.screen = screenMenu, screenMenu
}

// skipHeader moves the cursor off a section header, down or up. The first row
// of a list can only be left downward.
func (m *Model) skipHeader(down bool) {
	if r, ok := m.list.SelectedItem().(row); !ok || r.kind != rowSection {
		return
	}
	if down || m.list.Index() == 0 {
		m.list.CursorDown()
	} else {
		m.list.CursorUp()
	}
}

// section returns rows under a header, or nothing when there are none.
func section[T any](title string, entries []T, toRow func(T) row) []list.Item {
	if len(entries) == 0 {
		return nil
	}
	items := []list.Item{sectionRow(title)}
	for _, e := range entries {
		items = append(items, toRow(e))
	}
	return items
}

// reloadPlaylistsCmd loads the playlists again for the list that shows them.
func (m *Model) reloadPlaylistsCmd() tea.Cmd {
	load := m.playlistsCmd()
	return func() tea.Msg {
		msg := load()
		if shelf, ok := msg.(shelfResult); ok {
			if pm, ok := shelf.result.(playlistsMsg); ok {
				pm.reload = true
				shelf.result = pm
			}
			return shelf
		}
		return msg
	}
}
