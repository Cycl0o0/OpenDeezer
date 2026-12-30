package scrobble

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/discord"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/lastfm"
)

func nativeConfig(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	config.SetBaseDir(dir)
	t.Cleanup(func() { config.SetBaseDir("") })
	t.Setenv("OPENDEEZER_DISCORD_APP_ID", "")
	t.Setenv("OPENDEEZER_LASTFM", "1")
	t.Setenv("OPENDEEZER_LASTFM_API_KEY", "test-key")
	t.Setenv("OPENDEEZER_LASTFM_API_SECRET", "test-secret")
	if err := lastfm.SaveSession(lastfm.Session{Name: "destination", Key: "fm-key"}); err != nil {
		t.Fatal(err)
	}
	settings(t, "lb-token")
	return dir
}

func idleSample() (lastfm.Play, discord.State) { return lastfm.Play{}, discord.State{} }

func TestNativeProviderConsentFollowsProfileAndAccount(t *testing.T) {
	dir := nativeConfig(t)
	var n Native
	defer n.Close()
	n.Bind("family-A", false, idleSample)
	if n.fm != nil || n.lb != nil || n.stop != nil {
		t.Fatal("sharing before explicit opt-in")
	}
	if !n.Set(Private, true) || !n.Set(LastFM, true) || !n.Set(ListenBrainz, true) || n.stop != nil {
		t.Fatal("private launch started a worker")
	}
	if !PrivateListening() {
		t.Fatal("private setting not persisted")
	}
	n.Bind("family-B", false, idleSample)
	if !n.Set(Private, false) || n.fm != nil || n.lb != nil || n.Set(LastFM, true) || n.Set(ListenBrainz, true) {
		t.Fatal("Family profile borrowed other user's credentials")
	}
	n.Bind("family-A", false, idleSample)
	if n.fm == nil || n.lb == nil {
		t.Fatal("lost original profile consent")
	}
	n.Close()
	if n.Set(Private, false) || n.stop != nil {
		t.Fatal("stale toggle after logout")
	}
	settings(t, "different-token")
	if err := lastfm.SaveSession(lastfm.Session{Name: "new-destination", Key: "other"}); err != nil {
		t.Fatal(err)
	}
	n.Bind("family-A", false, idleSample)
	if n.fm != nil || n.lb != nil || n.Setting(LastFM) != 0 || n.Setting(ListenBrainz) != 0 {
		t.Fatal("replacement credential reused consent")
	}
	b, err := os.ReadFile(filepath.Join(dir, sharingFile))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"family-A", "destination", "fm-key", "lb-token"} {
		if bytes.Contains(b, []byte(secret)) {
			t.Fatal("identity or credential in preferences")
		}
	}
	if err := config.WriteFile(sharingFile, "{"); err != nil {
		t.Fatal(err)
	}
	n.Bind("family-A", true, idleSample)
	if !PrivateListening() || n.stop != nil || n.Set(Private, false) {
		t.Fatal("malformed privacy settings did not fail closed")
	}
}

type fakePresence struct{ closed atomic.Bool }

func (*fakePresence) Update(discord.State) {}
func (p *fakePresence) Close()             { p.closed.Store(true) }

func TestNativePrivateStopsBothProvidersAndPresence(t *testing.T) {
	nativeConfig(t)
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	started := make(chan string, 8)
	canceled := make(chan string, 8)
	http.DefaultTransport = roundTrip(func(req *http.Request) (*http.Response, error) {
		defer req.Body.Close()
		host := req.URL.Host
		started <- host
		<-req.Context().Done()
		canceled <- host
		return nil, req.Context().Err()
	})
	var n Native
	defer n.Close()
	n.Bind("family-A", false, idleSample)
	if !n.Set(LastFM, true) || !n.Set(ListenBrainz, true) {
		t.Fatal("opt-in failed")
	}
	presence := &fakePresence{}
	n.mu.Lock()
	n.presence = presence
	fm, lb := n.fm, n.lb
	n.mu.Unlock()
	play := lastfm.Play{TrackID: "1", Artist: "test", Title: "song", Playing: true, DurationMS: 90000}
	fm.Observe(play)
	lb.Observe(play)
	waitBoth := func(messages chan string) {
		t.Helper()
		seen := map[string]bool{}
		for range 2 {
			select {
			case msg := <-messages:
				seen[msg] = true
			case <-time.After(2 * time.Second):
				t.Fatal("expected both providers")
			}
		}
		if len(seen) != 2 {
			t.Fatal("missing second provider")
		}
	}
	waitBoth(started)
	if !n.Set(Private, true) {
		t.Fatal("cannot enter private mode")
	}
	waitBoth(canceled)
	if !presence.closed.Load() || n.fm != nil || n.lb != nil || n.stop != nil {
		t.Fatal("private switch left publishers running")
	}
	// A stale ticker callback cannot earn offline listens after cancellation.
	for i := range 210 {
		play.PositionMS = int64(i * 1000)
		fm.Observe(play)
		lb.Observe(play)
	}
	if len(started) != 0 || lastfm.Pending() != 0 {
		t.Fatal("private listening generated a submission")
	}
	if err := config.WriteFile(queueName, "not a queue"); err != nil {
		t.Fatal(err)
	}
	n.Bind("family-A", true, idleSample)
	if n.stop != nil || !PrivateListening() {
		t.Fatal("private restart reactivated sharing")
	}
}

func TestNativeDisabledCredentialGate(t *testing.T) {
	nativeConfig(t)
	var n Native
	defer n.Close()
	if err := config.WriteFile("listenbrainz.json", `{"enabled":false,"token":"secret"}`); err != nil {
		t.Fatal(err)
	}
	if err := lastfm.ClearSession(); err != nil {
		t.Fatal(err)
	}
	n.Bind("profile", false, idleSample)
	for _, k := range []int{ListenBrainz, LastFM, 99} {
		if n.Setting(k) != -1 || n.Set(k, true) {
			t.Fatalf("unavailable switch %d", k)
		}
	}
}

func TestTerminalHonorsNativeProfileAndPrivacy(t *testing.T) {
	nativeConfig(t)
	var n Native
	defer n.Close()
	n.Bind("A", false, idleSample)
	if !n.Set(Private, true) || !n.ConnectListenBrainz("new-token") || config.ListenBrainzToken() != "new-token" {
		t.Fatal("could not connect in private mode")
	}
	if fm, lb := Terminal("A"); fm != nil || lb != nil {
		t.Fatal("terminal replayed queue despite private setting")
	}
	if !n.Set(LastFM, true) || !n.Set(Private, false) {
		t.Fatal("cannot resume")
	}
	n.Bind("B", false, idleSample)
	if n.ConnectListenBrainz("replacement") || config.ListenBrainzToken() != "new-token" {
		t.Fatal("another profile replaced a bound token")
	}
	if fm, lb := Terminal("B"); fm != nil || lb != nil {
		t.Fatal("terminal inherited another profile's consent")
	}
	fm, lb := Terminal("A")
	defer fm.Pause()
	defer lb.Close()
	if fm == nil || lb == nil {
		t.Fatal("terminal lost original profile grants")
	}
}

func TestTerminalBindsLegacyOptInBeforeReplay(t *testing.T) {
	nativeConfig(t)
	fm, lb := Terminal("A")
	if fm == nil || lb == nil {
		t.Fatal("configured providers did not start")
	}
	fm.Pause()
	lb.Close()
	if fm, lb := Terminal("B"); fm != nil || lb != nil {
		t.Fatal("legacy opt-in carried across profiles")
	}
}

func TestConnectRequiresWritableConsent(t *testing.T) {
	dir := nativeConfig(t)
	var n Native
	defer n.Close()
	n.Bind("A", false, idleSample)
	// A symlink to readable settings in a different directory would still
	// allow atomic replacement. Use a directory to force a storage error.
	if err := os.Mkdir(filepath.Join(dir, sharingFile), 0700); err != nil {
		t.Fatal(err)
	}
	if n.ConnectListenBrainz("replacement") || config.ListenBrainzToken() != "lb-token" {
		t.Fatal("enabled a replacement token without stored consent")
	}
}

func TestFailedConnectionCannotEnableLaterPlayback(t *testing.T) {
	dir := nativeConfig(t)
	var n Native
	defer n.Close()
	n.Bind("first", false, idleSample)
	if n.ConnectListenBrainz("bad token") {
		t.Fatal("accepted malformed token")
	}
	if _, err := os.Stat(filepath.Join(dir, sharingFile)); !os.IsNotExist(err) {
		t.Fatal("invalid input wrote consent")
	}
	path := filepath.Join(dir, "listenbrainz.json")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if n.ConnectListenBrainz("replacement") {
		t.Fatal("credential storage unexpectedly succeeded")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	settings(t, "replacement")
	n.Bind("first", false, idleSample)
	if n.lb != nil || n.Setting(ListenBrainz) != 0 {
		t.Fatal("failed connection silently enabled a later credential")
	}
	fm, lb := Terminal("second")
	fm.Pause()
	lb.Close()
	if lb != nil {
		t.Fatal("uncommitted token was claimed by a different profile")
	}
}

func TestCompetingProfileCannotClaimWhileSettingsLocked(t *testing.T) {
	dir := nativeConfig(t)
	lock, err := config.TryLockFile(filepath.Join(dir, sharingFile+".lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Close() }()
	fm, lb := Terminal("second")
	defer fm.Pause()
	defer lb.Close()
	if fm != nil || lb != nil {
		t.Fatal("replayed credentials before first profile finished binding")
	}
	var n Native
	defer n.Close()
	n.Bind("second", false, idleSample)
	if n.Set(LastFM, true) || n.ConnectListenBrainz("alternate") {
		t.Fatal("overwrote a concurrent consent change")
	}
	if config.ListenBrainzToken() != "lb-token" {
		t.Fatal("credential changed despite contention")
	}
}

func TestContendedPrivateToggleStillStopsLocalPublishing(t *testing.T) {
	dir := nativeConfig(t)
	var n Native
	defer n.Close()
	n.Bind("first", false, idleSample)
	if !n.Set(LastFM, true) || !n.Set(ListenBrainz, true) {
		t.Fatal("providers unavailable")
	}
	lock, err := config.TryLockFile(filepath.Join(dir, sharingFile+".lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Close() }()
	if n.Set(Private, true) {
		t.Fatal("reported success without writing privacy setting")
	}
	if n.Setting(Private) != 1 || n.stop != nil || n.fm != nil || n.lb != nil {
		t.Fatal("failed private toggle kept publishing")
	}
	if PrivateListening() {
		t.Fatal("overwrote the concurrent writer's preferences")
	}
}
