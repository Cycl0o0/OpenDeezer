package ui

import (
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/i18n"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"
)

// onScreen reports whether profile is the listener whose pages are open. The engine
// can already have another one whom Update has not heard of yet.
func (m *Model) onScreen(profile string) bool {
	return m.acct.UserID == "" || profile == m.acct.UserID
}

// owner is the listener on screen as the local stores know them, or nobody, for whom
// nothing is stored, when the engine already has another one.
func (m *Model) owner() session.Owner {
	if m.client == nil {
		return session.Owner{}
	}
	root, profile := m.client.Identity()
	if !m.onScreen(profile) {
		return session.Owner{}
	}
	return session.FromIdentity(root, profile)
}

// writer changes the library of the listener on screen, and of nobody else when its
// command runs late. There is none during a login or a switch. Without a client it
// refuses every change.
func (m *Model) writer() (w deezer.LibraryWriter, ok bool) {
	if m.filterJobs.switching {
		return w, false
	}
	if m.client == nil {
		return w, true
	}
	w = m.client.LibraryWriter()
	return w, m.onScreen(w.Profile())
}

// A successful page can still be waiting in the event queue when a Family
// switch completes. Keep the listener until the result reaches the UI.
type shelfResult struct {
	reader deezer.LibraryReader
	result tea.Msg
}

func (m *Model) readShelf(read func(deezer.LibraryReader) tea.Msg) tea.Cmd {
	reader := m.client.LibraryReader()
	return func() tea.Msg {
		return shelfResult{reader: reader, result: read(reader)}
	}
}

type musicShelfMsg struct {
	action menuAction
	items  []list.Item
	err    error
}

func (m *Model) shelfCmd(action menuAction) tea.Cmd {
	return m.readShelf(func(reader deezer.LibraryReader) tea.Msg {
		msg := musicShelfMsg{action: action}
		switch action {
		case actAlbums:
			albums, err := reader.Albums()
			msg.err = err
			for _, a := range albums {
				msg.items = append(msg.items, albumRow(a))
			}
		case actArtists:
			artists, err := reader.Artists()
			msg.err = err
			for _, a := range artists {
				msg.items = append(msg.items, artistRow(a))
			}
		}
		return msg
	})
}

func (m *Model) showMusicShelf(msg musicShelfMsg) {
	m.loading = false
	if msg.err != nil {
		m.status = i18n.T("Could not load your library.")
		return
	}
	title := i18n.T("Saved albums")
	if msg.action == actArtists {
		title = i18n.T("Followed artists")
	}
	for i, item := range msg.items {
		r := item.(row)
		r.fromLibrary = true
		msg.items[i] = r
	}
	m.openPage(page{title: title, key: "library", items: msg.items})
	m.status = i18n.T("F remove from library")
	if len(msg.items) == 0 {
		m.status = i18n.T("Nothing here yet")
	}
}

type libraryEditMsg struct {
	reader deezer.LibraryReader
	kind   rowKind
	id     string
	remove bool
	err    error
}

func (m *Model) changeLibrary(it row) tea.Cmd {
	if m.shelfBusy || m.client == nil || m.filterJobs.switching {
		return nil
	}
	client := m.client
	reader := client.LibraryReader()
	if !reader.Current() || reader.Profile() != m.acct.UserID {
		return nil
	}
	var kind, id string
	switch it.kind {
	case rowAlbum:
		kind, id = "album", it.album.ID
	case rowArtist:
		kind, id = "artist", it.artist.ID
	case rowPlaylist:
		if it.playlist.OwnerID == reader.Profile() || it.fromLibrary && it.playlist.OwnerID == "" {
			return nil
		}
		kind, id = "playlist", it.playlist.ID
	default:
		return nil
	}
	if id == "" {
		return nil
	}
	root, profile := client.Identity()
	if !reader.Current() {
		return nil
	}
	m.shelfBusy = true
	m.status = i18n.T("Saving…")
	return func() tea.Msg {
		err := client.SetLibraryFavorite(root, profile, kind, id, !it.fromLibrary)
		return libraryEditMsg{reader: reader, kind: it.kind, id: id, remove: it.fromLibrary, err: err}
	}
}

func (m *Model) finishLibraryEdit(msg libraryEditMsg) {
	if m.client == nil || msg.reader != m.client.LibraryReader() || !msg.reader.Current() {
		return
	}
	m.shelfBusy = false
	if msg.err != nil {
		m.status = i18n.T("Could not confirm the change. Reload your library.")
		return
	}
	m.status = i18n.T("Library updated")
	if !msg.remove || m.screen != screenList {
		return
	}
	// Remove only the confirmed ID. The cursor or list may have changed.
	for i, item := range m.list.Items() {
		r, ok := item.(row)
		if !ok || !r.fromLibrary || r.kind != msg.kind {
			continue
		}
		if r.artist.ID == msg.id || r.album.ID == msg.id || r.playlist.ID == msg.id {
			m.list.ResetFilter()
			m.list.RemoveItem(i)
			if len(m.list.Items()) == 0 {
				m.status = i18n.T("Nothing here yet")
			}
			break
		}
	}
}
