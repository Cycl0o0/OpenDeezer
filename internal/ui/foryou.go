package ui

import (
	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/i18n"
)

type forYouMsg struct{ sections []deezer.HomeSection }

func (m *Model) forYouCmd() tea.Cmd {
	lang := i18n.Locale()
	return m.forListener(func() tea.Msg {
		s, err := m.client.Home(lang)
		if err != nil {
			return errMsg{err}
		}
		return forYouMsg{sections: s}
	})
}

func homeCardRow(c deezer.HomeCard) row {
	switch {
	case c.Track != nil:
		r := trackRow(*c.Track)
		r.mix = c.Mix
		return r
	case c.Album != nil:
		return albumRow(*c.Album)
	case c.Artist != nil:
		return artistRow(*c.Artist)
	case c.Playlist != nil:
		return playlistRow(*c.Playlist)
	case c.Podcast != nil:
		return podcastRow(*c.Podcast)
	}
	return row{kind: rowInfo}
}

func forYouPage(sections []deezer.HomeSection) page {
	var items []list.Item
	var songs []deezer.Track // what a song of the page plays in
	for _, s := range sections {
		items = append(items, section(s.Title, s.Cards, homeCardRow)...)
		for _, c := range s.Cards {
			if c.Track != nil && !c.Mix {
				songs = append(songs, *c.Track)
			}
		}
	}
	if len(items) == 0 {
		items = []list.Item{row{kind: rowInfo, title: i18n.T("Deezer has no picks for you right now.")}}
	}
	return page{title: i18n.T("For you"), key: "foryou", items: items, browse: songs}
}
