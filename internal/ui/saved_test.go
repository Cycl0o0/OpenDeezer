package ui

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/mediacache"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/offline"
)

func savedFixture(t *testing.T) (*Model, *mediacache.Cache) {
	t.Helper()
	config.SetBaseDir(t.TempDir())
	t.Cleanup(func() { config.SetBaseDir("") })
	m, mc := offlineModel(t, screenMenu)
	var unused []string
	m.client = loggedInFakeClient(t, "41", &unused)
	m.bindSaved()
	if !m.validSaved() {
		t.Fatal("missing captured listener")
	}
	t.Cleanup(m.closeSaved)
	return m, mc
}

func savedCmd(t *testing.T, m *Model, cmd tea.Cmd) {
	t.Helper()
	for n := 0; cmd != nil; n++ {
		if n > 5 {
			t.Fatal("unbounded collection refresh")
		}
		msg := cmd()
		if _, ok := msg.(savedReply); !ok {
			t.Fatalf("unexpected %T", msg)
		}
		_, cmd = m.Update(msg)
	}
}

func savedRune(m *Model, k rune) tea.Cmd {
	_, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{k}})
	return cmd
}

func localSongs(owner string) mediacache.Collection {
	return mediacache.Collection{Kind: "playlist", ID: "17", Title: "Road", Listener: owner, Tracks: []mediacache.CollectionTrack{
		{ID: "11", Title: "First", Artist: "One"},
		{ID: "12", Title: "Second"},
		{ID: "11", Title: "Again", Artist: "One"},
	}}
}

func TestSavedTerminalOfflineStartupAndOccurrences(t *testing.T) {
	m, mc := savedFixture(t)
	owner := m.saved.owner
	if err := offline.Remember(m.client); err != nil {
		t.Fatal(err)
	}
	if err := mc.SaveCollection(localSongs(owner)); err != nil {
		t.Fatal(err)
	}
	if err := mc.SaveCollection(localSongs("someone-else")); err != nil {
		t.Fatal(err)
	}
	cacheTrack(t, mc, "11", "First", "One", 9)
	m.client = deezer.New("arl-41")
	requests := 0
	m.client.SetTransport(uiRTFunc(func(req *http.Request) (*http.Response, error) {
		requests++
		return nil, errNoNet
	}))
	_, _ = m.Update(loginDoneMsg{err: errNoNet})
	if !m.offline || !m.validSaved() || m.saved.owner != owner {
		t.Fatal("cold binding")
	}
	for n, it := range m.list.Items() {
		if it.(row).action == actSaved {
			m.list.Select(n)
			break
		}
	}
	savedCmd(t, m, pressKey(m, tea.KeyEnter))
	if m.screen != screenSaved || len(m.list.Items()) != 1 {
		t.Fatal("collection isolation", m.screen, m.list.Items())
	}
	if cmd := pressKey(m, tea.KeyEnter); cmd != nil || len(m.list.Items()) != 3 {
		t.Fatal("missing rows")
	}
	m.list.Select(1)
	if cmd := pressKey(m, tea.KeyEnter); cmd != nil || m.q.Len() != 0 {
		t.Fatal("pending row started playback")
	}
	m.list.Select(2)
	cmd := pressKey(m, tea.KeyEnter)
	if cmd == nil {
		t.Fatal("missing saved queue check")
	}
	_, cmd = m.Update(cmd())
	if cmd == nil || m.q.Len() != 2 || m.q.Index() != 1 || m.q.Tracks()[1].Name != "Again" {
		t.Fatal("duplicate collapsed", m.q.Tracks())
	}
	if _, ok := cmd().(streamReadyMsg); !ok || requests != 0 {
		t.Fatal("remote fallback", requests)
	}
	if savedRune(m, 'O') != nil {
		t.Fatal("offline refresh issued")
	}
	if savedRune(m, 'X') != nil || m.saved.page != savedRemoval {
		t.Fatal("remove did not ask")
	}
	savedCmd(t, m, savedRune(m, 'n'))
	if len(mc.Collections(owner)) != 1 {
		t.Fatal("cancel lost list")
	}

	savedRune(m, 'X')
	savedCmd(t, m, savedRune(m, 'y'))
	if len(mc.Collections(owner)) != 0 || len(mc.Collections("someone-else")) != 1 {
		t.Fatal("removed wrong listener")
	}
	if _, ok := deezer.OfflinePlan("11", mc); !ok {
		t.Fatal("removed shared track")
	}
	if len(m.listenerTracks()) != 0 || m.cachedCount() != 0 {
		t.Fatal("foreign collection on cached shelf")
	}
	m.client = deezer.New("unrelated")
	m.bindSaved()
	if m.saved != nil || m.cachedCount() != 0 {
		t.Fatal("unverified account inherited shelf")
	}
}

func TestSavedTerminalSourceAndApproval(t *testing.T) {
	m, _ := savedFixture(t)
	for _, tc := range []struct {
		entry    row
		kind, id string
	}{
		{row{kind: rowMenu, action: actLiked}, "liked", ""},
		{albumRow(deezer.Album{ID: "14", Name: "Moon"}), "album", "14"},
		{playlistRow(deezer.Playlist{ID: "15", Name: "Day"}), "playlist", "15"},
	} {
		m.screen = screenMenu
		m.list.SetItems([]list.Item{tc.entry})
		m.list.ResetSelected()
		if savedRune(m, 'O') == nil || m.saved.source.Kind != tc.kind || m.saved.source.ID != tc.id {
			t.Fatal(m.saved.source)
		}
	}
	s := m.saved
	src := s.source
	e := offline.Estimate{Required: 4000, Available: 3000, Rows: 5, Cached: 1, Missing: 2, Skipped: []string{"19", "21"}}
	result := offline.Result{Source: &src, Estimate: &e, Status: "ready", Job: "job-a"}
	respond := func(res offline.Result) { m.savedResponse(savedReply{s, s.seq, "status", res}) }
	respond(result)
	if !strings.Contains(m.list.Items()[1].(row).title, fmtBytes(4000)) || savedRune(m, 'y') != nil || s.approvable() {
		t.Fatal("oversized quote accepted")
	}
	if !strings.Contains(m.list.Items()[3].(row).title, "19") {
		t.Fatal("skipped IDs lost")
	}
	e.Available = 4100
	bad := src
	bad.ID = "98"
	result.Source = &bad
	respond(result)
	if savedRune(m, 'y') != nil {
		t.Fatal("unrelated collection approved")
	}
	result.Source = &src
	s.source = src
	s.job = "job-a"
	respond(result)
	if !s.approvable() || pressKey(m, tea.KeyEnter) != nil {
		t.Fatal("approval must be explicit")
	}
	m.width, m.height = 28, 7
	if savedRune(m, 'y') != nil || strings.Contains(m.savedHelp(), "y download") {
		t.Fatal("clipped quote actionable")
	}
	m.width, m.height = 80, 24
	if !strings.Contains(m.savedHelp(), fmtBytes(e.Required)) {
		t.Fatal("hidden approval cost", m.savedHelp())
	}
	if savedRune(m, 'y') == nil || savedRune(m, 'y') != nil {
		t.Fatal("duplicate approval")
	}
	m.closeSaved()
}

func TestSavedTerminalStaleReplyAndLateRemoval(t *testing.T) {
	m, mc := savedFixture(t)
	key := m.saved.owner
	if err := mc.SaveCollection(localSongs(key)); err != nil {
		t.Fatal(err)
	}
	open := m.openSaved(offline.Source{})
	stale := open()
	pressKey(m, tea.KeyEsc)
	if _, cmd := m.Update(stale); cmd != nil || m.screen != screenMenu {
		t.Fatal("late result reopened shelf")
	}
	savedCmd(t, m, m.openSaved(offline.Source{}))
	savedRune(m, 'X')
	del := savedRune(m, 'y')
	if pressKey(m, tea.KeyEsc) != nil || m.saved.page != savedRemoval {
		t.Fatal("navigation overtook confirmed removal")
	}
	if del == nil {
		t.Fatal("remove missing")
	}
	m.bindSaved()
	if got := del().(savedReply); got.result.Status == "ok" {
		t.Fatal("old owner issued a write after rebind")
	}
	if len(mc.Collections(key)) != 1 {
		t.Fatal("old request removed the list")
	}
	savedCmd(t, m, m.openSaved(offline.Source{}))
	if m.screen != screenSaved {
		t.Fatal("shelf missing")
	}
	if err := m.client.SwitchProfile("42"); err != nil {
		t.Fatal(err)
	}
	if m.validSaved() {
		t.Fatal("old listener still valid")
	}
	m.savedKeys(tea.KeyMsg{Type: tea.KeyEnter})
	if m.screen != screenMenu || m.saved != nil {
		t.Fatal("listener switch kept rows")
	}
}

func TestSavedTerminalProgressAndCancel(t *testing.T) {
	m, _ := savedFixture(t)
	s := m.saved
	m.screen = screenSaved
	s.page = savedJob
	s.job = "job-a"
	src := offline.Source{Kind: "album", ID: "61", Title: "Morning"}
	progress := offline.Progress{Total: 6, Completed: 2, Skipped: 1, Downloaded: 1200, InFlight: 320}
	result := offline.Result{Source: &src, Progress: &progress, Job: s.job, Status: "download"}
	next := m.savedResponse(savedReply{s, s.seq, "status", result})
	if next == nil || len(m.list.Items()) != 2 || !strings.Contains(m.list.Items()[1].(row).title, fmtBytes(1520)) {
		t.Fatal("no progress")
	}
	before := s.seq
	cancel := savedRune(m, 'c')
	if cancel == nil || savedRune(m, 'c') != nil {
		t.Fatal("cancellation was not single use")
	}
	if _, cmd := m.Update(savedTick{s, before}); cmd != nil {
		t.Fatal("old tick survived cancellation")
	}
	if cmd := m.savedResponse(savedReply{s, before, "status", result}); cmd != nil || !s.busy {
		t.Fatal("old poll overtook cancel")
	}
	savedCmd(t, m, cancel)
	if s.result.Status != "stale" || s.approvable() {
		t.Fatal("unconfirmed action replayable")
	}
}

func TestSavedTerminalStorageFence(t *testing.T) {
	m, mc := savedFixture(t)
	if err := mc.SaveCollection(localSongs(m.saved.owner)); err != nil {
		t.Fatal(err)
	}
	cacheTrack(t, mc, "11", "First", "One", 3)
	m.openCachedList(0)
	m.removeCached()
	if !strings.Contains(m.status, "saved list") {
		t.Fatal(m.status)
	}
	before := m.saved
	m.clearCached()
	if m.saved == before || before.engine.Listener() != "" || len(mc.Collections(m.saved.owner)) != 0 {
		t.Fatal("clear retained job")
	}
}

func TestSavedTerminalRecoverFinishedJob(t *testing.T) {
	m, mc := savedFixture(t)
	s := m.saved
	if err := mc.SaveCollection(localSongs(s.owner)); err != nil {
		t.Fatal(err)
	}
	savedCmd(t, m, m.openSaved(offline.Source{}))
	src := offline.Source{Kind: "playlist", ID: "17", Title: "Road"}
	status := offline.Result{Source: &src, Job: "same", Status: "download"}
	next := m.savedResponse(savedReply{s, s.seq, "status", status})
	if next == nil || len(m.list.Items()) != 2 {
		t.Fatal("shelf lost active job")
	}
	m.list.Select(1)
	if cmd := m.savedResponse(savedReply{s, s.seq, "status", status}); cmd == nil || m.list.Index() != 1 {
		t.Fatal("poll reset selection")
	}
	status.Status = "complete"
	status.Progress = &offline.Progress{Completed: 1, Total: 1, Skipped: 2}
	if next = m.savedResponse(savedReply{s, s.seq, "status", status}); next == nil || s.items != nil {
		t.Fatal("final rows not reloaded")
	}
	reopen := next().(savedReply)
	reopen.result = status
	savedCmd(t, m, m.savedResponse(reopen))
	if len(m.list.Items()) != 2 {
		t.Fatal("lost completion")
	}
	if it := m.list.Items()[0].(row); it.savedIndex != -1 || it.desc != savedStatus(status.Status) {
		t.Fatal(it)
	}
	if pressKey(m, tea.KeyEnter) == nil || s.job != "same" {
		t.Fatal("job not resumable")
	}
	m.savedResponse(savedReply{s, s.seq, "status", status})
	if !strings.Contains(m.list.Items()[1].(row).desc, "2") {
		t.Fatal("lost skip count")
	}
}

func TestSavedTerminalControllerAcceptsOneApproval(t *testing.T) {
	for _, over := range []bool{false, true} {
		t.Run(fmt.Sprintf("over=%v", over), func(t *testing.T) {
			m, _ := savedFixture(t)
			owner := m.saved.owner
			m.client.SetTransport(uiRTFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Query().Get("method") != "favorite_song.getList" {
					t.Fatalf("unexpected request %s", req.URL.Path)
				}
				data := `{"error":[],"results":{"data":[],"total":0}}`
				return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(data))}, nil
			}))
			s := m.saved
			cmd := m.openSaved(offline.Source{Kind: "liked", Title: "Local"})
			r := cmd().(savedReply)
			if r.result.Job == "" {
				t.Fatal(r.result.Status)
			}
			var snapshot offline.Result
			for n := 0; n < 150; n++ {
				snapshot = s.engine.Call(owner, `{"action":"status"}`)
				if snapshot.Status != "estimate" {
					break
				}
				time.Sleep(2 * time.Millisecond)
			}
			if snapshot.Status != "ready" || snapshot.Estimate == nil {
				t.Fatal(snapshot.Status)
			}
			if over {
				e := *snapshot.Estimate
				e.Required = e.Available + 1
				snapshot.Estimate = &e
				rejected := s.releaseOversize(snapshot)
				if rejected.Status != "full" || rejected.Estimate != &e {
					t.Fatal("lost rejected price")
				}
				if status := s.engine.Call(owner, `{"action":"status"}`); status.Status != "cancelled" || status.Job != snapshot.Job {
					t.Fatal("over-budget quote still active")
				}
				if next := m.openSaved(*snapshot.Source)().(savedReply); next.result.Job == snapshot.Job || next.result.Status != "estimate" {
					t.Fatal("new estimate locked", next.result.Status)
				}
				return
			}
			s.busy = false
			s.job = snapshot.Job
			m.savedResponse(savedReply{s, s.seq, "status", snapshot})
			if !s.approvable() {
				t.Fatal("ready controller job missing")
			}
			approve := savedRune(m, 'y')
			if pressKey(m, tea.KeyEsc) != nil || m.saved.page != savedJob {
				t.Fatal("navigation overtook approval")
			}
			if approve == nil {
				t.Fatal("missing explicit approval")
			}
			got := approve().(savedReply).result
			if got.Status != "download" || got.Job != snapshot.Job {
				t.Fatal(got.Status)
			}
			if again := approve().(savedReply).result; again.Status != "stale" {
				t.Fatal("approval replay", again.Status)
			}
		})
	}
}

func TestSavedTerminalCardsFit(t *testing.T) {
	m, _ := savedFixture(t)
	src := offline.Source{Kind: "album", ID: "9", Title: "Home"}
	e := offline.Estimate{Required: 5012, Available: 6013, Rows: 4, Cached: 0, Missing: 4}
	m.saved.page = savedJob
	m.screen = screenSaved
	m.savedResponse(savedReply{m.saved, m.saved.seq, "status", offline.Result{Source: &src, Job: "quote", Status: "ready", Estimate: &e}})
	for _, size := range [][2]int{{32, 8}, {60, 16}, {120, 30}} {
		m.width, m.height = size[0], size[1]
		m.list.SetSize(m.width, m.height-4)
		pane := m.list.View()
		if !strings.Contains(pane, src.Title) {
			t.Fatal("missing title", size, pane)
		}
		if m.width >= 60 && !strings.Contains(pane, fmtBytes(e.Required)) {
			t.Fatal("missing price", size, pane)
		}
		if strings.Contains(m.savedHelp(), "y download") != (m.width >= 60) {
			t.Fatal("unsafe footer", size, m.savedHelp())
		}
	}
}

func TestSavedTerminalShelfReadsRowsAfterCompletion(t *testing.T) {
	m, mc := savedFixture(t)
	s := m.saved
	// A background transfer may finish as the listener returns to the shelf.
	// Once the terminal sees completion it stops polling, so the snapshot
	// displayed with that status must already include the published rows.
	first := m.openSaved(offline.Source{})().(savedReply)
	if first.action != "shelf" {
		t.Fatal("read saved rows before checking for a completed transfer")
	}
	if err := mc.SaveCollection(localSongs(s.owner)); err != nil {
		t.Fatal(err)
	}
	first.result.Status = "complete"
	first.result.Job = "finished"
	first.result.Source = &offline.Source{Kind: "playlist", ID: "17", Title: "Road"}
	savedCmd(t, m, m.savedResponse(first))
	if len(s.items) != 1 || s.items[0].ID != "17" || len(m.list.Items()) != 2 {
		t.Fatal("completion displayed without the saved playlist")
	}
}

func TestSavedTerminalRechecksQueueBeforePlay(t *testing.T) {
	for _, change := range []string{"removed", "reordered", "completed", "lost next", "queue edit", "new playback", "listener"} {
		t.Run(change, func(t *testing.T) {
			m, mc := savedFixture(t)
			list := localSongs(m.saved.owner)
			if err := mc.SaveCollection(list); err != nil {
				t.Fatal(err)
			}
			cacheTrack(t, mc, "11", "First", "One", 9)
			if change == "lost next" {
				cacheTrack(t, mc, "12", "Second", "Two", 7)
			}
			savedCmd(t, m, m.openSaved(offline.Source{}))
			pressKey(m, tea.KeyEnter)
			m.list.Select(2)
			cmd := pressKey(m, tea.KeyEnter)
			if cmd == nil || m.q.Len() != 0 {
				t.Fatal("queue changed before verifying the saved rows")
			}
			switch change {
			case "removed":
				if err := mc.ForgetCollection(list.Listener, list.Kind, list.ID); err != nil {
					t.Fatal(err)
				}
			case "reordered":
				list.Tracks[0], list.Tracks[2] = list.Tracks[2], list.Tracks[0]
				if err := mc.SaveCollection(list); err != nil {
					t.Fatal(err)
				}
			case "completed":
				cacheTrack(t, mc, "12", "Second", "Two", 7)
			case "lost next":
				if err := mc.ForgetCollection(list.Listener, list.Kind, list.ID); err != nil {
					t.Fatal(err)
				}
				if !mc.RemoveTrack("12") {
					t.Fatal("missing fixture")
				}
				if err := mc.SaveCollection(list); err != nil {
					t.Fatal(err)
				}
			case "queue edit":
				m.q.Set([]deezer.Track{{ID: "99"}}, 0)
			case "new playback":
				m.playSeq++
			case "listener":
				m.bindSaved()
			}
			version := m.q.Version()
			if change == "completed" || change == "lost next" {
				want := 3
				if change == "lost next" {
					want = 2
				}
				_, play := m.Update(cmd())
				if play == nil || m.q.Len() != want || m.q.Index() != want-1 || m.list.Index() != 2 || m.q.Tracks()[want-1].Name != "Again" {
					t.Fatal("completion shifted the selected duplicate")
				}
				return
			}
			savedCmd(t, m, cmd)
			if m.q.Version() != version {
				t.Fatal("late playback replaced the queue")
			}
			if change == "removed" && len(m.list.Items()) != 0 {
				t.Fatal("removed playlist still visible")
			}
		})
	}
}

// Saved lists that were opened from a list go back to it, on the same row.
func TestSavedListsGoBackToTheirPage(t *testing.T) {
	m, mc := savedFixture(t)
	if err := mc.SaveCollection(localSongs(m.saved.owner)); err != nil {
		t.Fatal(err)
	}
	m.returnToMenu()
	albums := []list.Item{
		row{kind: rowAlbum, album: deezer.Album{ID: "1", Name: "A"}},
		row{kind: rowAlbum, album: deezer.Album{ID: "2", Name: "B"}},
	}
	m.openPage(page{title: "Albums", items: albums, cursor: 1})
	open := func() {
		t.Helper()
		savedCmd(t, m, m.openSaved(offline.Source{}))
		if m.screen != screenSaved || len(m.list.Items()) != 1 {
			t.Fatal("not on the saved lists:", m.screen, len(m.list.Items()))
		}
	}
	open()
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.screen != screenList || m.list.Title != "Albums" || m.list.Index() != 1 || len(m.trail) != 0 {
		t.Fatal(m.screen, m.list.Title, m.list.Index(), len(m.trail))
	}

	// A page that arrives meanwhile goes over that list, not over the saved ones.
	open()
	m.Update(tracksMsg{title: "Charts", tracks: testTracks(2)})
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.screen != screenList || m.list.Title != "Albums" || len(m.list.Items()) != 2 {
		t.Fatal(m.screen, m.list.Title, len(m.list.Items()))
	}

	// Another listener does not come back to it.
	open()
	m.closeSaved()
	if !m.atHome() || m.screen != screenMenu || len(m.trail) != 0 {
		t.Fatal("not at home:", m.screen, len(m.trail))
	}
}
