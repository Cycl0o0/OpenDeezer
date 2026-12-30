package ui

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/i18n"
	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"
)

type moveFixture struct {
	afterRead func()
	writes    int
	body, ack string
	ids       []string
	spoil     func(ids []string) // Deezer has another order after a move
}

func moveModel(t *testing.T) (*Model, *moveFixture) {
	t.Helper()
	return moveModelOf(t, "10", "11", "12")
}

func moveModelOf(t *testing.T, ids ...string) (*Model, *moveFixture) {
	t.Helper()
	old := i18n.Locale()
	i18n.SetLocale("en")
	t.Cleanup(func() { i18n.SetLocale(old) })
	m := interactionModel(screenList)
	m.ready = true
	m.client = loggedInFakeClient(t, "42", nil)
	m.acct = m.client.Account()
	f := &moveFixture{ids: ids, ack: `{"error":[],"results":true}`}
	m.client.SetTransport(uiRTFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Query().Get("method") {
		case "deezer.pagePlaylist":
			return fakeJSONResp(fmt.Sprintf(`{"error":[],"results":{"DATA":{"PLAYLIST_ID":"900","TITLE":"List","NB_SONG":%d,"STATUS":1,"PARENT_USER_ID":"42"},"SONGS":{"data":[]}}}`, len(f.ids))), nil
		case "playlist.getSongs":
			if f.afterRead != nil {
				hook := f.afterRead
				f.afterRead = nil
				hook()
			}
			var ask struct{ Start, Nb int }
			if err := json.NewDecoder(req.Body).Decode(&ask); err != nil {
				return nil, err
			}
			var rows []string
			for _, id := range f.ids[min(ask.Start, len(f.ids)):min(ask.Start+ask.Nb, len(f.ids))] {
				rows = append(rows, fmt.Sprintf(`{"SNG_ID":"%s","SNG_TITLE":"Song %s"}`, id, id))
			}
			return fakeJSONResp(fmt.Sprintf(`{"error":[],"results":{"total":%d,"data":[%s]}}`, len(f.ids), strings.Join(rows, ","))), nil
		case "playlist.updateOrder":
			body, err := io.ReadAll(req.Body)
			if err != nil {
				return nil, err
			}
			f.writes++
			f.body = string(body)
			var posted struct{ Order []string }
			if err := json.Unmarshal(body, &posted); err != nil {
				return nil, err
			}
			f.ids = append(posted.Order, f.ids[min(len(posted.Order), len(f.ids)):]...)
			if f.spoil != nil {
				f.spoil(f.ids)
			}
			return fakeJSONResp(f.ack), nil
		default:
			t.Fatalf("unexpected method %s", req.URL.Query().Get("method"))
			return nil, nil
		}
	}))
	p := deezer.Playlist{ID: "900", Name: "List", OwnerID: "42", TrackCount: len(ids)}
	m.Update(m.playlistTracksCmd(p, true)())
	if len(m.browse) != len(ids) || m.browse[0].ID != ids[0] {
		t.Fatal(m.status, m.browse)
	}
	return m, f
}

func TestTerminalMoveCommit(t *testing.T) {
	m, f := moveModel(t)
	m.q.Set(slices.Clone(m.browse), 0)
	if !strings.Contains(m.footerHelp("", "", 0), "J/K") {
		t.Fatal("missing move hint")
	}
	keyRunes(m, 'J')
	if m.move == nil || !strings.Contains(m.View(), "position 2") {
		t.Fatal("no preview")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if m.move.to != 2 || f.writes != 0 || m.browse[0].ID != "10" || m.list.Index() != 0 {
		t.Fatal("preview edited the list")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.move != nil || f.writes != 0 {
		t.Fatal("escape saved")
	}
	keyRunes(m, 'J')
	keyRunes(m, 'J')
	keyRunes(m, 'J')
	save := formKey(m, tea.KeyEnter)
	if save == nil || formKey(m, tea.KeyEnter) != nil || formKey(m, tea.KeyEsc) != nil {
		t.Fatal("missing or repeated request")
	}
	m.Update(save())
	if f.writes != 1 || f.body != `{"playlist_id":"900","position":"0","order":["11","12","10"]}` || m.move != nil || m.list.Index() != 2 || m.browse[2].ID != "10" || m.list.Items()[0].(row).track.ID != "11" || m.q.Tracks()[0].ID != "10" {
		t.Fatalf("payload %s status %q browse %v", f.body, m.status, m.browse)
	}
	keyRunes(m, 'K')
	if m.move == nil || m.move.from != 2 || m.move.to != 1 {
		t.Fatal("wrong selection after save")
	}
}

// A long playlist: whole screens at a time, and only its beginning is sent.
func TestTerminalMoveLong(t *testing.T) {
	ids := make([]string, 206)
	for i := range ids {
		ids[i] = fmt.Sprint(i + 1)
	}
	m, f := moveModelOf(t, slices.Clone(ids)...)
	m.height = 13 // ten songs in the preview
	m.list.Select(159)
	keyRunes(m, 'K')
	for _, step := range []struct {
		key tea.KeyType
		to  int
	}{{tea.KeyPgUp, 148}, {tea.KeyPgDown, 158}, {tea.KeyEnd, 205}, {tea.KeyPgDown, 205}, {tea.KeyHome, 0}, {tea.KeyPgUp, 0}, {tea.KeyDown, 1}} {
		formKey(m, step.key)
		if m.move == nil || m.move.to != step.to || !strings.Contains(m.View(), fmt.Sprintf("position %d", step.to+1)) {
			t.Fatalf("%v: %+v", step.key, m.move)
		}
	}
	m.Update(formKey(m, tea.KeyEnter)())
	want := slices.Insert(slices.Delete(slices.Clone(ids), 159, 160), 1, "160")
	var sent struct{ Order []string }
	if err := json.Unmarshal([]byte(f.body), &sent); err != nil || !slices.Equal(sent.Order, want[:160]) || !slices.Equal(f.ids, want) {
		t.Fatalf("sent %v, %v", sent.Order, err)
	}
	if m.browse[1].ID != "160" || m.browse[205].ID != "206" || m.list.Index() != 1 || !m.canMoveSong() {
		t.Fatal(m.status, m.list.Index())
	}

	// Deezer says yes and shows another order: that one is on screen, with a word about it.
	f.spoil = func(ids []string) { ids[0], ids[1] = ids[1], ids[0] }
	m.list.Select(5)
	keyRunes(m, 'J')
	m.Update(formKey(m, tea.KeyEnter)())
	if f.writes != 2 || !strings.Contains(m.status, "may differ") {
		t.Fatal(f.writes, m.status)
	}
	for i, id := range f.ids {
		if m.browse[i].ID != id || m.list.Items()[i].(row).track.ID != id {
			t.Fatalf("row %d is %s, Deezer has %s", i+1, m.browse[i].ID, id)
		}
	}
}

func TestTerminalMoveGuards(t *testing.T) {
	for _, name := range []string{"duplicates", "filtered", "oversize", "count", "permission", "display", "profile", "offline", "incomplete"} {
		t.Run(name, func(t *testing.T) {
			m, f := moveModel(t)
			switch name {
			case "duplicates":
				m.browse[1] = m.browse[0]
				setTrackList(m, m.browse)
			case "filtered":
				m.list.SetFilterState(list.FilterApplied)
			case "oversize":
				m.openPlaylist.TrackCount = 41
			case "count":
				m.openPlaylist.TrackCount = 4
			case "permission":
				m.openPlaylist.OwnerID = "99"
			case "display":
				m.list.Items()[0] = trackRow(m.browse[1])
			case "profile":
				m.acct.UserID = "2"
			case "offline":
				m.offline = true
			case "incomplete":
				m.browse = m.browse[:2]
			}
			keyRunes(m, 'J')
			if m.move != nil || f.writes != 0 {
				t.Fatal("unsafe preview")
			}
			if name == "duplicates" && !strings.Contains(m.status, "Repeated") {
				t.Fatal(m.status)
			}
			if name == "filtered" && !strings.Contains(m.status, "filter") {
				t.Fatal(m.status)
			}
		})
	}
}

func TestTerminalMoveUncertain(t *testing.T) {
	for _, name := range []string{"lost", "changed", "retired", "reopened", "switch", "tiny", "no-op"} {
		t.Run(name, func(t *testing.T) {
			m, f := moveModel(t)
			origin := m.openPlaylist
			keyRunes(m, 'J')
			if m.move == nil {
				t.Fatal("no preview")
			}
			switch name {
			case "tiny":
				m.width = 16
				if formKey(m, tea.KeyEnter) != nil {
					t.Fatal("saved a clipped prompt")
				}
				return
			case "no-op":
				keyRunes(m, 'K')
				if formKey(m, tea.KeyEnter) != nil {
					t.Fatal("no-op saved")
				}
				return
			case "switch":
				m.acct.UserID = "2"
				if formKey(m, tea.KeyEnter) != nil || m.move != nil {
					t.Fatal("listener switch kept preview")
				}
				return
			}
			keyRunes(m, 'J')
			save := formKey(m, tea.KeyEnter)
			if save == nil {
				t.Fatal("missing command")
			}
			switch name {
			case "retired":
				m.Update(tracksMsg{title: "Album", tracks: testTracks(2)})
				m.Update(save())
				if f.writes != 0 || m.list.Title != "Album" {
					t.Fatal("submitted after leaving")
				}
				return
			case "reopened":
				reply := save()
				f.ids = []string{"10", "11", "12"}
				m.Update(m.playlistTracksCmd(origin, true)())
				m.Update(reply)
				if f.writes != 1 || m.browse[0].ID != "10" || m.status != "" {
					t.Fatal("late result overwrote reload")
				}
				return
			case "changed":
				f.ids = []string{"12", "10", "11"}
			case "lost":
				f.ack = `{"error":[],"results":false}`
			}
			m.Update(save())
			if m.orderPage != nil || m.move != nil || m.browse[0].ID != "10" || !strings.Contains(m.status, "Reopen") {
				t.Fatal(m.status)
			}
			keyRunes(m, 'J')
			if m.move != nil || f.writes != map[string]int{"lost": 1, "changed": 0}[name] {
				t.Fatal("replayed", f.writes)
			}
		})
	}
}

func TestTerminalMoveFreshPageAndEditor(t *testing.T) {
	m, f := moveModel(t)
	playlist := m.openPlaylist
	old := m.playlistTracksCmd(playlist, true)()
	m.Update(m.playlistTracksCmd(playlist, true)())
	current := m.orderPage
	m.Update(old)
	if m.orderPage != current || !m.canMoveSong() {
		t.Fatal("late listing displaced the page")
	}
	keyRunes(m, 'J')
	save := formKey(m, tea.KeyEnter)
	if save == nil {
		t.Fatal("no command")
	}
	// Playback loading may change independently while the editor is waiting.
	m.loading = true
	m.Update(save())
	if f.writes != 1 || m.browse[0].ID != "11" || m.list.Index() != 1 {
		t.Fatal(m.status, f.writes)
	}

	m.loading = false
	keyRunes(m, 'K')
	save = formKey(m, tea.KeyEnter)
	if save == nil {
		t.Fatal("no second selection")
	}
	m.client = loggedInFakeClient(t, "42", nil)
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m.Update(save())
	if m.move != nil || f.writes != 1 || m.browse[0].ID != "11" {
		t.Fatal("replaced client acquired the previous edit")
	}
}

func TestTerminalMoveLocalePreview(t *testing.T) {
	m, _ := moveModel(t)
	m.width, m.height = 96, 5
	m.browse[0].Name = "title\nfirst\x1b[2J"
	setTrackList(m, m.browse)
	keyRunes(m, 'J')
	for _, lang := range []string{"en", "fr", "es", "ar", "ru", "hi", "zh"} {
		i18n.SetLocale(lang)
		view := m.View()
		if !m.moveFits() || strings.Count(view, "\n") != 4 || !strings.Contains(view, "title first [2J") || strings.Contains(view, "%!") || !strings.Contains(view, "›") {
			t.Fatalf("%s: %q", lang, view)
		}
	}
}

func TestTerminalMoveShelfSupersedesApproval(t *testing.T) {
	m, fixture := moveModel(t)
	keyRunes(m, 'J')
	save := formKey(m, tea.KeyEnter)
	if save == nil {
		t.Fatal("missing approval")
	}
	// Navigation may finish while Bubble Tea is still scheduling the command.
	m.Update(playlistsMsg{title: "Library", playlists: []deezer.Playlist{m.openPlaylist}})
	m.Update(save())
	if fixture.writes != 0 || !m.ownPlaylists || m.list.Title != "Library" || m.move != nil {
		t.Fatalf("command from closed rows reached the gateway: %d writes", fixture.writes)
	}
}

func TestTerminalMoveRetiredDuringRead(t *testing.T) {
	m, f := moveModel(t)
	keyRunes(m, 'J')
	save := formKey(m, tea.KeyEnter)
	if save == nil {
		t.Fatal("missing approval")
	}
	f.afterRead = func() { m.Update(tracksMsg{title: "Album", tracks: testTracks(2)}) }
	m.Update(save())
	if f.afterRead != nil || f.writes != 0 || m.list.Title != "Album" {
		t.Fatal("late preflight authorized a retired playlist")
	}
}

func TestTerminalMoveLimitAndClipping(t *testing.T) {
	m, _ := moveModel(t)
	rows := make([]deezer.Track, deezer.PlaylistMoveLimit+1)
	for i := range rows {
		rows[i] = deezer.Track{ID: fmt.Sprint(i + 1), Name: fmt.Sprintf("Song %d", i+1)}
	}
	setTrackList(m, rows)
	m.openPlaylist.TrackCount = len(rows)
	if m.canMoveSong() || strings.Contains(m.footerHelp("", "", 0), "J/K") {
		t.Fatal("over-limit move advertised")
	}
	rows = rows[:40]
	setTrackList(m, rows)
	m.openPlaylist.TrackCount = len(rows)
	m.list.Select(39)
	m.height = 6
	keyRunes(m, 'K')
	if m.move == nil || !strings.Contains(m.View(), "position 39") || !strings.Contains(m.View(), "Song 40") || strings.Contains(m.View(), "Song 1 ") {
		t.Fatal("last row went out of view")
	}
}

// Opening something from the playlist and coming back leaves its songs movable.
// The playlist itself, opened again, comes too late once the listener went back.
func TestTerminalMoveAfterBack(t *testing.T) {
	m, f := moveModel(t)
	m.Update(tracksMsg{title: "Album", tracks: testTracks(2)})
	if m.canMoveSong() {
		t.Fatal("the songs of an album can be moved")
	}
	late := m.playlistTracksCmd(m.trail[0].openPlaylist, true)()
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m.Update(late)
	if m.list.Title != "List" || !m.canMoveSong() || len(m.trail) != 0 {
		t.Fatal("back on the playlist:", m.list.Title, m.canMoveSong(), len(m.trail))
	}
	keyRunes(m, 'J')
	save := formKey(m, tea.KeyEnter)
	if save == nil {
		t.Fatal("no command")
	}
	m.Update(save())
	if f.writes != 1 || m.browse[0].ID != "11" {
		t.Fatal(m.status, f.writes)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if !m.atHome() || m.orderPage != nil {
		t.Fatal("the menu can still move a song")
	}
}
