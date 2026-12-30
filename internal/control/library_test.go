package control

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
)

type shelfTransport func(*http.Request) (*http.Response, error)

func (f shelfTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func shelfClient(t *testing.T, answer func(string, string) string) *deezer.Client {
	t.Helper()
	c := deezer.New("fixture")
	c.SetTransport(shelfTransport(func(r *http.Request) (*http.Response, error) {
		method := r.URL.Query().Get("method")
		h := make(http.Header)
		var body string
		if method == "deezer.getUserData" {
			h.Add("Set-Cookie", "sid=fixture; Path=/")
			body = `{"error":{},"results":{"checkForm":"test-only","USER":{"USER_ID":"42","OPTIONS":{"license_token":"private-value"}}}}`
		} else {
			raw, err := io.ReadAll(r.Body)
			if err != nil {
				return nil, err
			}
			body = answer(method, string(raw))
		}
		return &http.Response{StatusCode: 200, Header: h, Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
	if err := c.Login(); err != nil {
		t.Fatal(err)
	}
	return c
}

func shelfSession(t *testing.T, s *Server, h http.Handler) string {
	t.Helper()
	r := playerRequest("POST", "/pair")
	r.Body = io.NopCloser(strings.NewReader(fmt.Sprintf(`{"code":%q}`, s.EnableConnectPairing())))
	w := servePlayer(h, r)
	var g struct{ Token string }
	if json.Unmarshal(w.Body.Bytes(), &g) != nil || g.Token == "" {
		t.Fatalf("pair: %d", w.Code)
	}
	return g.Token
}

func TestLibraryScopeAndWire(t *testing.T) {
	for _, scope := range []Scope{0, QueueRead | QueueWrite | History | Equalizer, Library} {
		s, h := protected(t, scope)
		calls := 0
		s.client = shelfClient(t, func(method, body string) string {
			calls++
			if method == "favorite_song.getList" {
				return `{"error":[],"results":{"data":[{"SNG_ID":"7","SNG_TITLE":"Liked","TRACK_TOKEN":"hidden-token"}]}}`
			}
			var q struct {
				Tab    string
				UserID json.Number `json:"user_id"`
			}
			if method != "deezer.pageProfile" || json.Unmarshal([]byte(body), &q) != nil || q.UserID.String() != "42" {
				t.Fatalf("unexpected call %s %s", method, body)
			}
			row := map[string]string{"albums": `{"ALB_ID":"11","ALB_TITLE":"Saved"}`, "artists": `{"ART_ID":"9","ART_NAME":"Followed"}`, "playlists": `{"PLAYLIST_ID":"6","TITLE":"Shared","PARENT_USER_ID":"7"}`}[q.Tab]
			return fmt.Sprintf(`{"error":[],"results":{"TAB":{%q:{"data":[%s]}}}}`, q.Tab, row)
		})
		token := shelfSession(t, s, h)
		for _, path := range append(libraryPaths[:], "/playlists") {
			req := playerRequest("GET", path)
			req.Header.Set("X-OpenDeezer-Session", token)
			w := servePlayer(h, req)
			if scope&Library == 0 {
				if w.Code != 403 || calls != 0 {
					t.Fatalf("scope %d: %s read through: %d", scope, path, w.Code)
				}
				continue
			}
			if w.Code != 200 || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
				t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
			}
			var reply map[string][]map[string]any
			key := strings.TrimPrefix(path, "/library/")
			if path == "/playlists" {
				key = "playlists"
			}
			if json.Unmarshal(w.Body.Bytes(), &reply) != nil || len(reply) != 1 || len(reply[key]) != 1 || strings.Contains(w.Body.String(), "hidden-token") || strings.Contains(w.Body.String(), "private-value") {
				t.Fatalf("unexpected %s: %s", path, w.Body.String())
			}
			if path == "/playlists" && reply[key][0]["ID"] != "6" || path != "/playlists" && reply[key][0]["id"] == nil {
				t.Fatalf("bad wire %s", w.Body.String())
			}
			req = playerRequest("POST", path)
			req.Header.Set("X-OpenDeezer-Session", token)
			if w := servePlayer(h, req); w.Code != 405 {
				t.Errorf("write on %s: %d", path, w.Code)
			}
		}
		if scope == Library && calls != 5 {
			t.Fatalf("%d calls", calls)
		}
	}
}

func TestLibraryDiscardsRevokedResponse(t *testing.T) {
	for _, mode := range []string{"grant", "listener", "peer"} {
		t.Run(mode, func(t *testing.T) {
			s, h := protected(t, Library)
			var token string
			s.client = shelfClient(t, func(method, body string) string {
				switch mode {
				case "grant":
					s.RevokeSession(token)
				case "listener":
					if err := s.client.SetProfileID("83"); err != nil {
						t.Fatal(err)
					}
				case "peer":
					s.secure.Admit = func(context.Context, string) (string, error) { return "other", nil }
				}
				return `{"error":[],"results":{"TAB":{"albums":{"data":[{"ALB_ID":"11","ALB_TITLE":"PRIVATE"}]}}}}`
			})
			token = shelfSession(t, s, h)
			r := playerRequest("GET", "/library/albums")
			r.Header.Set("X-OpenDeezer-Session", token)
			w := servePlayer(h, r)
			if w.Code != 401 || strings.Contains(w.Body.String(), "PRIVATE") {
				t.Fatalf("leaked read %d %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestRefusedShelfNeverFallsBackToAmbientCredentials(t *testing.T) {
	calls := 0
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("X-OpenDeezer-Session") == "" {
			t.Error("replayed private shelf")
			return
		}
		w.WriteHeader(401)
	}))
	defer h.Close()
	for _, path := range append(libraryPaths[:], "/playlists") {
		c := NewClient(h.URL, "ambient", "42")
		c.SetSession("expired", nil)
		if _, err := c.raw("GET", path); err == nil {
			t.Fatal("refusal succeeded")
		}
	}
	if calls != 5 {
		t.Fatal(calls)
	}
}

func TestLibraryBrowserVisibilityAndRoutePolicy(t *testing.T) {
	for _, scopes := range []Scope{0, Library} {
		s, h := protected(t, scopes)
		page := servePlayer(h, playerRequest(http.MethodGet, "/remote"))
		if page.Code != 200 || !strings.Contains(page.Body.String(), fmt.Sprintf(`data-library="%t"`, scopes == Library)) {
			t.Fatal("incorrect library visibility")
		}
		for _, route := range libraryPaths {
			unauth := servePlayer(h, playerRequest("GET", route))
			if scopes == Library && unauth.Code != 401 || scopes == 0 && unauth.Code != 403 {
				t.Fatalf("anonymous %s: %d", route, unauth.Code)
			}
		}
		for _, path := range []string{"/library", "/library/unknown", "/library/albums/add", "/library/likes", "/library/albums/", "/library/../search"} {
			if s.secure.allows(path) {
				t.Fatalf("unexpected grant %s", path)
			}
		}
	}
}

func TestUnavailableShelfDoesNotDiscloseProviderErrors(t *testing.T) {
	s, h := protected(t, Library)
	s.client = shelfClient(t, func(method, body string) string { return `{"error":{"bad":"private provider message"},"results":{}}` })
	token := shelfSession(t, s, h)
	req := playerRequest("GET", "/library/artists")
	req.Header.Set("X-OpenDeezer-Session", token)
	w := servePlayer(h, req)
	if w.Code != 502 || strings.Contains(w.Body.String(), "private provider") || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
		t.Fatalf("%d: %s", w.Code, w.Body.String())
	}
}

func TestLibraryRefusalPersistsAcrossTabs(t *testing.T) {
	var calls int
	c := NewClient("http://localhost:7654", "ambient", "42")
	c.http.Transport = shelfTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Header.Get("X-OpenDeezer-Session") == "" {
			t.Error("private shelf sent with ambient credentials")
		}
		return &http.Response{StatusCode: 401, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	c.SetSession("expired", nil)
	if _, err := c.FavoriteAlbums(); err != ErrPairingRequired {
		t.Fatal(err)
	}
	if _, err := c.LibraryPlaylists(); err != ErrPairingRequired || calls != 1 {
		t.Fatalf("follow-up shelf: %d calls, %v", calls, err)
	}
	c.SetSession("fresh", nil)
	if _, err := c.FavoriteArtists(); err != ErrPairingRequired || calls != 2 {
		t.Fatalf("new grant never reached player: %v", err)
	}
}

func TestLibraryDropsResponseIfGrantReplaced(t *testing.T) {
	c := NewClient("http://localhost:7654", "", "")
	c.SetSession("first", nil)
	c.http.Transport = shelfTransport(func(r *http.Request) (*http.Response, error) {
		c.SetSession("second", nil)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"tracks":[{"id":"7"}]}`))}, nil
	})
	if b, err := c.FavoriteTracks(); b != nil || err != ErrPairingRequired {
		t.Fatalf("released previous grant's data: %v", err)
	}
	if c.currentSession() != "second" {
		t.Fatal("discarded newer grant")
	}
}
