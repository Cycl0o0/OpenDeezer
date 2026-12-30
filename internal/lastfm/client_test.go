package lastfm

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// fakeAPI serves handler as the Last.fm API root and returns a client for it.
func fakeAPI(t *testing.T, handler func(w http.ResponseWriter, form url.Values)) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if r.URL.RawQuery != "" {
			t.Errorf("parameters leaked into the URL: %q", r.URL.RawQuery)
		}
		if ua := r.Header.Get("User-Agent"); !strings.HasPrefix(ua, "OpenDeezer/") {
			t.Errorf("User-Agent = %q", ua)
		}
		if err := r.ParseForm(); err != nil {
			t.Errorf("ParseForm: %v", err)
		}
		handler(w, r.PostForm)
	}))
	t.Cleanup(srv.Close)
	return &Client{APIKey: "KEY", Secret: "SECRET", BaseURL: srv.URL}
}

func TestSign(t *testing.T) {
	form := url.Values{
		"method":       {"track.scrobble"},
		"api_key":      {"KEY"},
		"sk":           {"SK"},
		"artist[0]":    {"Daft Punk"},
		"artist[10]":   {"Z"},
		"track[0]":     {"Aerodynamic (Live) é&="},
		"timestamp[0]": {"1700000000"},
		"format":       {"json"}, // never signed
		"callback":     {"x"},    // never signed
	}
	// md5 of the parameters in name order, name then value, then the secret:
	// api_keyKEYartist[0]Daft Punkartist[10]Zmethodtrack.scrobbleskSK
	// timestamp[0]1700000000track[0]Aerodynamic (Live) é&=SECRET
	const want = "209f3faabfe472e8392aaa27d7d28363"
	if got := sign(form, "SECRET"); got != want {
		t.Fatalf("sign = %s, want %s", got, want)
	}
}

func TestScrobbleRequest(t *testing.T) {
	var got url.Values
	c := fakeAPI(t, func(w http.ResponseWriter, form url.Values) {
		got = form
		_, _ = w.Write([]byte(`{"scrobbles":{"@attr":{"accepted":1,"ignored":"1"},"scrobble":[]}}`))
	})
	batch := []Scrobble{
		{Artist: "Air", Track: "La femme d'argent", Album: "Moon Safari", Timestamp: 1700000000, DurationSec: 430},
		{Artist: "Air", Track: "Sexy Boy", Timestamp: 1700000430},
	}
	res, err := c.Scrobble(context.Background(), "SK", batch)
	if err != nil {
		t.Fatal(err)
	}
	if res != (Result{Accepted: 1, Ignored: 1}) {
		t.Fatalf("result = %+v", res)
	}
	want := map[string]string{
		"method": "track.scrobble", "api_key": "KEY", "sk": "SK", "format": "json",
		"artist[0]": "Air", "track[0]": "La femme d'argent", "album[0]": "Moon Safari",
		"timestamp[0]": "1700000000", "duration[0]": "430",
		"artist[1]": "Air", "track[1]": "Sexy Boy", "timestamp[1]": "1700000430",
	}
	for k, v := range want {
		if got.Get(k) != v {
			t.Errorf("%s = %q, want %q", k, got.Get(k), v)
		}
	}
	// Unknown album and length are left out, not sent empty.
	for _, k := range []string{"album[1]", "duration[1]"} {
		if got.Has(k) {
			t.Errorf("%s was sent", k)
		}
	}
	// Only what Last.fm needs: nothing beyond the fields above and the signature.
	if len(got) != len(want)+1 {
		t.Errorf("sent %d fields, want %d: %v", len(got), len(want)+1, got)
	}
	sig := got.Get("api_sig")
	got.Del("api_sig")
	if sig == "" || sig != sign(got, "SECRET") {
		t.Errorf("api_sig = %q does not match the request", sig)
	}
}

func TestScrobbleBatchBounds(t *testing.T) {
	c := fakeAPI(t, func(http.ResponseWriter, url.Values) { t.Error("request sent for an invalid batch") })
	for _, n := range []int{0, MaxBatch + 1} {
		if _, err := c.Scrobble(context.Background(), "SK", make([]Scrobble, n)); err == nil {
			t.Errorf("a batch of %d was accepted", n)
		}
	}
}

func TestNoAPIKeySendsNothing(t *testing.T) {
	c := fakeAPI(t, func(http.ResponseWriter, url.Values) { t.Error("request sent without an API key") })
	for _, bad := range []Client{{BaseURL: c.BaseURL}, {APIKey: "KEY", BaseURL: c.BaseURL}, {Secret: "SECRET", BaseURL: c.BaseURL}} {
		if _, err := bad.AuthToken(context.Background()); !errors.Is(err, ErrNoAPIKey) {
			t.Errorf("AuthToken with %+v: %v, want ErrNoAPIKey", bad, err)
		}
	}
}

func TestDesktopLogin(t *testing.T) {
	approved := false
	c := fakeAPI(t, func(w http.ResponseWriter, form url.Values) {
		switch form.Get("method") {
		case "auth.getToken":
			_, _ = w.Write([]byte(`{"token":"TOKEN"}`))
		case "auth.getSession":
			if form.Get("token") != "TOKEN" {
				t.Errorf("token = %q", form.Get("token"))
			}
			if !approved {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":14,"message":"This token has not been authorized"}`))
				return
			}
			_, _ = w.Write([]byte(`{"session":{"subscriber":0,"name":"listener","key":"SESSIONKEY"}}`))
		default:
			t.Errorf("unexpected method %q", form.Get("method"))
		}
	})
	ctx := context.Background()
	token, err := c.AuthToken(ctx)
	if err != nil || token != "TOKEN" {
		t.Fatalf("AuthToken = %q, %v", token, err)
	}
	if got, want := c.AuthURL(token), "https://www.last.fm/api/auth/?api_key=KEY&token=TOKEN"; got != want {
		t.Fatalf("AuthURL = %q, want %q", got, want)
	}
	if strings.Contains(c.AuthURL(token), "SECRET") {
		t.Fatal("the shared secret is in the login URL")
	}
	if _, err := c.Session(ctx, token); !TokenNotApproved(err) {
		t.Fatalf("Session before approval: %v, want TokenNotApproved", err)
	}
	approved = true
	sess, err := c.Session(ctx, token)
	if err != nil || sess != (Session{Name: "listener", Key: "SESSIONKEY"}) {
		t.Fatalf("Session = %+v, %v", sess, err)
	}
}

func TestErrorClassification(t *testing.T) {
	cases := []struct {
		name      string
		status    int
		body      string
		retryable bool
		rejected  bool
	}{
		{"invalid session", 403, `{"error":9,"message":"Invalid session key"}`, false, true},
		{"auth failed", 403, `{"error":4,"message":"Authentication failed"}`, false, true},
		{"invalid api key", 403, `{"error":10,"message":"Invalid API key"}`, false, true},
		{"bad signature", 403, `{"error":13,"message":"Invalid method signature"}`, false, true},
		{"suspended key", 403, `{"error":26,"message":"Suspended API key"}`, false, true},
		{"service offline", 503, `{"error":11,"message":"Service Offline"}`, true, false},
		{"temporary", 200, `{"error":16,"message":"Temporarily unavailable"}`, true, false},
		{"rate limit", 429, `{"error":29,"message":"Rate limit exceeded"}`, true, false},
		{"operation failed", 500, `{"error":8,"message":"Operation failed"}`, true, false},
		{"invalid parameters", 400, `{"error":6,"message":"Invalid parameters"}`, false, false},
		{"gateway page", 502, `<html>Bad Gateway</html>`, true, false},
		{"proxy page", 403, `<html>Blocked</html>`, true, false},
		{"plain 404", 404, `not found`, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := fakeAPI(t, func(w http.ResponseWriter, _ url.Values) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			})
			_, err := c.Scrobble(context.Background(), "SK", []Scrobble{{Artist: "a", Track: "t", Timestamp: 1}})
			if err == nil {
				t.Fatal("no error")
			}
			if Retryable(err) != tc.retryable || CredentialsRejected(err) != tc.rejected {
				t.Fatalf("%v: retryable=%v rejected=%v, want %v %v",
					err, Retryable(err), CredentialsRejected(err), tc.retryable, tc.rejected)
			}
		})
	}
}

// With no network the failure is retryable, and the error never names the
// session key or the secret.
func TestTransportFailure(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close() // nothing listens there any more
	c := &Client{APIKey: "KEY", Secret: "SECRET", BaseURL: srv.URL}
	_, err := c.Scrobble(context.Background(), "SESSIONKEY", []Scrobble{{Artist: "a", Track: "t", Timestamp: 1}})
	if err == nil || !Retryable(err) || CredentialsRejected(err) {
		t.Fatalf("err = %v, want a retryable transport error", err)
	}
	for _, secret := range []string{"SESSIONKEY", "SECRET"} {
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("error leaks %s: %v", secret, err)
		}
	}
	if Retryable(nil) {
		t.Fatal("Retryable(nil)")
	}
}

func TestUnreadableResponse(t *testing.T) {
	c := fakeAPI(t, func(w http.ResponseWriter, _ url.Values) { _, _ = w.Write([]byte(`<html>`)) })
	if _, err := c.AuthToken(context.Background()); err == nil {
		t.Fatal("an HTML body with status 200 was taken as success")
	}
}

func TestUnacknowledgedScrobblesAreRetried(t *testing.T) {
	dst := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("followed a redirect with a signed request")
	}))
	defer dst.Close()
	for _, status := range []int{200, 307, 308} {
		c := fakeAPI(t, func(w http.ResponseWriter, _ url.Values) {
			w.Header().Set("Location", dst.URL)
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{}`))
		})
		_, err := c.Scrobble(context.Background(), "SK", []Scrobble{{Track: "test"}})
		if !Retryable(err) {
			t.Errorf("HTTP %d: want retry, got %v", status, err)
		}
	}
}
