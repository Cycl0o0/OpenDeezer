package ui

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/i18n"
	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type fakePlaylistStore struct {
	owner, title, description string
	creates, updates, adds    int
	settings                  map[string]any
	payload                   string
	uncertain                 bool
}

func terminalFormFixture(t *testing.T) (*Model, *fakePlaylistStore) {
	t.Helper()
	old := i18n.Locale()
	i18n.SetLocale("en")
	t.Cleanup(func() { i18n.SetLocale(old) })
	m := interactionModel(screenList)
	m.ready = true
	m.client = loggedInFakeClient(t, "140", nil)
	m.acct = m.client.Account()
	store := &fakePlaylistStore{owner: "140", title: "A playlist", description: "First\nSecond"}
	m.client.SetTransport(uiRTFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "www.deezer.com":
			if strings.Contains(r.URL.RawQuery, "method=deezer.getUserData") {
				return fakeJSONResp(`{"error":{},"results":{"checkForm":"test","USER":{"USER_ID":"140"}}}`), nil
			}
			if strings.Contains(r.URL.RawQuery, "method=playlist.addSongs") {
				store.adds++
				b, err := io.ReadAll(r.Body)
				if err != nil {
					t.Fatal(err)
				}
				store.payload = string(b)
				return fakeJSONResp(`{"error":{"code":"PERMISSION"}}`), nil
			}
			t.Fatalf("unexpected gateway call: %s", r.URL.Query().Get("method"))
		case "auth.deezer.com":
			return fakeJSONResp(`{"jwt":"synthetic"}`), nil
		case "pipe.deezer.com":
			var op struct {
				OperationName string
				Variables     struct{ Input map[string]any }
			}
			if err := json.NewDecoder(r.Body).Decode(&op); err != nil {
				t.Fatal(err)
			}
			switch op.OperationName {
			case "PlaylistById":
				return fakeJSONResp(fmt.Sprintf(`{"data":{"playlistsByIds":[{"id":"43","title":%q,"description":%q,"isPrivate":false,"isCollaborative":true,"owner":{"id":%q}}]}}`, store.title, store.description, store.owner)), nil
			case "CreatePlaylist", "UpdatePlaylist":
				field := "createPlaylist"
				if op.OperationName == "UpdatePlaylist" {
					store.updates++
					field = "updatePlaylist"
				} else {
					store.creates++
				}
				store.settings = op.Variables.Input
				if store.uncertain {
					return fakeJSONResp(`{"errors":[{"message":"sensitive failure"}]}`), nil
				}
				data, _ := json.Marshal(map[string]any{"id": "43", "title": store.settings["title"], "description": store.settings["description"], "isPrivate": store.settings["isPrivate"], "isCollaborative": store.settings["isCollaborative"]})
				return fakeJSONResp(fmt.Sprintf(`{"data":{"%s":{"playlist":%s}}}`, field, data)), nil
			}
		}
		t.Fatalf("unexpected fake request: %s %s", r.URL.Host, r.URL.Path)
		return nil, nil
	}))
	m.Update(playlistsMsg{title: "My Playlists", playlists: []deezer.Playlist{{ID: "43", Name: "Mix", OwnerID: "140"}}})
	return m, store
}

func formKey(m *Model, k tea.KeyType) tea.Cmd {
	_, cmd := m.Update(tea.KeyMsg{Type: k})
	return cmd
}

func openTerminalEdit(t *testing.T, m *Model) tea.Cmd {
	t.Helper()
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'R'}})
	if cmd == nil || m.form == nil || !m.form.reading {
		t.Fatal("expected details read")
	}
	return cmd
}

func TestPlaylistFormPreservesUntouchedTabsAndNewlines(t *testing.T) {
	m, store := terminalFormFixture(t)
	store.description = "Before\tand after\n"
	m.Update(openTerminalEdit(t, m)())
	if m.form == nil {
		t.Fatal("missing form")
	}
	m.form.title.SetValue("Updated")
	_, refreshed := m.Update(formKey(m, tea.KeyCtrlS)())
	if refreshed == nil || store.updates != 1 || store.settings["description"] != store.description {
		t.Fatalf("editing only the name changed other settings: %v", store.settings)
	}
}

func TestPlaylistFormDoesNotReplayUnconfirmedCreate(t *testing.T) {
	m, store := terminalFormFixture(t)
	store.uncertain = true
	keyRunes(m, 'N')
	m.form.title.SetValue("Draft")
	_, refresh := m.Update(formKey(m, tea.KeyEnter)())
	if refresh == nil || m.form != nil || store.creates != 1 {
		t.Fatal("missing reconciliation")
	}
	m.client.SetTransport(uiRTFunc(func(req *http.Request) (*http.Response, error) {
		if !strings.Contains(req.URL.RawQuery, "method=deezer.pageProfile") {
			t.Fatalf("unexpected retry: %s", req.URL.Query().Get("method"))
		}
		return fakeJSONResp(`{"error":{},"results":{"TAB":{"playlists":{"data":[],"total":0}}}}`), nil
	}))
	m.Update(refresh())
	if store.creates != 1 || !strings.Contains(m.status, "unconfirmed") || strings.Contains(m.status, "sensitive") {
		t.Fatal(m.status)
	}
}

func TestPlaylistFormBackgroundRefreshLeavesANewerDraftAlone(t *testing.T) {
	m, _ := terminalFormFixture(t)
	keyRunes(m, 'N')
	m.form.title.SetValue("First")
	_, refresh := m.Update(formKey(m, tea.KeyCtrlS)())
	if refresh == nil || m.loading {
		t.Fatal("background refresh took over the loading indicator")
	}
	m.client.SetTransport(uiRTFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Query().Get("method") != "deezer.pageProfile" {
			t.Fatal(req.URL.Path)
		}
		return fakeJSONResp(`{"error":{"code":"PERMISSION"}}`), nil
	}))
	keyRunes(m, 'N')
	m.form.title.SetValue("Next")
	m.status = "more recent message"
	m.Update(refresh())
	if m.form == nil || m.form.title.Value() != "Next" || m.loading || m.status != "more recent message" {
		t.Fatal("delayed refresh affected later work")
	}
}

func TestPlaylistFormCallsNeedCurrentPermissionsAndMandatoryFields(t *testing.T) {
	m, store := terminalFormFixture(t)
	_, _ = m.Update(playlistsMsg{playlists: []deezer.Playlist{{ID: "43", OwnerID: "99", Collaborative: true}}})
	keyRunes(m, 'R')
	if m.form != nil {
		t.Fatal("collaborating gave edit permission")
	}

	keyRunes(m, 'N')
	m.form.title.SetValue(" ")
	formKey(m, tea.KeyCtrlS)
	if m.form.notice == "" || m.form.saving {
		t.Fatal("blank title accepted")
	}
	formKey(m, tea.KeyEsc)

	store.owner = "140"
	store.description = strings.Repeat("1234567890\n", 120)
	m.Update(playlistsMsg{playlists: []deezer.Playlist{{ID: "43", Name: "Mix", OwnerID: "140"}}})
	m.Update(openTerminalEdit(t, m)())
	if m.form == nil || m.form.description.Value() != store.description {
		t.Fatal("large draft was truncated")
	}
	m.form.title.SetValue("Draft")
	store.title = "Someone else"
	m.Update(formKey(m, tea.KeyEnter)())
	if m.form == nil || !m.form.conflict {
		t.Fatal("missing conflict")
	}
	formKey(m, tea.KeyTab)
	if m.form.field != playlistDescription {
		t.Fatal("draft not navigable")
	}
	keyRunes(m, 'x')
	formKey(m, tea.KeyShiftTab)
	if m.form.title.Value() != "Draft" || m.form.description.Value() != store.description {
		t.Fatal("conflict allowed mutation")
	}
	formKey(m, tea.KeyEsc)
	if m.form != nil || store.updates != 0 || store.creates != 0 {
		t.Fatal("unexpected write")
	}
}

func TestPlaylistFormEditConflictAndReload(t *testing.T) {
	m, store := terminalFormFixture(t)
	m.Update(openTerminalEdit(t, m)())
	f := m.form
	if f.before.ID != "43" || f.visibility != deezer.PlaylistCollaborative || f.description.Value() != store.description || f.title.Value() != store.title {
		t.Fatal("missing initial settings")
	}
	f.title.SetValue("Draft")
	store.title = "Other device"
	_, refresh := m.Update(formKey(m, tea.KeyCtrlS)())
	if refresh != nil || store.updates != 0 || !f.conflict || f.title.Value() != "Draft" || !strings.Contains(m.View(), "ctrl+r") {
		t.Fatalf("stale draft: %s", m.View())
	}
	m.Update(tea.WindowSizeMsg{Width: 32, Height: 5})
	if !strings.Contains(m.View(), "ctrl+r") {
		t.Fatalf("reload key clipped: %s", m.View())
	}
	if cmd := formKey(m, tea.KeyEnter); cmd != nil {
		t.Fatal("enter retried a stale edit")
	}
	m.Update(formKey(m, tea.KeyCtrlR)())
	if f.title.Value() != store.title || f.conflict {
		t.Fatal("reload did not fetch current settings")
	}
	f.title.SetValue("新的标题")
	_, refresh = m.Update(formKey(m, tea.KeyCtrlS)())
	if refresh == nil || m.form != nil || store.updates != 1 || store.settings["playlistId"] != "43" || store.settings["description"] != store.description || store.settings["isCollaborative"] != true || store.settings["isPrivate"] != false {
		t.Fatal(store.settings)
	}
}

func TestPlaylistFormPrivateAndSeedAcknowledgements(t *testing.T) {
	for _, uncertain := range []bool{false, true} {
		m, store := terminalFormFixture(t)
		store.uncertain = uncertain
		m.ownPlaylists = false
		m.openPlaylistForm(deezer.Playlist{}, []string{"99"}, screenList)
		formKey(m, tea.KeyEnter)
		if m.form.saving || m.form.notice == "" {
			t.Fatal("blank title accepted")
		}
		m.form.title.SetValue("Draft")
		formKey(m, tea.KeyTab)
		keyRunes(m, 'a')
		formKey(m, tea.KeyEnter)
		keyRunes(m, 'b')
		if m.form.description.Value() != "a\nb" {
			t.Fatalf("multiline description: %q", m.form.description.Value())
		}
		cmd := formKey(m, tea.KeyCtrlS)
		if cmd == nil || formKey(m, tea.KeyCtrlS) != nil || formKey(m, tea.KeyEnter) != nil {
			t.Fatal("duplicate save")
		}
		m.Update(cmd())
		if store.creates != 1 || store.updates != 0 || store.settings["isPrivate"] != true || store.settings["isCollaborative"] != false || store.settings["description"] != "a\nb" || m.form != nil {
			t.Fatal(store.settings)
		}
		if uncertain {
			if store.adds != 0 || !strings.Contains(m.status, "unconfirmed") {
				t.Fatal(store.adds, m.status)
			}
		} else if store.adds != 1 || !strings.Contains(m.status, "Playlist created") {
			t.Fatal(store.adds, m.status)
		}
	}
}

func TestPlaylistFormRejectsReplacedDraftAndFamilySwitch(t *testing.T) {
	m, store := terminalFormFixture(t)
	read := openTerminalEdit(t, m)
	late := read()
	formKey(m, tea.KeyEsc)
	m.client = loggedInFakeClient(t, "140", nil)
	keyRunes(m, 'N')
	m.form.title.SetValue("Next")
	m.Update(late)
	if m.form.title.Value() != "Next" || m.form.visibility != deezer.PlaylistPrivate {
		t.Fatal("reply replaced a later draft")
	}
	save := formKey(m, tea.KeyEnter)
	if err := m.client.SwitchProfile("1401"); err != nil {
		t.Fatal(err)
	}
	m.acct = m.client.Account()
	m.client.SetTransport(uiRTFunc(func(r *http.Request) (*http.Response, error) {
		t.Fatal("queued write escaped to another listener")
		return nil, nil
	}))
	if strings.Contains(m.View(), "Next") {
		t.Fatal("draft visible after switch")
	}
	m.Update(save())
	if m.form != nil || m.status != "" || store.creates != 0 {
		t.Fatal("stale completion surfaced")
	}
}

func TestPlaylistFormPermissionAndVisibilityKeys(t *testing.T) {
	m, store := terminalFormFixture(t)
	store.owner = "99"
	m.Update(openTerminalEdit(t, m)())
	if m.form != nil || store.updates != 0 {
		t.Fatal("ownership changed")
	}
	keyRunes(m, 'N')
	m.form.title.SetValue("Draft")
	m.Update(tea.WindowSizeMsg{Width: 42, Height: 6})
	if !strings.Contains(m.View(), "Private") {
		t.Fatalf("quick save hides visibility: %s", m.View())
	}
	formKey(m, tea.KeyShiftTab)
	if m.form.field != playlistVisibility {
		t.Fatal("reverse navigation")
	}
	formKey(m, tea.KeyRight)
	if m.form.visibility != deezer.PlaylistPublic {
		t.Fatal("public option")
	}
	formKey(m, tea.KeyRight)
	if m.form.visibility != deezer.PlaylistCollaborative {
		t.Fatal("collaborative option")
	}
	formKey(m, tea.KeyRight)
	if m.form.visibility != deezer.PlaylistPrivate {
		t.Fatal("did not return to private")
	}
	for _, size := range [][2]int{{80, 24}, {44, 10}, {12, 5}, {2, 2}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		view := m.View()
		if lipgloss.Width(view) > m.width || lipgloss.Height(view) > m.height {
			t.Fatalf("%v: %q", size, view)
		}
		if size[0] >= 44 && (!strings.Contains(view, "Draft") || !strings.Contains(view, "ctrl+s") || !strings.Contains(view, "Private")) {
			t.Fatalf("clipped controls: %s", view)
		}
	}
}

func TestSaveQueueSnapshotAndRepeats(t *testing.T) {
	m, store := terminalFormFixture(t)
	m.screen = screenQueue
	m.ownPlaylists = false
	m.ready = true
	m.width = 82
	m.height = 19
	m.q.Set([]deezer.Track{{ID: "17"}, {ID: "17"}, {ID: "13"}}, 1)
	keyRunes(m, 'N')
	if m.form == nil || m.form.back != screenQueue || m.form.visibility != deezer.PlaylistPrivate {
		t.Fatal("missing queue draft")
	}
	m.q.Set([]deezer.Track{{ID: "50"}}, 0)
	m.form.title.SetValue("Queue")
	if cmd := formKey(m, tea.KeyCtrlS); cmd != nil || store.creates != 0 || !strings.Contains(m.View(), "y/n") {
		t.Fatal("no repeat warning", m.View())
	}
	if cmd := formKey(m, tea.KeyEnter); cmd != nil {
		t.Fatal("Enter bypassed confirmation")
	}
	keyRunes(m, 'n')
	if m.form == nil || m.form.title.Value() != "Queue" || store.creates != 0 {
		t.Fatal("cancel lost draft")
	}
	formKey(m, tea.KeyCtrlS)
	m.width, m.height = 10, 1
	if _, hidden := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}}); hidden != nil {
		t.Fatal("invisible repeat warning")
	}
	m.width, m.height = 82, 19
	if len(m.form.seed) != 3 || m.form.seed[0] != "17" || m.form.seed[1] != "17" || m.form.seed[2] != "13" {
		t.Fatal("queue mutated")
	}
	_, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if cmd == nil || formKey(m, tea.KeyCtrlS) != nil {
		t.Fatal("duplicate key")
	}
	m.Update(cmd())
	if !strings.Contains(store.payload, `"songs":[["17",0],["17",0],["13",0]]`) {
		t.Fatal(store.payload)
	}
	if store.creates != 1 || store.adds != 1 || m.screen != screenQueue || m.q.Tracks()[0].ID != "50" {
		t.Fatal("unexpected queue state", store)
	}
	m.episodeMode = true
	keyRunes(m, 'N')
	if m.form != nil {
		t.Fatal("episode queue accepted")
	}
}

func TestPlaylistAppendConfirmationBindsPicker(t *testing.T) {
	m, _ := terminalFormFixture(t)
	m.ownPlaylists = false
	m.ready = true
	m.width = 82
	m.height = 19
	m.client.SetTransport(uiRTFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Query().Get("method") {
		case "deezer.pagePlaylist":
			return fakeJSONResp(`{"error":[],"results":{"DATA":{"PLAYLIST_ID":"43","PARENT_USER_ID":"140","STATUS":1,"NB_SONG":1}}}`), nil
		case "playlist.getSongs":
			return fakeJSONResp(`{"error":[],"results":{"data":[{"SNG_ID":"99"}]}}`), nil
		default:
			t.Fatalf("unexpected call %s", r.URL.Query().Get("method"))
			return nil, nil
		}
	}))
	pick := func() tea.Cmd {
		m.Update(playlistPickMsg{editor: m.client.PlaylistEditor(), playlists: []deezer.Playlist{{ID: "43", Name: "Mix", OwnerID: "140"}}, ids: []string{"99"}})
		m.list.Select(1)
		_, cmd := m.activate()
		return cmd
	}
	cmd := pick()
	m.Update(cmd())
	if !strings.Contains(m.View(), "y/n") {
		t.Fatal("no warning", m.View())
	}
	m.width, m.height = 9, 1
	_, blocked := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if blocked != nil {
		t.Fatal("accepted hidden question")
	}
	m.width, m.height = 82, 19
	keyRunes(m, 'n')
	if m.addition != nil {
		t.Fatal("did not cancel")
	}
	running := pick()
	keyRunes(m, 'n')
	_, late := m.Update(running())
	if late != nil || m.addition != nil {
		t.Fatal("cancelled preparation reopened confirmation")
	}
	stale := pick()()
	m.client = loggedInFakeClient(t, "30", nil)
	m.acct = m.client.Account()
	m.Update(stale)
	if m.addition != nil {
		t.Fatal("stale confirmation")
	}
}

func TestPlaylistAlbumPickerPreservesReleaseOrder(t *testing.T) {
	m, _ := terminalFormFixture(t)
	m.ownPlaylists = false
	m.client.SetTransport(uiRTFunc(func(req *http.Request) (*http.Response, error) {
		if req.Method == "GET" && req.URL.Path == "/album/36/tracks" {
			return fakeJSONResp(`{"data":[{"id":98},{"id":16},{"id":98}],"total":3}`), nil
		}
		if req.URL.Query().Get("method") == "deezer.pageProfile" {
			return fakeJSONResp(`{"error":[],"results":{"TAB":{"playlists":{"data":[]}}}}`), nil
		}
		t.Fatalf("unexpected method %s", req.URL.Query().Get("method"))
		return nil, nil
	}))
	m.list.SetItems([]list.Item{albumRow(deezer.Album{ID: "36", Name: "Album"})})
	_, read := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	if read == nil {
		t.Fatal("missing album read")
	}
	m.Update(read())
	if m.screen != screenPlaylistPick {
		t.Fatal("missing picker", m.status)
	}
	m.activate()
	if m.form == nil || strings.Join(m.form.seed, ",") != "98,16,98" {
		t.Fatal("partial selection")
	}
}

func TestPlaylistSingleAppendRequiresCurrentScreen(t *testing.T) {
	m, _ := terminalFormFixture(t)
	m.ownPlaylists = false
	var writes int
	m.client.SetTransport(uiRTFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Query().Get("method") {
		case "deezer.pagePlaylist":
			return fakeJSONResp(`{"error":[],"results":{"DATA":{"PLAYLIST_ID":"43","PARENT_USER_ID":"140","STATUS":1,"NB_SONG":0}}}`), nil
		case "playlist.getSongs":
			return fakeJSONResp(`{"error":[],"results":{"data":[]}}`), nil
		case "playlist.addSongs":
			writes++
			return fakeJSONResp(`{"error":[],"results":true}`), nil
		default:
			t.Fatalf("unexpected method %s", r.URL.Query().Get("method"))
			return nil, nil
		}
	}))
	pick := func() tea.Msg {
		m.Update(playlistPickMsg{editor: m.client.PlaylistEditor(), playlists: []deezer.Playlist{{ID: "43", Name: "Mix", OwnerID: "140"}}, ids: []string{"99"}})
		m.list.Select(1)
		_, check := m.activate()
		return check()
	}
	first := pick()
	keyRunes(m, 'n')
	_, write := m.Update(first)
	if write != nil || writes != 0 {
		t.Fatal("cancelled addition still wrote")
	}
	second := pick()
	_, write = m.Update(second)
	if write == nil || writes != 0 {
		t.Fatal("missing submission")
	}
	if _, again := m.Update(second); again != nil {
		t.Fatal("duplicated submission")
	}
	m.Update(write())
	if writes != 1 || !strings.Contains(m.status, "Mix") || m.addition != nil {
		t.Fatal(writes, m.status)
	}
}
