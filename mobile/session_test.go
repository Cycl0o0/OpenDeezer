package odmobile

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/control"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/mediacache"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
)

type mobileRTFunc func(*http.Request) (*http.Response, error)

func (f mobileRTFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// refusedProfile is the one Family profile that can't be entered.
const refusedProfile = "999"

// onUserData, when set, runs before Deezer answers whose session it is.
var onUserData atomic.Pointer[func(userID string)]

// onTrack, when set, runs before Deezer answers a track lookup, which then finds a song.
var onTrack atomic.Pointer[func()]

func fakeMobileClient(t *testing.T, rootID string) *deezer.Client {
	t.Helper()
	sidUser := map[string]string{}
	c := deezer.New("arl-" + rootID)
	c.SetTransport(mobileRTFunc(func(r *http.Request) (*http.Response, error) {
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
				sid = "ms" + rootID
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
					`","USER":{"USER_ID":"` + uid + `","BLOG_NAME":"M` + uid + `","OPTIONS":{"license_token":"lic"}}}}`)),
			}, nil
		case strings.Contains(q, "method=deezer.getChildAccounts"):
			return &http.Response{
				StatusCode: 200, Status: "200 OK", Header: h,
				Body: io.NopCloser(strings.NewReader(`{"error":{},"results":[` +
					`{"USER_ID":` + rootID + `,"BLOG_NAME":"Owner","USER_PICTURE":"abc","IS_KID":false,"PARENT_ID":0,"EXTRA_FAMILY":{"IS_LOGGABLE_AS":true}},` +
					`{"USER_ID":` + rootID + `1,"BLOG_NAME":"Kid","USER_PICTURE":"","IS_KID":true,"PARENT_ID":` + rootID + `,"EXTRA_FAMILY":{"IS_LOGGABLE_AS":true}}` +
					`]}`)),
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

func TestMobileProfilesAndSessionIsolation(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "opendeezer")
	config.SetBaseDir(dir)
	t.Cleanup(func() { config.SetBaseDir("") })
	if err := config.WriteFile("resume.json", `{"id":"99","name":"Old"}`); err != nil {
		t.Fatal(err)
	}

	c := fakeMobileClient(t, "500")
	mu.Lock()
	oldC := client
	client = c
	mu.Unlock()
	t.Cleanup(func() {
		mu.Lock()
		client = oldC
		mu.Unlock()
		queueMu.Lock()
		engineQ.Set(nil, 0)
		queueMu.Unlock()
		setCurrentTrack(deezer.Track{})
	})

	// Legacy resume.json is ignored and untouched.
	if got := SessionJSON(); got != "{}" {
		t.Fatalf("SessionJSON with only legacy file = %s, want {}", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "resume.json")); err != nil {
		t.Fatalf("legacy resume.json touched: %v", err)
	}

	// Profiles lists owner + kid with pictureUrl and isKid.
	var ps []struct {
		UserID     string `json:"userId"`
		Name       string `json:"name"`
		PictureURL string `json:"pictureUrl"`
		IsKid      bool   `json:"isKid"`
		IsAdmin    bool   `json:"isAdmin"`
		Current    bool   `json:"current"`
	}
	if err := json.Unmarshal([]byte(Profiles()), &ps); err != nil {
		t.Fatalf("Profiles JSON: %v", err)
	}
	if len(ps) != 2 || !ps[0].IsAdmin || !ps[0].Current || ps[0].PictureURL == "" || !ps[1].IsKid {
		t.Fatalf("Profiles = %+v", ps)
	}

	// Queue on owner profile -> switch to kid -> owner session saved, queue dropped,
	// kid sees empty session.
	queueMu.Lock()
	engineQ.Set([]deezer.Track{{ID: "10", Name: "Song 10"}, {ID: "11", Name: "Song 11"}}, 1)
	queueMu.Unlock()
	setCurrentTrack(deezer.Track{ID: "11", Name: "Song 11"})
	ownerKey := LibraryListener()
	if ownerKey == "" {
		t.Fatal("missing library listener")
	}
	if rc := SwitchProfile("5001"); rc != 1 {
		t.Fatalf("SwitchProfile(5001) = %d, want 1", rc)
	}
	var qSnap struct {
		Tracks []json.RawMessage `json:"tracks"`
	}
	if err := json.Unmarshal([]byte(QueueJSON()), &qSnap); err != nil || len(qSnap.Tracks) != 0 || currentTrackID() != "" {
		t.Fatalf("playback not dropped after switch: q=%s cur=%q err=%v", QueueJSON(), currentTrackID(), err)
	}
	if got := SessionJSON(); got != "{}" {
		t.Fatalf("kid profile saw owner's session: %s", got)
	}

	for _, action := range []string{"add", "remove", "rename", "delete", "create"} {
		if EditLibraryPlaylist(ownerKey, action, "42", "73") || EditLibraryPlaylist("", action, "42", "73") {
			t.Fatalf("queued %s accepted after profile switch", action)
		}
	}

	// Switch back to owner: session still there, and ClearSession removes it.
	if key := LibraryListener(); key == "" || key == ownerKey || SetLibraryFavorite(ownerKey, "album", "42", true) {
		t.Fatal("library grant survived profile switch")
	}
	if rc := SwitchProfile("500"); rc != 1 {
		t.Fatalf("SwitchProfile(500) = %d, want 1", rc)
	}
	var st session.State
	if err := json.Unmarshal([]byte(SessionJSON()), &st); err != nil || len(st.Tracks) != 2 || st.Index != 1 {
		t.Fatalf("owner SessionJSON = %s (%v)", SessionJSON(), err)
	}
	if !ClearSession() || SessionJSON() != "{}" {
		t.Fatalf("ClearSession failed: %s", SessionJSON())
	}
}

func TestMobileCacheInspectionAndPairing(t *testing.T) {
	config.SetBaseDir(filepath.Join(t.TempDir(), "opendeezer"))
	t.Cleanup(func() { config.SetBaseDir("") })
	t.Setenv("OPENDEEZER_CONTROL_REQUIRE_PAIRING", "")

	mc, err := mediacache.New(filepath.Join(t.TempDir(), "mc"), 4096)
	if err != nil {
		t.Fatal(err)
	}
	if err := mc.Fill("9.MP3_320", strings.NewReader("bytes")); err != nil {
		t.Fatal(err)
	}
	_ = mc.PutMeta("9.MP3_320", mediacache.StreamMeta{Format: "MP3_320", Encrypted: true, Title: "Nine", Artist: "Art"})
	mu.Lock()
	oldMC := mediaCache
	mediaCache = mc
	mu.Unlock()
	t.Cleanup(func() { mu.Lock(); mediaCache = oldMC; mu.Unlock() })

	var snap struct {
		Enabled bool                     `json:"enabled"`
		Bytes   int64                    `json:"bytes"`
		Tracks  []mediacache.CachedTrack `json:"tracks"`
	}
	if err := json.Unmarshal([]byte(CacheJSON()), &snap); err != nil {
		t.Fatal(err)
	}
	if !snap.Enabled || snap.Bytes != 5 || len(snap.Tracks) != 1 || snap.Tracks[0].ID != "9" {
		t.Fatalf("CacheJSON = %+v", snap)
	}
	if !RemoveCachedTrack("9") || RemoveCachedTrack("9") {
		t.Fatal("RemoveCachedTrack should remove once")
	}
	if !ClearMediaCache() {
		t.Fatal("ClearMediaCache returned false")
	}

	// Pairing & RequirePairing toggle.
	if RequirePairing() {
		t.Fatal("RequirePairing must default off")
	}
	if !SetRequirePairing(true) || !RequirePairing() || !SetRequirePairing(false) || RequirePairing() {
		t.Fatal("SetRequirePairing round-trip failed")
	}
	host := control.New(control.Config{Addr: "127.0.0.1:0", WebRemote: true},
		func() control.State { return control.State{State: "playing"} },
		func() control.Account { return control.Account{UserID: "42", Name: "Host"} },
		control.Commands{}, nil)
	if err := host.Start(); err != nil {
		t.Fatal(err)
	}
	defer host.Close()

	c := fakeMobileClient(t, "42")
	mu.Lock()
	oldC := client
	client = c
	mu.Unlock()
	t.Cleanup(func() { mu.Lock(); client = oldC; mu.Unlock(); clearRemote() })

	if ConnectDevice(host.Addr()) || !ConnectNeedsPairing() {
		t.Fatalf("unpaired connect: needsPairing=%v", ConnectNeedsPairing())
	}
	code := host.EnablePairing()
	if !PairDevice(host.Addr(), code) {
		t.Fatal("PairDevice failed")
	}
	if !ConnectDevice(host.Addr()) || ConnectNeedsPairing() {
		t.Fatalf("paired connect failed: needsPairing=%v", ConnectNeedsPairing())
	}
}

// The session must survive a queue that was filled but not played, and a Connect
// device whose host played its own music.
func TestMobileSessionIsNotReplacedByWhatWasNotPlayed(t *testing.T) {
	config.SetBaseDir(filepath.Join(t.TempDir(), "opendeezer"))
	c := fakeMobileClient(t, "100")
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
	DisconnectDevice()
	check("after disconnecting")
}

// noNetworkClient is a client whose every request fails the way a machine
// without a network fails it.
func noNetworkClient(t *testing.T) *deezer.Client {
	t.Helper()
	c := deezer.New("arl-offline")
	c.SetTransport(mobileRTFunc(func(r *http.Request) (*http.Response, error) {
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
	}))
	return c
}

// A launch with no network must leave an engine that plays what is complete on
// disk, refuses the rest, and knows nobody is logged in.
func TestMobileOfflineStart(t *testing.T) {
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

	if OfflineMode() {
		t.Fatal("no client yet: not offline mode, not anything")
	}
	c := noNetworkClient(t)
	lerr := c.Login()
	if loginKind(lerr) != 2 {
		t.Fatalf("login without a network = %v, want kind 2", lerr)
	}
	startOffline(c)
	if !OfflineMode() || curClient() != c || c.LoggedIn() {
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
	fetchTrackMeta(c, "7", setCurrentTrack(deezer.Track{ID: "7"}))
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
	online := fakeMobileClient(t, "100")
	mu.Lock()
	client = online
	mu.Unlock()
	if OfflineMode() {
		t.Fatal("still offline mode after a login")
	}
	startOffline(noNetworkClient(t)) // the network drops again later
	if curClient() != online || OfflineMode() {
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

// Logging out while casting must keep the local resume point that ConnectDevice
// saved before stopping the local player, rather than disconnecting first and
// overwriting it with position 0.
func TestMobileLogoutWhileCastingPreservesLocalSession(t *testing.T) {
	config.SetBaseDir(filepath.Join(t.TempDir(), "opendeezer"))
	c := fakeMobileClient(t, "101")
	oldC := curClient()
	setClient(c)
	t.Cleanup(func() {
		setClient(oldC)
		mu.Lock()
		remoteCli = nil
		mu.Unlock()
		resetEngineQueue()
		setCurrentTrack(deezer.Track{})
		config.SetBaseDir("")
	})

	mine := []deezer.Track{{ID: "1", Name: "One"}, {ID: "2", Name: "Two"}}
	// Simulate the saved local session written by ConnectDevice before stopping
	// the local player.
	if err := session.Save(session.OwnerOf(c), session.New(mine, 1, 90_000)); err != nil {
		t.Fatal(err)
	}
	queueMu.Lock()
	engineQ.Set(mine, 1)
	queueMu.Unlock()
	// Remote either stayed idle or played the same track id as engineQ.Current(),
	// so forgetRemoteTrack leaves curTrack intact after DisconnectDevice.
	setCurrentTrack(mine[1])
	mu.Lock()
	remoteCli = control.NewClient("http://127.0.0.1:1", "", "")
	mu.Unlock()

	Logout()

	got := session.Load(session.OwnerOf(c))
	if got == nil || len(got.Tracks) != 2 || got.Index != 1 || got.PositionMS != 90_000 {
		t.Fatalf("session after Logout while casting = %+v, want 2 tracks at index 1 pos 90000", got)
	}
	if curClient() != nil || currentTrackID() != "" {
		t.Fatalf("Logout left client=%v cur=%q", curClient(), currentTrackID())
	}
}

func TestMobileLogoutSavesLocalSessionAndDropsPlayback(t *testing.T) {
	config.SetBaseDir(filepath.Join(t.TempDir(), "opendeezer"))
	c := fakeMobileClient(t, "102")
	oldC := curClient()
	setClient(c)
	t.Cleanup(func() {
		setClient(oldC)
		mu.Lock()
		remoteCli = nil
		mu.Unlock()
		resetEngineQueue()
		setCurrentTrack(deezer.Track{})
		config.SetBaseDir("")
	})

	mine := []deezer.Track{{ID: "10", Name: "A"}, {ID: "20", Name: "B"}, {ID: "30", Name: "C"}}
	queueMu.Lock()
	engineQ.Set(mine, 1)
	queueMu.Unlock()
	setCurrentTrack(mine[1])

	Logout()

	got := session.Load(session.OwnerOf(c))
	if got == nil || len(got.Tracks) != 3 || got.Index != 1 || got.Current().ID != "20" {
		t.Fatalf("session after Logout = %+v, want 3 tracks at index 1", got)
	}
	var qSnap struct {
		Tracks []json.RawMessage `json:"tracks"`
	}
	if err := json.Unmarshal([]byte(QueueJSON()), &qSnap); err != nil || len(qSnap.Tracks) != 0 {
		t.Fatalf("engine queue not emptied on Logout: %s (%v)", QueueJSON(), err)
	}
	if currentTrackID() != "" || curClient() != nil {
		t.Fatalf("Logout left state: cur=%q client=%v", currentTrackID(), curClient())
	}
}

func TestSwitchProfilePersistenceFailureAndLocalRetry(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "opendeezer")
	config.SetBaseDir(dir)
	t.Cleanup(func() { config.SetBaseDir("") })

	// Placing a directory at profile.txt makes SaveProfileID fail deterministically.
	blocker := filepath.Join(dir, "profile.txt")
	if err := os.MkdirAll(blocker, 0o700); err != nil {
		t.Fatal(err)
	}

	c := fakeMobileClient(t, "600")
	oldC := curClient()
	setClient(c)
	t.Cleanup(func() {
		setClient(oldC)
		resetEngineQueue()
		setCurrentTrack(deezer.Track{})
	})

	// Switch succeeds live, but saving profile.txt fails -> return code 2.
	if rc := SwitchProfile("6001"); rc != 2 {
		t.Fatalf("SwitchProfile(6001) with unwritable profile.txt = %d, want 2", rc)
	}
	if c.UserID() != "6001" || c.ProfileID() != "6001" {
		t.Fatalf("live switch not retained: uid=%q profile=%q", c.UserID(), c.ProfileID())
	}

	// Cut off network access and capture the active download context to prove
	// retrying persistence on the active profile runs purely locally.
	c.SetTransport(mobileRTFunc(func(*http.Request) (*http.Response, error) {
		return nil, io.ErrUnexpectedEOF
	}))
	_, dlCtx := downloadSession()

	if rc := SwitchProfile("6001"); rc != 2 {
		t.Fatalf("retry while still unwritable = %d, want 2", rc)
	}
	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	if rc := SwitchProfile("6001"); rc != 1 {
		t.Fatalf("retry after unblocking = %d, want 1", rc)
	}
	if dlCtx.Err() != nil {
		t.Fatalf("local save retry cancelled active downloads: %v", dlCtx.Err())
	}
	if got := config.LoadProfileID(); got != "6001" {
		t.Fatalf("saved profile id = %q, want 6001", got)
	}
}
