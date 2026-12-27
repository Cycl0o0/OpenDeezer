package odmobile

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
	"github.com/Cycl0o0/OpenDeezer/v4/internal/mediacache"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
)

type mobileRTFunc func(*http.Request) (*http.Response, error)

func (f mobileRTFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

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
		switch {
		case strings.Contains(q, "method=deezer.getUserData"):
			if sid == "" {
				sid = "ms" + rootID
				sidUser[sid] = rootID
				h.Add("Set-Cookie", "sid="+sid+"; Path=/")
			}
			uid := sidUser[sid]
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

	// Switch back to owner: session still there, and ClearSession removes it.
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
