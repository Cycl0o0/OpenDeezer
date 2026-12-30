package ui

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"
)

func TestTerminalMusicShelvesAndFavorite(t *testing.T) {
	m := interactionModel(screenMenu)
	m.client = loggedInFakeClient(t, "140", nil)
	m.acct = m.client.Account()
	var saved bool
	writes := 0
	m.client.SetTransport(uiRTFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Query().Get("method") {
		case "deezer.pageProfile":
			b, _ := io.ReadAll(req.Body)
			if strings.Contains(string(b), `"tab":"artists"`) {
				return fakeJSONResp(`{"error":[],"results":{"TAB":{"artists":{"data":[{"ART_ID":"88","ART_NAME":"Fixture"}]}}}}`), nil
			}
			rows := "[]"
			if saved {
				rows = `[{"ALB_ID":"11","ALB_TITLE":"Saved","ART_NAME":"Fixture"}]`
			}
			return fakeJSONResp(`{"error":[],"results":{"TAB":{"albums":{"data":` + rows + `}}}}`), nil
		case "album.addFavorite", "album.deleteFavorite":
			saved = req.URL.Query().Get("method") == "album.addFavorite"
			writes++
			return fakeJSONResp(`{"error":[],"results":true}`), nil
		default:
			t.Fatalf("unexpected method %s", req.URL.Query().Get("method"))
			return nil, nil
		}
	}))
	open := func(action menuAction) {
		t.Helper()
		m.screen = screenMenu
		m.list.SetItems(m.menuRows())
		for i, item := range m.list.Items() {
			if item.(row).action == action {
				m.list.Select(i)
				_, cmd := m.activate()
				if cmd == nil {
					t.Fatal("missing shelf request")
				}
				m.Update(cmd())
				return
			}
		}
		t.Fatal("missing library entry")
	}
	open(actArtists)
	if len(m.list.Items()) != 1 || m.list.Items()[0].(row).artist.ID != "88" {
		t.Fatal("wrong artist list")
	}
	_, cmd := m.activate()
	if cmd == nil {
		t.Fatal("cannot open artist")
	}
	m.Update(searchMsg{results: &deezer.SearchResults{Albums: []deezer.Album{{ID: "11", Name: "Fixture"}}}})
	key := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'F'}}
	_, cmd = m.handleKey(key)
	if cmd == nil {
		t.Fatal("no save")
	}
	m.Update(cmd())
	if !saved || writes != 1 {
		t.Fatal("save not acknowledged")
	}
	open(actAlbums)
	if len(m.list.Items()) != 1 || m.list.Items()[0].(row).album.ID != "11" {
		t.Fatal("wrong album list")
	}
	_, cmd = m.handleKey(key)
	if cmd == nil {
		t.Fatal("no removal")
	}
	m.Update(cmd())
	if saved || writes != 2 || len(m.list.Items()) != 0 {
		t.Fatal("saved list stale after removal")
	}
}

func TestTerminalDropsDelayedLibraryWork(t *testing.T) {
	m := interactionModel(screenMenu)
	m.client = loggedInFakeClient(t, "140", nil)
	m.acct = m.client.Account()

	reader := m.client.LibraryReader()
	old := shelfResult{reader: reader, result: musicShelfMsg{action: actAlbums, items: []list.Item{albumRow(deezer.Album{ID: "11", Name: "Saved"})}}}
	m.Update(old)
	_, write := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'F'}})
	if write == nil {
		t.Fatal("missing pending change")
	}
	if err := m.client.SwitchProfile("1401"); err != nil {
		t.Fatal(err)
	}
	m.client.SetTransport(uiRTFunc(func(req *http.Request) (*http.Response, error) {
		t.Fatal("stale edit reached network")
		return nil, nil
	}))
	m.acct = m.client.Account()
	m.screen = screenMenu
	m.list.SetItems(nil)
	m.Update(old)
	m.Update(write())
	if m.screen != screenMenu || len(m.list.Items()) != 0 {
		t.Fatal("previous listener's shelf escaped")
	}
}

func TestTerminalUnconfirmedRemovalKeepsSelection(t *testing.T) {
	m := interactionModel(screenList)
	m.client = loggedInFakeClient(t, "140", nil)
	m.acct = m.client.Account()
	calls := 0
	m.client.SetTransport(uiRTFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.Query().Get("method") != "album.deleteFavorite" {
			t.Fatal("unexpected operation")
		}
		return fakeJSONResp(`{"error":[],"results":false}`), nil
	}))
	m.Update(musicShelfMsg{action: actAlbums, items: []list.Item{albumRow(deezer.Album{ID: "14", Name: "Kept"})}})
	key := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'F'}}
	_, cmd := m.handleKey(key)
	if cmd == nil {
		t.Fatal("missing removal")
	}
	if _, repeat := m.handleKey(key); repeat != nil {
		t.Fatal("sent a second edit while waiting")
	}
	m.Update(cmd())
	if calls != 1 || m.shelfBusy || len(m.list.Items()) != 1 || m.list.Items()[0].(row).album.ID != "14" {
		t.Fatal("lost album or retried an ambiguous write")
	}
	for _, creator := range []string{"", "140"} {
		it := playlistRow(deezer.Playlist{ID: "18", OwnerID: creator, Collaborative: true})
		it.fromLibrary = true
		if m.changeLibrary(it) != nil {
			t.Fatal("offered to unfollow an unknown or owned playlist")
		}
	}
}
