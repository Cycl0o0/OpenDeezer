package ui

import (
	"os"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/recent"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
)

func albums(ids string) []deezer.Album {
	var as []deezer.Album
	for _, id := range strings.Split(ids, "") {
		as = append(as, deezer.Album{ID: id, Name: "Album " + id})
	}
	return as
}

func found(m *Model) {
	_, _ = m.Update(searchPageMsg{query: "a", page: &deezer.SearchPage{
		Tracks: testTracks(2), Albums: albums("12"), Podcasts: []deezer.Podcast{{ID: "9", Name: "Show"}},
		Next: map[string]int{deezer.KindTrack: 40, deezer.KindAlbum: 20},
	}})
}

func pressAction(t *testing.T, m *Model, a menuAction, key string) tea.Cmd {
	t.Helper()
	selectRow(t, m, func(r row) bool { return r.action == a && r.key == key })
	return press(m, tea.KeyEnter)
}

func TestSearchResultsListEveryTypeAndLeadToAllOfIt(t *testing.T) {
	m := pagesModel()
	found(m)
	ts := testTracks(2)
	want := "── Tracks ──\n" + trackRow(ts[0]).title + "/" + trackRow(ts[0]).desc + "\n" + trackRow(ts[1]).title + "/" + trackRow(ts[1]).desc +
		"\nShow all\n── Albums ──\nAlbum 1/album\nAlbum 2/album\nShow all\n── Podcasts ──\nShow/podcast"
	if got := rowTexts(m); got != want {
		t.Errorf("results:\n%s\nwant:\n%s", got, want)
	}

	if pressAction(t, m, actSearchAll, "album") == nil {
		t.Fatal("Show all asks for nothing")
	}
	want = "── Albums ──\nAlbum 1/album\nAlbum 2/album\nMore results"
	if got := rowTexts(m); got != want {
		t.Fatalf("before the answer:\n%s\nwant:\n%s", got, want)
	}

	more := m.list.Items()[3].(row)
	m.list.Select(3)
	_, _ = m.Update(searchMoreMsg{from: more, page: &deezer.SearchPage{Albums: albums("234"), Next: map[string]int{"album": 120}}})
	want = "── Albums ──\nAlbum 1/album\nAlbum 2/album\nAlbum 3/album\nAlbum 4/album\nMore results"
	if got := rowTexts(m); got != want {
		t.Errorf("after it:\n%s\nwant:\n%s", got, want)
	}
	if selected(t, m).title != "Album 3" || m.loading || m.status != "" {
		t.Errorf("cursor on %q, loading %v, status %q; want the first new album", selected(t, m).title, m.loading, m.status)
	}
	_, _ = m.Update(searchMoreMsg{from: more, page: &deezer.SearchPage{Albums: albums("567")}})
	if got := rowTexts(m); got != want {
		t.Errorf("the same answer twice:\n%s", got)
	}
	more = m.list.Items()[5].(row)
	_, _ = m.Update(searchMoreMsg{from: more, page: &deezer.SearchPage{Albums: albums("5")}})
	if got := rowTexts(m); !strings.HasSuffix(got, "Album 4/album\nAlbum 5/album") {
		t.Errorf("after the last page:\n%s", got)
	}

	press(m, tea.KeyEsc)
	if r := selected(t, m); r.action != actSearchAll || r.key != "album" {
		t.Errorf("back from all albums on %q", r.title)
	}
	_, _ = m.Update(searchPageMsg{query: "zz", page: &deezer.SearchPage{}})
	if got := rowTexts(m); got != "Nothing found." {
		t.Errorf("a search without results shows %q", got)
	}
}

func TestMoreSongsPlayAlongAndWaitBelowOtherPages(t *testing.T) {
	m := pagesModel()
	found(m)
	pressAction(t, m, actSearchAll, "track")
	if len(m.browse) != 2 {
		t.Fatalf("%d songs to play, want the two listed", len(m.browse))
	}
	more := m.list.Items()[3].(row)
	all := testTracks(5)
	_, _ = m.Update(tracksMsg{title: "South", key: albumKey + "7", tracks: all[:1]}) // an album opened meanwhile
	_, _ = m.Update(searchMoreMsg{from: more, page: &deezer.SearchPage{Tracks: all[1:]}})
	if m.list.Title != "South" || len(m.browse) != 1 {
		t.Errorf("the answer changed the page on top: %q with %d songs", m.list.Title, len(m.browse))
	}
	press(m, tea.KeyEsc)
	if len(m.list.Items()) != 6 || len(m.browse) != 5 || m.browse[4].ID != all[4].ID {
		t.Errorf("below it: %d rows and %d songs, want 6 and 5", len(m.list.Items()), len(m.browse))
	}

	// Left before the answer: nothing to put it on.
	found(m)
	pressAction(t, m, actSearchAll, "album")
	more = m.list.Items()[3].(row)
	press(m, tea.KeyEsc)
	before := rowTexts(m)
	_, _ = m.Update(searchMoreMsg{from: more, page: &deezer.SearchPage{Albums: albums("3")}})
	if got := rowTexts(m); got != before {
		t.Errorf("an answer nobody waits for changed the page:\n%s", got)
	}
}

func TestRecentSearches(t *testing.T) {
	dir := t.TempDir()
	config.SetBaseDir(dir)
	t.Cleanup(func() { config.SetBaseDir("") })
	m := pagesModel()
	m.client = loggedInFakeClient(t, "500", nil)
	m.height, m.width = 24, 80
	owner := session.OwnerOf(m.client).Key()
	if owner == "" {
		t.Fatal("nobody is logged in")
	}

	m.openSearch(false)
	if got := m.searchView(20); strings.Contains(got, "Recent searches") {
		t.Errorf("a first search shows recent ones:\n%s", got)
	}
	for _, q := range []string{"zaz", "adele"} {
		m.search.SetValue(q)
		if press(m, tea.KeyEnter) == nil {
			t.Fatalf("%q is not searched for", q)
		}
		m.openSearch(false)
	}
	if got := m.searchView(20); !strings.Contains(got, "Recent searches\n  adele\n  zaz\n  Clear recent searches\n\n↑/↓ to choose · enter to search") {
		t.Errorf("search screen:\n%s", got)
	}

	// A search is chosen with the arrows, and typing puts the list away.
	press(m, tea.KeyDown)
	press(m, tea.KeyDown)
	if got := m.searchView(20); !strings.Contains(got, "\n  adele\n› zaz\n") {
		t.Errorf("after two presses of ↓:\n%s", got)
	}
	if got := m.searchView(8); strings.Contains(got, "adele") || !strings.Contains(got, "› zaz") {
		t.Errorf("in few lines the chosen one is out of sight:\n%s", got)
	}
	if press(m, tea.KeyEnter) == nil || m.search.Value() != "zaz" {
		t.Errorf("enter searches for %q, want zaz", m.search.Value())
	}
	if got := recent.Searches(owner); len(got) != 2 || got[0] != "zaz" {
		t.Errorf("kept: %q, want zaz first", got)
	}
	if got := m.searchView(20); strings.Contains(got, "Recent searches") {
		t.Errorf("the list stays while something is typed:\n%s", got)
	}

	m.openSearch(true)
	if got := m.searchView(20); strings.Contains(got, "zaz") {
		t.Errorf("the podcast search lists songs:\n%s", got)
	}

	m.openSearch(false)
	for range 9 {
		press(m, tea.KeyDown)
	}
	press(m, tea.KeyEnter)
	if got := m.searchView(20); strings.Contains(got, "Recent searches") || len(recent.Searches(owner)) != 0 || m.screen != screenSearch {
		t.Errorf("after Clear:\n%s", got)
	}
	if es, _ := os.ReadDir(dir); len(es) != 0 {
		t.Errorf("files left: %v", es)
	}
}
