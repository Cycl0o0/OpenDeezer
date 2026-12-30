package ui

import (
	"bytes"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/control"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/discovery"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/i18n"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/peers"
	tea "github.com/charmbracelet/bubbletea"
)

func TestNormalizePeer(t *testing.T) {
	cases := []struct{ in, base, hostport string }{
		{"192.168.1.5", "http://192.168.1.5:7654", "192.168.1.5:7654"},
		{"192.168.1.5:9000", "http://192.168.1.5:9000", "192.168.1.5:9000"},
		{"http://host:7654/", "http://host:7654", "host:7654"},
		{"https://Player.Example./", "https://player.example:443", "https://player.example:443"},
		{"  host  ", "http://host:7654", "host:7654"},
		{"", "", ""},
	}
	for _, c := range cases {
		base, hp := normalizePeer(c.in)
		if base != c.base || hp != c.hostport {
			t.Errorf("normalizePeer(%q) = (%q,%q), want (%q,%q)", c.in, base, hp, c.base, c.hostport)
		}
	}
}

// stopCountingServer returns a control-API stub that counts POST /stop calls and
// signals `hit` on each, replying with an empty State to every request.
func stopCountingServer(t *testing.T, stops *int32, hit chan<- struct{}) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/stop" {
			atomic.AddInt32(stops, 1)
			select {
			case hit <- struct{}{}:
			default:
			}
		}
		_, _ = w.Write([]byte("{}"))
	}))
}

// assertHomeMenu verifies m is back on Home with menu rows (not lingering peer
// picker items from discovery).
func assertHomeMenu(t *testing.T, m *Model) {
	t.Helper()
	if m.screen != screenMenu {
		t.Fatalf("screen = %v, want screenMenu", m.screen)
	}
	if m.list.Title != "OpenDeezer" {
		t.Fatalf("list.Title = %q, want OpenDeezer", m.list.Title)
	}
	items := m.list.Items()
	if len(items) == 0 {
		t.Fatal("Home menu has no items")
	}
	for _, it := range items {
		r, ok := it.(row)
		if !ok || r.kind != rowMenu || r.action == actRemoteManual {
			t.Fatalf("stale non-Home row left in list after disconnect: %+v", it)
		}
	}
}

// TestRemoteEscDetachesWithoutStoppingPeer pins B18 + BUG-G-21: leaving the
// remote screen with esc must detach non-destructively (no /stop) AND restore
// the Home menu rows instead of leaving the device picker on screen.
func TestRemoteEscDetachesWithoutStoppingPeer(t *testing.T) {
	i18n.SetLocale("en")
	var stops int32
	srv := stopCountingServer(t, &stops, nil)
	defer srv.Close()

	m := interactionModel(screenMenu)
	// Populate the shared list with discovered peers, then connect (mirrors real flow).
	_, _ = m.Update(devicesDiscoveredMsg{peers: []discovery.Device{{Name: "Den", Addr: "127.0.0.1:7654"}}})
	m.screen = screenRemoteCtl
	m.remote = control.NewClient(srv.URL, "", "acct")
	m.remoteState = control.State{Volume: 0.5}

	_, cmd := m.handleRemoteKey(tea.KeyMsg{Type: tea.KeyEsc})
	if m.remote != nil {
		t.Fatal("esc did not detach the remote client")
	}
	assertHomeMenu(t, m)
	if cmd != nil {
		t.Fatal("esc returned a cmd; detach must be non-blocking with no peer call")
	}
	// Give any (erroneous) stop a chance to land, then assert none was sent.
	time.Sleep(50 * time.Millisecond)
	if n := atomic.LoadInt32(&stops); n != 0 {
		t.Fatalf("esc sent %d /stop to the peer; disconnect must not stop it", n)
	}
}

// TestRemoteStopKeyStopsPeerAndDetaches pins the explicit stop-and-disconnect
// key ('S') + BUG-G-21: detaches immediately, restores Home menu rows, reports
// disconnecting immediately, and reports the actual stop outcome asynchronously.
func TestRemoteStopKeyStopsPeerAndDetaches(t *testing.T) {
	i18n.SetLocale("en")
	var stops int32
	hit := make(chan struct{}, 1)
	srv := stopCountingServer(t, &stops, hit)
	defer srv.Close()

	m := interactionModel(screenMenu)
	_, _ = m.Update(devicesDiscoveredMsg{peers: []discovery.Device{{Name: "Den", Addr: "127.0.0.1:7654"}}})
	m.screen = screenRemoteCtl
	m.remote = control.NewClient(srv.URL, "", "acct")

	_, cmd := m.handleRemoteKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'S'}})
	if m.remote != nil {
		t.Fatal("S did not detach the remote client")
	}
	assertHomeMenu(t, m)
	if m.status != "Disconnected — stopping remote…" {
		t.Fatalf("immediate status = %q, want disconnecting notice before /stop completes", m.status)
	}
	if cmd == nil {
		t.Fatal("S must return an async stop-and-detach cmd")
	}
	msg := cmd()
	wrapped, ok := msg.(listenerMsg)
	if !ok {
		t.Fatalf("stop-detach cmd returned %#v, want listenerMsg", msg)
	}
	done, ok := wrapped.msg.(remoteStopDoneMsg)
	if !ok || done.err != nil {
		t.Fatalf("stop-detach inner msg = %#v, want nil-err remoteStopDoneMsg", wrapped.msg)
	}
	_, _ = m.Update(msg)
	if m.status != "Stopped remote and disconnected" {
		t.Fatalf("post-stop status = %q, want Stopped remote and disconnected", m.status)
	}
	select {
	case <-hit:
	case <-time.After(time.Second):
		t.Fatal("peer never received /stop from the S key cmd")
	}
	if n := atomic.LoadInt32(&stops); n != 1 {
		t.Fatalf("peer received %d /stop, want exactly 1", n)
	}
}

func TestRemoteStopFailureAndNilGuardRestoreHome(t *testing.T) {
	i18n.SetLocale("en")
	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer failSrv.Close()

	m := interactionModel(screenMenu)
	_, _ = m.Update(devicesDiscoveredMsg{peers: []discovery.Device{{Name: "Den", Addr: "127.0.0.1:7654"}}})
	m.screen = screenRemoteCtl
	m.remote = control.NewClient(failSrv.URL, "", "acct")

	_, cmd := m.handleRemoteKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'S'}})
	assertHomeMenu(t, m)
	_, _ = m.Update(cmd())
	if !strings.Contains(m.status, "couldn't stop remote") {
		t.Fatalf("failed stop status = %q, want error report", m.status)
	}

	// A late remoteStopDoneMsg after a listener switch must not clobber the new
	// listener's status.
	m.screen = screenRemoteCtl
	m.remote = control.NewClient(failSrv.URL, "", "acct")
	_, lateCmd := m.handleRemoteKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'S'}})
	m.listenerGen++
	m.status = "Switched to Kid"
	_, _ = m.Update(lateCmd())
	if m.status != "Switched to Kid" {
		t.Fatalf("stale remoteStopDoneMsg overwrote new listener status: %q", m.status)
	}

	// Nil-remote guard must also restore Home menu rows instead of leaving peers.
	_, _ = m.Update(devicesDiscoveredMsg{peers: []discovery.Device{{Name: "Den", Addr: "127.0.0.1:7654"}}})
	m.screen = screenRemoteCtl
	m.remote = nil
	_, _ = m.handleRemoteKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{' '}})
	assertHomeMenu(t, m)
}

// TestRepeatShuffleKeysDoNotMutateLocalWhenRemote pins item 3: while driving a
// peer, the r/z keys must forward to the peer and leave the LOCAL queue's
// repeat/shuffle untouched (the peer's reported state drives the display).
func TestRepeatShuffleKeysDoNotMutateLocalWhenRemote(t *testing.T) {
	m := interactionModel(screenList) // not the remote screen: global keys own r/z
	m.q.Set(testTracks(3), 0)
	m.remote = control.NewClient("http://127.0.0.1:0", "", "acct") // cmd never executed

	repBefore := m.q.Repeat()
	shufBefore := m.q.Shuffle()

	_, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	if cmd == nil {
		t.Fatal("r while driving a peer must forward a cmd to it")
	}
	if m.q.Repeat() != repBefore {
		t.Fatalf("r mutated local repeat (%v -> %v) while driving a peer", repBefore, m.q.Repeat())
	}

	_, cmd = m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'z'}})
	if cmd == nil {
		t.Fatal("z while driving a peer must forward a cmd to it")
	}
	if m.q.Shuffle() != shufBefore {
		t.Fatalf("z mutated local shuffle (%v -> %v) while driving a peer", shufBefore, m.q.Shuffle())
	}
}

// TestPlaybackKeysRouteToPeerWhenRemote pins item 4: on the remote lyrics/
// now-playing screens the transport keys must target the peer, not the local
// player. The model has a nil player, so any LOCAL playback path would panic —
// returning a peer cmd instead proves the key routed to the peer.
func TestPlaybackKeysRouteToPeerWhenRemote(t *testing.T) {
	keys := []tea.KeyMsg{
		{Type: tea.KeyRunes, Runes: []rune{' '}}, // play/pause
		{Type: tea.KeyRunes, Runes: []rune{'n'}}, // next
		{Type: tea.KeyRunes, Runes: []rune{'p'}}, // prev
		{Type: tea.KeyRunes, Runes: []rune{'s'}}, // stop
		{Type: tea.KeyLeft},                      // seek back
		{Type: tea.KeyRight},                     // seek forward
		{Type: tea.KeyRunes, Runes: []rune{'+'}}, // volume up
		{Type: tea.KeyRunes, Runes: []rune{'-'}}, // volume down
	}
	for _, k := range keys {
		// Fresh model per key: nil player means a local playback path panics.
		m := interactionModel(screenLyrics)
		m.remote = control.NewClient("http://127.0.0.1:0", "", "acct")
		m.remoteState = control.State{Volume: 0.5, PositionMS: 30000}
		_, cmd := m.handleKey(k)
		if cmd == nil {
			t.Fatalf("key %q while driving a peer returned no cmd (routed locally?)", k.String())
		}
	}
}

// A host that wants pairing opens the code prompt; the typed code then connects.
func TestRemotePairPrompt(t *testing.T) {
	config.SetBaseDir(t.TempDir())
	t.Cleanup(func() { config.SetBaseDir("") })
	host := control.New(control.Config{Addr: "127.0.0.1:0", WebRemote: true},
		func() control.State { return control.State{State: "playing"} },
		func() control.Account { return control.Account{UserID: "42", Name: "Den"} }, control.Commands{}, nil)
	if err := host.Start(); err != nil {
		t.Fatal(err)
	}
	defer host.Close()

	m := interactionModel(screenRemote)
	m.client = deezer.New("dummy")
	m.Update(m.remoteConnectCmd(host.Addr(), false)())
	if m.screen != screenRemotePair || m.remote != nil {
		t.Fatalf("screen = %v, connected = %v; want the code prompt", m.screen, m.remote != nil)
	}
	if !strings.Contains(m.remotePairView(20), "Den") {
		t.Error("the prompt does not name the device")
	}
	enter := tea.KeyMsg{Type: tea.KeyEnter}
	if _, cmd := m.Update(enter); cmd != nil {
		t.Fatal("an empty code must not be sent")
	}

	code := host.EnablePairing()
	m.search.SetValue("not it")
	_, cmd := m.Update(enter)
	m.Update(cmd())
	if m.screen != screenRemotePair || m.status == "" || m.loading {
		t.Fatalf("after a wrong code: screen=%v status=%q loading=%v", m.screen, m.status, m.loading)
	}
	m.search.SetValue(code)
	_, cmd = m.Update(enter)
	m.Update(cmd())
	if m.screen != screenRemoteCtl || m.remote == nil {
		t.Fatalf("after the right code: screen=%v status=%q", m.screen, m.status)
	}
}

// /whoami answers anyone, so it must not be enough to count as connected.
func TestRemoteConnectNeedsWorkingCredentials(t *testing.T) {
	config.SetBaseDir(t.TempDir())
	t.Cleanup(func() { config.SetBaseDir("") })
	host := control.New(control.Config{Addr: "127.0.0.1:0", Token: "secret"},
		func() control.State { return control.State{} }, nil, control.Commands{}, nil)
	if err := host.Start(); err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	m := interactionModel(screenRemote)
	m.client = deezer.New("dummy")
	m.Update(m.remoteConnectCmd(host.Addr(), false)())
	if m.remote != nil || m.screen != screenRemote || m.status == "" {
		t.Fatalf("connected=%v screen=%v status=%q", m.remote != nil, m.screen, m.status)
	}
}

func TestFetchCoverRefusesHugeCanvas(t *testing.T) {
	var small, huge bytes.Buffer
	_ = png.Encode(&small, image.NewGray(image.Rect(0, 0, 4, 4)))
	_ = png.Encode(&huge, image.NewGray(image.Rect(0, 0, maxCoverSide+1, 1)))
	body := small.Bytes()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }))
	defer srv.Close()
	if _, err := fetchCover(srv.URL); err != nil {
		t.Fatal(err)
	}
	body = huge.Bytes()
	if _, err := fetchCover(srv.URL); err == nil {
		t.Fatal("want an error")
	}
}

// A previously paired player is still an untrusted candidate during a scan.
// Capture the requests on both sides of selection with real credentials set.
func TestPickerWaitsForSelectionBeforeSendingCredentials(t *testing.T) {
	dir := t.TempDir()
	config.SetBaseDir(dir)
	t.Cleanup(func() { config.SetBaseDir("") })
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("OPENDEEZER_CONTROL_TOKEN", "local-token")
	var selected atomic.Bool
	var probes, statuses atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		account := r.Header.Get("X-OpenDeezer-Account")
		session := r.Header.Get("X-OpenDeezer-Session")
		if r.Header.Get("X-OpenDeezer-Token") != "" || r.Header.Get("Authorization") != "" ||
			r.Header.Get("Cookie") != "" || r.URL.RawQuery != "" {
			t.Error("unexpected credential or query on picker request")
		}
		switch r.URL.Path {
		case "/pair":
			_, _ = w.Write([]byte(`{"token":"saved-session"}`))
		case "/whoami":
			probes.Add(1)
			if account != "" || session != "" {
				t.Error("probe disclosed a credential")
			}
			_, _ = w.Write([]byte(`{"name":"Desk","auth":"session"}`))
		case "/status":
			statuses.Add(1)
			if !selected.Load() || account != "42" || session != "saved-session" {
				t.Error("status sent before selection or with wrong credentials")
			}
			_, _ = w.Write([]byte(`{"state":"playing"}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	addr := srv.Listener.Addr().String()
	if err := peers.Pair(addr, "123456"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENDEEZER_CONNECT_PEERS", addr)
	m := interactionModel(screenRemote)
	m.client = loggedInFakeClient(t, "42", nil)
	scan := m.discoverDevicesCmd()().(devicesDiscoveredMsg)
	for _, d := range scan.peers {
		if d.Addr != addr {
			continue
		}
		if statuses.Load() != 0 || probes.Load() != 1 {
			t.Fatalf("scan made %d probes and %d status requests", probes.Load(), statuses.Load())
		}
		selected.Store(true)
		result := m.remoteConnectCmd(peerRow(d).peerAddr, false)().(remoteConnMsg)
		if result.err != nil || statuses.Load() != 1 || result.state.State != "playing" {
			t.Fatalf("selected player status: %v, %d requests", result.err, statuses.Load())
		}
		return
	}
	t.Fatal("configured peer missing from picker")
}

func TestDismissedScanCannotReopenPicker(t *testing.T) {
	m := interactionModel(screenMenu)
	scan := m.discoverDevicesCmd()
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m.Update(scan())
	if m.screen != screenMenu || m.scanCancel != nil || m.loading {
		t.Fatal("late scan reopened picker or left scan active")
	}
	next := m.discoverDevicesCmd()
	defer m.cancelDeviceScan()
	m.Update(devicesDiscoveredMsg{id: m.scanID - 1})
	if next == nil || m.screen != screenMenu || m.scanCancel == nil {
		t.Fatal("superseded scan displaced current scan")
	}
}
