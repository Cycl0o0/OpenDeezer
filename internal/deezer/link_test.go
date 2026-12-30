package deezer

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestParseLinkKindsAndLocale(t *testing.T) {
	cases := []struct {
		raw  string
		kind string
		id   string
	}{
		{"https://www.deezer.com/track/123", "track", "123"},
		{"https://deezer.com/en/album/44?utm=1#frag", "album", "44"},
		{"https://www.deezer.com/us/playlist/9/", "playlist", "9"},
		{"http://link.deezer.com/artist/7", "artist", "7"},
		{"https://www.deezer.com/fr/show/15", "show", "15"},
		{"https://www.deezer.com/podcast/15", "show", "15"},
		{"https://www.deezer.com/episode/-3", "episode", "-3"},
		{"deezer:track:88", "track", "88"},
		{"deezer://album/88", "album", "88"},
		{"www.deezer.com/track/5", "track", "5"},
	}
	for _, tc := range cases {
		got, err := ParseLink(tc.raw)
		if err != nil || got.Kind != tc.kind || got.ID != tc.id {
			t.Errorf("ParseLink(%q) = %+v %v, want %s %s", tc.raw, got, err, tc.kind, tc.id)
		}
		if ShareURL(got.Kind, got.ID) != "https://www.deezer.com/"+got.Kind+"/"+got.ID {
			t.Errorf("ShareURL(%s,%s) mismatch", got.Kind, got.ID)
		}
	}
}

func TestParseLinkRejects(t *testing.T) {
	if _, err := ParseLink("https://evil.example/track/1"); !errors.Is(err, ErrLinkBadHost) {
		t.Fatalf("foreign host: %v", err)
	}
	if _, err := ParseLink("https://deezer.com.evil.com/track/1"); !errors.Is(err, ErrLinkBadHost) {
		t.Fatalf("suffix trick: %v", err)
	}
	if _, err := ParseLink("https://a..b.deezer.com/track/1"); !errors.Is(err, ErrLinkBadHost) {
		t.Fatalf("dot dot: %v", err)
	}
	if _, err := ParseLink("https://notdeezer.com/track/1"); !errors.Is(err, ErrLinkBadHost) {
		t.Fatalf("notdeezer: %v", err)
	}
	if _, err := ParseLink("https://www.deezer.com/foo/1"); !errors.Is(err, ErrLinkUnsupported) {
		t.Fatalf("kind: %v", err)
	}
	if _, err := ParseLink("https://www.deezer.com/track/abc"); !errors.Is(err, ErrLinkNotFound) {
		t.Fatalf("id: %v", err)
	}
	if _, err := ParseLink("https://link.deezer.com/s/abc"); !errors.Is(err, ErrLinkNotFound) {
		t.Fatalf("short parse: %v", err)
	}
	if LooksLikeLink("notdeezer.com loves jazz") || LooksLikeLink("https://notdeezer.com/track/1") {
		t.Fatal("a title or a foreign host must not look like a link")
	}
	if !LooksLikeLink("https://www.deezer.com/track/1") || !LooksLikeLink("deezer:album:2") || !LooksLikeLink("https://link.deezer.com/s/abc") {
		t.Fatal("real links must look like links")
	}
	if ShareURL("nope", "1") != "" || ShareURL("track", "abc") != "" {
		t.Fatal("share URL must stay empty for a bad kind or id")
	}
}

func TestResolveShortLinkStaysOnDeezer(t *testing.T) {
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://www.deezer.com/en/track/42", http.StatusFound)
	}))
	defer good.Close()
	got, err := resolveLink(context.Background(), "https://link.deezer.com/s/abc", fetchServer(t, good))
	if err != nil || got.Kind != "track" || got.ID != "42" {
		t.Fatalf("short = %+v %v", got, err)
	}

	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://evil.example/track/1", http.StatusFound)
	}))
	defer bad.Close()
	_, err = resolveLink(context.Background(), "https://link.deezer.com/s/abc", fetchServer(t, bad))
	if !errors.Is(err, ErrLinkBadHost) {
		t.Fatalf("evil redirect: %v", err)
	}

	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://127.0.0.1/track/1", http.StatusFound)
	}))
	defer local.Close()
	_, err = resolveLink(context.Background(), "https://link.deezer.com/s/abc", fetchServer(t, local))
	if err == nil || LinkCode(err) != "not_found" {
		t.Fatalf("local redirect: %v", err)
	}
}

// fetchServer answers a classified short link from srv, and applies the same
// redirect policy a real resolve uses. The content host is never contacted.
func fetchServer(t *testing.T, srv *httptest.Server) func(context.Context, string) (*http.Response, error) {
	t.Helper()
	c := srv.Client()
	c.CheckRedirect = deezerRedirect
	return func(ctx context.Context, raw string) (*http.Response, error) {
		if _, err := classify(raw); err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/s/abc", nil)
		if err != nil {
			return nil, err
		}
		return c.Do(req)
	}
}
