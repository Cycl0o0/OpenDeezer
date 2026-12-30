package ui

import (
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/i18n"
)

// albumKey prefixes the page.key of an album's list of tracks.
const albumKey = "album "

// albumDetailsMsg carries the line that goes above an album's tracks.
type albumDetailsMsg struct {
	id      string
	details *deezer.AlbumDetails
}

type trackDetailsMsg struct{ details *deezer.TrackDetails }

// albumDetailsCmd fetches an album's details once its tracks show. Without them
// the page is complete, so a failure says nothing.
func (m *Model) albumDetailsCmd(id string) tea.Cmd {
	return m.forListener(func() tea.Msg {
		d, err := m.client.AlbumDetails(id)
		if err != nil {
			return nil
		}
		return albumDetailsMsg{id: id, details: d}
	})
}

func (m *Model) trackDetailsCmd(id string) tea.Cmd {
	return m.forListener(func() tea.Msg {
		d, err := m.client.TrackDetails(id)
		if err != nil {
			return errMsg{err}
		}
		return trackDetailsMsg{details: d}
	})
}

// showAlbumDetails puts the details above the album's tracks, on the page that
// shows or on one below it, and keeps the cursor on its row.
func (m *Model) showAlbumDetails(msg albumDetailsMsg) tea.Cmd {
	line := row{kind: rowInfo, title: albumLine(msg.details), desc: msg.details.Label}
	for i := range m.trail {
		if p := &m.trail[i]; p.key == albumKey+msg.id && !hasAlbumLine(p.items) {
			p.items = append([]list.Item{line}, p.items...)
			p.cursor++
		}
	}
	if m.pageKey != albumKey+msg.id || m.devSavedItems != nil || hasAlbumLine(m.list.Items()) {
		return nil // another page, or a picker that borrowed the list
	}
	cursor := m.list.Index()
	cmd := m.list.InsertItem(0, line)
	if m.list.FilterState() == list.Unfiltered {
		m.list.Select(cursor + 1)
	}
	return cmd
}

func hasAlbumLine(items []list.Item) bool {
	if len(items) == 0 {
		return false
	}
	r, ok := items[0].(row)
	return ok && r.kind == rowInfo
}

// albumLine reads "EP · 2001 · 5 tracks · 21 min".
func albumLine(d *deezer.AlbumDetails) string {
	parts := []string{releaseType(d.Type)}
	if d.ReleaseDate != "" {
		parts = append(parts, d.ReleaseDate[:4])
	}
	if d.TrackCount > 0 {
		parts = append(parts, i18n.Tn("%d track", "%d tracks", d.TrackCount))
	}
	if d.DurationMS > 0 {
		parts = append(parts, fmtListened(d.DurationMS/1000))
	}
	return strings.Join(parts, " · ")
}

func releaseType(t string) string {
	switch t {
	case deezer.ReleaseEP:
		return i18n.T("EP")
	case deezer.ReleaseSingle:
		return i18n.T("single")
	case deezer.ReleaseCompilation:
		return i18n.T("compilation")
	}
	return i18n.T("album")
}

// releaseItems lists an artist's releases under a header for each type.
func releaseItems(releases []deezer.Release) []list.Item {
	var items []list.Item
	for _, group := range []struct{ kind, title string }{
		{deezer.ReleaseAlbum, i18n.T("Albums")},
		{deezer.ReleaseEP, i18n.T("EPs")},
		{deezer.ReleaseSingle, i18n.T("Singles")},
		{deezer.ReleaseCompilation, i18n.T("Compilations")},
	} {
		var of []deezer.Release
		for _, r := range releases {
			if r.Type == group.kind {
				of = append(of, r)
			}
		}
		items = append(items, section(group.title, of, releaseRow)...)
	}
	return items
}

func releaseRow(r deezer.Release) row {
	out := row{kind: rowAlbum, title: r.Name, desc: releaseType(r.Type), album: r.Album}
	if r.ReleaseDate != "" {
		out.desc += " · " + r.ReleaseDate[:4]
	}
	return out
}

// openTrackDetails opens the page of the song under the cursor, or of the one
// that plays where no list of songs shows.
func (m *Model) openTrackDetails() (tea.Model, tea.Cmd) {
	id := ""
	switch m.screen {
	case screenList:
		if it, ok := m.list.SelectedItem().(row); ok {
			switch it.kind {
			case rowTrack:
				id = it.track.ID
			case rowHistory:
				id = it.histID
			}
		}
	case screenQueue:
		if ts := m.q.Tracks(); !m.episodeMode && m.queueSel >= 0 && m.queueSel < len(ts) {
			id = ts[m.queueSel].ID
		}
	default:
		if t, ok := m.q.Current(); ok && !m.episodeMode {
			id = t.ID
		}
	}
	if id == "" {
		return m, nil
	}
	m.loading = true
	m.status = i18n.T("Loading…")
	return m, m.trackDetailsCmd(id)
}

// trackPage is a song's own page: the song, the way to its album and to its
// artists, and what is known about it.
func trackPage(d *deezer.TrackDetails) page {
	items := []list.Item{trackRow(d.Track)}
	if d.AlbumID != "" {
		items = append(items, section(i18n.T("Album"), []deezer.Album{
			{ID: d.AlbumID, Name: d.AlbumName, Artists: d.Artists, ArtworkURL: d.ArtworkURL},
		}, albumRow)...)
	}
	var artists []deezer.ArtistInfo
	for _, a := range d.Artists {
		if a.ID != "" && a.ID != "0" {
			artists = append(artists, deezer.ArtistInfo{ID: a.ID, Name: a.Name})
		}
	}
	items = append(items, section(i18n.T("Artists"), artists, artistRow)...)

	type fact struct{ value, label string }
	var facts []fact
	if d.ReleaseDate != "" {
		facts = append(facts, fact{d.ReleaseDate, i18n.T("Release date")})
	}
	if d.TrackNumber > 0 {
		place := strconv.Itoa(d.TrackNumber)
		if d.DiscNumber > 1 {
			place = strconv.Itoa(d.DiscNumber) + "-" + place
		}
		facts = append(facts, fact{place, i18n.T("Track number")})
	}
	for _, c := range d.Credits {
		facts = append(facts, fact{strings.Join(c.Names, ", "), creditLabel(c.Role)})
	}
	items = append(items, section(i18n.T("Details"), facts, func(f fact) row {
		return row{kind: rowInfo, title: f.value, desc: f.label}
	})...)
	return page{title: d.Name, key: "track " + d.ID, items: items, browse: []deezer.Track{d.Track}}
}

func creditLabel(role string) string {
	switch role {
	case "composer":
		return i18n.T("Composer")
	case "author":
		return i18n.T("Lyricist")
	case "producer":
		return i18n.T("Producer")
	case "vocals":
		return i18n.T("Lead vocals")
	case "mixing":
		return i18n.T("Mixing")
	case "mastering":
		return i18n.T("Mastering")
	}
	return role
}
