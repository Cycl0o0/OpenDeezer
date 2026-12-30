package ui

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/audio"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/control"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/controlhost"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/history"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/i18n"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/queue"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
	tea "github.com/charmbracelet/bubbletea"
)

type uiRTFunc func(*http.Request) (*http.Response, error)

func (f uiRTFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func fakeJSONResp(body string, cookies ...string) *http.Response {
	h := make(http.Header)
	h.Set("Content-Type", "application/json")
	for _, c := range cookies {
		h.Add("Set-Cookie", c)
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Status:     "200 OK",
		Header:     h,
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

// loggedInFakeClient returns a deezer.Client logged in as rootID (and
// supporting Family profile switching to members + playlist.deleteSongs).
func loggedInFakeClient(t *testing.T, rootID string, deleted *[]string) *deezer.Client {
	t.Helper()
	return fakeFamilyClient(t, rootID, func(_, method, body string) string {
		if method == "playlist.deleteSongs" {
			if deleted != nil {
				*deleted = append(*deleted, body)
			}
			return `{"error":[],"results":true}`
		}
		return ""
	})
}

// fakeFamilyClient is the same with an answer for each call: answer gets the profile
// that is asking, the method and the body, and returns "" for the usual reply.
func fakeFamilyClient(t *testing.T, rootID string, answer func(user, method, body string) string) *deezer.Client {
	t.Helper()
	sidUser := map[string]string{}
	nextSid := 0
	c := deezer.New("arl-" + rootID)
	c.SetTransport(uiRTFunc(func(r *http.Request) (*http.Response, error) {
		var body []byte
		if r.Body != nil {
			body, _ = io.ReadAll(r.Body)
		}
		sid := ""
		for _, part := range strings.Split(r.Header.Get("Cookie"), "; ") {
			if v, ok := strings.CutPrefix(part, "sid="); ok {
				sid = v
			}
		}
		q := r.URL.RawQuery
		if reply := answer(sidUser[sid], r.URL.Query().Get("method"), string(body)); reply != "" {
			return fakeJSONResp(reply), nil
		}
		switch {
		case strings.Contains(q, "method=deezer.getUserData"):
			var cookies []string
			if sid == "" {
				nextSid++
				sid = "s" + rootID + "-" + string(rune('0'+nextSid))
				sidUser[sid] = rootID
				cookies = append(cookies, "sid="+sid+"; Path=/")
			}
			uid := sidUser[sid]
			return fakeJSONResp(`{"error":{},"results":{"checkForm":"tok-`+uid+
				`","USER":{"USER_ID":"`+uid+`","BLOG_NAME":"User `+uid+`","OPTIONS":{"license_token":"lic"}}}}`, cookies...), nil
		case strings.Contains(q, "method=deezer.getChildAccounts"):
			return fakeJSONResp(`{"error":{},"results":[` +
				`{"USER_ID":` + rootID + `,"BLOG_NAME":"Parent","USER_PICTURE":"","IS_KID":false,"PARENT_ID":0,"EXTRA_FAMILY":{"IS_LOGGABLE_AS":true}},` +
				`{"USER_ID":` + rootID + `1,"BLOG_NAME":"Junior","USER_PICTURE":"","IS_KID":true,"PARENT_ID":` + rootID + `,"EXTRA_FAMILY":{"IS_LOGGABLE_AS":true}}` +
				`]}`), nil
		case strings.Contains(q, "method=user.loginMulti"):
			var in struct {
				AccountID json.Number `json:"account_id"`
			}
			_ = json.Unmarshal(body, &in)
			sidUser[sid] = in.AccountID.String()
			return fakeJSONResp(`{"error":[],"results":true}`), nil
		default:
			return fakeJSONResp(`{"error":{},"results":{}}`), nil
		}
	}))
	if err := c.Login(); err != nil {
		t.Fatalf("fake Login(%s): %v", rootID, err)
	}
	return c
}

func hasResumeRow(m *Model) (row, bool) {
	for _, it := range m.menuRows() {
		if r, ok := it.(row); ok && r.kind == rowMenu && r.action == actResume {
			return r, true
		}
	}
	return row{}, false
}

// TestTUIUpgradeLegacyResumeNotShownToAccountB verifies Correction 1 on the TUI
// home screen itself: an unowned 3.2.1 resume.json is left untouched and never
// offered when Account B signs in first after an upgrade, while new sessions
// restore full queues strictly per account.
func TestTUIUpgradeLegacyResumeNotShownToAccountB(t *testing.T) {
	i18n.SetLocale("en")
	dir := filepath.Join(t.TempDir(), "opendeezer")
	config.SetBaseDir(dir)
	t.Cleanup(func() { config.SetBaseDir("") })

	// Legacy 3.2.1 resume.json saved by Account A (carries no account id).
	legacy := `{"id":"99","name":"Account A Song","artistLine":"Artist A","positionMs":45000}`
	if err := config.WriteFile("resume.json", legacy); err != nil {
		t.Fatal(err)
	}

	// Account B signs in first after the upgrade: home menu must NOT show Resume
	// and legacy resume.json must remain untouched.
	mB := interactionModel(screenMenu)
	mB.client = loggedInFakeClient(t, "200", nil)
	if r, ok := hasResumeRow(mB); ok {
		t.Fatalf("Account B home screen offered legacy resume row: %+v", r)
	}
	gotLegacy, err := os.ReadFile(filepath.Join(dir, "resume.json"))
	if err != nil || string(gotLegacy) != legacy {
		t.Fatalf("legacy resume.json was altered: %q err=%v", gotLegacy, err)
	}

	// Account A plays a 3-track queue and saves its session.
	mA := interactionModel(screenList)
	mA.client = loggedInFakeClient(t, "100", nil)
	ts := testTracks(3)
	mA.q.Set(ts, 1)
	mA.playing = true
	if err := session.Save(session.OwnerOf(mA.client), session.New(ts, 1, 33000)); err != nil {
		t.Fatal(err)
	}

	// Account B still sees no Resume row on its home screen.
	if r, ok := hasResumeRow(mB); ok {
		t.Fatalf("Account B saw Account A's saved session: %+v", r)
	}

	// Account A sees Resume on its home screen and activating it restores the
	// full queue, cursor index, and seek position.
	rA, ok := hasResumeRow(mA)
	if !ok || !strings.Contains(rA.title, "Track b") {
		t.Fatalf("Account A resume row = (%+v, %v), want Track b", rA, ok)
	}
	mA.screen = screenMenu
	mA.list.SetItems(mA.menuRows())
	mA.list.Select(0)
	mA.q.Set(nil, 0)
	_, cmd := mA.activate()
	if cmd == nil {
		t.Fatal("activating Resume returned nil cmd")
	}
	mockPreview(mA)
	ready := cmd().(streamReadyMsg)
	if mA.q.Len() != 3 || mA.q.Index() != 1 || ready.seekMS != 33000 {
		t.Fatalf("restored queue len=%d idx=%d seek=%d, want 3/1/33000", mA.q.Len(), mA.q.Index(), ready.seekMS)
	}
}

func TestTUIFamilyProfilePickerAndSwitchIsolation(t *testing.T) {
	i18n.SetLocale("en")
	dir := filepath.Join(t.TempDir(), "opendeezer")
	config.SetBaseDir(dir)
	t.Cleanup(func() { config.SetBaseDir("") })

	m := interactionModel(screenMenu)
	m.client = loggedInFakeClient(t, "100", nil)
	ts := testTracks(2)
	m.q.Set(ts, 0)
	m.playing = true

	// Open the Family profile picker via profilesCmd -> profilesMsg.
	msg := m.profilesCmd()()
	_, _ = m.Update(msg)
	if m.screen != screenProfiles {
		t.Fatalf("screen = %v, want screenProfiles", m.screen)
	}
	items := m.list.Items()
	if len(items) != 2 {
		t.Fatalf("got %d profile rows, want 2", len(items))
	}
	parentRow := items[0].(row)
	kidRow := items[1].(row)
	if !strings.Contains(parentRow.title, "● ") || !strings.Contains(kidRow.title, "Kids") || !strings.Contains(kidRow.desc, "Kids profile") {
		t.Fatalf("unexpected profile rows: parent=%+v kid=%+v", parentRow, kidRow)
	}

	// Activate the kid profile: parent's session is saved, switch runs, queue clears,
	// and kid's home menu does NOT show parent's saved session.
	m.list.Select(1)
	_, cmd := m.activate()
	if cmd == nil {
		t.Fatal("selecting kid profile returned nil cmd")
	}
	_, _ = m.Update(cmd())
	if m.screen != screenMenu {
		t.Fatalf("after switch screen = %v, want screenMenu", m.screen)
	}
	if m.q.Len() != 0 || m.playing {
		t.Fatalf("playback not cleared on profile switch: len=%d playing=%v", m.q.Len(), m.playing)
	}
	if got := config.LoadProfileID(); got != "1001" {
		t.Fatalf("saved profile id = %q, want 1001", got)
	}
	if r, ok := hasResumeRow(m); ok {
		t.Fatalf("kid profile saw parent's saved session: %+v", r)
	}
}

// A reply still on its way when the Family profile changes belongs to the
// previous listener: it must not start their radio, open their list or fill the
// likes of the next one.
func TestTUIProfileSwitchDropsLateReplies(t *testing.T) {
	i18n.SetLocale("en")
	config.SetBaseDir(filepath.Join(t.TempDir(), "opendeezer"))
	t.Cleanup(func() { config.SetBaseDir("") })

	m := interactionModel(screenMenu)
	m.client = loggedInFakeClient(t, "100", nil)
	var late []tea.Cmd
	for _, msg := range []tea.Msg{
		playNowMsg{tracks: testTracks(2)},
		tracksMsg{title: "Liked Songs", tracks: testTracks(2), favorites: true},
		likedIDsMsg{ids: map[string]bool{"a": true}},
		lyricsMsg{trackID: "1", err: io.ErrUnexpectedEOF},
		forYouMsg{sections: []deezer.HomeSection{{Title: "For the other listener"}}},
		errMsg{io.ErrUnexpectedEOF},
	} {
		late = append(late, m.forListener(func() tea.Msg { return msg }))
	}

	_, _ = m.Update(profileSwitchedMsg{profile: deezer.Profile{UserID: "1001", Name: "Junior"}})
	status := m.status
	for _, cmd := range late {
		if _, next := m.Update(cmd()); next != nil {
			t.Fatal("a late reply started a command")
		}
	}
	if m.q.Len() != 0 || m.screen != screenMenu || len(m.likedIDs) != 0 || m.status != status {
		t.Fatalf("late replies reached the new listener: queue=%d screen=%v likes=%v status=%q",
			m.q.Len(), m.screen, m.likedIDs, m.status)
	}

	_, _ = m.Update(m.forListener(func() tea.Msg {
		return likedIDsMsg{ids: map[string]bool{"z": true}}
	})())
	if !m.isLiked("z") {
		t.Fatal("the new listener's own reply was dropped")
	}
}

// The client is the next listener's from the moment Deezer accepts the switch, before
// Update hears of it. What it answers in between is not shown on the pages that are still
// open.
func TestTUIPagesOfTheNextListenerWaitForTheSwitch(t *testing.T) {
	i18n.SetLocale("en")
	config.SetBaseDir(filepath.Join(t.TempDir(), "opendeezer"))
	t.Cleanup(func() { config.SetBaseDir("") })

	m := interactionModel(screenMenu)
	m.client = fakeFamilyClient(t, "100", func(_, method, body string) string {
		if method == "user.loginMulti" && strings.Contains(body, "4004") {
			return `{"error":{"GATEWAY_ERROR":"no such profile"},"results":{}}`
		}
		return ""
	})
	m.acct = m.client.Account()
	m.likedIDs = map[string]bool{"mine": true}
	m.status = "as it was"
	replies := []tea.Msg{
		likedIDsMsg{ids: map[string]bool{"theirs": true}},
		tracksMsg{title: "Liked Songs", tracks: testTracks(2), favorites: true},
		playNowMsg{tracks: testTracks(2)},
		forYouMsg{sections: []deezer.HomeSection{{Title: "For the next listener"}}},
		profilesMsg{profiles: []deezer.Profile{{UserID: "1001", Name: "Junior"}}},
		errMsg{io.ErrUnexpectedEOF},
	}
	ask := func(msg tea.Msg) tea.Cmd { return m.forListener(func() tea.Msg { return msg }) }

	if err := m.client.SwitchProfile("4004"); err == nil {
		t.Fatal("a profile that is not there was accepted")
	}
	_, _ = m.Update(ask(likedIDsMsg{ids: map[string]bool{"mine": true, "more": true}})())
	if !m.isLiked("more") {
		t.Fatal("after a refused switch the listener's own answer was dropped")
	}

	switched := m.switchProfileCmd(deezer.Profile{UserID: "1001", Name: "Junior"})()
	for _, msg := range replies {
		if _, next := m.Update(ask(msg)()); next != nil {
			t.Fatalf("%T started a command", msg)
		}
	}
	if m.isLiked("theirs") || !m.isLiked("mine") || m.screen != screenMenu || m.q.Len() != 0 || m.status != "as it was" {
		t.Fatalf("the next listener's answers are on the pages of the last one: likes=%v screen=%v queue=%d status=%q",
			m.likedIDs, m.screen, m.q.Len(), m.status)
	}

	_, _ = m.Update(switched)
	_, _ = m.Update(ask(replies[0])())
	if !m.isLiked("theirs") {
		t.Fatal("the next listener's answer was dropped after the switch")
	}
}

// heldListener keeps the hosts busy until release is closed.
type heldListener struct {
	net.Listener
	asked, release chan struct{}
}

func (l heldListener) Addr() net.Addr {
	close(l.asked)
	<-l.release
	return &net.UnixAddr{} // not what the hosts take, so they stay as they were
}

// A remote paired with a listener is let go of before the client answers for the next one.
func TestTUIRemotesOfTheLastListenerGoFirst(t *testing.T) {
	config.SetBaseDir(filepath.Join(t.TempDir(), "opendeezer"))
	t.Cleanup(func() { config.SetBaseDir("") })
	m := interactionModel(screenMenu)
	answered, once := make(chan struct{}), sync.Once{}
	m.client = fakeFamilyClient(t, "100", func(user, method, _ string) string {
		if user == "1001" && method == "deezer.getUserData" {
			once.Do(func() { close(answered) })
		}
		return ""
	})
	server := func() *control.Server {
		return control.New(control.Config{Addr: "127.0.0.1:0", WebRemote: true},
			func() control.State { return control.State{} }, nil, control.Commands{}, nil)
	}
	srv := server()
	if err := m.hosts.Start(controlhost.Loopback, srv); err != nil {
		t.Fatal(err)
	}
	defer m.hosts.Close()
	remote := control.NewClient("http://"+srv.Addr(), "", "")
	token, err := remote.Pair(srv.EnablePairing())
	if err != nil {
		t.Fatal(err)
	}
	remote.SetSession(token, nil)
	if _, err := remote.Status(); err != nil {
		t.Fatal(err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	held := heldListener{ln, make(chan struct{}), make(chan struct{})}
	go func() { _ = m.hosts.StartDirect(server(), held, nil) }()
	<-held.asked // from here on no remote can be let go of
	switched := make(chan tea.Msg, 1)
	cmd := m.switchProfileCmd(deezer.Profile{UserID: "1001", Name: "Junior"})
	go func() { switched <- cmd() }()
	<-answered
	for range 20 {
		if m.client.UserID() != "100" {
			t.Error("the client answers for the next listener while the remote is still there")
			break
		}
		time.Sleep(time.Millisecond)
	}
	close(held.release)
	if msg := (<-switched).(profileSwitchedMsg); msg.err != nil || m.client.UserID() != "1001" {
		t.Fatalf("the listener is %s: %v", m.client.UserID(), msg.err)
	}
	if _, err := remote.Status(); !errors.Is(err, control.ErrUnauthorized) {
		t.Errorf("the remote of the last listener after the switch: %v", err)
	}
}

func TestTUIProfileSwitchSaveFailureAndRetry(t *testing.T) {
	i18n.SetLocale("en")
	dir := filepath.Join(t.TempDir(), "opendeezer")
	config.SetBaseDir(dir)
	t.Cleanup(func() { config.SetBaseDir("") })

	// Placing a directory at profile.txt makes SaveProfileID fail deterministically.
	blocker := filepath.Join(dir, "profile.txt")
	if err := os.MkdirAll(blocker, 0o700); err != nil {
		t.Fatal(err)
	}

	m := interactionModel(screenMenu)
	m.client = loggedInFakeClient(t, "100", nil)
	kid := deezer.Profile{UserID: "1001", Name: "Junior", IsKid: true}

	// Switch works live, persistence fails -> stay on Junior, warn, offer retry row.
	_, _ = m.Update(m.switchProfileCmd(kid)())
	if m.screen != screenMenu || m.client.UserID() != "1001" {
		t.Fatalf("live switch not retained: screen=%v uid=%q", m.screen, m.client.UserID())
	}
	if m.unsavedProfile == nil || m.unsavedProfile.UserID != "1001" {
		t.Fatalf("unsavedProfile = %+v, want 1001", m.unsavedProfile)
	}
	if !strings.Contains(m.status, "profile not saved") {
		t.Fatalf("status = %q, want persistence warning", m.status)
	}
	first, ok := m.list.Items()[0].(row)
	if !ok || first.kind != rowMenu || first.action != actRetryProfileSave {
		t.Fatalf("top menu row = %+v, want actRetryProfileSave", m.list.Items()[0])
	}

	// Retry while still blocked keeps the warning row and reports the error.
	m.list.Select(0)
	_, retryCmd := m.activate()
	if retryCmd == nil {
		t.Fatal("activating retry row returned nil cmd")
	}
	_, _ = m.Update(retryCmd())
	if m.unsavedProfile == nil || !strings.Contains(m.status, "Couldn't save profile") {
		t.Fatalf("failed retry state: unsaved=%+v status=%q", m.unsavedProfile, m.status)
	}

	// Unblock and retry while an overlay is shown over Home -> profile.txt is
	// written and returning to Home must not leave a stale retry row behind.
	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	_, retryCmd = m.activate()
	if retryCmd == nil {
		t.Fatal("second retry returned nil cmd")
	}
	m.prevScreen = screenMenu
	m.screen = screenHelp
	_, _ = m.Update(retryCmd())
	if m.unsavedProfile != nil {
		t.Fatalf("unsavedProfile still set after successful retry: %+v", m.unsavedProfile)
	}
	if got := config.LoadProfileID(); got != "1001" {
		t.Fatalf("saved profile id = %q, want 1001", got)
	}
	if top, ok := m.list.Items()[0].(row); ok && top.action == actRetryProfileSave {
		t.Fatalf("retry row still shown after successful save while overlay open: %+v", top)
	}
}

func TestTUIPlaylistRemoveTrack(t *testing.T) {
	i18n.SetLocale("en")
	var deleted []string
	m := interactionModel(screenList)
	m.client = loggedInFakeClient(t, "100", &deleted)
	pl := deezer.Playlist{ID: "777", Name: "Roadtrip"}

	// Open an owned playlist (ownPlaylists = true before activating rowPlaylist).
	m.ownPlaylists = true
	_, _ = m.Update(tracksMsg{title: pl.Name, tracks: testTracks(3), playlist: pl})
	if m.openPlaylist.ID != "777" {
		t.Fatalf("openPlaylist = %+v, want 777", m.openPlaylist)
	}
	m.list.Select(1) // Track b
	x := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'X'}}
	m.updateInfo.HasUpdate = true
	_, cmd := m.handleKey(x)
	if cmd != nil || m.plConfirm || !m.updateDismissed {
		t.Fatal("dismissing the update must not start a removal")
	}
	for _, cancel := range []tea.KeyMsg{{Type: tea.KeyRunes, Runes: []rune{'n'}}, {Type: tea.KeyEsc}} {
		_, cmd = m.handleKey(x)
		if cmd != nil || !m.plConfirm || !strings.Contains(m.status, "Track b") || !strings.Contains(m.status, pl.Name) {
			t.Fatalf("expected a confirmation naming the track and playlist, got %q", m.status)
		}
		_, cmd = m.handleKey(cancel)
		if cmd != nil || m.plConfirm || m.status != "" || len(m.browse) != 3 {
			t.Fatal("cancelling removal changed the playlist or left a confirmation pending")
		}
	}
	_, cmd = m.handleKey(tea.KeyMsg{Type: tea.KeyDelete})
	if cmd != nil || !m.plConfirm {
		t.Fatal("delete must also ask for confirmation")
	}
	_, cmd = m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if cmd == nil || m.plConfirm {
		t.Fatal("y should dispatch removal exactly once")
	}
	_, _ = m.Update(cmd())
	if len(deleted) != 1 || !strings.Contains(deleted[0], `"777"`) || !strings.Contains(deleted[0], `"b"`) {
		t.Fatalf("playlist.deleteSongs calls = %v", deleted)
	}
	if len(m.browse) != 2 || len(m.list.Items()) != 2 {
		t.Fatalf("after removal len(browse)=%d len(list)=%d, want 2", len(m.browse), len(m.list.Items()))
	}

	// Non-owned playlist (opened from search, so playlist is empty) must NOT remove.
	deleted = nil
	_, _ = m.Update(tracksMsg{title: "Public", tracks: testTracks(2)})
	_, cmd = m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'X'}})
	if cmd != nil || len(deleted) != 0 {
		t.Fatalf("X on non-owned list triggered removal: cmd=%v deleted=%v", cmd, deleted)
	}
}

func TestTUIWebRemoteToggleRequirePairing(t *testing.T) {
	i18n.SetLocale("en")
	config.SetBaseDir(filepath.Join(t.TempDir(), "opendeezer"))
	t.Cleanup(func() { config.SetBaseDir("") })
	t.Setenv("OPENDEEZER_CONTROL_REQUIRE_PAIRING", "")

	m := interactionModel(screenWebRemote)
	m.ctrl = control.New(control.Config{Addr: "127.0.0.1:0", SameAccountOnly: true},
		func() control.State { return control.State{} }, nil, control.Commands{}, nil)
	if config.LoadControl().RequirePairing {
		t.Fatal("RequirePairing should default to off")
	}
	keyRunes(m, 'p')
	if !config.LoadControl().RequirePairing {
		t.Fatal("p should enable RequirePairing")
	}
	if !strings.Contains(m.webRemoteView(30), "Require pairing: on") {
		t.Fatalf("webRemoteView missing on status:\n%s", m.webRemoteView(30))
	}
	keyRunes(m, 'p')
	if config.LoadControl().RequirePairing {
		t.Fatal("second p should disable RequirePairing")
	}
}

// Adding to the queue and quitting must not cost the listener the session they
// could still resume; stopping what did play must save it.
func TestTUIOnlyAPlayedQueueReplacesTheSession(t *testing.T) {
	config.SetBaseDir(filepath.Join(t.TempDir(), "opendeezer"))
	t.Cleanup(func() { config.SetBaseDir("") })
	c := loggedInFakeClient(t, "100", nil)
	saved := []deezer.Track{{ID: "1"}, {ID: "2"}}
	if err := session.Save(session.OwnerOf(c), session.New(saved, 1, 30000)); err != nil {
		t.Fatal(err)
	}

	m := &Model{client: c, q: queue.New()}
	m.q.Append(deezer.Track{ID: "9"})
	m.saveResume()
	if s := session.Load(session.OwnerOf(c)); s == nil || len(s.Tracks) != 2 || s.PositionMS != 30000 {
		t.Fatalf("an unplayed queue replaced the session: %+v", s)
	}

	m.q.Set([]deezer.Track{{ID: "9"}, {ID: "10"}}, 1)
	m.played = true // played, then stopped
	m.saveResume()
	if s := session.Load(session.OwnerOf(c)); s == nil || s.Current().ID != "10" || s.PositionMS != 0 {
		t.Fatalf("a stopped queue was not saved: %+v", s)
	}
}

// The control API starts before TUI login. Until a listener is named, and after
// another account signs in, /history/recent must not show someone else's plays
// or the unowned lines written before 4.0.
func TestTUIHistoryHiddenUntilTheRightListener(t *testing.T) {
	config.SetBaseDir(filepath.Join(t.TempDir(), "opendeezer"))
	t.Cleanup(func() { config.SetBaseDir("") })

	st, err := history.Default()
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Record(history.Entry{TrackID: "1", Title: "Legacy song", Artist: "A", DurationPlayedSec: 30}); err != nil {
		t.Fatal(err)
	}
	a := loggedInFakeClient(t, "100", nil)
	st.SetOwner(session.OwnerOf(a).Key())
	if err := st.Record(history.Entry{TrackID: "2", Title: "A song", Artist: "A", DurationPlayedSec: 40}); err != nil {
		t.Fatal(err)
	}

	st.SetOwner("") // same state New leaves the store in, before login
	m := interactionModel(screenMenu)
	cmds := buildControlCommands(syncSend(m), nil, st)
	raw, err := cmds.HistoryRecent(5)
	if err != nil || string(raw) != "[]" {
		t.Fatalf("before login history = %s, %v", raw, err)
	}

	b := loggedInFakeClient(t, "200", nil)
	st.SetOwner(session.OwnerOf(b).Key())
	raw, err = cmds.HistoryRecent(5)
	if err != nil || string(raw) != "[]" {
		t.Fatalf("account B saw another listener: %s, %v", raw, err)
	}

	st.SetOwner(session.OwnerOf(a).Key())
	raw, err = cmds.HistoryRecent(5)
	if err != nil {
		t.Fatal(err)
	}
	body := string(raw)
	if !strings.Contains(body, `"title":"A song"`) {
		t.Fatalf("account A missing own play: %s", body)
	}
	if strings.Contains(body, "Legacy song") || strings.Contains(body, `"owner"`) {
		t.Fatalf("legacy play or listener key leaked: %s", body)
	}
}

func TestFailedResumeDoesNotSeekNextTrack(t *testing.T) {
	config.SetBaseDir(t.TempDir())
	t.Cleanup(func() { config.SetBaseDir("") })
	m := interactionModel(screenMenu)
	m.client = loggedInFakeClient(t, "100", nil)
	ts := testTracks(2)
	if err := session.Save(session.OwnerOf(m.client), session.New(ts, 0, 90000)); err != nil {
		t.Fatal(err)
	}
	m.list.SetItems(m.menuRows())
	_, resume := m.activate()
	if resume == nil {
		t.Fatal("expected a resume command")
	}
	// The fake client returns no playable source for the saved track.
	_, next := m.Update(resume())
	if cur, _ := m.q.Current(); cur.ID != "b" || next == nil {
		t.Fatalf("resume failure did not skip to b: current=%q", cur.ID)
	}
	mockPreview(m)
	ready := next().(streamReadyMsg)
	if ready.seekMS != 0 {
		t.Fatalf("next track inherited a seek of %d ms", ready.seekMS)
	}
}

func mockPreview(m *Model) {
	m.client.SetTransport(uiRTFunc(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Path, "/track/") {
			return fakeJSONResp(`{"preview":"https://example.org/preview"}`), nil
		}
		return fakeJSONResp(`{"error":{},"results":{}}`), nil
	}))
}

func TestStaleResumeIgnoredForRepeatedTrack(t *testing.T) {
	m := interactionModel(screenList)
	m.client = loggedInFakeClient(t, "100", nil)
	mockPreview(m)
	ts := testTracks(2)
	ts[1] = ts[0]
	m.q.Set(ts, 0)
	resume := m.playCurrentAt(90000)
	_ = m.next()
	_, cmd := m.Update(resume())
	if cmd != nil || !m.loading || m.q.Index() != 1 {
		t.Fatal("late resume displaced the second request for the same track")
	}
}

func TestStopCancelsResume(t *testing.T) {
	m := interactionModel(screenList)
	m.player = &audio.Player{}
	m.client = loggedInFakeClient(t, "100", nil)
	mockPreview(m)
	m.q.Set(testTracks(1), 0)
	resume := m.playCurrentAt(90000)
	keyRunes(m, 's')
	_, cmd := m.Update(resume())
	if cmd != nil || m.loading || m.playing {
		t.Fatal("late resume was not cancelled by stop")
	}
}

func TestStopWhileSkippingFailedResume(t *testing.T) {
	m := interactionModel(screenList)
	m.player = &audio.Player{}
	m.client = loggedInFakeClient(t, "100", nil)
	m.q.Set(testTracks(2), 0)
	_, next := m.Update(m.playCurrentAt(90000)())
	keyRunes(m, 's')
	mockPreview(m)
	_, cmd := m.Update(next())
	if cmd != nil || m.loading || m.playing {
		t.Fatal("stop left the replacement stream loading")
	}
}

// X and Delete drop the saved session from the home screen, but X answers the
// update notice first.
func TestDismissSavedSession(t *testing.T) {
	for _, tc := range []struct {
		key    tea.KeyMsg
		notice bool
		kept   bool
	}{
		{key: tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("X")}},
		{key: tea.KeyMsg{Type: tea.KeyDelete}, notice: true},
		{key: tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("X")}, notice: true, kept: true},
	} {
		config.SetBaseDir(t.TempDir())
		t.Cleanup(func() { config.SetBaseDir("") })
		m := interactionModel(screenMenu)
		m.client = loggedInFakeClient(t, "100", nil)
		m.updateInfo.HasUpdate = tc.notice
		owner := session.OwnerOf(m.client)
		if err := session.Save(owner, session.New(testTracks(2), 0, 90000)); err != nil {
			t.Fatal(err)
		}
		m.list.SetItems(m.menuRows())

		// On another row the key leaves the session alone.
		m.list.Select(1)
		m.Update(tea.KeyMsg{Type: tea.KeyDelete})
		if session.Load(owner) == nil {
			t.Fatal("Delete on another row dropped the session")
		}
		m.list.Select(0)
		m.Update(tc.key)
		_, shown := hasResumeRow(m)
		listed := m.list.Items()[0].(row).action == actResume
		if shown != tc.kept || listed != tc.kept || (session.Load(owner) != nil) != tc.kept {
			t.Fatalf("%s with notice=%v: shown=%v listed=%v, want kept=%v", tc.key, tc.notice, shown, listed, tc.kept)
		}
	}
}

// Every page and mix a listener asked for must carry who asked, or a slow answer
// opens under the next profile.
func TestTUIPagesAreDroppedAfterASwitch(t *testing.T) {
	i18n.SetLocale("en")
	config.SetBaseDir(filepath.Join(t.TempDir(), "opendeezer"))
	t.Cleanup(func() { config.SetBaseDir("") })
	m := interactionModel(screenMenu)
	m.client = loggedInFakeClient(t, "100", nil)
	seed := testTracks(1)[0]
	cmds := map[string]tea.Cmd{
		"flow":           m.flowCmd(),
		"track mix":      m.trackMixCmd("1"),
		"autoplay":       m.autoplayCmd(seed),
		"search":         m.searchCmd("abba"),
		"more results":   m.searchMoreCmd(row{}),
		"podcast search": m.podcastSearchCmd("news"),
		"episodes":       m.episodesCmd(deezer.Podcast{ID: "88"}),
		"podcast feed":   m.podcastFeed(),
		"my podcasts":    m.myPodcasts(),
		"playlist":       m.playlistTracksCmd(deezer.Playlist{ID: "5"}, true),
		"album":          m.albumTracksCmd(deezer.Album{ID: "5"}),
		"artist":         m.artistPageCmd(deezer.ArtistInfo{ID: "5"}),
		"link":           m.openLinkCmd("https://www.deezer.com/track/1"),
		"episode":        m.openEpisodeCmd("5"),
		"explore":        m.exploreCmd(),
		"genre":          m.genreCmd("5", "Rock"),
		"for you":        m.forYouCmd(),
		"album details":  m.albumDetailsCmd("5"),
		"track details":  m.trackDetailsCmd("5"),
		"profiles":       m.profilesCmd(),
		"stats":          m.statsCmd(),
	}
	asked := m.listenerGen
	_, _ = m.Update(profileSwitchedMsg{profile: deezer.Profile{UserID: "1001", Name: "Junior"}})
	for name, cmd := range cmds {
		if cmd == nil {
			t.Errorf("%s: no command", name)
			continue
		}
		if reply, ok := cmd().(listenerMsg); !ok || reply.gen != asked || reply.gen == m.listenerGen {
			t.Errorf("%s: the answer does not say who asked", name)
		}
	}
}

// What the last listener was in the middle of is gone after a switch.
func TestTUISwitchEndsWhatWasOpen(t *testing.T) {
	i18n.SetLocale("en")
	config.SetBaseDir(filepath.Join(t.TempDir(), "opendeezer"))
	t.Cleanup(func() { config.SetBaseDir("") })
	m := interactionModel(screenMenu)
	m.client = loggedInFakeClient(t, "100", nil)
	m.libKind, m.libGen = libRestore, 3
	m.libraryJob()
	asked := m.libSeq
	m.autoplayAsk, m.autoplaySeed = true, testTracks(1)[0]
	m.plConfirm, m.plTarget = true, deezer.Playlist{ID: "5"}
	m.search.SetValue("half typed")
	_, _ = m.Update(profileSwitchedMsg{profile: deezer.Profile{UserID: "1001", Name: "Junior"}})
	if m.libKind != libNone || m.libGen != 0 || m.libJob != nil || m.libSeq == asked {
		t.Errorf("the file prompt is still open: kind %v gen %d", m.libKind, m.libGen)
	}
	if m.autoplayAsk || m.autoplaySeed.ID != "" {
		t.Error("the last listener's autoplay goes on")
	}
	if m.plConfirm || m.plTarget.ID != "" || m.search.Value() != "" {
		t.Errorf("left open: confirm %v, playlist %q, text %q", m.plConfirm, m.plTarget.ID, m.search.Value())
	}
}
