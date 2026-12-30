package main

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/lastfm"
)

// lastfmEnv isolates the config dir and the Last.fm environment, and returns
// the config dir.
func lastfmEnv(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "opendeezer")
	config.SetBaseDir(dir)
	t.Cleanup(func() { config.SetBaseDir("") })
	// Keep the ~/.config fallback of the config reader inside the sandbox too.
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("OPENDEEZER_LASTFM", "")
	t.Setenv("OPENDEEZER_LASTFM_API_KEY", "")
	t.Setenv("OPENDEEZER_LASTFM_API_SECRET", "")
	return dir
}

// fakeLastfm answers the two login calls; the token is approved after
// `refusals` attempts.
func fakeLastfm(t *testing.T, refusals int) (*lastfm.Client, *int) {
	t.Helper()
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_ = r.ParseForm()
		switch r.PostForm.Get("method") {
		case "auth.getToken":
			_, _ = w.Write([]byte(`{"token":"TOKEN"}`))
		case "auth.getSession":
			if refusals > 0 {
				refusals--
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":14,"message":"Unauthorized Token"}`))
				return
			}
			_, _ = w.Write([]byte(`{"session":{"name":"listener","key":"SESSIONKEY"}}`))
		default:
			t.Errorf("unexpected method %q", r.PostForm.Get("method"))
		}
	}))
	t.Cleanup(srv.Close)
	return &lastfm.Client{APIKey: "KEY", Secret: "SECRET", BaseURL: srv.URL}, &calls
}

func writeLastfmConfig(t *testing.T, dir, contents string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lastfm.json"), []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}

// OpenDeezer ships no Last.fm key: without one, login explains what is needed
// and contacts nobody.
func TestLastfmLoginRequiresTheUsersKey(t *testing.T) {
	lastfmEnv(t)
	api, calls := fakeLastfm(t, 0)
	var out bytes.Buffer
	err := runLastfm("login", strings.NewReader("\n"), &out, api)
	if !errors.Is(err, lastfm.ErrNoAPIKey) {
		t.Fatalf("login without a key: %v, want ErrNoAPIKey", err)
	}
	for _, want := range []string{"https://www.last.fm/api/account/create", "lastfm.json", "OPENDEEZER_LASTFM_API_KEY"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error does not mention %s:\n%v", want, err)
		}
	}
	if *calls != 0 {
		t.Fatalf("%d requests were sent without a key", *calls)
	}
	if _, ok := lastfm.LoadSession(); ok || config.LoadLastfm().Enabled {
		t.Fatal("a failed login left a session or turned scrobbling on")
	}
}

func TestLastfmLoginLogout(t *testing.T) {
	dir := lastfmEnv(t)
	writeLastfmConfig(t, dir, `{"apiKey":"KEY","apiSecret":"SECRET"}`)
	if config.LoadLastfm().Enabled {
		t.Fatal("a key alone turned scrobbling on")
	}
	api, _ := fakeLastfm(t, 1) // the first Enter comes before the approval
	var out bytes.Buffer
	if err := runLastfm("login", strings.NewReader("\n\n"), &out, api); err != nil {
		t.Fatalf("login: %v\n%s", err, out.String())
	}
	text := out.String()
	for _, want := range []string{"https://www.last.fm/api/auth/?api_key=KEY&token=TOKEN", "not been allowed yet", "Logged in to Last.fm as listener", "Scrobbling is on"} {
		if !strings.Contains(text, want) {
			t.Errorf("login output lacks %q:\n%s", want, text)
		}
	}
	for _, secret := range []string{"SECRET", "SESSIONKEY"} {
		if strings.Contains(text, secret) {
			t.Errorf("login printed %s:\n%s", secret, text)
		}
	}
	sess, ok := lastfm.LoadSession()
	if !ok || sess.Key != "SESSIONKEY" || sess.Name != "listener" {
		t.Fatalf("stored session = %+v, %v", sess, ok)
	}
	cfg := config.LoadLastfm()
	if !cfg.Enabled || cfg.APIKey != "KEY" || cfg.APISecret != "SECRET" {
		t.Fatalf("config after login = %+v", cfg)
	}

	out.Reset()
	if err := runLastfm("status", nil, &out, nil); err != nil {
		t.Fatal(err)
	}
	text = out.String()
	if !strings.Contains(text, "scrobbling: on") || !strings.Contains(text, "logged in as listener") {
		t.Errorf("status after login:\n%s", text)
	}
	for _, secret := range []string{"KEY", "SECRET", "SESSIONKEY"} {
		if strings.Contains(text, secret) {
			t.Errorf("status printed %s:\n%s", secret, text)
		}
	}

	out.Reset()
	if err := runLastfm("logout", nil, &out, nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := lastfm.LoadSession(); ok {
		t.Fatal("the session survived logout")
	}
	cfg = config.LoadLastfm()
	if cfg.Enabled || cfg.APIKey != "KEY" {
		t.Fatalf("config after logout = %+v, want scrobbling off and the key kept", cfg)
	}
}

func TestLastfmLoginCancelledSavesNothing(t *testing.T) {
	dir := lastfmEnv(t)
	writeLastfmConfig(t, dir, `{"apiKey":"KEY","apiSecret":"SECRET"}`)
	api, _ := fakeLastfm(t, 0)
	var out bytes.Buffer
	// Input ends before Enter is pressed (Ctrl-D, a closed terminal).
	if err := runLastfm("login", strings.NewReader(""), &out, api); err == nil {
		t.Fatal("a cancelled login reported success")
	}
	if _, ok := lastfm.LoadSession(); ok || config.LoadLastfm().Enabled {
		t.Fatal("a cancelled login left a session or turned scrobbling on")
	}
}

func TestLastfmLoginGivesUpOnAnUnapprovedToken(t *testing.T) {
	dir := lastfmEnv(t)
	writeLastfmConfig(t, dir, `{"apiKey":"KEY","apiSecret":"SECRET"}`)
	api, _ := fakeLastfm(t, 100)
	var out bytes.Buffer
	err := runLastfm("login", strings.NewReader(strings.Repeat("\n", 50)), &out, api)
	if !lastfm.TokenNotApproved(err) {
		t.Fatalf("login = %v, want the unapproved-token error", err)
	}
	if _, ok := lastfm.LoadSession(); ok || config.LoadLastfm().Enabled {
		t.Fatal("an unapproved login left a session or turned scrobbling on")
	}
}

func TestLastfmStatusByDefault(t *testing.T) {
	dir := lastfmEnv(t)
	var out bytes.Buffer
	if err := runLastfm("status", nil, &out, nil); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{"scrobbling: off", "missing", "not logged in"} {
		if !strings.Contains(text, want) {
			t.Errorf("default status lacks %q:\n%s", want, text)
		}
	}
	// Looking at the status, or logging out with nothing set up, creates nothing.
	if err := runLastfm("logout", nil, &out, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the config dir was created: %v", err)
	}
	if err := runLastfm("nonsense", nil, &out, nil); err == nil {
		t.Fatal("an unknown command was accepted")
	}
}
