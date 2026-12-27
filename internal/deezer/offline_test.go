package deezer

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/mediacache"
)

func offlineCache(t *testing.T) *mediacache.Cache {
	t.Helper()
	mc, err := mediacache.New(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	return mc
}

func fullPlan(url string) *StreamPlan {
	return &StreamPlan{CDNURL: url, TrackID: "dl1", Format: "MP3_128", GainDB: -4, Encrypted: true}
}

func TestCachePlanStoresBodyAndMeta(t *testing.T) {
	want := []byte("ciphertext-bytes-0123456789")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(want) }))
	defer srv.Close()
	mc := offlineCache(t)
	key, fetched, err := cachePlan("dl1", fullPlan(srv.URL), mc)
	if err != nil || !fetched || key != "dl1.MP3_128" {
		t.Fatalf("cachePlan = %q, %v, %v", key, fetched, err)
	}
	rc, _, ok := mc.Get(key)
	if !ok {
		t.Fatal("body missing from the cache")
	}
	got, _ := io.ReadAll(rc)
	_ = rc.Close()
	if !bytes.Equal(got, want) {
		t.Fatalf("cached body = %q", got)
	}
	// The second call must not need the network or a session.
	if _, fetched, err := New("dummy").CacheTrack("dl1", mc); err != nil || fetched {
		t.Fatalf("second CacheTrack: fetched=%v err=%v", fetched, err)
	}
}

// A torn download used to be committed as a complete track, which then played
// short from the cache for good.
func TestCachePlanCommitsNothingOnFailure(t *testing.T) {
	cases := map[string]http.HandlerFunc{
		"connection cut": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "1000")
			_, _ = w.Write([]byte("only a part"))
		},
		"partial content": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write([]byte("only a part"))
		},
		"empty body": func(http.ResponseWriter, *http.Request) {},
		"larger than the cache": func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write(make([]byte, 1<<20+1))
		},
	}
	for name, h := range cases {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(h)
			defer srv.Close()
			mc := offlineCache(t)
			if _, _, err := cachePlan("dl1", fullPlan(srv.URL), mc); err == nil {
				t.Fatal("want an error")
			}
			if n, b := mc.Stats(); n != 0 || b != 0 {
				t.Fatalf("cache holds %d entries, %d bytes", n, b)
			}
			if _, ok := mc.GetMetaForTrack("dl1"); ok {
				t.Fatal("metadata stored for a failed download")
			}
		})
	}
}

func TestCachePlanRefusesWhatCannotPlayOffline(t *testing.T) {
	mc := offlineCache(t)
	preview, plain, replaced := fullPlan("http://127.0.0.1:1"), fullPlan("http://127.0.0.1:1"), fullPlan("http://127.0.0.1:1")
	preview.Preview = true
	plain.Encrypted = false
	replaced.TrackID = "other"
	for name, p := range map[string]*StreamPlan{"preview": preview, "plain": plain, "replaced": replaced} {
		if _, _, err := cachePlan("dl1", p, mc); !errors.Is(err, ErrNotCacheable) {
			t.Errorf("%s: err = %v, want ErrNotCacheable", name, err)
		}
	}
}

func TestRestIDsStayInTheirPathSegment(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.EscapedPath())
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer srv.Close()
	c := New("dummy")
	c.restURLOverride = srv.URL
	c.http = srv.Client()
	const evil = "../user/me?x=#"
	_, _ = c.AlbumTracks(evil)
	_, _ = c.ArtistTop(evil)
	_, _ = c.Charts(evil)
	_, _ = c.EpisodeMeta(evil)
	_, _ = c.PodcastEpisodes(evil)
	if len(paths) != 5 {
		t.Fatalf("saw %d requests, want 5: %v", len(paths), paths)
	}
	for _, p := range paths {
		if !strings.Contains(p, "..%2Fuser%2Fme%3Fx=%23") {
			t.Errorf("id not escaped in %q", p)
		}
	}
}

func TestMediaURLBodyIsValidJSON(t *testing.T) {
	const license, token = `lic"ense`, `tok\"en`
	c := New("dummy")
	var body []byte
	c.http = &http.Client{Transport: rtFunc(func(r *http.Request) (*http.Response, error) {
		body, _ = io.ReadAll(r.Body)
		return jsonResponse([]byte(`{"data":[]}`)), nil
	})}
	_, _, _, _ = c.getMediaURL(license, token, `{"cipher":"BF_CBC_STRIPE","format":"FLAC"}`)
	var got struct {
		License string `json:"license_token"`
		Media   []struct {
			Type    string              `json:"type"`
			Formats []map[string]string `json:"formats"`
		} `json:"media"`
		Tokens []string `json:"track_tokens"`
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("body %s: %v", body, err)
	}
	if got.License != license || len(got.Tokens) != 1 || got.Tokens[0] != token ||
		len(got.Media) != 1 || got.Media[0].Type != "FULL" || got.Media[0].Formats[0]["format"] != "FLAC" {
		t.Fatalf("unexpected body: %s", body)
	}
}

// The gw requests carry the ARL cookie: a redirect may not downgrade or go local.
func TestDeezerRedirectsStayPublicHTTPS(t *testing.T) {
	c := New("dummy")
	for u, allowed := range map[string]bool{
		"https://www.deezer.com/x": true, "http://www.deezer.com/x": false,
		"https://127.0.0.1/x": false, "https://192.168.1.1/x": false, "https://169.254.169.254/x": false,
	} {
		req, _ := http.NewRequest(http.MethodGet, u, nil)
		if err := c.http.CheckRedirect(req, nil); (err == nil) != allowed {
			t.Errorf("redirect to %s: err = %v, allowed = %v", u, err, allowed)
		}
	}
}

// Download and artwork transfers must not redirect onto loopback, LAN, or metadata hosts.
func TestDownloadClientRedirectsStayPublic(t *testing.T) {
	if downloadClient.CheckRedirect == nil {
		t.Fatal("downloadClient.CheckRedirect must be set")
	}
	for u, allowed := range map[string]bool{
		"https://cdn.example.com/a.mp3": true,
		"http://cdn.example.com/a.mp3":  true,
		"http://127.0.0.1:7654/status":  false,
		"http://169.254.169.254/latest": false,
		"https://192.168.1.10/a":        false,
		"file:///etc/passwd":            false,
	} {
		req, _ := http.NewRequest(http.MethodGet, u, nil)
		if err := downloadClient.CheckRedirect(req, nil); (err == nil) != allowed {
			t.Errorf("download redirect to %s: err = %v, allowed = %v", u, err, allowed)
		}
	}
}
