package control

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const lanPeer = "192.168.1.50:40000"

func sameAccountServer(strict bool) *Server {
	return New(Config{Addr: "0.0.0.0:0", SameAccountOnly: true, RequirePairing: strict},
		func() State { return State{State: "playing"} },
		func() Account { return Account{UserID: "42", Name: "me"} },
		Commands{SetVolume: func(float64) {}}, nil)
}

// ask sends one request as if it came from the given address.
func ask(s *Server, method, path, from string, headers map[string]string, body string) *httptest.ResponseRecorder {
	return askCtx(context.Background(), s, method, path, from, headers, body)
}

// askCtx is ask for a request that may be cancelled.
func askCtx(ctx context.Context, s *Server, method, path, from string, headers map[string]string, body string) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	s.routes(mux)
	r := httptest.NewRequestWithContext(ctx, method, "http://192.168.1.2:7654"+path, strings.NewReader(body))
	r.RemoteAddr = from
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func TestRequirePairing(t *testing.T) {
	account := map[string]string{"X-OpenDeezer-Account": "42"}

	// Default: a 3.2.1 controller, which only knows the account id, keeps casting.
	loose := sameAccountServer(false)
	if w := ask(loose, "GET", "/status", lanPeer, account, ""); w.Code != 200 {
		t.Fatalf("default mode, account id from the LAN: %d", w.Code)
	}
	if w := ask(loose, "GET", "/whoami", lanPeer, nil, ""); !strings.Contains(w.Body.String(), `"auth":"account"`) {
		t.Fatalf("default whoami: %s", w.Body)
	}

	s := sameAccountServer(true)
	w := ask(s, "GET", "/status", lanPeer, account, "")
	if w.Code != 401 || !strings.Contains(w.Body.String(), pairingRequiredMessage) {
		t.Fatalf("strict mode, account id from the LAN: %d %s", w.Code, w.Body)
	}
	if w := ask(s, "GET", "/whoami", lanPeer, nil, ""); !strings.Contains(w.Body.String(), `"auth":"session"`) {
		t.Fatalf("strict whoami: %s", w.Body)
	}
	if w := ask(s, "GET", "/status", "127.0.0.1:40000", account, ""); w.Code != 200 {
		t.Fatalf("strict mode, account id from this machine: %d", w.Code)
	}
	s.injectSession("tok", time.Now().Add(time.Hour))
	if w := ask(s, "GET", "/status", lanPeer, map[string]string{"X-OpenDeezer-Session": "tok"}, ""); w.Code != 200 {
		t.Fatalf("strict mode, paired session: %d", w.Code)
	}
	s.SetRequirePairing(false)
	if w := ask(s, "GET", "/status", lanPeer, account, ""); w.Code != 200 {
		t.Fatalf("after turning strict mode off: %d", w.Code)
	}

	// The bearer token stays valid in strict mode.
	withToken := New(Config{Addr: "0.0.0.0:0", Token: "s3cret", RequirePairing: true},
		func() State { return State{} }, nil, Commands{}, nil)
	if w := ask(withToken, "GET", "/status", lanPeer, map[string]string{"X-OpenDeezer-Token": "s3cret"}, ""); w.Code != 200 {
		t.Fatalf("strict mode, bearer token: %d", w.Code)
	}
}

func TestPairOriginCheck(t *testing.T) {
	for origin, want := range map[string]int{
		"":                                    200, // a native controller
		"http://192.168.1.2:7654":             200, // the page this server serves
		"https://192.168.1.2:7654":            200, // same host behind a TLS proxy
		"http://evil.example":                 403,
		"http://192.168.1.2:8080":             403,
		"evil://192.168.1.2:7654":             403,
		"chrome-extension://192.168.1.2:7654": 403,
		"http://u@192.168.1.2:7654":           403,
		"http://192.168.1.2:7654/path":        403,
		"null":                                403,
	} {
		s := sameAccountServer(false)
		code := s.EnablePairing()
		h := map[string]string{}
		if origin != "" {
			h["Origin"] = origin
		}
		if w := ask(s, "POST", "/pair", lanPeer, h, `{"code":"`+code+`"}`); w.Code != want {
			t.Errorf("Origin %q: %d, want %d", origin, w.Code, want)
		}
	}
}

func TestPairBlockedByDNSRebindingGuard(t *testing.T) {
	s := sameAccountServer(false)
	code := s.EnablePairing()
	mux := http.NewServeMux()
	s.routes(mux)
	r := httptest.NewRequest(http.MethodPost, "http://attacker.example:7654/pair", strings.NewReader(`{"code":"`+code+`"}`))
	r.RemoteAddr = lanPeer
	r.Header.Set("Origin", "http://attacker.example:7654")
	w := httptest.NewRecorder()
	s.checkHost(mux).ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("DNS rebinding on /pair: got %d, want 403", w.Code)
	}
}

func TestEQRejectsNonFinite(t *testing.T) {
	s := sameAccountServer(false)
	s.SetEQ(&EQ{
		SetPreamp: func(float64) { t.Error("preamp was set") },
		SetBand:   func(int, float64) error { t.Error("band was set"); return nil },
	})
	for _, q := range []string{"preamp=NaN", "preamp=%2BInf", "band=1&db=nan", "band=1&db=-Infinity"} {
		w := ask(s, "POST", "/eq?"+q, lanPeer, map[string]string{"X-OpenDeezer-Account": "42"}, "")
		if w.Code != http.StatusBadRequest {
			t.Errorf("/eq?%s: %d, want 400", q, w.Code)
		}
	}
}

func TestEventSubscriberCap(t *testing.T) {
	s := sameAccountServer(false)
	first := s.subscribeEvents()
	for i := 1; i < maxEventSubscribers; i++ {
		if s.subscribeEvents() == nil {
			t.Fatalf("subscriber %d refused", i)
		}
	}
	w := ask(s, "GET", "/events", lanPeer, map[string]string{"X-OpenDeezer-Account": "42"}, "")
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("over the cap: %d, want 503", w.Code)
	}
	s.unsubscribeEvents(first)
	if s.subscribeEvents() == nil {
		t.Fatal("a freed slot must be usable")
	}
}

func TestRemotePageHeaders(t *testing.T) {
	s := sameAccountServer(false)
	s.EnablePairing()
	w := ask(s, "GET", "/remote", lanPeer, nil, "")
	csp := w.Header().Get("Content-Security-Policy")
	for _, want := range []string{"default-src 'none'", "script-src 'sha256-", "img-src https:;", "connect-src 'self'", "frame-ancestors 'none'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("CSP lacks %q: %s", want, csp)
		}
	}
	if strings.Contains(csp, "data:") {
		t.Errorf("CSP must not allow data: images: %s", csp)
	}
	if w.Header().Get("X-Frame-Options") != "DENY" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("headers: %v", w.Header())
	}
	// The policy allows one inline script and no inline event handler, so the page
	// may not grow either.
	page := string(remoteHTML)
	if n := strings.Count(page, "<script"); n != 1 {
		t.Errorf("%d script tags, want 1", n)
	}
	markup, _, _ := strings.Cut(page, "<script>")
	for _, attr := range []string{" onclick=", " onerror=", " onload=", " oninput=", " onchange=", "javascript:"} {
		if strings.Contains(markup, attr) {
			t.Errorf("the CSP would block %q in the page", attr)
		}
	}
}

func TestPeerArtworkMustBePublicHTTPS(t *testing.T) {
	for raw, want := range map[string]string{
		"https://cdn.example/c.jpg": "https://cdn.example/c.jpg",
		"http://cdn.example/c.jpg":  "",
		"file:///etc/passwd":        "",
		"https://192.168.1.1/x":     "",
		"https://localhost/x":       "",
	} {
		var tr Track
		if err := tr.UnmarshalJSON([]byte(`{"id":"1","title":"T","artworkUrl":"` + raw + `"}`)); err != nil {
			t.Fatal(err)
		}
		if tr.ArtworkURL != want || tr.Title != "T" {
			t.Errorf("%q decoded to %+v", raw, tr)
		}
	}
}

func hasCredentials(r *http.Request) bool {
	return r.Header.Get("X-OpenDeezer-Token")+r.Header.Get("X-OpenDeezer-Account")+r.Header.Get("X-OpenDeezer-Session") != ""
}

func TestClientKeepsCredentialsToItself(t *testing.T) {
	var leaked atomic.Bool
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		leaked.Store(true)
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/whoami" {
			if hasCredentials(r) {
				t.Error("/whoami received credentials")
			}
			_, _ = io.WriteString(w, `{"name":"n"}`)
			return
		}
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "tok", "42")
	c.SetSession("sess", nil)
	if _, err := c.Whoami(); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Status(); err == nil {
		t.Error("a redirect must be an error")
	}
	if _, err := c.EventsTyped(t.Context()); err == nil {
		t.Error("a redirected event stream must be an error")
	}
	if leaked.Load() {
		t.Error("the client followed a redirect")
	}
}

// A host restart or 12 hours end a session. With the account id still accepted,
// the user must not notice.
func TestExpiredSessionFallsBackToAccount(t *testing.T) {
	s := New(Config{Addr: "127.0.0.1:0", SameAccountOnly: true}, func() State { return State{State: "playing"} },
		func() Account { return Account{UserID: "42"} },
		Commands{SetQueue: func(string, int) error { return nil }}, nil)
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c := NewClient("http://"+s.Addr(), "", "42")
	dropped := 0
	c.SetSession("stale", func() { dropped++ })
	// A request with a body has to be replayed whole.
	if _, err := c.SetQueue(`[{"id":"1"}]`, 0); err != nil {
		t.Fatalf("queue/set with a stale session: %v", err)
	}
	if _, err := c.Status(); err != nil {
		t.Fatal(err)
	}
	if dropped != 1 {
		t.Fatalf("onExpired ran %d times, want 1", dropped)
	}
}

func TestClientPairs(t *testing.T) {
	s := New(Config{Addr: "127.0.0.1:0", WebRemote: true}, func() State { return State{State: "playing"} },
		func() Account { return Account{UserID: "42"} }, Commands{}, nil)
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	code := s.EnablePairing()
	c := NewClient("http://"+s.Addr(), "", "")
	_, err := c.Status()
	if !errors.Is(err, ErrPairingRequired) || !c.NeedsPairing(err) {
		t.Fatalf("unpaired status: %v", err)
	}
	if _, err := c.Pair("wrong"); err == nil {
		t.Fatal("a wrong code must fail")
	}
	tok, err := c.Pair(" " + code + " ")
	if err != nil {
		t.Fatal(err)
	}
	c.SetSession(tok, nil)
	if _, err := c.Status(); err != nil {
		t.Fatalf("paired status: %v", err)
	}
	if _, err := c.Pair(code); err == nil {
		t.Fatal("the code is single-use")
	}
}

func TestPairingCodeFold(t *testing.T) {
	if got := pairingCode(" 12-34 56 "); got != "123456" {
		t.Fatalf("spaced code = %q", got)
	}
	if got := pairingCode("١٢٣٤٥٦"); got != "123456" {
		t.Fatalf("arabic-indic = %q", got)
	}
	if got := pairingCode("०९६६५४"); got != "096654" {
		t.Fatalf("devanagari = %q", got)
	}
	if got := pairingCode("１２３４５６７"); got != "1234567" {
		t.Fatalf("fullwidth = %q", got)
	}
	// Mathematical bold digits are five adjacent runs. The fifth of the first
	// run must stay 5, not walk into the run before it.
	if got := pairingCode(string(rune(0x1D7CE + 5))); got != "5" {
		t.Fatalf("mathematical bold = %q", got)
	}
	if got := pairingCode("no digits"); got != "" {
		t.Fatalf("letters = %q", got)
	}
}

func TestClientPairsOtherDigits(t *testing.T) {
	s := New(Config{Addr: "127.0.0.1:0", WebRemote: true}, func() State { return State{State: "playing"} },
		func() Account { return Account{UserID: "42"} }, Commands{}, nil)
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	code := s.EnablePairing()
	var arabic strings.Builder
	for _, r := range code {
		arabic.WriteRune('٠' + (r - '0'))
	}
	c := NewClient("http://"+s.Addr(), "", "")
	tok, err := c.Pair(arabic.String())
	if err != nil {
		t.Fatalf("arabic digits of %q: %v", code, err)
	}
	c.SetSession(tok, nil)
	if _, err := c.Status(); err != nil {
		t.Fatalf("paired status: %v", err)
	}
}

// Before 4.0 a host that wants pairing answered a plain "unauthorized".
func TestNeedsPairingWithOlderHost(t *testing.T) {
	mode := "session"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/whoami" {
			_, _ = io.WriteString(w, `{"auth":"`+mode+`"}`)
			return
		}
		http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "", "42")
	_, err := c.Status()
	if !c.NeedsPairing(err) {
		t.Fatalf("session host: %v", err)
	}
	mode = "token"
	if c.NeedsPairing(err) || c.NeedsPairing(nil) || c.NeedsPairing(errors.New("no route")) {
		t.Fatal("only a session host needs pairing")
	}
}
