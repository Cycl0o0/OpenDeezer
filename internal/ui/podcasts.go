package ui

import (
	"errors"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/audio"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/i18n"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/podcasts"
	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"
)

func (m *Model) myPodcasts() tea.Cmd {
	owner := podcasts.For(m.client)
	return m.forListener(func() tea.Msg {
		lib, err := owner.Read()
		if err != nil {
			return statusMsg{text: podcastError(err)}
		}
		shows := make([]deezer.Podcast, 0, len(lib.Shows))
		for _, p := range lib.Shows {
			shows = append(shows, deezer.Podcast{ID: p.ID, Name: p.Name, ArtworkURL: p.ArtworkURL})
		}
		return podcastsMsg{owner: owner, title: i18n.T("My podcasts"), key: "library", library: true, podcasts: shows}
	})
}

func (m *Model) podcastFeed() tea.Cmd {
	owner := podcasts.For(m.client)
	return m.forListener(func() tea.Msg {
		lib, err := owner.Read()
		if err != nil {
			return statusMsg{text: podcastError(err)}
		}
		episodes, missing := podcasts.Feed(lib.Shows, m.client.RecentEpisodes)
		return episodesMsg{owner: owner, title: i18n.T("Latest episodes"), key: "library", episodes: episodes, missing: missing}
	})
}

func savedShow(p deezer.Podcast, following bool) row {
	r := podcastRow(p)
	if following {
		r.desc = i18n.T("Following · F unfollow")
	} else {
		r.desc = i18n.T("F follow")
	}
	return r
}

func savedEpisode(e deezer.Episode, p podcasts.Progress) row {
	r := episodeRow(e)
	if e.PodcastName != "" {
		r.desc = e.PodcastName + " · " + r.desc
	}
	if p.Played {
		r.desc = "✓ " + i18n.T("Played") + " · " + r.desc
	} else if pos := p.Resume(e.DurationMS); pos > 0 {
		r.desc = i18n.T("Resume") + " " + fmtMS(pos) + " · " + r.desc
	}
	return r
}

func (m *Model) showPodcasts(msg podcastsMsg) {
	lib, err := msg.owner.Read()
	var items []list.Item
	if msg.library {
		items = append(items, row{kind: rowMenu, title: i18n.T("Search podcasts"), action: actPodcastSearch, desc: i18n.T("Find a show and press F to follow")})
		if len(msg.podcasts) > 0 {
			items = append(items, row{kind: rowMenu, title: i18n.T("Latest episodes"), desc: i18n.T("Unplayed first across followed shows"), action: actPodcastFeed})
		}
	}
	for _, p := range msg.podcasts {
		r := savedShow(p, lib.Follows(p.ID))
		r.fromLibrary = msg.library
		items = append(items, r)
	}
	m.openPage(page{title: msg.title, key: msg.key, items: items})
	if err != nil {
		m.status = podcastError(err)
	}
}

func (m *Model) showEpisodes(msg episodesMsg) {
	lib, err := msg.owner.Read()
	episodes := podcasts.Latest(msg.episodes, lib.Episodes)
	items := make([]list.Item, 0, len(episodes))
	browse := make([]deezer.Track, 0, len(episodes))
	for _, e := range episodes {
		items = append(items, savedEpisode(e, lib.Episodes[e.ID]))
		browse = append(browse, e.AsTrack())
	}
	m.openPage(page{title: msg.title, key: msg.key, items: items, browse: browse})
	switch {
	case err != nil:
		m.status = podcastError(err)
	case msg.missing > 0:
		m.status = i18n.Tf("Shows unavailable: %d", msg.missing)
	case len(items) == 0:
		m.status = i18n.T("No episodes yet")
	default:
		m.status = i18n.T("P played / unplayed · ← 15s · → 30s")
	}
}

func (m *Model) podcastKey(it row) tea.Cmd {
	if m.podcastOwner != podcasts.For(m.client) {
		return nil
	}
	owner := podcasts.For(m.client)
	lib, err := owner.Read()
	if err != nil {
		m.status = podcastError(err)
		return nil
	}
	idx := m.list.Index()
	if it.kind == rowPodcast {
		p := it.podcast
		on := !lib.Follows(p.ID)
		if err := owner.Follow(podcasts.Show{ID: p.ID, Name: p.Name, ArtworkURL: p.ArtworkURL}, on); err != nil {
			m.status = podcastError(err)
			return nil
		}
		if it.fromLibrary {
			m.loading = true
			return m.myPodcasts()
		}
		m.status = ""
		return m.list.SetItem(idx, savedShow(p, on))
	}
	e := it.episode
	if m.episodeSession != nil && m.histTrack.ID == e.ID {
		m.status = i18n.T("Stop the episode before changing its played marker")
		return nil
	}
	state := podcasts.Progress{Played: !lib.Episodes[e.ID].Played}
	if err := owner.Save(e.ID, state); err != nil {
		m.status = podcastError(err)
		return nil
	}
	m.status = ""
	return m.list.SetItem(idx, savedEpisode(e, state))
}

func podcastError(err error) string {
	switch {
	case errors.Is(err, podcasts.ErrNoProfile):
		return i18n.T("Sign in to save podcasts")
	case errors.Is(err, podcasts.ErrBusy):
		return i18n.T("Podcast library busy. Try again.")
	default:
		return i18n.T("Check podcast library permissions and file contents")
	}
}

type episodeSaveMsg struct {
	session *podcasts.Playback
	err     error
}

func (m *Model) checkpointEpisode() tea.Cmd {
	if m.episodeSession == nil || m.episodeFinished || m.histPosMS <= 0 {
		return nil
	}
	if absDelta := m.histPosMS - m.episodeSavedMS; absDelta < 15000 && absDelta > -15000 && m.player.State() != audio.Paused {
		return nil
	}
	if m.episodeSavedMS == m.histPosMS {
		return nil
	}
	m.episodeSavedMS = m.histPosMS
	p, pos := m.episodeSession, m.histPosMS
	save := p.Checkpoint(pos)
	return func() tea.Msg { return episodeSaveMsg{p, save()} }
}

func (m *Model) finishEpisode() {
	if m.episodeSession == nil {
		return
	}
	if err := m.episodeSession.End(m.histPosMS, m.episodeFinished); err != nil {
		m.status = podcastError(err)
		return
	}
	m.episodeSession = nil
	// Keep an open episode list current after completion or a manual stop.
	if m.screen != screenList || m.podcastOwner != podcasts.For(m.client) {
		return
	}
	for i, it := range m.list.Items() {
		if r, ok := it.(row); ok && r.kind == rowEpisode && r.episode.ID == m.histTrack.ID {
			m.list.SetItem(i, savedEpisode(r.episode, podcasts.Progress{PositionMS: m.histPosMS, Played: m.episodeFinished}))
			return
		}
	}
}
