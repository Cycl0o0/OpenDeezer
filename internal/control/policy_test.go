package control

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/webauth"
)

const playerHost = "desk.example.ts.net:8443"

func protected(t *testing.T, scopes Scope) (*Server, http.Handler) {
	t.Helper()
	p := &HTTPSPolicy{InstanceID: "1234567890abcdef1234567890abcdef", Origin: "https://" + playerHost, Scopes: scopes, Admit: func(_ context.Context, addr string) (string, error) {
		if addr == "denied:1" {
			return "", fmt.Errorf("unapproved peer")
		}
		return addr, nil
	}}
	s := New(Config{HTTPS: p, WebRemote: true, Token: "ambient", SameAccountOnly: true},
		func() State { return State{State: "playing", Queue: []Track{{ID: "hidden-queue"}}} },
		func() Account { return Account{UserID: "42", Name: "Owner"} },
		Commands{PlayPause: func() {}, QueueJump: func(int) error { return nil }, HistoryRecent: func(int) (json.RawMessage, error) { return nil, nil }}, nil)
	t.Cleanup(s.Close)
	h, err := s.handler()
	if err != nil {
		t.Fatal(err)
	}
	return s, h
}

func playerRequest(method, path string) *http.Request {
	r := httptest.NewRequest(method, path, nil)
	r.Host = playerHost
	r.RemoteAddr = "node:42"
	r.TLS = &tls.ConnectionState{}
	return r
}

func servePlayer(h http.Handler, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestSecureBrowserGrant(t *testing.T) {
	s, h := protected(t, 0)
	origin := "https://" + playerHost
	page := servePlayer(h, playerRequest("GET", "/remote"))
	if !strings.Contains(page.Body.String(), `data-cookie="true"`) {
		t.Fatal("missing cookie mode")
	}
	for _, path := range []string{"/whoami", "/events", "/status"} {
		r := playerRequest("GET", path)
		r.Header.Set("X-OpenDeezer-Token", "ambient")
		r.Header.Set("X-OpenDeezer-Account", "42")
		if w := servePlayer(h, r); w.Code != 401 {
			t.Fatalf("ambient auth on %s: %d", path, w.Code)
		}
	}
	code := s.EnablePairing()
	pair := func() *http.Request {
		r := playerRequest("POST", "/pair")
		body := strings.NewReader(fmt.Sprintf(`{"code":%q}`, code))
		r.Body = io.NopCloser(body)
		r.Header.Set("Origin", origin)
		r.Header.Set("X-OpenDeezer-Remote", "1")
		return r
	}
	for _, mutate := range []func(*http.Request){
		func(r *http.Request) { r.Host = "other.example" },
		func(r *http.Request) { r.TLS = nil },
		func(r *http.Request) { r.Header.Del("X-OpenDeezer-Remote") },
		func(r *http.Request) { r.Header.Del("Origin") },
		func(r *http.Request) { r.Header.Set("Origin", "https://elsewhere") },
		func(r *http.Request) { r.RemoteAddr = "denied:1"; r.Header.Set("X-Forwarded-For", "node:42") },
	} {
		r := pair()
		mutate(r)
		if w := servePlayer(h, r); w.Code != 403 {
			t.Fatalf("pairing bypass: %d", w.Code)
		}
	}
	resp := servePlayer(h, pair())
	cookies := resp.Result().Cookies()
	if resp.Code != 200 || len(cookies) != 1 || strings.Contains(resp.Body.String(), "token") {
		t.Fatalf("browser pair returned HTTP %d and %d cookies", resp.Code, len(cookies))
	}
	c := cookies[0]
	if c.Name != webauth.PlayerCookie || !c.HttpOnly || !c.Secure || c.Path != "/" || c.Domain != "" || c.SameSite != http.SameSiteStrictMode || c.Expires.After(time.Now().Add(12*time.Hour)) || c.Expires.Before(time.Now().Add(11*time.Hour)) || strings.Contains(resp.Body.String(), c.Value) {
		t.Fatal("incorrect cookie or bearer disclosure")
	}
	cookieRequest := func(method, path string) *http.Request {
		r := playerRequest(method, path)
		r.AddCookie(c)
		return r
	}
	for _, path := range []string{"/status", "/whoami", "/playpause"} {
		method := "GET"
		if path == "/playpause" {
			method = "POST"
		}
		r := cookieRequest(method, path)
		r.Header.Set("Origin", origin)
		r.Header.Set("X-OpenDeezer-Remote", "1")
		w := servePlayer(h, r)
		if w.Code != 200 || strings.Contains(w.Body.String(), "hidden-queue") || strings.Contains(w.Body.String(), "queueJump") || strings.Contains(w.Body.String(), "history") {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
	}
	for _, path := range []string{"/history/recent", "/eq", "/queue/add", "/search", "/playlists", "/future", "/events?session=secret", "/events?%73ession=secret", "/status?token=secret"} {
		if w := servePlayer(h, cookieRequest("GET", path)); w.Code != 403 {
			t.Errorf("%s accepted (%d)", path, w.Code)
		}
	}
	for _, header := range []string{"Origin", "X-OpenDeezer-Remote"} {
		r := cookieRequest("POST", "/playpause")
		r.Header.Set("Origin", origin)
		r.Header.Set("X-OpenDeezer-Remote", "1")
		r.Header.Del(header)
		if w := servePlayer(h, r); w.Code != 403 {
			t.Errorf("accepted missing %s", header)
		}
	}
	wrong := cookieRequest("GET", "/status")
	wrong.RemoteAddr = "different:42"
	if w := servePlayer(h, wrong); w.Code != 401 {
		t.Error("grant crossed verified peer")
	}
	native := playerRequest("GET", "/status")
	native.Header.Set("X-OpenDeezer-Session", c.Value)
	if w := servePlayer(h, native); w.Code != 401 {
		t.Error("browser grant worked as native token")
	}
	st, err := s.stateEventPayload()
	if err != nil || strings.Contains(st, "hidden-queue") {
		t.Fatal("SSE disclosed queue")
	}
	s.RevokeSession(c.Value)
	if w := servePlayer(h, cookieRequest("GET", "/status")); w.Code != 401 {
		t.Error("revocation by token kept cookie")
	}
}

func TestScopedNativeSession(t *testing.T) {
	s, h := protected(t, QueueRead|QueueWrite)
	code := s.EnableConnectPairing()
	req := playerRequest("POST", "/pair")
	req.Body = io.NopCloser(strings.NewReader(fmt.Sprintf(`{"code":%q}`, code)))
	resp := servePlayer(h, req)
	var grant struct{ Token string }
	if json.Unmarshal(resp.Body.Bytes(), &grant) != nil || grant.Token == "" || len(resp.Result().Cookies()) != 0 {
		t.Fatal("invalid native grant")
	}
	for _, path := range []string{"/status", "/whoami"} {
		r := playerRequest("GET", path)
		r.Header.Set("X-OpenDeezer-Session", grant.Token)
		w := servePlayer(h, r)
		if w.Code != 200 || path == "/status" && !strings.Contains(w.Body.String(), "hidden-queue") || path == "/whoami" && !strings.Contains(w.Body.String(), "queueJump") {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
	}
	r := playerRequest("GET", "/status")
	r.AddCookie(&http.Cookie{Name: webauth.PlayerCookie, Value: grant.Token})
	if w := servePlayer(h, r); w.Code != 401 {
		t.Fatal("native grant worked as browser cookie")
	}
	s.RevokeGrants()
	r = playerRequest("GET", "/status")
	r.Header.Set("X-OpenDeezer-Session", grant.Token)
	if w := servePlayer(h, r); w.Code != 401 {
		t.Fatal("profile switch kept native grant")
	}
}

func TestSameAccountDifferentProfileInvalidatesCodeAndStream(t *testing.T) {
	c := deezer.New("test")
	s := New(Config{WebRemote: true}, func() State { return State{} }, func() Account { return Account{UserID: "42"} }, Commands{}, c)
	defer s.Close()
	s.injectSession("first", time.Now().Add(time.Hour))
	watch := s.watchSession("first")
	code := s.EnablePairing()
	if err := c.SetProfileID("123"); err != nil {
		t.Fatal(err)
	}
	if s.hasValidSession("first") {
		t.Fatal("same account kept a session after a profile change")
	}
	select {
	case <-watch:
	case <-time.After(time.Second):
		t.Fatal("stream survived owner change")
	}
	r := playerRequest("POST", "/pair")
	r.Body = io.NopCloser(strings.NewReader(fmt.Sprintf(`{"code":%q}`, code)))
	w := httptest.NewRecorder()
	s.handlePair(w, r)
	if w.Code == 200 {
		t.Fatal("old profile code still pairs")
	}
}

// A stalled reader must not keep the subscription alive after revocation.
// net.Pipe has no kernel buffer, so the first state write really blocks.
type stalledWriter struct {
	net.Conn
	header  http.Header
	started chan struct{}
}

func (w *stalledWriter) Header() http.Header { return w.header }
func (w *stalledWriter) WriteHeader(int)     {}
func (w *stalledWriter) Flush()              {}
func (w *stalledWriter) Write(p []byte) (int, error) {
	close(w.started)
	return w.Conn.Write(p)
}

func TestRevokeDuringBlockedEventWrite(t *testing.T) {
	s := New(Config{WebRemote: true}, func() State { return State{State: "playing"} }, nil, Commands{}, nil)
	defer s.Close()
	s.injectSession("slow", time.Now().Add(time.Hour))
	writer, reader := net.Pipe()
	defer func() { _ = writer.Close() }()
	defer func() { _ = reader.Close() }()
	w := &stalledWriter{writer, make(http.Header), make(chan struct{})}
	r := httptest.NewRequest("GET", "/events", nil)
	r.Header.Set("X-OpenDeezer-Session", "slow")
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.handleEvents(w, r)
	}()
	select {
	case <-w.started:
	case <-time.After(time.Second):
		t.Fatal("no state write")
	}
	s.RevokeSession("test-slow")
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("stalled write retained a revoked stream")
	}
	if eventSubscriberCount(s) != 0 {
		t.Fatal("leaked subscriber")
	}
}

func TestRejectAmbiguousListenerOrigins(t *testing.T) {
	s, _ := protected(t, 0)
	for _, origin := range []string{"https://Player.example", "https://player.example:443", "https://player.example:0", "https://player.example/", "http://player.example", "https://user@player.example"} {
		p := *s.secure
		p.Origin = origin
		if p.validate() == nil {
			t.Errorf("accepted %q", origin)
		}
	}
}

func TestDirectClientModes(t *testing.T) {
	for _, browser := range []bool{false, true} {
		s, _ := protected(t, 0)
		s.secure.BrowserOnly = browser
		s.secure.NativeOnly = !browser
		h, err := s.handler()
		if err != nil {
			t.Fatal(err)
		}
		probe := servePlayer(h, playerRequest("GET", playerProbe))
		if probe.Code != 200 || strings.Contains(probe.Body.String(), `"session"`) == browser {
			t.Fatal("incorrect native advertisement")
		}
		shell := servePlayer(h, playerRequest("GET", "/remote"))
		if (shell.Code == 200) != browser {
			t.Fatal("incorrect browser shell access")
		}
		code := s.EnablePairing()
		r := playerRequest("POST", "/pair")
		r.Body = io.NopCloser(strings.NewReader(fmt.Sprintf(`{"code":%q}`, code)))
		if !browser {
			r.Header.Set("Origin", "https://"+playerHost)
			r.Header.Set("X-OpenDeezer-Remote", "1")
		}
		if servePlayer(h, r).Code != http.StatusForbidden || s.PairingCode() != code {
			t.Fatal("wrong client could use code")
		}
	}
}

func TestPairBodyCannotOutlivePeerEnrollment(t *testing.T) {
	s, h := protected(t, 0)
	const peer = "node:42"
	s.RetainPeers([]string{peer})
	code := s.EnablePairing()
	r := playerRequest("POST", "/pair")
	body, writer := io.Pipe()
	defer func() { _ = body.Close() }()
	defer func() { _ = writer.Close() }()
	r.Body = body
	result := make(chan *httptest.ResponseRecorder, 1)
	go func() { result <- servePlayer(h, r) }()
	// A completed pipe write proves the handler reached the body decoder.
	if _, err := io.WriteString(writer, `{"code":"`); err != nil {
		t.Fatal(err)
	}
	s.RetainPeers([]string{"node:other"})
	s.RetainPeers([]string{peer})
	if _, err := io.WriteString(writer, code+`"}`); err != nil {
		t.Fatal(err)
	}
	_ = writer.Close()
	if w := <-result; w.Code != 403 || s.PairingCode() != code {
		t.Fatalf("stale pairing returned %d and left window active=%v", w.Code, s.PairingActive())
	}
	fresh := playerRequest("POST", "/pair")
	fresh.Body = io.NopCloser(strings.NewReader(fmt.Sprintf(`{"code":%q}`, code)))
	if w := servePlayer(h, fresh); w.Code != 200 {
		t.Fatalf("fresh pairing got %d", w.Code)
	}
}

// A transfer may be visible only in WhoIs while the status map and the
// previous controller's enrollment epoch are still unchanged.
func TestPairRechecksSocketAfterReadingCode(t *testing.T) {
	for _, tc := range []struct {
		name, peer string
		err        error
	}{
		{"new owner", "node:other", nil},
		{"lost admission", "", errors.New("no longer eligible")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := protected(t, 0)
			s.RetainPeers([]string{"node:42", "node:other"})
			var calls int
			s.secure.Admit = func(_ context.Context, remote string) (string, error) {
				if remote != "node:42" {
					t.Errorf("changed socket address %q", remote)
				}
				calls++
				if calls == 2 {
					return tc.peer, tc.err
				}
				return "node:42", nil
			}
			h, err := s.handler()
			if err != nil {
				t.Fatal(err)
			}
			code := s.EnablePairing()
			pair := func() *httptest.ResponseRecorder {
				r := playerRequest("POST", "/pair")
				r.Body = io.NopCloser(strings.NewReader(fmt.Sprintf(`{"code":%q}`, code)))
				return servePlayer(h, r)
			}
			if w := pair(); w.Code != http.StatusForbidden || s.PairingCode() != code {
				t.Fatalf("identity changed during pairing: status %d, active=%v", w.Code, s.PairingActive())
			}
			if w := pair(); w.Code != http.StatusOK {
				t.Fatalf("fresh pairing got %d", w.Code)
			}
		})
	}
}
