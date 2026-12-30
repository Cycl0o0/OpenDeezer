package ui

import (
	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/i18n"
)

type exploreMsg struct{ page *deezer.ExplorePage }

func (m *Model) exploreCmd() tea.Cmd {
	lang := i18n.Locale()
	return m.forListener(func() tea.Msg {
		p, err := m.client.Explore(lang)
		if err != nil {
			return errMsg{err}
		}
		return exploreMsg{page: p}
	})
}

// genreCmd opens the charts of a genre.
func (m *Model) genreCmd(id, name string) tea.Cmd {
	return m.forListener(func() tea.Msg {
		ch, err := m.client.Charts(id)
		if err != nil {
			return errMsg{err}
		}
		return searchMsg{title: name, results: &deezer.SearchResults{
			Tracks: ch.Tracks, Albums: ch.Albums, Artists: ch.Artists, Playlists: ch.Playlists,
		}}
	})
}

// stationCmd starts a themed radio, like a mix made from a song.
func (m *Model) stationCmd(id string) tea.Cmd {
	return m.mixCmd(func() ([]deezer.Track, error) { return m.client.StationTracks(id) })
}

func explorePage(p *deezer.ExplorePage) page {
	items := section(i18n.T("Picked by Deezer"), p.Albums, albumRow)
	items = append(items, section(i18n.T("Genres"), p.Genres, func(g deezer.Genre) row {
		return row{kind: rowMenu, action: actGenre, key: g.ID, title: g.Name, desc: i18n.T("genre")}
	})...)
	items = append(items, section(i18n.T("Radios"), p.Stations, func(s deezer.Station) row {
		return row{kind: rowMenu, action: actStation, key: s.ID, title: s.Name, desc: i18n.T("radio")}
	})...)
	if len(items) == 0 {
		items = []list.Item{row{kind: rowInfo, title: i18n.T("Nothing to explore right now.")}}
	}
	return page{title: i18n.T("Explore"), key: "explore", items: items}
}
