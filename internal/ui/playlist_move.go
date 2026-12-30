package ui

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"unicode"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/i18n"
	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// Each opening has a distinct identity, even when the playlist ID is the same.
type playlistPage struct {
	editor deezer.PlaylistEditor
	id     string
	loaded bool
}

type songMove struct {
	page     *playlistPage
	ids      []string
	from, to int
	saving   bool
	retired  atomic.Bool
}

type songMoveMsg struct {
	request *songMove
	order   []string
	err     error
}

func (m *Model) canMoveSong() bool {
	p := m.openPlaylist
	n := len(m.browse)
	return m.screen == screenList && !m.offline && !m.filterJobs.switching && m.orderPage != nil && m.orderPage.loaded &&
		m.orderPage.id == p.ID && p.EditableBy(m.acct.UserID) && m.activeEditor(m.orderPage.editor) &&
		m.list.FilterState() == list.Unfiltered && n >= 2 && n <= deezer.PlaylistMoveLimit &&
		(p.TrackCount == 0 || p.TrackCount == n) && len(m.list.Items()) == n
}

func (m *Model) moveCurrent() bool {
	r := m.move
	if r == nil || r.page != m.orderPage || !m.canMoveSong() || len(m.browse) != len(r.ids) {
		return false
	}
	for i, id := range r.ids {
		item, ok := m.list.Items()[i].(row)
		if !ok || item.kind != rowTrack || item.track.ID != id || m.browse[i].ID != id {
			return false
		}
	}
	return true
}

func (m *Model) retireMove() {
	if m.move != nil {
		m.move.retired.Store(true)
		m.move = nil
	}
}

// forgetOrder is for a change of listener, or for home: no playlist can be edited
// until it is opened again, and one that is still loading comes too late.
func (m *Model) forgetOrder() {
	m.retireMove()
	m.orderPage, m.orderAsked = nil, nil
}

// A partial or repeated list must never become an order replacement.
func (m *Model) moveOrder() ([]string, string) {
	ids := make([]string, len(m.browse))
	for i, t := range m.browse {
		ids[i] = t.ID
	}
	repeats, err := deezer.InspectTracks(ids)
	if err != nil {
		return nil, i18n.T("Reopen the playlist to check its order.")
	}
	if repeats > 0 {
		return nil, i18n.T("Repeated tracks could be lost. Moving is disabled.")
	}
	return ids, ""
}

func (m *Model) beginMove(key string) tea.Cmd {
	if m.list.FilterState() != list.Unfiltered {
		m.status = i18n.T("Clear the filter before moving a track.")
		return nil
	}
	if m.loading || !m.canMoveSong() {
		if m.openPlaylist.TrackCount > deezer.PlaylistMoveLimit || len(m.browse) > deezer.PlaylistMoveLimit {
			m.status = i18n.Tf("Moving is limited to %d tracks.", deezer.PlaylistMoveLimit)
		}
		return nil
	}
	source := m.list.Index()
	if source < 0 || source >= len(m.browse) {
		return nil
	}
	ids, reason := m.moveOrder()
	if reason != "" {
		m.status = reason
		return nil
	}
	m.move = &songMove{page: m.orderPage, ids: ids, from: source, to: source}
	if !m.moveCurrent() {
		m.retireMove()
		return nil
	}
	m.status = ""
	return m.moveKey(key)
}

func (m *Model) moveKey(key string) tea.Cmd {
	r := m.move
	if r == nil || r.saving || !m.moveCurrent() {
		return nil
	}
	switch key {
	case "esc", "backspace":
		m.retireMove()
	case "J", "j", "down":
		r.to = min(len(r.ids)-1, r.to+1)
	case "K", "k", "up":
		r.to = max(0, r.to-1)
	case "pgdown":
		r.to = min(len(r.ids)-1, r.to+m.moveRows())
	case "pgup":
		r.to = max(0, r.to-m.moveRows())
	case "home":
		r.to = 0
	case "end":
		r.to = len(r.ids) - 1
	case "enter":
		if r.to == r.from || !m.moveFits() {
			return nil
		}
		r.saving = true
		return func() tea.Msg {
			ids, err := r.page.editor.MoveTrack(r.page.id, r.ids, r.from, r.to, func() bool { return !r.retired.Load() })
			return songMoveMsg{request: r, order: ids, err: err}
		}
	}
	return nil
}

func (m *Model) finishMove(msg songMoveMsg) tea.Cmd {
	r := msg.request
	if r == nil || r != m.move || !r.saving || !m.moveCurrent() {
		return nil
	}
	m.retireMove()
	if errors.Is(msg.err, deezer.ErrPlaylistOrderDiffers) && m.showOrder(msg.order) {
		m.status = i18n.T("The order on Deezer may differ from the one you chose. This is the order there now.")
		return nil
	}
	if msg.err != nil {
		// The server might have committed the move even if its answer was lost.
		// Retire this snapshot so another keypress cannot submit it again.
		m.orderPage = nil
		m.openPlaylist = deezer.Playlist{}
		switch {
		case errors.Is(msg.err, deezer.ErrPlaylistDuplicates):
			m.status = i18n.T("Repeated tracks could be lost. Moving is disabled.")
		case errors.Is(msg.err, deezer.ErrPlaylistOrderLimit):
			m.status = i18n.Tf("Moving is limited to %d tracks.", deezer.PlaylistMoveLimit)
		case errors.Is(msg.err, deezer.ErrPlaylistReadOnly):
			m.status = i18n.T("This playlist is read-only.")
		case errors.Is(msg.err, deezer.ErrPlaylistChanged):
			m.status = i18n.T("Playlist changed. Reopen it to see the new order.")
		default:
			m.status = i18n.T("Move unconfirmed. Reopen the playlist to check.")
		}
		return nil
	}
	m.showOrder(msg.order)
	m.list.Select(r.to)
	m.status = i18n.Tf("Moved track %d to position %d.", r.from+1, r.to+1)
	return nil
}

// showOrder rebuilds both the rows and the subsequent Play selection from readback.
// The currently playing queue is an independent snapshot. It returns false when the
// order does not hold the songs on screen.
func (m *Model) showOrder(order []string) bool {
	byID := make(map[string]deezer.Track, len(m.browse))
	for _, t := range m.browse {
		byID[t.ID] = t
	}
	tracks := make([]deezer.Track, len(order))
	items := make([]list.Item, len(tracks))
	for i, id := range order {
		t, ok := byID[id]
		if !ok || len(order) != len(m.browse) {
			return false
		}
		tracks[i], items[i] = t, trackRow(t)
	}
	m.browse = tracks
	m.list.SetItems(items)
	return true
}

// moveRows is how many songs the preview shows.
func (m *Model) moveRows() int { return max(1, min(m.height-3, len(m.browse))) }

func (m *Model) movePrompt() string {
	r := m.move
	return i18n.Tf("Move track %d to position %d", r.from+1, r.to+1) + "\n" + i18n.T("↑/↓ PgUp/PgDn choose position · enter save · esc cancel")
}

func (m *Model) moveFits() bool {
	return m.ready && m.height >= 4 && lipgloss.Width(m.movePrompt()) <= m.width
}

func (m *Model) moveView() string {
	r := m.move
	if r.saving {
		return i18n.T("Saving…")
	}
	if !m.moveFits() {
		return lipgloss.NewStyle().MaxWidth(max(1, m.width)).MaxHeight(max(1, m.height)).Render(i18n.T("Widen the window or press esc to cancel."))
	}
	// Preview in a private slice. The real rows change only on verified success.
	preview := slices.Clone(m.browse)
	preview = slices.Insert(slices.Delete(preview, r.from, r.from+1), r.to, m.browse[r.from])
	count, digits := m.moveRows(), len(strconv.Itoa(len(preview)))
	first := min(max(0, r.to-count/2), len(preview)-count)
	lines := []string{m.movePrompt(), ""}
	for i := first; i < first+count; i++ {
		t := preview[i]
		text := strings.Map(func(c rune) rune {
			if unicode.IsControl(c) || unicode.Is(unicode.Bidi_Control, c) {
				return ' '
			}
			return c
		}, t.Name+" · "+t.ArtistLine())
		line := fmt.Sprintf("%*d  %s", max(2, digits), i+1, text)
		if i == r.to {
			line = accent.Render("› " + line)
		} else {
			line = "  " + line
		}
		lines = append(lines, lipgloss.NewStyle().MaxWidth(m.width).Render(line))
	}
	return strings.Join(lines, "\n")
}
