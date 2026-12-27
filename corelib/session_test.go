package main

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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
		switch {
		case strings.Contains(q, "method=deezer.getUserData"):
			if sid == "" {
				nextSid++
				sid = "cs" + rootID
				sidUser[sid] = rootID
				h.Add("Set-Cookie", "sid="+sid+"; Path=/")
			}
			uid := sidUser[sid]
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
