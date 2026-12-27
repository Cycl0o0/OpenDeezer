package ui

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/control"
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
		case strings.Contains(q, "method=playlist.deleteSongs"):
			if deleted != nil {
				*deleted = append(*deleted, string(body))
			}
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
	if mA.q.Len() != 3 || mA.q.Index() != 1 || mA.pendingSeek != 33000 {
		t.Fatalf("restored queue len=%d idx=%d seek=%d, want 3/1/33000", mA.q.Len(), mA.q.Index(), mA.pendingSeek)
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
	_, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'X'}})
	if cmd == nil {
		t.Fatal("X inside owned playlist returned nil cmd")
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
