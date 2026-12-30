package ui

import (
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/control"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"
)

func pagesModel() *Model {
	m := interactionModel(screenMenu)
	m.client = deezer.New("")
	m.returnToMenu()
	return m
}

func press(m *Model, k tea.KeyType) tea.Cmd {
	_, cmd := m.handleKey(tea.KeyMsg{Type: k})
	return cmd
}

func selected(t *testing.T, m *Model) row {
	t.Helper()
	r, ok := m.list.SelectedItem().(row)
	if !ok {
		t.Fatalf("no row selected on %q", m.list.Title)
	}
	return r
}

func selectRow(t *testing.T, m *Model, match func(row) bool) {
	t.Helper()
	for i, it := range m.list.Items() {
		if match(it.(row)) {
			m.list.Select(i)
			return
		}
	}
	t.Fatalf("row not found on %q", m.list.Title)
}

func openHomeRow(t *testing.T, m *Model, a menuAction) {
	t.Helper()
	selectRow(t, m, func(r row) bool { return r.action == a })
	press(m, tea.KeyEnter)
}

func TestEscGoesBackOnePageAtATime(t *testing.T) {
	m := pagesModel()
	openHomeRow(t, m, actCharts)
	artist := deezer.ArtistInfo{ID: "7", Name: "Air"}
	albums := []deezer.Album{{ID: "1", Name: "Moon Safari"}, {ID: "2", Name: "10 000 Hz"}}
	_, _ = m.Update(searchMsg{title: "Charts", results: &deezer.SearchResults{
		Tracks: testTracks(3), Artists: []deezer.ArtistInfo{{ID: "6", Name: "M83"}, artist},
	}})
	if r := selected(t, m); r.kind != rowTrack {
		t.Fatalf("the cursor starts on %q, not on a track", r.title)
	}
	selectRow(t, m, func(r row) bool { return r.artist.ID == "7" })
	_, _ = m.Update(artistPageMsg{page: &deezer.ArtistPage{Artist: artist, Top: testTracks(2), Albums: albums}})
	selectRow(t, m, func(r row) bool { return r.album.ID == "2" })
	_, _ = m.Update(tracksMsg{title: "10 000 Hz", tracks: testTracks(5)})

	press(m, tea.KeyEsc)
	if m.list.Title != "Air" || selected(t, m).album.ID != "2" || m.pageArtist.ID != "7" || len(m.browse) != 2 {
		t.Fatalf("back from the album: %q on %q, artist %q, %d tracks to play",
			m.list.Title, selected(t, m).title, m.pageArtist.ID, len(m.browse))
	}
	press(m, tea.KeyEsc)
	if m.list.Title != "Charts" || selected(t, m).artist.ID != "7" || m.pageArtist.ID != "" || len(m.browse) != 3 {
		t.Fatalf("back from the artist: %q on %q", m.list.Title, selected(t, m).title)
	}
	press(m, tea.KeyEsc)
	if m.screen != screenMenu || selected(t, m).action != actCharts {
		t.Fatalf("back from the charts: screen %v on %q", m.screen, selected(t, m).title)
	}
	press(m, tea.KeyEsc)
	if m.screen != screenMenu || selected(t, m).action != actCharts {
		t.Fatalf("esc at home moved to screen %v on %q", m.screen, selected(t, m).title)
	}
}

func TestOpeningFromAFilteredListShowsTheNewRows(t *testing.T) {
	m := pagesModel()
	_, _ = m.Update(tracksMsg{title: "Liked Songs", tracks: testTracks(9)})
	m.list.SetFilterText("Track g")
	if r := selected(t, m); r.track.ID != "g" {
		t.Fatalf("the filter selects %q", r.title)
	}
	_, _ = m.Update(tracksMsg{title: "Album", tracks: testTracks(4)})
	if n := len(m.list.VisibleItems()); n != 4 || m.list.FilterState() != list.Unfiltered {
		t.Fatalf("the new list shows %d of its 4 rows", n)
	}
	press(m, tea.KeyEsc)
	if r := selected(t, m); r.track.ID != "g" {
		t.Fatalf("back on %q, want the row that was selected", r.title)
	}
}

func TestAlbumNamedAfterItsArtistIsAPageOfItsOwn(t *testing.T) {
	m := pagesModel()
	album := deezer.Album{ID: "1", Name: "Metallica"}
	_, _ = m.Update(artistPageMsg{page: &deezer.ArtistPage{
		Artist: deezer.ArtistInfo{ID: "119", Name: "Metallica"}, Top: testTracks(2), Albums: []deezer.Album{album},
	}})
	selectRow(t, m, func(r row) bool { return r.album.ID == "1" })
	_, _ = m.Update(tracksMsg{title: album.Name, key: "album 1", tracks: testTracks(5)})
	press(m, tea.KeyEsc)
	if m.screen != screenList || m.pageArtist.ID != "119" || selected(t, m).album.ID != "1" {
		t.Fatalf("back from the album: screen %v, artist %q on %q", m.screen, m.pageArtist.ID, selected(t, m).title)
	}
}

func TestSamePageLoadedAgainIsOneStep(t *testing.T) {
	m := pagesModel()
	for range 3 { // radios started one after the other, or by a remote
		_, _ = m.Update(tracksMsg{title: "Flow", tracks: testTracks(2)})
	}
	press(m, tea.KeyEsc)
	if m.screen != screenMenu {
		t.Fatalf("one esc from Flow leads to %q", m.list.Title)
	}
}

func TestPlaylistsReloadAfterAnEditElsewhere(t *testing.T) {
	m := pagesModel()
	playlists := []deezer.Playlist{{ID: "1", Name: "A"}, {ID: "2", Name: "B"}}
	_, _ = m.Update(playlistsMsg{title: "My Playlists", playlists: playlists})
	m.list.Select(1)
	_, _ = m.Update(tracksMsg{title: "B", tracks: testTracks(2), playlist: playlists[1]})
	_, _ = m.Update(playlistOpMsg{status: "Created", refresh: true})

	// A reload that answers late must not pull the user out of the playlist.
	_, _ = m.Update(playlistsMsg{title: "My Playlists", playlists: playlists, reload: true})
	if m.list.Title != "B" || m.openPlaylist.ID != "2" {
		t.Fatalf("a late reload shows %q", m.list.Title)
	}
	if cmd := press(m, tea.KeyEsc); cmd == nil || m.list.Title != "My Playlists" || !m.ownPlaylists || m.list.Index() != 1 {
		t.Fatalf("back on %q, row %d, reload %v", m.list.Title, m.list.Index(), cmd != nil)
	}
	playlists = append(playlists, deezer.Playlist{ID: "3", Name: "C"})
	_, _ = m.Update(playlistsMsg{title: "My Playlists", playlists: playlists, reload: true})
	if len(m.list.Items()) != 3 || m.list.Index() != 1 || len(m.trail) != 0 || m.playlistsStale {
		t.Fatalf("after the reload: %d rows, row %d, trail %d", len(m.list.Items()), m.list.Index(), len(m.trail))
	}
}

func TestPickerOverAPageKeepsTheTrail(t *testing.T) {
	m := pagesModel()
	m.client = loggedInFakeClient(t, "42", nil)
	m.acct = m.client.Account()
	pick := playlistPickMsg{editor: m.client.PlaylistEditor(), ids: []string{"1"}}
	_, _ = m.Update(searchMsg{title: "Charts", results: &deezer.SearchResults{Tracks: testTracks(3)}})
	_, _ = m.Update(tracksMsg{title: "Album", tracks: testTracks(2)})
	_, _ = m.Update(pick)
	press(m, tea.KeyEsc)
	if m.list.Title != "Album" || m.screen != screenList {
		t.Fatalf("closing the picker shows %q", m.list.Title)
	}
	// A page that arrives over an open picker must not keep the picker's rows.
	_, _ = m.Update(pick)
	_, _ = m.Update(tracksMsg{title: "Flow", tracks: testTracks(2)})
	for _, want := range []string{"Album", "Charts", "OpenDeezer"} {
		press(m, tea.KeyEsc)
		if m.list.Title != want {
			t.Fatalf("esc shows %q, want %q", m.list.Title, want)
		}
	}
}

func TestLeavingARemoteShowsTheHomeRows(t *testing.T) {
	for _, k := range []tea.KeyMsg{{Type: tea.KeyEsc}, {Type: tea.KeyRunes, Runes: []rune{'S'}}} {
		m := pagesModel()
		m.scanCancel = func() {}
		_, _ = m.Update(devicesDiscoveredMsg{})
		if m.screen != screenRemote {
			t.Fatalf("device list on screen %v", m.screen)
		}
		_, _ = m.Update(remoteConnMsg{client: &control.Client{}, name: "Desk"})
		_, _ = m.handleKey(k)
		if m.screen != screenMenu || len(m.list.Items()) != len(m.menuRows()) || m.list.Title != "OpenDeezer" {
			t.Errorf("after %q: screen %v, %d rows under %q", k, m.screen, len(m.list.Items()), m.list.Title)
		}
	}
}

func TestCursorSkipsSectionHeaders(t *testing.T) {
	m := pagesModel()
	_, _ = m.Update(searchMsg{title: "Charts", results: &deezer.SearchResults{
		Tracks: testTracks(2), Artists: []deezer.ArtistInfo{{ID: "7", Name: "Air"}},
	}}) // header, a, b, header, Air
	down, up := tea.KeyDown, tea.KeyUp
	for i, step := range []struct {
		key  tea.KeyType
		want int
	}{{down, 2}, {down, 4}, {up, 2}, {up, 1}, {up, 1}, {down, 2}} {
		press(m, step.key)
		if m.list.Index() != step.want {
			t.Fatalf("step %d: on row %d, want %d", i, m.list.Index(), step.want)
		}
	}
	press(m, tea.KeyHome)
	if m.list.Index() != 1 {
		t.Errorf("home goes to row %d, want the first track", m.list.Index())
	}
}

func TestPodcastFoundInTheSearchOpens(t *testing.T) {
	m := pagesModel()
	m.client = loggedInFakeClient(t, "42", nil)
	_, _ = m.Update(searchPageMsg{query: "science", page: &deezer.SearchPage{Podcasts: []deezer.Podcast{{ID: "88", Name: "Science"}}}})
	if r := selected(t, m); r.podcast.ID != "88" {
		t.Fatalf("on %q, want the podcast", r.title)
	}
	if press(m, tea.KeyEnter) == nil {
		t.Error("enter on a podcast among the results does nothing")
	}
}

func TestBackToAFlowPageKeepsItsMix(t *testing.T) {
	m := pagesModel()
	m.client = loggedInFakeClient(t, "42", nil)
	mix := m.client.NewFlowSession()
	_, _ = m.Update(tracksMsg{title: "Flow", tracks: testTracks(2), flow: mix})
	_, _ = m.Update(tracksMsg{title: "Album", tracks: testTracks(2)})
	if m.browseFlow != nil {
		t.Fatal("an album keeps the mix of the page under it")
	}
	press(m, tea.KeyEsc)
	if m.list.Title != "Flow" || m.browseFlow != mix {
		t.Errorf("back on %q, with its mix: %v", m.list.Title, m.browseFlow == mix)
	}
	press(m, tea.KeyEsc)
	if m.browseFlow != nil {
		t.Error("the home menu keeps the mix")
	}
}
