package main

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/control"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/mediacache"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/peers"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
)

type coreRTFunc func(*http.Request) (*http.Response, error)

func (f coreRTFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// refusedProfile is the one Family profile that can't be entered.
const refusedProfile = "999"

// onUserData, when set, runs before Deezer answers whose session it is.
var onUserData atomic.Pointer[func(userID string)]

// onTrack, when set, runs before Deezer answers a track lookup, which then finds a song.
var onTrack atomic.Pointer[func()]

func fakeCoreClient(t *testing.T, rootID string) *deezer.Client {
	t.Helper()
	sidUser := map[string]string{}
	nextSid := 0
	c := deezer.New("arl-" + rootID)
	c.SetTransport(coreRTFunc(func(r *http.Request) (*http.Response, error) {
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
		h := make(http.Header)
		h.Set("Content-Type", "application/json")
		q := r.URL.RawQuery
		looked := onTrack.Load()
		switch {
		case looked != nil && strings.Contains(q, "method=song.getData"):
			(*looked)()
			return &http.Response{
				StatusCode: 200, Status: "200 OK", Header: h,
				Body: io.NopCloser(strings.NewReader(`{"error":{},"results":{"SNG_ID":"55","SNG_TITLE":"Late"}}`)),
			}, nil
		case strings.Contains(q, "method=deezer.getUserData"):
			if sid == "" {
				nextSid++
				sid = "cs" + rootID
				sidUser[sid] = rootID
				h.Add("Set-Cookie", "sid="+sid+"; Path=/")
			}
			uid := sidUser[sid]
			if f := onUserData.Load(); f != nil {
				(*f)(uid)
			}
			return &http.Response{
				StatusCode: 200, Status: "200 OK", Header: h,
				Body: io.NopCloser(strings.NewReader(`{"error":{},"results":{"checkForm":"tok-` + uid +
					`","USER":{"USER_ID":"` + uid + `","BLOG_NAME":"U` + uid + `","OPTIONS":{"license_token":"lic"}}}}`)),
			}, nil
		case strings.Contains(q, "method=user.loginMulti"):
			var in struct {
				AccountID json.Number `json:"account_id"`
			}
			_ = json.Unmarshal(body, &in)
			if in.AccountID.String() == refusedProfile {
				return &http.Response{
					StatusCode: 200, Status: "200 OK", Header: h,
					Body: io.NopCloser(strings.NewReader(`{"error":{"PERMISSION":"denied"},"results":{}}`)),
				}, nil
			}
			sidUser[sid] = in.AccountID.String()
			return &http.Response{
				StatusCode: 200, Status: "200 OK", Header: h,
				Body: io.NopCloser(strings.NewReader(`{"error":[],"results":true}`)),
			}, nil
		default:
			return &http.Response{
				StatusCode: 200, Status: "200 OK", Header: h,
				Body: io.NopCloser(strings.NewReader(`{"error":{},"results":{}}`)),
			}, nil
		}
	}))
	if err := c.Login(); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCoreSessionProfileSwitchAndLegacyIsolation(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "opendeezer")
	config.SetBaseDir(dir)
	t.Cleanup(func() { config.SetBaseDir("") })
	t.Cleanup(resetEngineQueue)

	// Legacy resume.json must never be read or touched.
	if err := config.WriteFile("resume.json", `{"id":"99","name":"Legacy"}`); err != nil {
		t.Fatal(err)
	}

	c := fakeCoreClient(t, "100")
	mu.Lock()
	oldC := client
	client = c
	mu.Unlock()
	t.Cleanup(func() { mu.Lock(); client = oldC; mu.Unlock() })

	// Account 100 starts with no session (ignores legacy resume.json).
	if s := session.Load(session.OwnerOf(c)); s != nil {
		t.Fatalf("unexpected session from legacy file: %+v", s)
	}
	if _, err := os.Stat(filepath.Join(dir, "resume.json")); err != nil {
		t.Fatalf("legacy resume.json disappeared: %v", err)
	}

	// Put a queue on profile 100, switch to Family profile 101:
	// profile 100's session is saved, queue is dropped, profile 101 has no session.
	engineQueueSet([]deezer.Track{{ID: "1", Name: "One"}, {ID: "2", Name: "Two"}})
	engineQueueSetIndex(1)
	setCurrentTrack(deezer.Track{ID: "2", Name: "Two"})
	saved, err := switchProfile("101")
	if err != nil || !saved {
		t.Fatalf("switchProfile(101) = (%v, %v)", saved, err)
	}
	queueMu.Lock()
	qLen := engineQ.Len()
	queueMu.Unlock()
	if qLen != 0 || currentTrack().ID != "" {
		t.Fatalf("switchProfile did not drop playback: len=%d cur=%q", qLen, currentTrack().ID)
	}
	if s := session.Load(session.OwnerOf(c)); s != nil {
		t.Fatalf("profile 101 saw profile 100's session: %+v", s)
	}

	// Switch back to 100: original queue session is still intact.
	if _, err := switchProfile("100"); err != nil {
		t.Fatal(err)
	}
	s := session.Load(session.OwnerOf(c))
	if s == nil || len(s.Tracks) != 2 || s.Index != 1 || s.Current().ID != "2" {
		t.Fatalf("profile 100 session lost: %+v", s)
	}
}

func TestCoreCacheInspectionAndClear(t *testing.T) {
	mc, err := mediacache.New(filepath.Join(t.TempDir(), "mc"), 4096)
	if err != nil {
		t.Fatal(err)
	}
	if err := mc.Fill("7.FLAC", strings.NewReader("ciphertext")); err != nil {
		t.Fatal(err)
	}
	_ = mc.PutMeta("7.FLAC", mediacache.StreamMeta{Format: "FLAC", Encrypted: true, Title: "Seven", Artist: "Band"})

	mu.Lock()
	oldMC := mediaCache
	mediaCache = mc
	mu.Unlock()
	t.Cleanup(func() { mu.Lock(); mediaCache = oldMC; mu.Unlock() })

	raw, err := json.Marshal(cacheJSON())
	if err != nil {
		t.Fatal(err)
	}
	var snap struct {
		Enabled bool                     `json:"enabled"`
		Bytes   int64                    `json:"bytes"`
		Tracks  []mediacache.CachedTrack `json:"tracks"`
	}
	if err := json.Unmarshal(raw, &snap); err != nil {
		t.Fatal(err)
	}
	if !snap.Enabled || snap.Bytes != 10 || len(snap.Tracks) != 1 || snap.Tracks[0].Title != "Seven" {
		t.Fatalf("cacheJSON = %+v", snap)
	}
	if !mc.RemoveTrack("7") || len(mc.Tracks()) != 0 {
		t.Fatal("RemoveTrack did not remove cached track")
	}
}

func TestCoreRequirePairingAndPeerPair(t *testing.T) {
	config.SetBaseDir(filepath.Join(t.TempDir(), "opendeezer"))
	t.Cleanup(func() { config.SetBaseDir("") })
	t.Setenv("OPENDEEZER_CONTROL_REQUIRE_PAIRING", "")

	host := control.New(control.Config{Addr: "127.0.0.1:0", WebRemote: true},
		func() control.State { return control.State{State: "playing"} },
		func() control.Account { return control.Account{UserID: "42", Name: "Desk"} },
		control.Commands{}, nil)
	if err := host.Start(); err != nil {
		t.Fatal(err)
	}
	defer host.Close()

	if err := setRequirePairing(true); err != nil || !config.LoadControl().RequirePairing {
		t.Fatalf("setRequirePairing(true): %v", err)
	}
	if err := setRequirePairing(false); err != nil || config.LoadControl().RequirePairing {
		t.Fatalf("setRequirePairing(false): %v", err)
	}

	code := host.EnablePairing()
	if err := peers.Pair(host.Addr(), code); err != nil {
		t.Fatalf("peers.Pair: %v", err)
	}
	if _, err := peers.Client(host.Addr(), "", "").Status(); err != nil {
		t.Fatalf("paired client Status: %v", err)
	}
}

// The session must survive a queue that was filled but not played, and a Connect
// device whose host played its own music.
func TestCoreSessionIsNotReplacedByWhatWasNotPlayed(t *testing.T) {
	config.SetBaseDir(filepath.Join(t.TempDir(), "opendeezer"))
	c := fakeCoreClient(t, "100")
	mu.Lock()
	oldC := client
	client = c
	mu.Unlock()
	t.Cleanup(func() {
		mu.Lock()
		client, remoteCli = oldC, nil
		mu.Unlock()
		resetEngineQueue()
		setCurrentTrack(deezer.Track{})
		config.SetBaseDir("")
	})
	check := func(when string) {
		t.Helper()
		if err := saveSession(c); err != nil {
			t.Fatal(err)
		}
		if s := session.Load(session.OwnerOf(c)); s == nil || len(s.Tracks) != 2 || s.Current().ID != "2" {
			t.Fatalf("%s: session lost: %+v", when, s)
		}
	}
	setQueue := func(ts []deezer.Track, i int) {
		queueMu.Lock()
		engineQ.Set(ts, i)
		queueMu.Unlock()
	}

	mine := []deezer.Track{{ID: "1"}, {ID: "2"}}
	setQueue(mine, 1)
	setCurrentTrack(mine[1])
	check("playing")

	setCurrentTrack(deezer.Track{})
	setQueue([]deezer.Track{{ID: "7"}, {ID: "8"}, {ID: "9"}}, 0)
	check("queue filled but not played")

	setQueue(mine, 1)
	setCurrentTrack(deezer.Track{ID: "50"}) // what the host was playing
	mu.Lock()
	remoteCli = control.NewClient("http://127.0.0.1:1", "", "")
	mu.Unlock()
	check("casting")
	DZDisconnectDevice()
	check("after disconnecting")
}

func TestPersistControlConfigUsesOwnerOnlyModes(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "opendeezer")
	config.SetBaseDir(dir)
	t.Cleanup(func() { config.SetBaseDir("") })

	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	tokPath := filepath.Join(dir, "control-token.txt")
	if err := os.WriteFile(tokPath, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(tokPath, 0o644); err != nil {
		t.Fatal(err)
	}

	persistControlConfig(true, "127.0.0.1:7654", "s3cr3t")
	if got := config.LoadControl(); !got.Enabled || got.Token != "s3cr3t" {
		t.Fatalf("LoadControl = %+v", got)
	}
	if runtime.GOOS == "windows" {
		return // POSIX modes do not apply; the Windows client restricts the ACL itself
	}
	if fi, err := os.Stat(tokPath); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("control-token.txt mode = %v, %v; want 0600", fi.Mode().Perm(), err)
	}
}

// noNetworkClient is a client whose every request fails the way a machine
// without a network fails it.
func noNetworkClient(t *testing.T) *deezer.Client {
	t.Helper()
	c := deezer.New("arl-offline")
	c.SetTransport(coreRTFunc(func(r *http.Request) (*http.Response, error) {
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
	}))
	return c
}

// A launch with no network must leave an engine that plays what is complete on
// disk, refuses the rest, and knows nobody is logged in.
func TestCoreOfflineStart(t *testing.T) {
	config.SetBaseDir(filepath.Join(t.TempDir(), "opendeezer"))
	mc, err := mediacache.New(filepath.Join(t.TempDir(), "mc"), 4096)
	if err != nil {
		t.Fatal(err)
	}
	if err := mc.Fill("7.FLAC", strings.NewReader("ciphertext")); err != nil {
		t.Fatal(err)
	}
	_ = mc.PutMeta("7.FLAC", mediacache.StreamMeta{Format: "FLAC", Encrypted: true, GainDB: -1, Title: "Seven", Artist: "Band", DurationMS: 123000})
	_ = mc.PutMeta("8.FLAC", mediacache.StreamMeta{Format: "FLAC", Encrypted: true}) // body evicted

	mu.Lock()
	oldC, oldMC := client, mediaCache
	client, mediaCache = nil, mc
	mu.Unlock()
	t.Cleanup(func() {
		mu.Lock()
		client, mediaCache = oldC, oldMC
		mu.Unlock()
		setCurrentTrack(deezer.Track{})
		config.SetBaseDir("")
	})

	if offlineMode() {
		t.Fatal("no client yet: not offline mode, not anything")
	}
	c := noNetworkClient(t)
	lerr := c.Login()
	if loginKind(lerr) != 2 {
		t.Fatalf("login without a network = %v, want kind 2", lerr)
	}
	startOffline(c)
	if !offlineMode() || curClient() != c || c.LoggedIn() {
		t.Fatal("the engine must run on the client that could not log in")
	}

	plan, err := preparePlan(c, "7")
	if err != nil || plan.CDNURL != "" || plan.Format != "FLAC" || !plan.Encrypted || plan.GainDB != -1 {
		t.Fatalf("cached track: plan=%+v err=%v", plan, err)
	}
	for _, id := range []string{"8", "9"} {
		if _, err := preparePlan(c, id); !deezer.IsNotOffline(err) {
			t.Fatalf("track %s is not on disk: err=%v, want ErrNotOffline", id, err)
		}
	}

	// Now-playing gets the title recorded with the body, since Deezer can't say.
	setCurrentTrack(deezer.Track{ID: "7"})
	fetchTrackMeta(c, "7")
	if cur := currentTrack(); cur.Name != "Seven" || cur.ArtistLine() != "Band" || cur.DurationMS != 123000 {
		t.Fatalf("now playing = %+v", cur)
	}

	// Nobody is logged in: there is no listener to save a session for.
	if session.OwnerOf(c).Key() != "" {
		t.Fatal("an offline client must have no listener identity")
	}
	if err := saveSession(c); err != nil {
		t.Fatal(err)
	}
	if files, _ := filepath.Glob(filepath.Join(mustConfigDir(t), "session-*.json")); len(files) != 0 {
		t.Fatalf("a session was saved for nobody: %v", files)
	}

	// A failed retry keeps the engine as it is; going online replaces the client.
	startOffline(noNetworkClient(t))
	if curClient() != c {
		t.Fatal("a second failed login replaced the client")
	}
	online := fakeCoreClient(t, "100")
	mu.Lock()
	client = online
	mu.Unlock()
	if offlineMode() {
		t.Fatal("still offline mode after a login")
	}
	startOffline(noNetworkClient(t)) // the network drops again later
	if curClient() != online || offlineMode() {
		t.Fatal("a failed re-login must not log the listener out")
	}
}

func mustConfigDir(t *testing.T) string {
	t.Helper()
	dir, err := config.Dir()
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// TestLogoutKeepsSavedSession: signing out saves the session once and leaves
// nothing behind that could be saved again. The next login used to save the
// signed-out listener a second time, from a stopped player: position 0.
func TestLogoutKeepsSavedSession(t *testing.T) {
	config.SetBaseDir(filepath.Join(t.TempDir(), "opendeezer"))
	a := fakeCoreClient(t, "100")
	mu.Lock()
	oldC := client
	client = a
	mu.Unlock()
	t.Cleanup(func() {
		mu.Lock()
		client = oldC
		mu.Unlock()
		resetEngineQueue()
		setCurrentTrack(deezer.Track{})
		config.SetBaseDir("")
	})
	mine := []deezer.Track{{ID: "1"}, {ID: "2"}}
	queueMu.Lock()
	engineQ.Set(mine, 1)
	queueMu.Unlock()
	setCurrentTrack(mine[1])

	logout()

	owner := session.OwnerOf(a)
	if s := session.Load(owner); s == nil || len(s.Tracks) != 2 || s.Current().ID != "2" {
		t.Fatalf("logout did not save the session: %+v", s)
	}
	queueMu.Lock()
	left := engineQ.Len()
	queueMu.Unlock()
	if left != 0 || currentTrack().ID != "" {
		t.Fatalf("logout left %d queued tracks and current track %q", left, currentTrack().ID)
	}

	// The position as a playing player would have saved it. What the next login
	// does with the previous client, and what quitting does, must not touch it.
	if err := session.Save(owner, session.New(mine, 1, 42000)); err != nil {
		t.Fatal(err)
	}
	if err := saveSession(a); err != nil {
		t.Fatal(err)
	}
	if s := session.Load(owner); s == nil || s.PositionMS != 42000 {
		t.Fatalf("a save after logout replaced the session: %+v", s)
	}
}

// TestLogoutStopsControlAPI: after a logout nothing answers for the account any
// more. A controller that holds the access token could otherwise go on playing
// and browsing as the listener who signed out. The login that follows brings
// the control API back, for the new listener.
func TestLogoutStopsControlAPI(t *testing.T) {
	config.SetBaseDir(filepath.Join(t.TempDir(), "opendeezer"))
	t.Setenv("OPENDEEZER_CONTROL", "127.0.0.1:0")
	t.Setenv("OPENDEEZER_CONTROL_TOKEN", "dummy-control-token")
	a := fakeCoreClient(t, "100")
	mu.Lock()
	oldC := client
	client = a
	mu.Unlock()
	t.Cleanup(func() {
		mu.Lock()
		srv := ctrlSrv
		client, ctrlSrv, ctrlSrvUserID, ctrlStopped = oldC, nil, "", false
		ctrlCfg = control.Config{}
		mu.Unlock()
		if srv != nil {
			srv.Close()
		}
		refreshAdvertiser()
		resetEngineQueue()
		setCurrentTrack(deezer.Track{})
		config.SetBaseDir("")
	})

	startControlServer(a)
	srv := getCtrlSrv()
	if srv == nil {
		t.Fatal("the control API did not start")
	}
	addr := srv.Addr()
	waitServing(t, addr)
	controller := control.NewClient("http://"+addr, "dummy-control-token", "")
	if _, err := controller.Status(); err != nil {
		t.Fatalf("the token was refused before the logout: %v", err)
	}

	logout()

	if _, err := controller.Status(); err == nil {
		t.Fatal("the control API still answers the token after the logout")
	}
	if getCtrlSrv() != nil || curClient() != nil {
		t.Fatalf("after logout: control server %v, client %v; want neither", getCtrlSrv(), curClient())
	}
	if n := engineAccount(); n.UserID != "" {
		t.Fatalf("the engine still reports account %q", n.UserID)
	}

	// The next login, as DZInit does it.
	b := fakeCoreClient(t, "200")
	mu.Lock()
	client = b
	mu.Unlock()
	refreshControlServer(b)
	srv2 := getCtrlSrv()
	if srv2 == nil {
		t.Fatal("the control API did not come back at the next login")
	}
	waitServing(t, srv2.Addr())
	who, err := control.NewClient("http://"+srv2.Addr(), "dummy-control-token", "").Whoami()
	if err != nil || who.Name != "U200" {
		t.Fatalf("whoami after the next login = %+v, %v; want the new listener U200", who, err)
	}
	// And only once: a further login of the same account leaves it alone.
	refreshControlServer(b)
	if getCtrlSrv() != srv2 {
		t.Error("a second login of the same account rebuilt the control server")
	}
}
