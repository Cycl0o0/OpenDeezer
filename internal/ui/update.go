package ui

import (
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/audio"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/autoplay"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/i18n"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/impex"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/offline"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/podcasts"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
	"github.com/charmbracelet/bubbles/list"
	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
)

// menuRows is the home screen. A "Resume" row is prepended when a saved
// session exists for the logged-in listener.
func (m *Model) menuRows() []list.Item {
	if m.offline {
		return m.offlineMenuRows()
	}
	var rows []list.Item
	if m.unsavedProfile != nil {
		rows = append(rows, row{
			kind: rowMenu, action: actRetryProfileSave,
			title: "⚠  " + i18n.T("Profile not saved — retry"),
			desc:  i18n.T("The next launch will open your previous profile"),
		})
	}
	if s := session.Load(m.owner()); s != nil {
		cur := s.Current()
		desc := cur.ArtistLine + " · " + fmtMS(s.PositionMS) + " / " + fmtMS(cur.DurationMS)
		if len(s.Tracks) > 1 {
			desc += " · " + i18n.Tn("Queue (%d track)", "Queue (%d tracks)", len(s.Tracks))
		}
		rows = append(rows, row{
			kind: rowMenu, action: actResume,
			title: i18n.T("Resume") + " — " + cur.Name,
			desc:  desc,
		})
	}
	rows = append(rows,
		row{kind: rowMenu, title: i18n.T("Liked Songs"), desc: i18n.T("favorites"), action: actLiked},
		row{kind: rowMenu, title: i18n.T("My Playlists"), desc: i18n.T("your playlists"), action: actPlaylists},
		row{kind: rowMenu, title: i18n.T("Saved albums"), desc: i18n.T("F remove from library"), action: actAlbums},
		row{kind: rowMenu, title: i18n.T("Followed artists"), desc: i18n.T("F remove from library"), action: actArtists},
		row{kind: rowMenu, title: i18n.T("Export liked songs"), desc: i18n.T("Save them as CSV, M3U, or JSON"), action: actExportLikes},
		row{kind: rowMenu, title: i18n.T("Back up the library"), desc: i18n.T("Liked songs and playlists in one file"), action: actBackupLibrary},
		row{kind: rowMenu, title: i18n.T("Import a playlist"), desc: i18n.T("Preview the file, then save it"), action: actImportPlaylist},
		row{kind: rowMenu, title: i18n.T("Restore a backup"), desc: i18n.T("Preview the file, then write it"), action: actRestoreLibrary},
		row{kind: rowMenu, title: "Flow", desc: i18n.T("non-stop mix"), action: actFlow},
		row{kind: rowMenu, title: i18n.T("Tune my recommendations"), desc: i18n.T("Excluded artists and tracks"), action: actRecommendations},
		row{kind: rowMenu, title: i18n.T("Filter AI-generated content"), desc: i18n.T("This filter applies to your Deezer account."), action: actContentFilter},
		row{kind: rowMenu, title: i18n.T("For you"), desc: i18n.T("picked for you by Deezer"), action: actForYou},
		row{kind: rowMenu, title: i18n.T("Charts"), desc: i18n.T("top tracks, albums & artists"), action: actCharts},
		row{kind: rowMenu, title: i18n.T("Explore"), desc: i18n.T("genres, radios and picked albums"), action: actExplore},
		row{kind: rowMenu, title: i18n.T("My podcasts"), desc: i18n.T("follow shows, resume & search"), action: actPodcasts},
		row{kind: rowMenu, title: i18n.T("Search"), desc: i18n.T("tracks, albums, artists, playlists"), action: actSearch},
		row{kind: rowMenu, title: i18n.T("Stats"), desc: i18n.T("recently played & top tracks"), action: actStats},
		row{kind: rowMenu, title: i18n.T("Downloads"), desc: i18n.T("D on a track, album or playlist"), action: actDownloads},
		row{kind: rowMenu, title: i18n.T("Cached tracks"), desc: i18n.T("play without a connection"), action: actCached},
		row{kind: rowMenu, title: i18n.T("Remote control"), desc: i18n.T("drive another OpenDeezer client"), action: actRemote},
		row{kind: rowMenu, title: i18n.T("Web Remote"), desc: i18n.T("control from your phone over Wi-Fi"), action: actWebRemote},
		row{kind: rowMenu, title: i18n.T("Switch profile"), desc: i18n.T("Deezer Family profiles"), action: actProfiles},
		row{kind: rowMenu, title: i18n.T("Settings"), desc: i18n.T("sound, equalizer, theme, cache"), action: actSettings},
		row{kind: rowMenu, title: i18n.T("Language") + ": " + currentLanguageName(), desc: i18n.T("interface language"), action: actLanguage},
	)
	if m.cache != nil {
		rows = append(rows, savedMenuItem())
	}
	return rows
}

// Update handles all messages.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.move != nil {
		// A message may replace the rows while the command is still queued
		// or reading the playlist. Revoke approval during that same update.
		defer func() {
			if m.move != nil && !m.moveCurrent() {
				m.retireMove()
			}
		}()
		switch msg.(type) {
		case tea.KeyMsg, tea.MouseMsg:
			if !m.moveCurrent() {
				return m, nil
			}
		}
	}
	if m.contentFilter != nil && !m.filterCurrent() {
		m.closeFilter()
	}
	if m.addition != nil && !m.currentAddition() {
		m.addition = nil
		m.status = ""
	}
	if m.form != nil && (m.screen != screenPlaylistPrompt || !m.currentPlaylistForm()) {
		// A listener change can race its profileSwitchedMsg in the event queue.
		m.form = nil
		if m.screen == screenPlaylistPrompt {
			m.returnToMenu()
			m.list.SetItems(nil)
			m.status = ""
		}
	}
	if m.exports != nil && (m.screen != screenDownloads || !m.exportsCurrent()) {
		m.closeExports()
		// Never replay a command from a retired panel on the home menu.
		switch msg.(type) {
		case tea.KeyMsg, tea.MouseMsg:
			return m, nil
		}
	}
	switch msg := msg.(type) {

	case savedReply:
		return m, m.savedResponse(msg)
	case savedTick:
		if m.screen == screenSaved && m.saved != nil && msg.state == m.saved && msg.seq == m.saved.seq && m.validSaved() {
			cmd := m.saved.request("status", offline.Source{})
			m.saved.busy = false // cancellation stays available between progress polls
			return m, cmd
		}
		return m, nil
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		if m.form != nil {
			m.form.resize(m.width, m.height)
		}
		// View sizes the list against the footer it actually renders. Give it a
		// usable interim size here so resize messages never leave a zero viewport.
		m.list.SetSize(max(1, msg.Width), max(1, msg.Height))
		m.ready = true
		m.refreshCover()
		return m, nil

	case tailnetMsg:
		return m, m.tailnetResult(msg)
	case loginDoneMsg:
		m.forgetOrder()
		m.resetFilter(false)
		m.bindSaved()
		m.loading = false
		if msg.err != nil {
			switch {
			case errors.Is(msg.err, deezer.ErrNoNetwork) && m.screen == screenLogin:
				m.status = i18n.T("No internet connection") // what was typed stays
			case errors.Is(msg.err, deezer.ErrNoNetwork) && m.offline:
				// Reconnect from the offline home: still nothing.
				m.status = i18n.T("No internet connection")
			case errors.Is(msg.err, deezer.ErrNoNetwork) && !m.client.LoggedIn() && (m.cachedCount() > 0 || m.saved != nil && len(m.cache.Collections(m.saved.owner)) > 0):
				// The launch login found no network, but there is music on disk:
				// start on it instead of a dead end.
				m.enterOffline()
			case errors.Is(msg.err, deezer.ErrNoNetwork):
				// Connectivity loss, not an auth problem — show the No-Internet
				// screen with a retry rather than telling the user to re-login.
				m.screen = screenNoInternet
				m.status = ""
			case errors.Is(msg.err, deezer.ErrARLExpired):
				why := i18n.T("Your login has expired.")
				if m.loggedOut { // a typed one
					why = i18n.T("Deezer refused this login.")
				}
				m.AskLogin(why)
			default:
				m.status = i18n.Tf("Login failed: %s", msg.err.Error())
			}
			return m, nil
		}
		m.loggedOut = false
		if m.acct.UserID != "" && m.acct.UserID != m.client.UserID() {
			_, _ = m.Update(profileSwitchedMsg{}) // an ARL of another account: nothing of the listener before stays
		}
		m.offline = false // back online after an offline start; what plays keeps playing
		m.acct = m.client.Account()
		m.StartListening()
		m.publishAccount()                                // identity snapshot for the control API (race-free read)
		m.client.SetAdsDisabled(config.LoadAdsDisabled()) // free-tier ads opt-out
		if m.hist != nil {
			m.hist.SetOwner(session.OwnerOf(m.client).Key())
		}
		m.returnToMenu()
		if m.acct.Name != "" {
			m.status = i18n.Tf("Logged in as %s · %s", m.acct.Name, m.acct.Offer)
		} else {
			m.status = i18n.Tf("Logged in · %s", m.acct.Offer)
		}
		switch {
		case !m.acct.Premium:
			// Free account: streams full tracks at 128 kbps (ad-supported, like
			// Deezer's web player); 320/FLAC and downloads need a paid plan. A track
			// with no full-length source falls back to a 30-second preview.
			m.status += "  " + i18n.T("(free account · 128 kbps; downloads need a paid plan)")
		case (m.client.Quality() == 2 && !m.acct.CanHiFi) || (m.client.Quality() == 1 && !m.acct.CanHQ):
			// Warn if the chosen quality exceeds the plan's entitlement.
			m.status += "  " + i18n.T("(plan can't stream that quality — will fall back)")
		}
		if msg.note != "" {
			m.status += "  " + msg.note
		}
		// Seed the liked-ids cache in the background so the 'f' toggle knows the
		// current state before the Liked Songs view is ever opened.
		if m.openLink != "" {
			raw := m.openLink
			m.openLink = ""
			m.loading = true
			m.status = i18n.T("Loading…")
			return m, tea.Batch(m.likedIDsCmd(), m.startTailnet(), m.openLinkCmd(raw))
		}
		return m, tea.Batch(m.likedIDsCmd(), m.startTailnet())

	case shelfResult:
		if m.client == nil || msg.reader != m.client.LibraryReader() || !msg.reader.Current() || msg.result == nil {
			return m, nil
		}
		return m.Update(msg.result)
	case musicShelfMsg:
		m.showMusicShelf(msg)
		return m, nil
	case libraryEditMsg:
		m.finishLibraryEdit(msg)
		return m, nil
	case listenerMsg:
		if msg.gen != m.listenerGen || msg.msg == nil {
			return m, nil
		}
		// The client may already be the next listener's, whose pages these then are.
		if m.client != nil && !m.onScreen(m.client.UserID()) {
			return m, nil
		}
		return m.Update(msg.msg)

	case likedIDsMsg:
		m.likedIDs = msg.ids
		return m, nil

	case contentFilterMsg:
		m.finishContentFilter(msg)
		return m, nil

	case recommendationMsg:
		return m, m.finishRecommendation(msg)

	case flowPanelMsg:
		m.finishFlowPanel(msg)
		return m, nil

	case flowTunersMsg:
		if m.screen != screenList || m.browseFlow != msg.source || !msg.source.Current() || len(m.list.Items()) != len(m.browse) {
			return m, nil
		}
		var refresh tea.Cmd
		for _, tuner := range msg.options {
			refresh = m.list.InsertItem(len(m.list.Items()), row{kind: rowMenu, title: "Flow · " + tuner.Title, action: actFlow, tuner: &tuner})
		}
		return m, refresh

	case flowBatchMsg:
		return m, m.finishFlowBatch(msg)

	case songMoveMsg:
		return m, m.finishMove(msg)
	case tracksMsg:
		if msg.orderPage != nil && (msg.orderPage != m.orderAsked || msg.orderPage.loaded || !m.activeEditor(msg.orderPage.editor)) {
			return m, nil
		}
		m.flowPanel = nil
		m.loading = false
		if msg.flow != nil && !msg.flow.Current() {
			return m, nil
		}
		items := make([]list.Item, len(msg.tracks))
		for i, t := range msg.tracks {
			items[i] = trackRow(t)
		}
		if msg.favorites {
			// The Liked Songs list is the authoritative liked set — refresh the cache.
			m.likedIDs = likedSet(msg.tracks)
		}
		// Browsing must not touch the live play queue — hold the tracks aside and
		// only commit to the queue on an explicit play (see activate).
		if msg.orderPage != nil {
			m.orderAsked = nil
			msg.orderPage.loaded = true
		}
		m.openPage(page{title: msg.title, key: msg.key, items: items, browse: msg.tracks, flow: msg.flow, openPlaylist: msg.playlist, orderPage: msg.orderPage})
		if msg.flow != nil && len(msg.tracks) > 0 {
			return m, flowTunersCmd(msg.flow)
		}
		if id, ok := strings.CutPrefix(msg.key, albumKey); ok {
			return m, m.albumDetailsCmd(id)
		}
		return m, nil

	case albumDetailsMsg:
		return m, m.showAlbumDetails(msg)

	case exploreMsg:
		m.openPage(explorePage(msg.page))
		return m, nil

	case forYouMsg:
		m.openPage(forYouPage(msg.sections))
		return m, nil

	case trackDetailsMsg:
		m.openPage(trackPage(msg.details))
		return m, nil

	case artistPageMsg:
		m.loading = false
		p := msg.page
		items := section(i18n.T("Top tracks"), p.Top, trackRow)
		if len(msg.releases) > 0 {
			items = append(items, releaseItems(msg.releases)...)
		} else {
			items = append(items, section(i18n.T("Albums"), p.Albums, albumRow)...)
		}
		items = append(items, section(i18n.T("Related artists"), p.Related, artistRow)...)
		// Only the top tracks are the playable context (playBrowsed maps rows to
		// the browse slice by id, so header/album/artist rows never shift plays).
		// 'm' with no seed row starts this artist's radio.
		m.openPage(page{title: p.Artist.Name, key: "artist " + p.Artist.ID, items: items, browse: p.Top, pageArtist: p.Artist})
		return m, nil

	case episodeSaveMsg:
		if msg.err != nil && msg.session == m.episodeSession {
			m.episodeSavedMS = 0
			m.status = podcastError(msg.err)
		}
		return m, nil

	case podcastsMsg:
		if msg.owner != podcasts.For(m.client) {
			return m, nil
		}
		m.loading = false
		m.showPodcasts(msg)
		return m, nil

	case episodesMsg:
		if msg.owner != podcasts.For(m.client) {
			return m, nil
		}
		m.loading = false
		m.showEpisodes(msg)
		return m, nil

	case statusMsg:
		m.loading = false
		m.status = msg.text
		return m, nil

	case openLinkMsg:
		m.loading = false
		if msg.err != nil || msg.link.ID == "" {
			m.status = i18n.T("That link could not be opened")
			return m, nil
		}
		m.loading = true
		m.status = i18n.T("Loading…")
		switch msg.link.Kind {
		case "track":
			return m, m.playTrackByIDCmd(msg.link.ID)
		case "album":
			return m, m.albumTracksCmd(deezer.Album{ID: msg.link.ID})
		case "playlist":
			return m, m.playlistTracksCmd(deezer.Playlist{ID: msg.link.ID}, false)
		case "artist":
			return m, m.artistPageCmd(deezer.ArtistInfo{ID: msg.link.ID})
		case "show":
			return m, m.episodesCmd(deezer.Podcast{ID: msg.link.ID})
		case "episode":
			return m, m.openEpisodeCmd(msg.link.ID)
		default:
			m.loading = false
			m.status = i18n.T("That link could not be opened")
			return m, nil
		}

	case episodeOpenMsg:
		m.mixAsked++
		m.q.Set([]deezer.Track{msg.track}, 0)
		m.episodeMode = true
		m.loading = true
		return m, m.playCurrent()

	case playlistAdditionMsg:
		return m, m.finishAddition(msg)

	case playlistFormMsg:
		return m, m.finishPlaylistForm(msg)

	case playlistsMsg:
		if msg.status != "" {
			// A background refresh must not steal focus or a newer load.
			if m.screen != screenList || !m.ownPlaylists || m.loading || m.plConfirm {
				return m, nil
			}
			if msg.refreshFailed {
				m.status = msg.status + " · " + i18n.T("Could not load your library.")
				return m, nil
			}
		}
		if m.form != nil {
			return m, nil
		}
		m.loading = false
		if msg.reload && !m.ownPlaylists {
			return m, nil // the user has left the list; it is reloaded on the way back
		}
		m.playlistsStale = false
		items := make([]list.Item, len(msg.playlists))
		for i, p := range msg.playlists {
			r := playlistRow(p)
			r.fromLibrary = true
			items[i] = r
		}
		// This shelf includes followed playlists. Check the creator on
		// each row before offering management actions.
		m.openPage(page{title: msg.title, items: items, ownPlaylists: true})
		m.status = msg.status
		return m, nil

	case favToggleMsg:
		m.loading = false
		if msg.err != nil {
			// Roll back the optimistic liked-set flip.
			if m.likedIDs != nil {
				if msg.liked {
					delete(m.likedIDs, msg.id)
				} else {
					m.likedIDs[msg.id] = true
				}
			}
			m.status = i18n.Tf("Error: %s", msg.err.Error())
			return m, nil
		}
		if msg.liked {
			m.status = i18n.Tf("Liked: %s", msg.name)
		} else {
			m.status = i18n.Tf("Unliked: %s", msg.name)
		}
		return m, nil

	case playlistPickMsg:
		if !m.activeEditor(msg.editor) || m.addition != nil || m.form != nil {
			return m, nil
		}
		// Snapshot the list the picker replaces (it borrows m.list), exactly like
		// the device picker — see devicesMsg for the prevScreen rationale.
		if m.screen != screenPlaylistPick {
			m.devSavedItems = m.list.Items()
			m.devSavedTitle = m.list.Title
			m.devSavedIndex = m.list.Index()
			switch m.screen {
			case screenNowPlaying, screenCredits, screenQueue, screenLyrics, screenHelp:
			default:
				m.prevScreen = m.screen
			}
		}
		m.pickIDs = msg.ids
		m.pickEditor = msg.editor
		desc := i18n.T("create a playlist with this track")
		if len(msg.ids) > 1 {
			desc = i18n.Tf("Tracks: %d", len(msg.ids))
		}
		items := []list.Item{row{
			kind: rowMenu, action: actNewPlaylist,
			title: i18n.T("New playlist…"), desc: desc,
		}}
		for _, p := range msg.playlists {
			if p.EditableBy(m.acct.UserID) {
				items = append(items, playlistRow(p))
			}
		}
		m.list.Title = i18n.T("Add to playlist")
		m.list.SetItems(items)
		m.list.ResetSelected()
		m.screen = screenPlaylistPick
		m.loading = false
		m.status = ""
		return m, nil

	case playlistOpMsg:
		m.loading = false
		if msg.err != nil {
			m.status = i18n.Tf("Error: %s", msg.err.Error())
			return m, nil
		}
		m.status = msg.status
		// Reload the playlists list so the op is visible immediately, but only
		// when it is what's on screen (create-from-picker returns to a browse list).
		m.playlistsStale = m.playlistsStale || msg.refresh
		if msg.refresh && m.screen == screenList && m.ownPlaylists {
			m.loading = true
			return m, m.reloadPlaylistsCmd()
		}
		return m, nil

	case removeTrackMsg:
		m.loading = false
		if msg.err != nil {
			m.status = i18n.Tf("Error: %s", msg.err.Error())
			return m, nil
		}
		if m.screen == screenList && m.openPlaylist.ID != "" && m.openPlaylist.ID == msg.playlist.ID {
			idx := m.list.Index()
			updated := make([]deezer.Track, 0, len(m.browse))
			removed := false
			for _, t := range m.browse {
				if !removed && t.ID == msg.trackID {
					removed = true
					continue
				}
				updated = append(updated, t)
			}
			m.browseFlow = nil
			m.browse = updated
			if removed && m.openPlaylist.TrackCount > 0 {
				m.openPlaylist.TrackCount--
			}
			items := make([]list.Item, len(updated))
			for i, t := range updated {
				items[i] = trackRow(t)
			}
			m.list.SetItems(items)
			if len(items) > 0 {
				m.list.Select(min(idx, len(items)-1))
			}
		}
		m.status = i18n.Tf("Removed %s from %s", msg.trackName, msg.playlist.Name)
		return m, nil

	case profilesMsg:
		m.loading = false
		if msg.err != nil {
			return m.Update(errMsg{msg.err})
		}
		if len(msg.profiles) == 0 {
			m.status = i18n.T("No Family profiles available")
			return m, nil
		}
		if m.screen != screenProfiles {
			m.devSavedItems = m.list.Items()
			m.devSavedTitle = m.list.Title
			m.devSavedIndex = m.list.Index()
			switch m.screen {
			case screenNowPlaying, screenCredits, screenQueue, screenLyrics, screenHelp:
			default:
				m.prevScreen = m.screen
			}
		}
		items := make([]list.Item, len(msg.profiles))
		for i, p := range msg.profiles {
			items[i] = profileRow(p)
		}
		m.list.Title = i18n.T("Switch profile")
		m.list.SetItems(items)
		m.list.ResetSelected()
		m.screen = screenProfiles
		m.status = ""
		return m, nil

	case profileSwitchedMsg:
		m.forgetOrder()
		m.closeExports()
		m.resetFilter(false)
		m.recommendations = nil
		m.bindSaved()
		m.flowPanel = nil
		if m.form != nil {
			m.leavePlaylistForm("")
		}
		m.pickIDs = nil
		m.pickEditor = deezer.PlaylistEditor{}
		m.addition = nil
		m.loading = false
		m.StartListening()
		if msg.err != nil {
			m.status = i18n.Tf("Error: %s", msg.err.Error())
			return m, nil
		}
		m.histSyncPos()
		if m.histEpisode {
			m.historyFlushNow()
		}
		m.episodeMode = false
		if m.player != nil {
			m.player.Stop()
		}
		m.listenerGen++
		m.playing, m.played = false, false
		m.playSeq++
		m.mixAsked++
		m.flow = nil
		m.q.Set(nil, 0)
		// What was open or half typed belongs to the previous listener. returnToMenu
		// below drops the pages.
		m.plTarget, m.plConfirm, m.plRemove = deezer.Playlist{}, false, nil
		m.autoplayAsk, m.autoplaySeed = false, deezer.Track{}
		m.libSeq++
		m.libKind, m.libGen, m.libStatus, m.libJob = libNone, 0, impex.Status{}, nil
		m.recents = nil
		m.closeLibraryField()
		m.likedIDs = nil
		m.shelfBusy = false
		m.lyrics = nil
		m.lyricsTrack = ""
		m.lyricsGen++
		m.lyricsPhase = lyricsNone
		m.lyricsOffset = 0
		m.curImg = nil
		m.curCover = ""
		m.curImgTrack = ""
		if m.client != nil {
			m.acct = m.client.Account()
			if m.hist != nil {
				m.hist.SetOwner(session.OwnerOf(m.client).Key())
			}
		}
		if msg.saveErr != nil {
			p := msg.profile
			m.unsavedProfile = &p
		} else {
			m.unsavedProfile = nil
		}
		m.publishAccount()
		m.publishControl()
		m.returnToMenu()
		if msg.saveErr != nil {
			m.status = i18n.Tf("Switched to %s (profile not saved)", msg.profile.Name)
		} else {
			m.status = i18n.Tf("Switched to %s", msg.profile.Name)
		}
		if m.client != nil {
			return m, m.likedIDsCmd()
		}
		return m, nil

	case profileSaveRetryMsg:
		m.loading = false
		if msg.err != nil {
			p := msg.profile
			m.unsavedProfile = &p
			m.status = i18n.Tf("Couldn't save profile: %s", msg.err.Error())
			return m, nil
		}
		m.unsavedProfile = nil
		// The row goes from the home menu, which can lie under a picker or an overlay.
		switch m.screen {
		case screenNowPlaying, screenCredits, screenQueue, screenLyrics, screenHelp:
			if m.prevScreen == screenMenu {
				m.list.SetItems(m.menuRows())
			}
		case screenMenu:
			m.list.SetItems(m.menuRows())
			m.list.Select(max(0, m.list.Index()-1))
		default:
			if m.atHome() && m.devSavedItems != nil {
				m.devSavedItems = m.menuRows()
			}
		}
		m.status = i18n.Tf("Saved profile %s", msg.profile.Name)
		return m, nil

	case searchMsg:
		m.loading = false
		r := msg.results
		items := section(i18n.T("Tracks"), r.Tracks, trackRow)
		items = append(items, section(i18n.T("Artists"), r.Artists, artistRow)...)
		items = append(items, section(i18n.T("Albums"), r.Albums, albumRow)...)
		items = append(items, section(i18n.T("Playlists"), r.Playlists, playlistRow)...)
		// Tracks are the playable context, held aside until an explicit play.
		m.openPage(page{title: msg.title, items: items, browse: r.Tracks})
		return m, nil

	case searchPageMsg:
		m.openPage(searchPage(msg))
		return m, nil

	case searchMoreMsg:
		return m, m.showMoreResults(msg)

	case streamReadyMsg:
		// The queue of a listener who has just been replaced starts nothing any more.
		if m.client != nil && !m.onScreen(m.client.UserID()) || m.episodeMode && msg.episodeOwner != podcasts.For(m.client) {
			return m, nil
		}
		// Another request may have selected even the same track again.
		if t, ok := m.q.Current(); msg.seq != m.playSeq || !ok || t.ID != msg.track.ID {
			return m, nil
		}
		m.loading = false
		m.noteCacheable(msg.track, msg.plan)
		if err := m.player.Play(msg.plan, msg.track.DurationMS); err != nil {
			m.status = i18n.Tf("Playback error: %s", err.Error())
			return m, nil
		}
		m.playing, m.played = true, true
		m.status = ""
		m.skippedInRow = 0
		// Resume: seek to the saved position once the stream is live.
		if msg.seekMS > 0 {
			m.player.SeekMS(msg.seekMS)
		}
		cmd := m.onTrackChanged(msg.track)
		// Preload the next track for a gapless/crossfaded transition, and report the
		// play to Deezer (log.listen) unless the user disabled ads/reporting.
		return m, tea.Batch(cmd, m.prefetchFlow(), m.preloadNextCmd(), m.nowPlayingCmd(msg.track.ID))

	case preloadMsg:
		if msg.plan == nil {
			return m, nil
		}
		// Drop a stale preload: if repeat/shuffle changed the upcoming track (or made
		// it non-deterministic) while this resolve was in flight, don't install it —
		// otherwise it would defeat the ClearPreload() done on those toggles.
		t, ok := m.q.PeekNext()
		if !ok || t.ID != msg.trackID {
			return m, nil
		}
		m.noteCacheable(t, msg.plan)
		m.player.Preload(msg.plan, msg.dur)
		return m, nil

	case devicesMsg:
		// Snapshot the list the picker is about to replace (it reuses m.list) and
		// remember the return screen — but only when not already on the picker, so
		// re-opening 'd' from itself can't overwrite either with device rows. Skip
		// recording an overlay as prevScreen (mirrors toggleScreen) to avoid an
		// esc self-loop when the picker is opened from another overlay.
		if m.screen != screenDevices {
			m.devSavedItems = m.list.Items()
			m.devSavedTitle = m.list.Title
			m.devSavedIndex = m.list.Index()
			switch m.screen {
			case screenNowPlaying, screenCredits, screenQueue, screenLyrics, screenHelp:
			default:
				m.prevScreen = m.screen
			}
		}
		items := make([]list.Item, len(msg.devices))
		cur := m.player.CurrentDevice()
		for i, d := range msg.devices {
			items[i] = deviceRow(d.ID, d.Name, d.ID == cur)
		}
		m.list.Title = i18n.T("Output device")
		m.list.SetItems(items)
		m.list.ResetSelected()
		m.screen = screenDevices
		m.loading = false
		m.status = ""
		return m, nil

	case lyricsMsg:
		m.loading = false
		if msg.gen != m.lyricsGen || msg.trackID != m.lyricsTrack {
			return m, nil
		}
		if msg.err != nil {
			m.lyrics = nil
			m.lyricsPhase = lyricsFailed
			return m, nil
		}
		m.lyrics = msg.lyrics
		if msg.lyrics == nil || (!msg.lyrics.IsSynced() && msg.lyrics.Plain == "") {
			m.lyricsPhase = lyricsEmpty
		} else {
			m.lyricsPhase = lyricsReady
		}
		return m, nil

	case artMsg:
		if msg.img != nil && msg.trackID == m.curImgTrack {
			m.curImg = msg.img
			m.refreshCover()
		}
		return m, nil

	case autoplayMsg:
		cur, ok := m.q.Current()
		if !ok || cur.ID != msg.seed {
			return m, nil
		}
		fresh := autoplay.Fresh(m.q.Tracks(), msg.mix)
		if msg.err != nil || len(fresh) == 0 {
			m.playing = false
			m.saveResume()
			m.status = i18n.T("Couldn't find similar tracks")
			return m, m.historyFlushCmd()
		}
		m.q.Append(fresh...)
		m.q.SetIndex(m.q.Len() - len(fresh))
		m.publishControl()
		m.status = ""
		return m, m.playCurrent()

	case trackFinishedMsg:
		if msg.trackID != "" && msg.Err == "" {
			m.hosts.NotifyFinished(msg.trackID)
		}
		// Branch on msg.Swapped (captured at the finish signal), not the live player
		// state, which a pause/stop/selection racing the signal could have changed.
		if m.flow != nil && m.player.State() == audio.Stopped && (!m.playing || m.loading) {
			// A stopped or replaced play request can leave a finish edge in
			// the channel even after its refill has arrived.
			return m, m.waitFinish()
		}
		switch {
		case msg.Swapped && m.player.State() != audio.Stopped:
			// The player gaplessly swapped in the preloaded next, which is always
			// the deterministic linear next (PeekNext). Advance the cursor to that
			// same track — NOT via Next(), which would re-evaluate shuffle/repeat at
			// finish time and could jump to a different track than the audio. No
			// re-Play(), so a user pause survives the transition.
			m.histMarkEnd(msg.PlayedMS) // the outgoing track, as far as it played
			m.cancelPendingPlay()
			m.q.AdvanceLinear()
			m.playing = true
			if t, ok := m.q.Current(); ok {
				return m, tea.Batch(m.onTrackChanged(t), m.prefetchFlow(), m.preloadNextCmd(), m.waitFinish())
			}
			return m, tea.Batch(m.historyFlushCmd(), m.waitFinish())
		case m.player.State() == audio.Stopped:
			// Track ended with no preload and nothing new started: advance + play.
			m.waitForFlow(msg)
			m.histMarkEnd(msg.PlayedMS) // advance() flushes if playback stops here
			return m, tea.Batch(m.advance(), m.waitFinish())
		default:
			// A user selection is already loading/playing — don't advance over it.
			return m, m.waitFinish()
		}

	case streamFailedMsg:
		return m, m.onStreamFailed(msg)

	case libResultMsg:
		return m.gotLibraryResult(msg)
	case libPreviewMsg:
		return m.gotLibraryPreview(msg)
	case libPollMsg:
		return m.gotLibraryPoll(msg)
	case libCommitMsg:
		return m.gotLibraryCommit(msg)

	case errMsg:
		m.loading = false
		// A browse/stream call failed because the network dropped: take over with
		// the No-Internet screen (remembering where to return) instead of leaving a
		// cryptic error in the footer. The session stays valid, so retry can just
		// go back once connectivity returns.
		if errors.Is(msg.err, deezer.ErrNoNetwork) && m.offline {
			// Already in the offline state: say why, and stay where the music is.
			m.status = i18n.T("No internet connection")
			return m, nil
		}
		if errors.Is(msg.err, deezer.ErrNoNetwork) && m.screen != screenNoInternet {
			m.prevScreen = m.screen
			m.screen = screenNoInternet
			m.status = ""
			return m, nil
		}
		if errors.Is(msg.err, deezer.ErrARLExpired) {
			m.AskLogin(i18n.T("Your login has expired."))
			return m, nil
		}
		if m.loggedOut { // Esc closed the screen, and this needs the login
			m.AskLogin("")
			return m, nil
		}
		m.status = i18n.Tf("Error: %s", msg.err.Error())
		return m, nil

	case updateCheckMsg:
		// Capture whether this reply answers a manual re-check before clearing the
		// flag: the status line is now localized, so it can't be compared against a
		// fixed English "Checking…" literal to tell manual from silent checks.
		wasManual := m.updateChecking
		m.updateChecking = false
		m.updateChecked = true
		if msg.err == nil {
			m.updateInfo = msg.info
		}
		// The silent startup check never touches m.status — the footer notice (see
		// footer()) is enough when an update exists. Only a manual re-check (About
		// screen) surfaces feedback here.
		if wasManual {
			switch {
			case msg.err != nil:
				m.status = i18n.T("Update check failed (network?)")
			case msg.info.HasUpdate:
				m.status = ""
			default:
				m.status = i18n.T("You're on the latest version.")
			}
		}
		return m, nil

	case tickMsg:
		if m.screen == screenDownloads {
			m.refreshExports()
		}
		var histFlush tea.Cmd
		// The end-of-track sleep timer stops the player without firing onFinish (so
		// the queue can't auto-advance), leaving m.playing stale. Reconcile it so the
		// footer stops showing "playing" and quit won't persist a bogus end-of-track
		// resume point.
		if m.playing && m.player.State() == audio.Stopped {
			m.playing = false
			// The player stopped without a track change (end-of-track sleep timer):
			// close the listening session at the last observed position.
			if m.histEpisode && m.player.EndedCleanly() {
				m.histMarkFull()
			}
			histFlush = m.historyFlushCmd()
		}
		m.histSyncPos() // keep the session's listened-position sample fresh
		episodeSave := m.checkpointEpisode()
		m.observeListening()
		m.publishMedia()
		m.publishControl()
		// Poll the peer on the remote-control screen and while viewing its lyrics
		// (so synced lyrics scroll with the peer's position).
		if m.remote != nil && (m.screen == screenRemoteCtl || m.screen == screenLyrics) {
			return m, tea.Batch(tickCmd(), remotePollCmd(m.remote), histFlush, episodeSave)
		}
		return m, tea.Batch(tickCmd(), histFlush, episodeSave)

	case remoteConnMsg:
		m.loading = false
		if msg.needsPairing {
			m.openPairPrompt(msg)
			return m, nil
		}
		if msg.err != nil {
			m.status = i18n.Tf("Remote: %s", msg.err.Error())
			return m, nil
		}
		m.remote = msg.client
		m.remoteAddr = msg.addr
		m.remoteName = msg.name
		m.remoteClient = msg.clientType
		m.remoteVersion = msg.version
		m.remoteState = msg.state
		m.screen = screenRemoteCtl
		name := msg.name
		if name == "" {
			name = msg.addr
		}
		m.status = i18n.Tf("Connected to %s", name)
		_ = SaveLastPeer(msg.addr)
		return m, nil

	case pairFailedMsg:
		m.loading = false
		m.search.SetValue("")
		m.status = i18n.Tf("Remote: %s", msg.err.Error())
		return m, nil

	case remoteStateMsg:
		if msg.err != nil {
			m.status = i18n.Tf("Remote: %s", msg.err.Error())
			return m, nil
		}
		prev := ""
		if m.remoteState.Track != nil {
			prev = m.remoteState.Track.ID
		}
		m.remoteState = msg.state
		next := ""
		if m.remoteState.Track != nil {
			next = m.remoteState.Track.ID
		}
		if next != prev {
			if cmd := m.noteLyricsTrack(next); cmd != nil {
				return m, cmd
			}
		}
		return m, nil

	case remoteStopDoneMsg:
		// Don't overwrite status if the user already connected to another peer.
		if m.remote != nil {
			return m, nil
		}
		if msg.err != nil {
			m.status = i18n.Tf("Disconnected, but couldn't stop remote: %s", msg.err.Error())
		} else {
			m.status = i18n.T("Stopped remote and disconnected")
		}
		return m, nil

	case webRemoteMsg:
		m.loading = false
		if msg.errStr != "" {
			m.status = i18n.Tf("Web Remote: %s", msg.errStr)
			return m, nil
		}
		m.webRemoteSrv = msg.srv
		m.webRemoteActive = msg.enabled
		m.webRemoteCode = msg.code
		m.webRemoteURL = msg.url
		m.webRemoteQR = msg.qr
		if msg.enabled {
			m.status = ""
		} else {
			m.status = i18n.T("Web remote disabled")
		}
		return m, nil

	case devicesDiscoveredMsg:
		if m.scanCancel == nil || msg.id != m.scanID {
			return m, nil
		}
		m.scanCancel = nil
		m.loading = false
		items := []list.Item{row{
			kind: rowMenu, action: actRemoteManual,
			title: i18n.T("Enter address…"), desc: i18n.T("type a host:port manually"),
		}}
		for _, p := range msg.peers {
			items = append(items, peerRow(p))
		}
		m.openPage(page{screen: screenRemote, title: i18n.T("Connect to a device"), items: items})
		if msg.err != nil {
			m.status = "Tailscale: " + msg.err.Error()
		} else if len(msg.peers) == 0 && m.tail.cfg.Provider == "system" {
			m.status = i18n.T("No player found in your tailnet. Enter its full HTTPS address.")
		} else if len(msg.peers) == 0 {
			m.status = i18n.T("No devices found — enable OPENDEEZER_CONTROL=:7654 on the target.")
		} else {
			m.status = ""
		}
		return m, nil

	case mediaCmdMsg:
		switch msg.kind {
		case "playpause":
			m.player.TogglePause()
		case "next":
			return m, tea.Batch(m.next(), nil)
		case "prev":
			return m, m.prev()
		case "stop":
			m.cancelPendingPlay()
			m.histSyncPos() // sample the position before the player forgets it
			m.player.Stop()
			m.playing = false
			m.publishMedia()
			return m, m.historyFlushCmd()
		case "seek":
			m.player.SeekMS(m.player.PositionMS() + msg.arg/1000)
		case "setpos":
			m.player.SeekMS(msg.arg / 1000)
		}
		m.publishMedia()
		return m, nil

	case controlCmdMsg:
		// Always for this player, also while the remote screen shows another one.
		// Passed on to that one, a command never ends when the players show each
		// other in a circle: this loop answers before it runs, so nobody waits.
		var cmd tea.Cmd
		switch msg.kind {
		case "playpause":
			m.player.TogglePause()
		case "next":
			cmd = m.next()
		case "prev":
			cmd = m.prev()
		case "stop":
			m.cancelPendingPlay()
			m.histSyncPos() // sample the position before the player forgets it
			m.player.Stop()
			m.playing = false
			cmd = m.historyFlushCmd()
		case "restart":
			m.player.SeekMS(0)
		case "repeat":
			m.q.CycleRepeat()
			m.player.ClearPreload() // upcoming track may differ under the new mode
			cmd = m.preloadNextCmd()
		case "shuffle":
			m.q.ToggleShuffle()
			m.player.ClearPreload()
			cmd = m.preloadNextCmd()
		case "repeat-set":
			// SET variant: absolute repeat mode from a GUI/web/SDK controller.
			m.q.SetRepeat(parseRepeatMode(msg.mode))
			cmd = m.invalidatePreload() // upcoming track may differ under the new mode
		case "shuffle-set":
			// SET variant: absolute shuffle state from a GUI/web/SDK controller.
			m.q.SetShuffle(msg.on)
			cmd = m.invalidatePreload()
		case "seek":
			m.player.SeekMS(msg.ms)
		case "volume":
			m.player.SetVolume(msg.vol)
		case "playtrack":
			cmd = m.playTrackByIDCmd(msg.id)
		case "playplaylist":
			cmd = m.playPlaylistByIDCmd(msg.id)
		case "sleep":
			m.player.SetSleepTimer(time.Duration(msg.ms)*time.Minute, msg.eot)
			m.status = sleepStatus(m.player)
		case "sleepcancel":
			m.player.CancelSleepTimer()
			m.status = i18n.T("Sleep timer off")
		}
		m.publishMedia()
		m.publishControl()
		return m, cmd

	case playNowMsg:
		if len(msg.tracks) == 0 || msg.mix != 0 && msg.mix != m.mixAsked {
			return m, nil
		}
		m.mixAsked++
		items := make([]list.Item, len(msg.tracks))
		for i, t := range msg.tracks {
			items[i] = trackRow(t)
		}
		m.flow = nil
		m.q.Set(slices.Clone(msg.tracks), 0)
		m.episodeMode = msg.episodes
		m.openPage(page{title: i18n.T("Now Playing"), items: items, browse: msg.tracks})
		return m, m.playCurrent()

	case statsMsg:
		m.loading = false
		// No browse slice: stats rows play by id.
		p := page{title: i18n.T("Stats"), items: statsItems(msg)}
		if m.list.Title == p.title {
			p.cursor = 1 // another period: stay on its row
		}
		m.openPage(p)
		return m, nil

	case statsExportedMsg:
		m.loading = false
		if msg.err != nil {
			m.status = i18n.Tf("Export failed: %s", msg.err.Error())
		} else {
			m.status = i18n.Tf("Saved to %s", msg.path)
		}
		return m, nil

	case controlMsg:
		return m.handleControl(msg)

	case controlQueueEditMsg:
		return m.handleControlQueueEdit(msg)

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	case tea.MouseMsg:
		if m.move != nil {
			return m, nil
		}
		if m.contentFilter != nil {
			return m, nil
		}
		if m.flowPanel != nil && m.screen == screenList {
			return m, nil
		}
		if m.screen == screenPlaylistPrompt || m.addition != nil {
			return m, nil
		}
		if msg.Button == tea.MouseButtonLeft && msg.Action == tea.MouseActionPress {
			m.cancelDeviceScan()
		}
		return m.handleMouse(msg)

	case tea.KeyMsg:
		if m.scanCancel != nil {
			m.cancelDeviceScan()
			if msg.String() == "esc" || msg.String() == "backspace" {
				return m, nil
			}
		}
		_, cmd := m.handleKey(msg)
		return m, tea.Batch(cmd, m.refreshSettings())
	}

	// Delegate to the active sub-component.
	return m.delegate(msg)
}

func (m *Model) delegate(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	if m.screen == screenPlaylistPrompt {
		return m, m.form.input(msg)
	}
	if m.screen == screenSearch {
		m.search, cmd = m.search.Update(msg)
		return m, cmd
	}
	m.list, cmd = m.list.Update(msg)
	return m, cmd
}

func (m *Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.move != nil && msg.String() != "ctrl+c" && msg.String() != "q" {
		return m, m.moveKey(msg.String())
	}
	if m.screen == screenDownloads && msg.String() != "ctrl+c" && msg.String() != "q" {
		return m, m.exportKey(msg)
	}
	// No-Internet screen: retry re-establishes the session (a fresh login round-
	// trip doubles as a connectivity probe); on success loginDoneMsg lands us back
	// in the app. If the session is still valid (in-session drop), retry still just
	// re-logs in — cheap and it confirms the network is back.
	if m.screen == screenNoInternet {
		switch msg.String() {
		case "r", "enter":
			if m.loading {
				return m, nil
			}
			m.loading = true
			m.status = ""
			return m, m.loginCmd("")
		case "o":
			// The network is gone, the cached tracks are not.
			if m.cachedCount() > 0 && !m.loading {
				m.openCachedList(0)
			}
			return m, nil
		case "q", "ctrl+c":
			m.shutdown()
			return m, tea.Quit
		}
		return m, nil
	}

	if m.screen == screenLogin {
		return m.handleLoginKey(msg)
	}

	if m.contentFilter != nil {
		if m.screen == screenMenu && msg.String() != "ctrl+c" && msg.String() != "q" {
			return m, m.contentFilterKey(msg.String())
		}
		m.closeFilter()
	}

	if m.recommendations != nil {
		if m.screen == screenMenu && msg.String() != "ctrl+c" && msg.String() != "q" {
			return m, m.recommendationKey(msg.String())
		}
		m.recommendations = nil
	}

	if m.flowPanel != nil {
		if m.screen == screenList && m.browseFlow == m.flowPanel.source && msg.String() != "ctrl+c" && msg.String() != "q" {
			return m, m.flowPanelKey(msg.String())
		}
		m.flowPanel = nil
	}

	// Remote-control screens own their keys.
	if m.screen == screenRemoteCtl {
		return m.handleRemoteKey(msg)
	}
	if m.screen == screenRemotePair {
		return m.handlePairKey(msg)
	}
	if m.screen == screenRemoteInput {
		switch msg.String() {
		case "esc":
			m.search.Blur()
			m.returnToMenu()
			m.status = ""
			return m, nil
		case "enter":
			if m.search.Value() == "" {
				return m, nil
			}
			m.loading = true
			m.status = i18n.T("Connecting…")
			return m, m.remoteConnectCmd(m.search.Value(), true) // manual: trusted, may use token
		}
		var cmd tea.Cmd
		m.search, cmd = m.search.Update(msg)
		return m, cmd
	}

	if m.screen == screenWebRemote {
		return m.handleWebRemoteKey(msg)
	}

	if m.addition != nil && msg.String() != "ctrl+c" && msg.String() != "q" {
		return m, m.additionKey(msg)
	}
	// Library file path and preview own their keys, including letters a path can contain.
	if m.screen == screenLibraryPath {
		return m.handleLibraryPathKey(msg)
	}
	if m.screen == screenLibraryPreview {
		return m.handleLibraryPreviewKey(msg)
	}

	if m.screen == screenDownloadDir {
		switch msg.String() {
		case "esc":
			m.search.Blur()
			m.screen, m.status = screenList, ""
			return m, nil
		case "enter":
			return m, m.saveDownloadDir(strings.TrimSpace(m.search.Value()))
		}
		var cmd tea.Cmd
		m.search, cmd = m.search.Update(msg)
		return m, cmd
	}

	// Playlist form (create / edit).
	if m.screen == screenPlaylistPrompt {
		return m, m.playlistKey(msg)
	}

	// Search input captures most keys; handle it first.
	if m.screen == screenSearch {
		if cmd, ok := m.recentKey(msg.String()); ok {
			return m, cmd
		}
		switch msg.String() {
		case "esc":
			m.search.Blur()
			m.screen = m.searchReturn
			return m, nil
		case "enter":
			q := m.search.Value()
			if q == "" {
				return m, nil
			}
			m.loading = true
			if !m.searchPodcast && deezer.LooksLikeLink(q) {
				m.status = i18n.T("Loading…")
				return m, m.openLinkCmd(q)
			}
			if m.searchPodcast {
				m.status = i18n.T("Searching…")
				return m, m.podcastSearchCmd(q)
			}
			m.status = i18n.T("Searching…")
			return m, m.searchCmd(q)
		}
		var cmd tea.Cmd
		m.search, cmd = m.search.Update(msg)
		return m, cmd
	}

	// Help is taller than many terminals. Scroll it directly instead of moving
	// the hidden list underneath the overlay.
	if m.screen == screenHelp {
		switch msg.String() {
		case "down", "j":
			m.helpOffset++
			return m, nil
		case "up", "k":
			m.helpOffset = max(0, m.helpOffset-1)
			return m, nil
		case "pgdown":
			m.helpOffset += max(1, m.height/2)
			return m, nil
		case "pgup":
			m.helpOffset = max(0, m.helpOffset-max(1, m.height/2))
			return m, nil
		case "home", "g":
			m.helpOffset = 0
			return m, nil
		case "end", "G":
			m.helpOffset = 1 << 30 // clamped to the last page by helpView
			return m, nil
		}
	}

	// Interactive queue view: cursor navigation + in-place editing. Unhandled
	// keys fall through to the global bindings (space, n/p, u to close, …).
	if m.screen == screenQueue {
		n := m.q.Len()
		switch msg.String() {
		case "N":
			if n == 0 || m.episodeMode || m.remote != nil || m.loading {
				return m, nil
			}
			ids := make([]string, n)
			for i, t := range m.q.Tracks() {
				ids[i] = t.ID
			}
			return m, m.openPlaylistForm(deezer.Playlist{}, ids, screenQueue)
		case "down", "j":
			if m.queueSel < n-1 {
				m.queueSel++
			}
			return m, nil
		case "up", "k":
			if m.queueSel > 0 {
				m.queueSel--
			}
			return m, nil
		case "pgdown":
			m.queueSel = min(max(0, n-1), m.queueSel+max(1, m.height/2))
			return m, nil
		case "pgup":
			m.queueSel = max(0, m.queueSel-max(1, m.height/2))
			return m, nil
		case "g", "home":
			m.queueSel = 0
			return m, nil
		case "G", "end":
			m.queueSel = max(0, n-1)
			return m, nil
		case "enter":
			return m, m.queueJump(m.queueSel)
		case "x":
			return m, m.queueRemove(m.queueSel)
		case "J":
			return m, m.queueMove(m.queueSel, m.queueSel+1)
		case "K":
			return m, m.queueMove(m.queueSel, m.queueSel-1)
		}
	}

	// Let the list own keys while filtering (so typing works).
	if m.screen == screenSaved {
		return m, m.savedKeys(msg)
	}
	if m.list.FilterState() == list.Filtering {
		var cmd tea.Cmd
		m.list, cmd = m.list.Update(msg)
		return m, cmd
	}

	// An asynchronous status update may have replaced the question.
	if m.plConfirm && m.status != m.playlistConfirmation() {
		m.plConfirm, m.plRemove = false, nil
	}

	// The footer advertises X while an update is visible, even on an owned playlist.
	if msg.String() == "X" && m.updateInfo.HasUpdate && !m.updateDismissed {
		m.updateDismissed = true
		return m, nil
	}

	// Both destructive actions require y. Swallow unrelated keys until answered.
	if m.plConfirm {
		switch msg.String() {
		case "y", "Y":
			track := m.plRemove
			m.plConfirm, m.plRemove = false, nil
			w, ok := m.writer()
			if !ok {
				m.status = ""
				return m, nil
			}
			if track != nil {
				// The list may have changed while the question was on screen.
				it, ok := m.list.SelectedItem().(row)
				if m.screen != screenList || m.openPlaylist.ID != m.plTarget.ID || !ok || it.kind != rowTrack || it.track.ID != track.ID {
					m.status = ""
					return m, nil
				}
				m.loading = true
				m.status = i18n.T("Removing…")
				return m, m.removeFromPlaylistCmd(w, m.plTarget, *track)
			}
			if selected, ok := m.selectedOwnPlaylist(); !ok || selected.ID != m.plTarget.ID {
				m.status = ""
				return m, nil
			}
			m.loading = true
			m.status = i18n.T("Deleting…")
			return m, m.deletePlaylistCmd(w, m.plTarget)
		case "n", "N", "esc":
			m.plConfirm, m.plRemove = false, nil
			m.status = ""
		}
		return m, nil
	}

	if m.screen == screenList && (msg.String() == "F" || msg.String() == "P") {
		if it, ok := m.list.SelectedItem().(row); ok && msg.String() == "F" && (it.kind == rowAlbum || it.kind == rowArtist || it.kind == rowPlaylist) {
			return m, m.changeLibrary(it)
		}
		if it, ok := m.list.SelectedItem().(row); ok && (it.kind == rowPodcast && msg.String() == "F" || it.kind == rowEpisode && msg.String() == "P") {
			return m, m.podcastKey(it)
		}
	}
	// Same for clearing the cache.
	if m.cacheConfirm {
		m.cacheConfirm = false
		m.status = ""
		if s := msg.String(); (s == "y" || s == "Y") && m.onCachedList() {
			m.clearCached()
		}
		return m, nil
	}

	if m.autoplayAsk {
		switch msg.String() {
		case "y", "Y":
			m.autoplayAsk = false
			_ = config.SaveAutoplay(true)
			m.status = i18n.T("Autoplay on")
			return m, m.autoplayCmd(m.autoplaySeed)
		case "n", "N", "esc":
			m.autoplayAsk = false
			_ = config.MarkAutoplayOffered()
			m.playing = false
			m.saveResume()
			m.status = i18n.T("Autoplay off")
			return m, m.historyFlushCmd()
		}
		return m, nil
	}

	if msg.String() == "O" && (m.screen == screenMenu || m.screen == screenList) && !m.loading {
		src := m.selectedSave()
		if src.Kind != "" {
			if m.offline {
				m.status = i18n.T("No internet connection")
				return m, nil
			}
			return m, m.openSaved(src)
		}
	}
	if m.offlineBlocked(msg.String()) {
		return m, nil
	}

	switch msg.String() {
	case "ctrl+c", "q":
		m.retireMove()
		m.shutdown()
		return m, tea.Quit
	case " ":
		// Driving a peer: transport keys target the peer, not the local player.
		if m.remote != nil {
			return m, remoteCmd(m.remote.PlayPause)
		}
		_, hasCur := m.q.Current()
		if spaceRetries(m.player.State(), m.player.LastError(), hasCur) {
			return m, m.playCurrent()
		}
		m.player.TogglePause()
		return m, nil
	case "n":
		// On a browse list with a track row selected, n queues it to play next
		// (see also e). Everywhere else it stays "next track".
		if t, ok := m.selectedBrowseTrack(); ok {
			m.q.InsertAfterCurrent(t)
			m.publishControl()
			m.status = i18n.Tf("Playing next: %s", t.Name)
			return m, m.invalidatePreload()
		}
		// Transport "next": drive the peer when connected (e.g. on the remote
		// lyrics/now-playing screens), otherwise the local queue.
		if m.remote != nil {
			return m, remoteCmd(m.remote.Next)
		}
		return m, m.next()
	case "e":
		// Add the selected browse track to the end of the queue.
		if t, ok := m.selectedBrowseTrack(); ok {
			m.q.Append(t)
			m.publishControl()
			m.status = i18n.Tf("Added to queue: %s", t.Name)
			return m, m.invalidatePreload()
		}
		return m, nil
	case "p":
		if m.remote != nil {
			return m, remoteCmd(m.remote.Prev)
		}
		return m, m.prev()
	case "o":
		return m.openTrackDetails()
	case "m":
		// Start radio: a mix seeded from the selected track/artist (browse lists,
		// queue view) or the current track (now playing) replaces the queue.
		return m.startRadio()
	case "b", "B", "v":
		return m, m.openFlowPanel(msg.String())
	case "f":
		// Toggle like on the highlighted track row, else the current track. The
		// cached liked set flips optimistically; favToggleMsg rolls back on error.
		var t deezer.Track
		if it, ok := m.list.SelectedItem().(row); ok && it.kind == rowTrack && m.screen == screenList {
			t = it.track
		} else if ct, ok := m.q.Current(); ok && !m.episodeMode {
			t = ct
		} else {
			return m, nil
		}
		if m.offline {
			m.status = i18n.T("No internet connection")
			return m, nil
		}
		w, ok := m.writer()
		if !ok {
			return m, nil
		}
		like := !m.likedIDs[t.ID]
		if m.likedIDs == nil {
			m.likedIDs = map[string]bool{}
		}
		if like {
			m.likedIDs[t.ID] = true
			m.status = i18n.T("Liking…")
		} else {
			delete(m.likedIDs, t.ID)
			m.status = i18n.T("Unliking…")
		}
		return m, m.favToggleCmd(w, t, like)
	case "a":
		if it, ok := m.list.SelectedItem().(row); ok && (it.kind == rowTrack || it.kind == rowAlbum) && m.screen == screenList && !m.loading && !m.filterJobs.switching {
			m.loading = true
			m.status = i18n.T("Loading…")
			return m, m.playlistPickCmd(it)
		}
		return m, nil
	case "r":
		// Driving a peer: forward the repeat cycle and let the peer's reported
		// state drive the display — do NOT mutate the local queue (it would drift
		// from the peer). A command from the control API is for this player, see
		// controlCmdMsg.
		if m.remote != nil {
			return m, remoteCmd(m.remote.CycleRepeat)
		}
		m.status = i18n.Tf("Repeat: %s", i18n.T(m.q.CycleRepeat().String()))
		m.publishControl()
		// The upcoming track may have changed; drop the stale linear preload and
		// re-preload for the new mode (no-op preload when now non-deterministic).
		m.player.ClearPreload()
		return m, m.preloadNextCmd()
	case "z":
		// Driving a peer: forward the shuffle toggle without mutating local state.
		if m.remote != nil {
			return m, remoteCmd(m.remote.ToggleShuffle)
		}
		if m.q.ToggleShuffle() {
			m.status = i18n.T("Shuffle on")
		} else {
			m.status = i18n.T("Shuffle off")
		}
		m.publishControl()
		m.player.ClearPreload()
		return m, m.preloadNextCmd()
	case "g":
		m.list.Select(0)
		return m, nil
	case "G":
		if n := len(m.list.Items()); n > 0 {
			m.list.Select(n - 1)
		}
		return m, nil
	case "u":
		// On the About screen, "u" is a manual "check for updates" instead
		// of the usual queue shortcut (pointless there anyway).
		if m.screen == screenCredits {
			if m.updateChecking {
				return m, nil
			}
			m.updateChecking = true
			m.status = i18n.T("Checking for updates…")
			return m, m.updateCheckCmd()
		}
		m.toggleScreen(screenQueue)
		if m.screen == screenQueue {
			m.queueSel = max(0, m.q.Index()) // open with the cursor on the playing track
		}
		return m, nil
	case ",":
		m.openSettings()
		return m, nil
	case "t":
		m.status = i18n.Tf("Theme: %s", m.cycleTheme())
		return m, nil
	case "T":
		// Cycle the sleep timer: off → 15 → 30 → 45 → 60 min → end-of-track → off.
		m.cycleSleepTimer()
		m.status = sleepStatus(m.player)
		return m, nil
	case "R":
		if p, ok := m.selectedOwnPlaylist(); ok {
			return m, m.openPlaylistForm(p, nil, screenList)
		}
		if m.screen == screenList && m.ownPlaylists {
			// R is reserved for settings here, even on a read-only row.
			return m, nil
		}
		on := !m.player.ReplayGain()
		m.player.SetReplayGain(on)
		_ = SaveReplayGain(on)
		if on {
			m.status = i18n.T("ReplayGain on (loudness normalization)")
		} else {
			m.status = i18n.T("ReplayGain off")
		}
		return m, nil
	case "E":
		on := !m.player.EQEnabled()
		m.player.SetEQEnabled(on)
		if on {
			m.status = i18n.Tf("Equalizer on (%s)", m.player.EQPreset())
		} else {
			m.status = i18n.T("Equalizer off")
		}
		return m, nil
	case "ctrl+e":
		// Cycle the EQ preset; wraps to the first after the last (a "custom"
		// state restarts the cycle).
		names := audio.EQPresetNames
		cur := m.player.EQPreset()
		next := names[0]
		for i, n := range names {
			if n == cur {
				next = names[(i+1)%len(names)]
				break
			}
		}
		_ = m.player.SetEQPreset(next)
		if m.player.EQEnabled() {
			m.status = i18n.Tf("EQ preset: %s", next)
		} else {
			m.status = i18n.Tf("EQ preset: %s (equalizer off — E to enable)", next)
		}
		return m, nil
	case "M":
		on := !m.player.MonoDownmix()
		m.player.SetMonoDownmix(on)
		if on {
			m.status = i18n.T("Mono downmix on")
		} else {
			m.status = i18n.T("Mono downmix off")
		}
		return m, nil
	case "d":
		// Output device picker.
		m.loading = true
		m.status = i18n.T("Loading…")
		return m, m.devicesCmd()
	case "x":
		// Cycle crossfade: 0 → 3s → 6s → 12s → 0.
		next := map[int]int{0: 3000, 3000: 6000, 6000: 12000, 12000: 0}[m.player.CrossfadeMS()]
		m.player.SetCrossfadeMS(next)
		_ = SaveCrossfadeMS(next)
		if next == 0 {
			m.status = i18n.T("Crossfade off")
		} else {
			m.status = i18n.Tf("Crossfade %ds", next/1000)
		}
		return m, nil
	case "S":
		// The next speed for podcast episodes; after the fastest comes the slowest.
		speeds := audio.EpisodeSpeeds()
		next := speeds[0]
		for _, v := range speeds {
			if v > m.player.EpisodeSpeed() {
				next = v
				break
			}
		}
		m.player.SetEpisodeSpeed(next)
		m.status = i18n.Tf("Podcast speed: %s", speedText(next))
		m.publishMedia()
		m.publishControl()
		return m, nil
	case "ctrl+g":
		on := !m.player.Gapless()
		m.player.SetGapless(on)
		_ = SaveGapless(on)
		if on {
			m.status = i18n.T("Gapless on")
		} else {
			m.status = i18n.T("Gapless off")
		}
		return m, nil
	case "ctrl+a":
		on, _ := config.LoadAutoplay()
		_ = config.SaveAutoplay(!on)
		if !on {
			m.status = i18n.T("Autoplay on")
		} else {
			m.status = i18n.T("Autoplay off")
		}
		return m, nil
	case "l":
		// Show synced lyrics for the current track. When a remote device is
		// connected, use the remote's now-playing track instead of the local queue.
		var t deezer.Track
		if m.remote != nil && m.remoteState.Track != nil {
			t = remoteTrack(m.remoteState.Track)
		} else if ct, ok := m.q.Current(); ok {
			t = ct
		} else {
			return m, nil
		}
		return m, m.openLyrics(t)
	case "+", "=":
		// Driving a peer: adjust the peer's volume (from its reported state).
		if m.remote != nil {
			return m, remoteVolumeCmd(m.remote, m.remoteState.Volume+0.1)
		}
		m.status = volStatus(m.player.AddVolume(0.1))
		return m, nil
	case "-", "_":
		if m.remote != nil {
			return m, remoteVolumeCmd(m.remote, m.remoteState.Volume-0.1)
		}
		m.status = volStatus(m.player.AddVolume(-0.1))
		return m, nil
	case "left":
		if m.changeBand(-1) {
			return m, nil
		}
		// Driving a peer: seek the peer relative to its reported position.
		if m.remote != nil {
			return m, remoteSeekCmd(m.remote, m.remoteState.PositionMS-10000)
		}
		if m.histEpisode {
			m.player.SeekMS(max(0, m.player.PositionMS()-15000))
		} else {
			m.player.SeekMS(m.player.PositionMS() - 10000)
		}
		return m, nil
	case "right":
		if m.changeBand(1) {
			return m, nil
		}
		if m.remote != nil {
			return m, remoteSeekCmd(m.remote, m.remoteState.PositionMS+10000)
		}
		if m.histEpisode {
			m.player.SeekMS(m.player.PositionMS() + 30000)
		} else {
			m.player.SeekMS(m.player.PositionMS() + 10000)
		}
		return m, nil
	case "h":
		q := (m.client.Quality() + 1) % 3
		m.client.SetQuality(q)
		_ = SaveQuality(q)
		switch q {
		case 2:
			m.status = i18n.T("Audio quality: HiFi (FLAC)")
		case 1:
			m.status = i18n.T("Audio quality: High (MP3 320)")
		default:
			m.status = i18n.T("Audio quality: Normal (MP3 128)")
		}
		return m, nil
	case "D":
		m.openExports(true)
		return m, nil
	case "A":
		// Toggle Deezer Free's play-reporting/ads (free accounts only). Paid plans
		// have no ads, so it's a no-op there.
		if m.acct.Premium {
			m.status = i18n.T("Your plan has no ads")
			return m, nil
		}
		off := !m.client.AdsDisabled()
		m.client.SetAdsDisabled(off)
		_ = config.SaveAdsDisabled(off)
		if off {
			m.status = i18n.T("Ads off — plays no longer reported (at your own risk: breaks Deezer's terms, denies artists their play count)")
		} else {
			m.status = i18n.T("Ads on — plays reported to Deezer (supports artists)")
		}
		return m, nil
	case "s":
		// Driving a peer: stop the peer's playback, not the local player.
		if m.remote != nil {
			return m, remoteCmd(m.remote.Stop)
		}
		m.cancelPendingPlay()
		m.histSyncPos() // sample the position before the player forgets it
		m.player.Stop()
		m.playing = false
		return m, m.historyFlushCmd()
	case "/":
		m.openSearch(false)
		return m, nil
	case "c":
		m.toggleScreen(screenNowPlaying)
		return m, nil
	case "y":
		kind, id := m.shareTarget()
		if url := deezer.ShareURL(kind, id); url != "" {
			m.status = url
		} else {
			m.status = i18n.T("Nothing to share")
		}
		return m, nil
	case "?":
		if m.screen != screenHelp {
			m.helpOffset = 0
		}
		m.toggleScreen(screenHelp)
		return m, nil
	case "i":
		m.toggleScreen(screenCredits)
		return m, nil
	case "U":
		// Open the available update's release page. Never downloads or
		// installs anything itself.
		if m.updateInfo.HasUpdate && m.updateInfo.URL != "" {
			openInBrowser(m.updateInfo.URL)
			m.updateDismissed = true
		}
		return m, nil
	case "J", "K":
		if m.screen == screenList && m.openPlaylist.ID != "" {
			return m, m.beginMove(msg.String())
		}
	case "X", "delete":
		if it, ok := m.list.SelectedItem().(row); ok && m.screen == screenMenu && it.action == actResume {
			if err := session.Clear(m.owner()); err != nil {
				m.status = i18n.T("Couldn't delete the saved session")
				return m, nil
			}
			m.list.SetItems(m.menuRows())
			return m, nil
		}
		if m.filterJobs.switching && !m.onCachedList() {
			return m, nil
		}
		if msg.String() == "X" {
			if p, ok := m.selectedOwnPlaylist(); ok {
				m.plConfirm = true
				m.plTarget = p
				m.status = m.playlistConfirmation()
				return m, nil
			}
		}
		if m.screen == screenList && m.openPlaylist.ID != "" {
			if it, ok := m.list.SelectedItem().(row); ok && it.kind == rowTrack {
				m.plConfirm = true
				m.plTarget = m.openPlaylist
				m.plRemove = &it.track
				m.status = m.playlistConfirmation()
				return m, nil
			}
		}
		// On the cached-tracks list, X/delete removes the highlighted track
		// from the disk.
		if m.onCachedList() {
			m.removeCached()
			return m, nil
		}
		if msg.String() == "X" {
			// Dismiss the footer's "update available" notice for this session.
			m.updateDismissed = true
		}
		return m, nil
	case "C":
		// On the cached-tracks list, C empties the cache (after a y/n confirm).
		if m.onCachedList() {
			m.cacheConfirm = true
			m.status = i18n.T("Clear cache? Cached tracks and offline collections are deleted for every profile on this computer. (y/n)")
		}
		return m, nil
	case "N":
		// New empty playlist, from the playlists screen.
		if m.screen == screenList && m.ownPlaylists {
			return m, m.openPlaylistForm(deezer.Playlist{}, nil, screenList)
		}
		return m, nil
	case "ctrl+f":
		// Start the local list filter (the list's Filter binding is ctrl+f, "/"
		// being Deezer search) — but only where the list is the visible body, so
		// an overlay can't put the hidden list into filtering mode.
		switch m.screen {
		case screenMenu, screenList, screenDevices, screenRemote, screenPlaylistPick, screenProfiles:
			var cmd tea.Cmd
			m.list, cmd = m.list.Update(msg)
			return m, cmd
		}
		return m, nil
	case "esc", "backspace", "alt+left":
		// An applied local filter clears first; a second esc then navigates.
		// (While typing the filter, the FilterState()==Filtering block above owns
		// esc via the list's cancel binding.)
		if m.list.FilterState() == list.FilterApplied {
			switch m.screen {
			case screenMenu, screenList, screenDevices, screenRemote, screenPlaylistPick, screenProfiles:
				m.list.ResetFilter()
				return m, nil
			}
		}
		switch m.screen {
		case screenNowPlaying, screenCredits, screenQueue, screenLyrics, screenHelp:
			m.screen = m.prevScreen
		case screenDevices, screenPlaylistPick, screenProfiles:
			m.restoreList() // the picker replaced m.list; put the browse list back
			m.screen = m.prevScreen
		case screenList, screenRemote:
			return m, m.back()
		}
		return m, nil
	case "enter":
		return m.activate()
	}

	var cmd tea.Cmd
	before := m.list.Index()
	m.list, cmd = m.list.Update(msg)
	m.skipHeader(m.list.Index() >= before)
	return m, cmd
}

// startRadio handles the 'm' key: pick a mix seed from context and start it.
// On a browse list the selected row decides (track row → song radio, artist
// row → artist radio, stats row → song radio); with no seed row on an artist
// page, the page's artist seeds. On the queue view the cursor row seeds; on
// now-playing (and anywhere else) the current track does. Podcast episodes
// have no mixes.
func (m *Model) startRadio() (tea.Model, tea.Cmd) {
	radio := func(cmd tea.Cmd) (tea.Model, tea.Cmd) {
		m.loading = true
		m.status = i18n.T("Starting radio…")
		return m, cmd
	}
	if m.screen == screenList {
		if it, ok := m.list.SelectedItem().(row); ok {
			switch {
			case it.kind == rowTrack:
				return radio(m.trackMixCmd(it.track.ID))
			case it.kind == rowArtist:
				return radio(m.artistMixCmd(it.artist.ID))
			case it.kind == rowHistory && it.histID != "":
				return radio(m.trackMixCmd(it.histID))
			}
		}
		if m.pageArtist.ID != "" {
			return radio(m.artistMixCmd(m.pageArtist.ID))
		}
		return m, nil
	}
	if m.screen == screenQueue && !m.episodeMode {
		if ts := m.q.Tracks(); m.queueSel >= 0 && m.queueSel < len(ts) {
			return radio(m.trackMixCmd(ts[m.queueSel].ID))
		}
		return m, nil
	}
	if t, ok := m.q.Current(); ok && !m.episodeMode {
		return radio(m.trackMixCmd(t.ID))
	}
	return m, nil
}

// openSearch records where the search overlay was opened and resets its mode.
// Keeping a dedicated return screen avoids corrupting prevScreen, which belongs
// to now-playing/help/lyrics overlays that may themselves open search.
func (m *Model) openSearch(podcasts bool) {
	m.searchReturn = m.screen
	m.searchPodcast = podcasts
	m.search.SetValue("")
	m.search.Focus()
	m.loadRecentSearches()
	m.status = ""
	m.screen = screenSearch
}

// activate handles Enter on the selected row.
func (m *Model) activate() (tea.Model, tea.Cmd) {
	if m.screen == screenDownloads {
		return m, m.exportKey(tea.KeyMsg{Type: tea.KeyEnter})
	}
	if m.screen == screenSaved {
		return m, m.savedEnter()
	}
	it, ok := m.list.SelectedItem().(row)
	if !ok {
		return m, nil
	}
	switch it.kind {
	case rowMenu:
		if m.screen == screenMenu {
			m.homeAction = it.action
		}
		switch it.action {
		case actLiked:
			m.status = i18n.T("Loading…")
			m.loading = true
			return m, m.favoritesCmd()
		case actPlaylists:
			m.status = i18n.T("Loading…")
			m.loading = true
			return m, m.playlistsCmd()
		case actAlbums, actArtists:
			m.status = i18n.T("Loading…")
			m.loading = true
			return m, m.shelfCmd(it.action)
		case actExportLikes:
			m.openLibraryPath(libExportLikes, false)
			return m, nil
		case actBackupLibrary:
			m.openLibraryPath(libBackup, false)
			return m, nil
		case actImportPlaylist:
			m.openLibraryPath(libImport, false)
			return m, nil
		case actRestoreLibrary:
			m.openLibraryPath(libRestore, false)
			return m, nil
		case actCharts:
			m.status = i18n.T("Loading…")
			m.loading = true
			return m, m.chartsCmd()
		case actForYou:
			m.status = i18n.T("Loading…")
			m.loading = true
			return m, m.forYouCmd()
		case actExplore:
			m.status = i18n.T("Loading…")
			m.loading = true
			return m, m.exploreCmd()
		case actGenre:
			m.status = i18n.T("Loading…")
			m.loading = true
			return m, m.genreCmd(it.key, it.title)
		case actStation:
			m.status = i18n.T("Starting radio…")
			m.loading = true
			return m, m.stationCmd(it.key)
		case actSearchAll:
			return m, m.openAllResults(it)
		case actSearchMore:
			return m, m.searchMoreCmd(it)
		case actContentFilter:
			return m, m.openContentFilter()
		case actRecommendations:
			return m, m.openRecommendations()
		case actFlow:
			var cmd tea.Cmd
			if it.tuner == nil {
				cmd = m.flowCmd()
			} else {
				mix, err := it.tuner.NewSession()
				if err != nil {
					return m, nil
				}
				cmd = m.forListener(flowTracksCmd(mix, it.title))
			}
			m.status = i18n.T("Loading…")
			m.loading = true
			return m, cmd
		case actSearch:
			m.openSearch(false)
			return m, nil
		case actStats:
			m.status = i18n.T("Loading…")
			m.loading = true
			return m, m.statsCmd()
		case actStatsPeriod:
			m.statsPeriod = (m.statsPeriod + 1) % len(statsPeriods)
			m.status = i18n.T("Loading…")
			m.loading = true
			return m, m.statsCmd()
		case actStatsExport:
			m.status = i18n.T("Loading…")
			m.loading = true
			return m, m.statsExportCmd()
		case actSettings:
			m.openSettings()
			return m, nil
		case actEqualizer:
			m.openPage(page{title: i18n.T("Equalizer"), key: equalizerPage, items: m.equalizerRows()})
			return m, nil
		case actKey:
			return m.pressSetting(it.key)
		case actCacheSize:
			m.nextCacheSize()
			return m, m.refreshSettings()
		case actDownloadDir:
			m.askDownloadDir()
			return m, nil
		case actSaved:
			return m, m.openSaved(offline.Source{})
		case actDownloads:
			m.openExports(false)
			return m, nil
		case actCached:
			m.openCachedList(0)
			return m, nil
		case actReconnect:
			return m, m.reconnectCmd()
		case actPodcasts:
			m.loading = true
			return m, m.myPodcasts()
		case actPodcastFeed:
			if m.podcastOwner != podcasts.For(m.client) {
				return m, nil
			}
			m.loading = true
			m.status = i18n.T("Refreshing podcasts…")
			return m, m.podcastFeed()
		case actPodcastSearch:
			m.openSearch(true)
			return m, nil
		case actRemote:
			m.loading = true
			m.status = i18n.T("Scanning…")
			return m, m.discoverDevicesCmd()
		case actWebRemote:
			m.screen = screenWebRemote
			m.status = ""
			return m, nil
		case actProfiles:
			m.loading = true
			m.status = i18n.T("Loading…")
			return m, m.profilesCmd()
		case actRetryProfileSave:
			if m.unsavedProfile == nil {
				return m, nil
			}
			return m, m.retrySaveProfileCmd(*m.unsavedProfile)
		case actLanguage:
			// Cycle the UI language and rebuild the home menu so every row
			// re-renders in the new language (the list holds a static snapshot of
			// its items; overlays/footer re-read T() every frame on their own).
			name := m.cycleLanguage()
			idx := m.list.Index()
			m.list.SetItems(m.menuRows())
			if idx >= 0 && idx < len(m.list.Items()) {
				m.list.Select(idx)
			}
			m.status = i18n.Tf("Language: %s", name)
			return m, nil
		case actRemoteManual:
			m.search.SetValue(LoadLastPeer())
			m.search.Focus()
			m.screen = screenRemoteInput
			m.status = ""
			return m, nil
		case actResume:
			if s := session.Load(m.owner()); s != nil {
				m.mixAsked++
				m.flow = nil
				m.q.Set(s.Queue(), s.Index)
				m.episodeMode = false
				return m, m.playCurrentAt(s.PositionMS)
			}
			return m, nil
		case actNewPlaylist:
			m.restoreList()
			m.screen = m.prevScreen
			if !m.activeEditor(m.pickEditor) {
				return m, nil
			}
			return m, m.openPlaylistForm(deezer.Playlist{}, m.pickIDs, m.prevScreen)
		}
	case rowTrack, rowCached:
		if it.mix {
			return m.startRadio()
		}
		// Explicit play: commit the browsed list to the play queue at this row.
		// This is the only place browsing turns into the live queue.
		return m, m.playBrowsed(it.track.ID, false)
	case rowHistory:
		// Stats rows carry only the track id — fetch the full track and play it
		// (same path as the control API's "play track <id>").
		if it.episode.ID != "" {
			m.mixAsked++
			m.q.Set([]deezer.Track{it.episode.AsTrack()}, 0)
			m.episodeMode = true
			return m, m.playCurrent()
		}
		if it.histID == "" {
			return m, nil
		}
		m.status = i18n.T("Loading…")
		m.loading = true
		return m, m.playTrackByIDCmd(it.histID)
	case rowArtist:
		m.status = i18n.T("Loading…")
		m.loading = true
		return m, m.artistPageCmd(it.artist)
	case rowPodcast:
		if m.podcastOwner != podcasts.For(m.client) {
			return m, nil
		}
		m.status = i18n.T("Loading…")
		m.loading = true
		return m, m.episodesCmd(it.podcast)
	case rowEpisode:
		if m.podcastOwner != podcasts.For(m.client) {
			return m, nil
		}
		// Explicit play: commit the browsed episodes to the play queue at this row.
		return m, m.playBrowsed(it.episode.ID, true)
	case rowDevice:
		if err := m.player.SetDevice(it.deviceID); err != nil {
			m.status = i18n.Tf("Device error: %s", err.Error())
		} else {
			_ = SaveAudioDevice(it.deviceID)
			m.status = i18n.Tf("Output: %s", it.title)
		}
		m.restoreList() // the picker replaced m.list; put the browse list back
		m.screen = m.prevScreen
		return m, nil
	case rowProfile:
		if m.filterJobs.switching {
			return m, nil
		}
		if it.profile.Current {
			if m.unsavedProfile != nil && m.unsavedProfile.UserID == it.profile.UserID {
				m.restoreList()
				m.screen = m.prevScreen
				return m, m.retrySaveProfileCmd(it.profile)
			}
			m.restoreList()
			m.screen = m.prevScreen
			return m, nil
		}
		m.histSyncPos()
		m.historyFlushNow()
		m.saveResume()
		m.loading = true
		m.status = i18n.Tf("Switching to %s…", it.profile.Name)
		// Stop before the asynchronous identity change. A different Family
		// profile must not inherit either external account or its listening time.
		m.scrobbler.Pause()
		m.listenBrainz.Close()
		m.scrobbler, m.listenBrainz = nil, nil
		if m.discord != nil {
			m.discord.Close()
			m.discord = nil
		}
		return m, m.switchProfileCmd(it.profile)
	case rowPlaylist:
		// Inside the add-to-playlist picker, enter adds the picked track here
		// instead of opening the playlist.
		if m.screen == screenPlaylistPick {
			m.restoreList()
			m.screen = m.prevScreen
			return m, m.startAddition(it.playlist)
		}
		m.status = i18n.T("Loading…")
		m.loading = true
		return m, m.playlistTracksCmd(it.playlist, m.ownPlaylists && it.playlist.EditableBy(m.acct.UserID))
	case rowAlbum:
		m.status = i18n.T("Loading…")
		m.loading = true
		return m, m.albumTracksCmd(it.album)
	case rowPeer:
		m.loading = true
		m.status = i18n.Tf("Connecting to %s…", it.title)
		return m, m.remoteConnectCmd(it.peerAddr, false) // discovered: account-only
	}
	return m, nil
}

// playBrowsed replaces the play queue with the browsed list, positioned at the
// activated row (mapped by the visible index, falling back to an ID search when
// filtering or non-track rows shift it), and sets the episode mode. Called only
// on an explicit play so browsing never clobbers the live queue.
func (m *Model) playBrowsed(id string, episodes bool) tea.Cmd {
	idx := m.list.Index()
	if idx < 0 || idx >= len(m.browse) || m.browse[idx].ID != id {
		idx = m.findInBrowse(id)
	}
	if idx < 0 {
		m.status = i18n.T("Selection no longer in this list")
		return nil
	}
	m.mixAsked++
	m.flow = nil
	m.q.Set(slices.Clone(m.browse), idx)
	if !episodes && m.browseFlow != nil {
		m.flow = &flowQueue{mix: m.browseFlow, version: m.q.Version()}
	}
	m.episodeMode = episodes
	return m.playCurrent()
}

func (m *Model) findInBrowse(id string) int {
	for i, t := range m.browse {
		if t.ID == id {
			return i
		}
	}
	return -1
}

// restoreList puts back the list the device picker temporarily replaced.
func (m *Model) restoreList() {
	if m.devSavedItems == nil {
		return
	}
	m.list.SetItems(m.devSavedItems)
	m.list.Title = m.devSavedTitle
	if m.devSavedIndex >= 0 && m.devSavedIndex < len(m.devSavedItems) {
		m.list.Select(m.devSavedIndex)
	}
	m.devSavedItems = nil
}

// A stopped or superseded stream won't clear its loading notice on arrival.
func (m *Model) cancelPendingPlay() {
	m.playSeq++
	if t, ok := m.q.Current(); ok && m.loading && m.status == i18n.Tf("Loading: %s", t.Name) {
		m.status = ""
	}
	m.loading = false
}

// playCurrent resolves + plays the queue's current track.
func (m *Model) playCurrent() tea.Cmd {
	return m.playCurrentAt(0)
}

func (m *Model) playCurrentAt(seekMS int64) tea.Cmd {
	m.playSeq++
	// The player is still on the outgoing track here (the queue cursor already
	// moved): capture its final position for the listening-history session,
	// which onTrackChanged flushes once the new stream is live.
	m.histSyncPos()
	t, ok := m.q.Current()
	if !ok {
		return nil
	}
	m.status = i18n.Tf("Loading: %s", t.Name)
	m.loading = true
	if m.episodeMode {
		return m.episodeStreamCmd(t)
	}
	return m.streamCmd(t, seekMS)
}

// shareTarget is the item the link key should name: the selection, or the
// track that is playing when the selection is not an item.
func (m *Model) shareTarget() (string, string) {
	if it, ok := m.list.SelectedItem().(row); ok {
		switch it.kind {
		case rowTrack, rowCached:
			kind := "track"
			if it.track.Kind == "episode" || (m.episodeMode && it.kind == rowTrack) {
				kind = "episode"
			}
			return kind, it.track.ID
		case rowHistory:
			return "track", it.histID
		case rowAlbum:
			return "album", it.album.ID
		case rowPlaylist:
			return "playlist", it.playlist.ID
		case rowArtist:
			return "artist", it.artist.ID
		case rowPodcast:
			return "show", it.podcast.ID
		case rowEpisode:
			return "episode", it.episode.ID
		}
	}
	if t, ok := m.q.Current(); ok {
		if t.Kind == "episode" || m.episodeMode {
			return "episode", t.ID
		}
		return "track", t.ID
	}
	return "", ""
}

// playTrackByIDCmd fetches a track by id and plays it (control API).
func (m *Model) playTrackByIDCmd(id string) tea.Cmd {
	return m.forListener(func() tea.Msg {
		t, err := m.client.Track(id)
		if err != nil {
			return errMsg{err}
		}
		return playNowMsg{tracks: []deezer.Track{t}}
	})
}

// playPlaylistByIDCmd loads a playlist by id and plays it from the top.
func (m *Model) playPlaylistByIDCmd(id string) tea.Cmd {
	return m.forListener(func() tea.Msg {
		ts, err := m.client.PlaylistTracks(id)
		if err != nil {
			return errMsg{err}
		}
		return playNowMsg{tracks: ts}
	})
}

// selectedBrowseTrack returns the highlighted track row on a browse list, for
// the n/e queue-building keys. Episode queues are excluded — mixing a music
// track into a plain-stream episode queue would break playback resolution.
func (m *Model) selectedBrowseTrack() (deezer.Track, bool) {
	if m.screen != screenList || m.episodeMode {
		return deezer.Track{}, false
	}
	it, ok := m.list.SelectedItem().(row)
	if !ok || (it.kind != rowTrack && it.kind != rowCached) {
		return deezer.Track{}, false
	}
	return it.track, true
}

func (m *Model) playlistConfirmation() string {
	if m.plRemove != nil {
		return i18n.Tf("Remove %s from %s? (y/n)", m.plRemove.Name, m.plTarget.Name)
	}
	return i18n.Tf("Delete playlist %s? (y/n)", m.plTarget.Name)
}

// selectedOwnPlaylist gates settings and delete. Collaboration only permits
// changes to the track list.
func (m *Model) selectedOwnPlaylist() (deezer.Playlist, bool) {
	if m.screen != screenList || !m.ownPlaylists {
		return deezer.Playlist{}, false
	}
	it, ok := m.list.SelectedItem().(row)
	if !ok || it.kind != rowPlaylist || it.playlist.OwnerID == "" || it.playlist.OwnerID != m.acct.UserID {
		return deezer.Playlist{}, false
	}
	return it.playlist, true
}

// invalidatePreload drops a possibly-stale gapless preload after the upcoming
// track changed (queue edit, jump), mirroring what the repeat/shuffle toggles
// do, and re-preloads for the new order. Nil-player safe so pure-UI tests can
// exercise queue editing without an audio device.
func (m *Model) invalidatePreload() tea.Cmd {
	if m.player == nil {
		return nil
	}
	m.player.ClearPreload()
	return m.preloadNextCmd()
}

// queueJump plays the queue entry under the queue-view cursor.
func (m *Model) queueJump(i int) tea.Cmd {
	if i < 0 || i >= m.q.Len() || i == m.q.Index() {
		return nil
	}
	m.mixAsked++
	m.q.SetIndex(i)
	m.publishControl()
	// The upcoming track changed with the cursor; drop the stale preload (the
	// stream-ready handler re-preloads once the picked track is playing).
	if m.player != nil {
		m.player.ClearPreload()
	}
	return m.playCurrent()
}

// queueRemove deletes the queue entry under the queue-view cursor. The playing
// track can't be removed — the queue cursor must keep matching the audio.
func (m *Model) queueRemove(i int) tea.Cmd {
	if i < 0 || i >= m.q.Len() {
		return nil
	}
	if i == m.q.Index() {
		m.status = i18n.T("Can't remove the playing track")
		return nil
	}
	name := m.q.Tracks()[i].Name
	if !m.q.Remove(i) {
		return nil
	}
	if m.queueSel >= m.q.Len() {
		m.queueSel = max(0, m.q.Len()-1)
	}
	m.publishControl()
	m.status = i18n.Tf("Removed from queue: %s", name)
	return m.invalidatePreload()
}

// queueMove moves the queue entry under the cursor to j (J/K), cursor following.
func (m *Model) queueMove(i, j int) tea.Cmd {
	if !m.q.Move(i, j) {
		return nil
	}
	m.queueSel = j
	m.publishControl()
	return m.invalidatePreload()
}

// maxUnavailableSkips caps how many unplayable tracks in a row the queue steps
// over, so a queue where nothing plays can't spin through the network forever.
const maxUnavailableSkips = 20

// onStreamFailed handles a queue track whose stream couldn't be resolved. When
// Deezer can't serve that track at all (pulled from the catalogue, no playable
// replacement, no preview) the queue moves on to the next track, like the web
// player, instead of stopping there. Other failures (network, login) stop
// playback with the error, since the next track would fail the same way.
func (m *Model) onStreamFailed(msg streamFailedMsg) tea.Cmd {
	// Drop a stale failure: the user has since picked another track.
	if t, ok := m.q.Current(); msg.seq != m.playSeq || !ok || t.ID != msg.track.ID {
		return nil
	}
	m.loading = false
	// Without a session a track that is not on disk can't be fetched: the queue
	// moves on to the next one that is, the same way.
	notOffline := deezer.IsNotOffline(msg.err)
	if !deezer.IsUnavailable(msg.err) && !notOffline {
		_, cmd := m.Update(errMsg{msg.err})
		return cmd
	}
	m.skippedInRow++
	if m.skippedInRow <= maxUnavailableSkips && m.skippedInRow < m.q.Len() && m.q.Next() {
		cmd := m.playCurrent()
		if notOffline {
			m.status = i18n.Tf("Not available offline: %s", msg.track.Name)
		} else {
			m.status = i18n.Tf("Unavailable, skipped: %s", msg.track.Name)
		}
		return cmd
	}
	m.skippedInRow = 0
	if notOffline {
		m.status = i18n.Tf("Not available offline: %s", msg.track.Name)
	} else {
		m.status = i18n.Tf("Unavailable on Deezer: %s", msg.track.Name)
	}
	return nil
}

func (m *Model) next() tea.Cmd {
	if m.q.Next() {
		return m.playCurrent()
	}
	return nil
}

func (m *Model) prev() tea.Cmd {
	if m.q.Prev() {
		return m.playCurrent()
	}
	return nil
}

// advance is called when a track finishes naturally.
func (m *Model) advance() tea.Cmd {
	if m.q.AdvanceAuto() {
		return m.playCurrent()
	}
	if cmd, asked := m.considerAutoplay(); asked {
		return cmd
	}
	m.playing = false
	m.saveResume()
	// End of the queue: nothing new will flush the session — record it now
	// (histMarkEnd already ran on the finish message).
	return m.historyFlushCmd()
}

// considerAutoplay runs only after the queue itself has nowhere to go.
// asked is false when this end is not an autoplay decision, so the caller
// stops as before. A refill returns the fetch and does not stop yet.
func (m *Model) considerAutoplay() (tea.Cmd, bool) {
	if m.remote != nil || m.episodeMode || m.player.SleepEndOfTrack() {
		return nil, false
	}
	cur, ok := m.q.Current()
	if !ok || cur.ID == "" || cur.Kind == "episode" {
		return nil, false
	}
	enabled, offered := config.LoadAutoplay()
	switch autoplay.Decide(autoplay.End{
		Enabled: enabled, Offered: offered, Repeat: m.q.Repeat(),
		Episode: false, Casting: false, SleepStop: false,
	}) {
	case autoplay.Refill:
		m.playing = false
		m.autoplaySeed = cur
		return m.autoplayCmd(cur), true
	case autoplay.Offer:
		m.playing = false
		m.autoplayAsk = true
		m.autoplaySeed = cur
		m.status = i18n.T("Play similar tracks? y / n")
		return nil, true
	default:
		return nil, false
	}
}

type autoplayMsg struct {
	seed string
	mix  []deezer.Track
	err  error
}

func (m *Model) autoplayCmd(seed deezer.Track) tea.Cmd {
	c := m.client
	return m.forListener(func() tea.Msg {
		if c == nil || seed.ID == "" {
			return autoplayMsg{seed: seed.ID}
		}
		mix, err := c.TrackMix(seed.ID)
		return autoplayMsg{seed: seed.ID, mix: mix, err: err}
	})
}

// onTrackChanged refreshes now-playing state (media, lyrics, cover) for a newly
// active track, records the outgoing track's listening-history session, and
// returns the follow-up commands (history write + cover fetch) if applicable.
func (m *Model) onTrackChanged(t deezer.Track) tea.Cmd {
	flush := m.historyFlushCmd() // record the outgoing track (if any)
	m.histStartSession(t)
	m.status = ""
	m.publishMedia()
	m.publishControl()
	lyrics := m.noteLyricsTrack(t.ID)
	m.curImg = nil
	m.curCover = ""
	m.curImgTrack = t.ID
	if artworkSupported() && t.ArtworkURL != "" {
		cover := m.coverCmd(t.ID, t.ArtworkURL)
		return tea.Batch(flush, cover, lyrics)
	}
	return tea.Batch(flush, lyrics)
}

// toggleScreen flips to dst (remembering the screen to return to) or back.
func (m *Model) toggleScreen(dst screen) {
	if m.screen == dst {
		m.screen = m.prevScreen
		return
	}
	if m.screen == screenDevices || m.screen == screenPlaylistPick || m.screen == screenProfiles {
		m.restoreList() // leaving a picker for an overlay; put the borrowed list back
	}
	// Don't stack overlay-on-overlay (incl. the pickers) as the return target.
	switch m.screen {
	case screenNowPlaying, screenCredits, screenQueue, screenLyrics, screenHelp,
		screenDevices, screenPlaylistPick, screenProfiles:
	default:
		m.prevScreen = m.screen
	}
	m.screen = dst
}

// saveResume persists the queue, current track, and playback position for the
// logged-in listener so they can resume on demand.
func (m *Model) saveResume() {
	if m.client == nil || m.remote != nil {
		return
	}
	var cur deezer.Track
	var pos int64
	if m.played { // also after Stop: the queue is then resumed from the track's start
		cur, _ = m.q.Current()
	}
	if m.playing && m.player != nil {
		pos = m.player.PositionMS()
	}
	var ts []deezer.Track
	idx := -1
	if m.q != nil && m.q.Len() > 0 {
		ts, idx = m.q.Tracks(), m.q.Index()
	}
	_ = session.Save(m.owner(), session.Snapshot(ts, idx, cur, m.episodeMode, pos))
}

// shutdown persists resume state and closes every background service. Shared by
// all quit paths so they can't drift (missing a saveResume or a Close leaks or
// loses state).
func (m *Model) shutdown() {
	m.closeExports()
	if m.client != nil {
		m.client.Downloads().Close()
	}
	m.resetFilter(true)
	m.closeSaved()
	m.histSyncPos()
	m.historyFlushNow() // synchronous: a goroutine could be killed mid-write on quit
	m.saveResume()
	m.player.Stop()
	if m.media != nil {
		m.media.Close()
	}
	if m.discord != nil {
		m.discord.Close()
	}
	m.listenBrainz.Close()
	m.scrobbler.Close() // nil-safe; unsent scrobbles stay queued on disk
	m.stopTailnet()
	m.hosts.Close()
	if m.advertiser != nil {
		m.advertiser.Close()
	}
}

func volStatus(v float64) string {
	return i18n.Tf("Volume %d%%", int(v*100+0.5))
}
