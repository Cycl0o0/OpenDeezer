package scrobble

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/lastfm"
)

func approvalPlayer(t *testing.T) (*Native, string) {
	t.Helper()
	dir := t.TempDir()
	config.SetBaseDir(dir)
	t.Cleanup(func() { config.SetBaseDir("") })
	t.Setenv("OPENDEEZER_LASTFM", "")
	t.Setenv("OPENDEEZER_LASTFM_API_KEY", "")
	t.Setenv("OPENDEEZER_LASTFM_API_SECRET", "")
	n := &Native{}
	n.Bind("alpha", false, idleSample)
	t.Cleanup(n.Close)
	return n, dir
}

// Transport deliberately ignores cancellation: even an accepted reply may
// arrive after closing Settings or starting an unsuccessful profile switch.
func authAPI(t *testing.T, reply func(string) string) *lastfm.Client {
	t.Helper()
	return &lastfm.Client{APIKey: "test-key", Secret: "test-secret", BaseURL: "https://service.invalid/2.0/", HTTP: &http.Client{
		Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
			if req.URL.Host != "service.invalid" || req.Method != "POST" || req.URL.RawQuery != "" {
				t.Error("wrong approval request")
				return nil, io.EOF
			}
			if err := req.ParseForm(); err != nil {
				return nil, err
			}
			if req.Form.Get("api_key") != "test-key" || req.Form.Get("api_sig") == "" {
				t.Error("missing key or signature")
			}
			var content string
			switch req.Form.Get("method") {
			case "auth.getToken":
				content = reply("token")
			case "auth.getSession":
				if req.Form.Get("token") != "test-token" {
					t.Error("exchanged a different token")
				}
				content = reply("session")
			default:
				t.Error("unexpected provider method")
				return nil, io.EOF
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(content)), Header: make(http.Header)}, nil
		}),
	}}
}

func grantBody(step string) string {
	if step == "token" {
		return `{"token":"test-token"}`
	}
	return `{"session":{"name":"MusicFan","key":"test-session"}}`
}

func TestLastFMApprovalExplicitBrowserConsent(t *testing.T) {
	n, dir := approvalPlayer(t)
	if n.NewLastFMApproval("") != "" || n.NewLastFMApproval("other") != "" {
		t.Fatal("admitted a stranger")
	}
	id := n.NewLastFMApproval("alpha")
	if id == "" || n.FinishLastFM(id) != -1 {
		t.Fatal("bad admission")
	}
	approved := false
	api := authAPI(t, func(step string) string {
		if step == "session" && !approved {
			return `{"error":14,"message":"not authorized"}`
		}
		return grantBody(step)
	})
	u, err := url.Parse(n.lastFMURL(id, api))
	if err != nil || u.Scheme != "https" || u.Host != "www.last.fm" || u.Path != "/api/auth/" || u.Query().Get("token") != "test-token" || u.Query().Get("api_key") != "test-key" || len(u.Query()) != 2 || strings.Contains(u.String(), "test-secret") {
		t.Fatal("unsafe approval URL")
	}
	if n.lastFMURL(id, api) != "" || n.FinishLastFM(id) != 0 {
		t.Fatal("unexpected pending behavior")
	}
	if _, ok := lastfm.LoadSession(); ok || config.LoadLastfm().HasKey() || n.Setting(LastFM) != -1 {
		t.Fatal("credentials saved before approval")
	}
	approved = true
	if n.FinishLastFM(id) != 1 || n.FinishLastFM(id) != -1 || n.Setting(LastFM) != 1 || n.fm == nil {
		t.Fatal("did not consume approval exactly once")
	}
	cfg := config.LoadLastfm()
	sess, ok := lastfm.LoadSession()
	if !ok || sess.Key != "test-session" || !cfg.Enabled || cfg.APIKey != "test-key" || cfg.APISecret != "test-secret" {
		t.Fatal("unexpected credentials")
	}
	for _, file := range []string{"lastfm.json", "lastfm-session.json", sharingFile} {
		p := filepath.Join(dir, file)
		b, err := os.ReadFile(p)
		if err != nil || strings.Contains(string(b), "test-token") {
			t.Fatal("pending approval persisted or file missing")
		}
		if file == sharingFile && (strings.Contains(string(b), "test-secret") || strings.Contains(string(b), "MusicFan") || strings.Contains(string(b), "test-session")) {
			t.Fatal("credential in consent")
		}
	}
	n.Bind("beta", false, idleSample)
	if n.Setting(LastFM) != -1 || n.fm != nil || n.Set(LastFM, true) {
		t.Fatal("session crossed listener switch")
	}
	n.Bind("alpha", false, idleSample)
	if n.Setting(LastFM) != 1 || n.fm == nil || !n.Set(LastFM, false) || n.fm != nil {
		t.Fatal("toggle after restart")
	}
}

func TestLastFMApprovalInvalidation(t *testing.T) {
	for _, step := range []string{"token", "session"} {
		for _, event := range []string{"close", "rebind", "switch", "private", "cancel", "replace"} {
			t.Run(step+"/"+event, func(t *testing.T) {
				n, _ := approvalPlayer(t)
				id := n.NewLastFMApproval("alpha")
				started, release := make(chan struct{}), make(chan struct{})
				api := authAPI(t, func(method string) string {
					if method == step {
						close(started)
						<-release
					}
					return grantBody(method)
				})
				result := make(chan bool, 1)
				if step == "token" {
					go func() { result <- n.lastFMURL(id, api) == "" }()
				} else {
					if n.lastFMURL(id, api) == "" {
						t.Fatal("no approval URL")
					}
					go func() { result <- n.FinishLastFM(id) == -1 }()
				}
				<-started
				if n.FinishLastFM(id) != -1 {
					t.Fatal("parallel exchange admitted")
				}
				switch event {
				case "close":
					n.Close()
				case "rebind":
					n.Bind("alpha", false, idleSample)
				case "switch":
					n.Bind("beta", false, idleSample)
				case "private":
					if !n.Set(Private, true) || n.NewLastFMApproval("alpha") != "" {
						t.Fatal("private approval")
					}
				case "cancel":
					n.CancelLastFM(id)
				case "replace":
					fresh := n.NewLastFMApproval("alpha")
					n.CancelLastFM(id)
					if fresh == "" || fresh == id || n.lastFMURL(fresh, authAPI(t, grantBody)) == "" {
						t.Fatal("stale dismissal canceled replacement")
					}
				}
				close(release)
				if !<-result || n.FinishLastFM(id) != -1 || config.LoadLastfm().HasKey() {
					t.Fatal("delayed approval accepted")
				}
				if _, ok := lastfm.LoadSession(); ok {
					t.Fatal("stale session written")
				}
			})
		}
	}
}

func TestLastFMApprovalConflict(t *testing.T) {
	n, _ := approvalPlayer(t)
	if err := lastfm.SaveSession(lastfm.Session{Name: "other", Key: "old-key"}); err != nil {
		t.Fatal(err)
	}
	id := n.NewLastFMApproval("alpha")
	if n.lastFMURL(id, authAPI(t, grantBody)) == "" || n.FinishLastFM(id) != -3 {
		t.Fatal("different account displaced")
	}
	if s, _ := lastfm.LoadSession(); s.Key != "old-key" {
		t.Fatal("old session lost")
	}
	if err := lastfm.ClearSession(); err != nil {
		t.Fatal(err)
	}
	if !(preferences{Providers: map[string]consent{"lastfm/" + fingerprint("musicfan"): {fingerprint("beta"), false}}}).save() {
		t.Fatal("fixture setup")
	}
	id = n.NewLastFMApproval("alpha")
	if n.lastFMURL(id, authAPI(t, grantBody)) == "" || n.FinishLastFM(id) != -3 {
		t.Fatal("claimed another listener's disabled credential")
	}
	if _, ok := lastfm.LoadSession(); ok {
		t.Fatal("overwrote a protected provider")
	}
}

func TestLastFMApprovalFailureDoesNotRetry(t *testing.T) {
	for i, body := range []string{`{"error":13,"message":"test-secret"}`, `{"session":{"key":"SESSION"}}`, `{}`, `not-json`} {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			n, _ := approvalPlayer(t)
			var writes atomic.Int32
			id := n.NewLastFMApproval("alpha")
			api := authAPI(t, func(step string) string {
				if step == "token" {
					return grantBody(step)
				}
				writes.Add(1)
				return body
			})
			if n.lastFMURL(id, api) == "" || n.FinishLastFM(id) != -2 || n.FinishLastFM(id) != -1 || writes.Load() != 1 || config.LoadLastfm().HasKey() {
				t.Fatal("unconfirmed exchange persisted or repeated")
			}
		})
	}
}

func TestLastFMDisconnectBoundToDisplayedConsent(t *testing.T) {
	n, dir := approvalPlayer(t)
	id := n.NewLastFMApproval("alpha")
	if n.lastFMURL(id, authAPI(t, grantBody)) == "" || n.FinishLastFM(id) != 1 {
		t.Fatal("setup failed")
	}
	if n.LastFMName("alpha") != "MusicFan" || n.LastFMName("beta") != "" {
		t.Fatal("wrong account visibility")
	}
	if n.DisconnectLastFM(n.NewLastFMDisconnect("alpha"), "unseen") {
		t.Fatal("signed out a different account")
	}
	stale := n.NewLastFMDisconnect("alpha")
	n.Bind("alpha", false, idleSample)
	if n.DisconnectLastFM(stale, "MusicFan") {
		t.Fatal("stale confirmation survived failed profile change")
	}
	n.Bind("beta", false, idleSample)
	if n.LastFMName("beta") != "" || n.DisconnectLastFM(n.NewLastFMDisconnect("beta"), "MusicFan") {
		t.Fatal("other listener could see or clear the connection")
	}
	id = n.NewLastFMApproval("beta")
	if n.lastFMURL(id, authAPI(t, grantBody)) == "" || n.FinishLastFM(id) != -3 {
		t.Fatal("another profile claimed the service")
	}
	n.Bind("alpha", false, idleSample)
	if !n.Set(LastFM, false) || n.LastFMName("alpha") != "MusicFan" {
		t.Fatal("disabled grant cannot be removed")
	}
	if err := config.WriteFile("lastfm-queue.json", `{"owner":"MusicFan","tracks":[]}`); err != nil {
		t.Fatal(err)
	}
	if !n.Set(Private, true) || n.NewLastFMApproval("alpha") != "" {
		t.Fatal("private approval")
	}

	unrelated := filepath.Join(dir, "lastfm.json.tmp-notes")
	if err := os.WriteFile(unrelated, []byte("notes"), 0600); err != nil {
		t.Fatal(err)
	}
	orphans := []string{filepath.Join(dir, "lastfm-session.json.tmp87345"), filepath.Join(dir, "listening-staging", "lastfm.json.tmp998")}
	for _, path := range orphans {
		if err := os.WriteFile(path, []byte("synthetic"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	id = n.NewLastFMDisconnect("alpha")
	api := authAPI(t, func(string) string { t.Error("unlink contacted provider"); return "" })
	if id == "" || n.lastFMURL(id, api) != "" || n.FinishLastFM(id) != -1 {
		t.Fatal("sign-out authorized an exchange")
	}
	if !n.DisconnectLastFM(id, "MusicFan") || n.DisconnectLastFM(id, "MusicFan") {
		t.Fatal("disconnect must consume the handle once")
	}
	if n.LastFMName("alpha") != "" || n.Setting(LastFM) != -1 || n.fm != nil {
		t.Fatal("session survived disconnect")
	}
	for _, file := range []string{"lastfm.json", "lastfm-session.json", "lastfm-queue.json"} {
		if _, err := os.Stat(filepath.Join(dir, file)); !os.IsNotExist(err) {
			t.Fatal("credential or queue left behind")
		}
	}
	for _, path := range orphans {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("temporary credential remained")
		}
	}
	if _, err := os.Stat(unrelated); err != nil {
		t.Fatal("unrelated file removed")
	}
	if !PrivateListening() || n.fm != nil || !n.Set(Private, false) {
		t.Fatal("unlink resumed listening")
	}
	n.Bind("beta", false, idleSample)
	id = n.NewLastFMApproval("beta")
	if n.lastFMURL(id, authAPI(t, grantBody)) == "" || n.FinishLastFM(id) != 1 {
		t.Fatal("explicit disconnect did not release the claim")
	}
}

func TestLastFMDisconnectAfterPrivateSaveFails(t *testing.T) {
	n, _ := approvalPlayer(t)
	id := n.NewLastFMApproval("alpha")
	if n.lastFMURL(id, authAPI(t, grantBody)) == "" || n.FinishLastFM(id) != 1 || !n.ConnectListenBrainz("fixture-token") {
		t.Fatal("setup failed")
	}
	lock, err := lockPreferences()
	if err != nil {
		t.Fatal(err)
	}
	saved := n.Set(Private, true)
	_ = lock.Close()
	if saved || n.Setting(Private) != 1 || PrivateListening() {
		t.Fatal("did not reproduce private memory-only state")
	}
	if !n.DisconnectLastFM(n.NewLastFMDisconnect("alpha"), "MusicFan") {
		t.Fatal("cannot disconnect while private")
	}
	if n.Setting(Private) != 1 || !PrivateListening() || n.lb != nil || n.stop != nil {
		t.Fatal("disconnect restarted the other provider after failed private save")
	}
}

func TestLastFMApprovalProtectsOverridesAndBrokenConfiguration(t *testing.T) {
	n, _ := approvalPlayer(t)
	if n.LastFMURL(n.NewLastFMApproval("alpha"), " ", "secret") != "" {
		t.Fatal("accepted blank key")
	}
	api := authAPI(t, func(string) string { t.Error("contacted provider with managed credentials"); return "" })
	t.Setenv("OPENDEEZER_LASTFM_API_SECRET", "managed")
	if n.lastFMURL(n.NewLastFMApproval("alpha"), api) != "" {
		t.Fatal("ignored override")
	}
	t.Setenv("OPENDEEZER_LASTFM_API_SECRET", "")
	if err := config.WriteFile("lastfm.json", "{"); err != nil {
		t.Fatal(err)
	}
	if n.lastFMURL(n.NewLastFMApproval("alpha"), api) != "" {
		t.Fatal("ignored corrupt config")
	}
}

func TestLastFMApprovalContendedStore(t *testing.T) {
	n, _ := approvalPlayer(t)
	id := n.NewLastFMApproval("alpha")
	var exchanges atomic.Int32
	api := authAPI(t, func(step string) string {
		if step == "session" {
			exchanges.Add(1)
		}
		return grantBody(step)
	})
	if n.lastFMURL(id, api) == "" {
		t.Fatal("request setup")
	}
	lock, err := lockPreferences()
	if err != nil {
		t.Fatal(err)
	}
	result := n.FinishLastFM(id)
	_ = lock.Close()
	if result != -4 || n.Setting(LastFM) != -1 || config.LoadLastfm().HasKey() {
		t.Fatal("published incomplete authorization")
	}
	if n.FinishLastFM(id) != 1 || exchanges.Load() != 1 || n.FinishLastFM(id) != -1 {
		t.Fatal("replayed provider exchange after contention")
	}
}

func TestLastFMRetryAfterSessionWriteFailure(t *testing.T) {
	for _, outcome := range []string{"retry", "switch", "cancel", "competing account"} {
		t.Run(outcome, func(t *testing.T) {
			n, dir := approvalPlayer(t)
			var exchanges atomic.Int32
			api := authAPI(t, func(step string) string {
				if step == "session" {
					exchanges.Add(1)
				}
				return grantBody(step)
			})
			id := n.NewLastFMApproval("alpha")
			if n.lastFMURL(id, api) == "" {
				t.Fatal("request setup")
			}
			// Block just the atomic session rename. A busy preference lock
			// fails earlier and never exercises the worker shutdown path.
			blocked := filepath.Join(dir, "lastfm-session.json")
			if err := os.Mkdir(blocked, 0700); err != nil {
				t.Fatal(err)
			}
			if got := n.FinishLastFM(id); got != -4 {
				t.Fatalf("approved session lost on write failure: %d", got)
			}
			if n.fm != nil || n.Setting(LastFM) == 1 || config.LoadLastfm().Enabled {
				t.Fatal("started sharing before completing storage")
			}
			if err := os.Remove(blocked); err != nil {
				t.Fatal(err)
			}
			want := -1
			switch outcome {
			case "retry":
				want = 1
			case "switch":
				n.Bind("alpha", false, idleSample)
			case "cancel":
				n.CancelLastFM(id)
			case "competing account":
				if err := lastfm.SaveSession(lastfm.Session{Name: "other", Key: "synthetic-other"}); err != nil {
					t.Fatal(err)
				}
				want = -3
			}
			if got := n.FinishLastFM(id); got != want || exchanges.Load() != 1 || n.FinishLastFM(id) != -1 {
				t.Fatalf("retry result %d, want %d with one exchange, got %d exchanges", got, want, exchanges.Load())
			}
			sess, ok := lastfm.LoadSession()
			if want == 1 && (!ok || sess.Name != "MusicFan" || n.Setting(LastFM) != 1) ||
				want == -1 && ok || want == -3 && (!ok || sess.Name != "other") {
				t.Fatal("authorization landed on the wrong account")
			}
		})
	}
}

// Simulate interruption after the atomic session rename, when only the
// disabled reservation is visible. Retry must not reclaim a changed slot.
func TestLastFMRetryAfterSessionWasStaged(t *testing.T) {
	for _, outcome := range []string{"resume", "changed key", "changed app", "removed", "another listener"} {
		t.Run(outcome, func(t *testing.T) {
			n, _ := approvalPlayer(t)
			id := n.NewLastFMApproval("alpha")
			api := authAPI(t, func(string) string {
				t.Fatal("local retry contacted provider")
				return ""
			})
			session := lastfm.Session{Name: "MusicFan", Key: "local-session"}
			key := "lastfm/" + fingerprint("musicfan")
			settings := preferences{Providers: map[string]consent{key: {fingerprint("alpha"), false}}}
			if !settings.save() || config.SaveLastfmCredentials(api.APIKey, api.Secret) != nil || lastfm.SaveSession(session) != nil {
				t.Fatal("cannot stage synthetic session")
			}
			n.mu.Lock()
			n.approval.client, n.approval.approved, n.approval.staged = api, &session, true
			n.prefs = settings
			n.mu.Unlock()
			var err error
			switch outcome {
			case "changed key":
				err = lastfm.SaveSession(lastfm.Session{Name: session.Name, Key: "replacement"})
			case "changed app":
				err = config.SaveLastfmCredentials("another", "different")
			case "removed":
				err = lastfm.ClearSession()
			case "another listener":
				settings.Providers[key] = consent{fingerprint("beta"), false}
				if !settings.save() {
					t.Fatal("cannot replace grant")
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			if outcome == "resume" {
				if n.FinishLastFM(id) != 1 || n.Setting(LastFM) != 1 {
					t.Fatal("could not finish the original reservation")
				}
			} else if n.FinishLastFM(id) != -3 || n.fm != nil || config.LoadLastfm().Enabled {
				t.Fatal("retry reclaimed a changed login")
			}
		})
	}
}
