package deezer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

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
	key, fetched, err := cachePlan(context.Background(), "dl1", fullPlan(srv.URL), mc)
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
	// A network restriction still permits a local pin. A miss must stop
	// before resolving a stream, even for an unauthenticated test client.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c := New("dummy")
	if _, fetched, err := c.CacheTrackContext(ctx, "dl1", mc); err != nil || fetched {
		t.Fatalf("local pin: %v %v", fetched, err)
	}
	if _, _, err := c.CacheTrackContext(ctx, "missing", mc); !errors.Is(err, context.Canceled) {
		t.Fatalf("blocked miss: %v", err)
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
			if _, _, err := cachePlan(context.Background(), "dl1", fullPlan(srv.URL), mc); err == nil {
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
		if _, _, err := cachePlan(context.Background(), "dl1", p, mc); !errors.Is(err, ErrNotCacheable) {
			t.Errorf("%s: err = %v, want ErrNotCacheable", name, err)
		}
	}
}

func TestCacheTrackContextCancellationCommitsNothing(t *testing.T) {
	t.Run("pre-cancelled skips network", func(t *testing.T) {
		c := New("dummy")
		c.http = &http.Client{Transport: rtFunc(func(r *http.Request) (*http.Response, error) {
			return nil, errors.New("unexpected network call from cancelled CacheTrackContext")
		})}
		mc := offlineCache(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, _, err := c.CacheTrackContext(ctx, "dl1", mc); !errors.Is(err, context.Canceled) {
			t.Fatalf("CacheTrackContext err = %v, want context.Canceled", err)
		}
	})

	t.Run("mid-stream cancel aborts without committing", func(t *testing.T) {
		started := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", "100000")
			_, _ = w.Write([]byte("partial-bytes"))
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			close(started)
			<-r.Context().Done()
		}))
		defer srv.Close()

		mc := offlineCache(t)
		ctx, cancel := context.WithCancel(context.Background())
		errCh := make(chan error, 1)
		go func() {
			_, _, err := cachePlan(ctx, "dl1", fullPlan(srv.URL), mc)
			errCh <- err
		}()
		<-started
		cancel()
		err := <-errCh
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cachePlan err = %v, want context.Canceled", err)
		}
		if n, b := mc.Stats(); n != 0 || b != 0 {
			t.Fatalf("cancelled download committed %d entries, %d bytes", n, b)
		}
		if _, ok := mc.GetMetaForTrack("dl1"); ok {
			t.Fatal("cancelled download committed metadata")
		}
	})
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

func TestOfflinePlanNeedsBodyAndMeta(t *testing.T) {
	mc := offlineCache(t)
	fill := func(key string) {
		t.Helper()
		if err := mc.Fill(key, strings.NewReader("ciphertext")); err != nil {
			t.Fatal(err)
		}
	}
	fill("1.FLAC")
	_ = mc.PutMeta("1.FLAC", mediacache.StreamMeta{Format: "FLAC", Encrypted: true, GainDB: -2, Title: "Song", Artist: "A, B", DurationMS: 201000})
	fill("2.MP3_128") // a body Deezer still has to resolve
	_ = mc.PutMeta("3.FLAC", mediacache.StreamMeta{Format: "FLAC", Encrypted: true})

	plan, ok := OfflinePlan("1", mc)
	if !ok || plan.CDNURL != "" || plan.TrackID != "1" || plan.Format != "FLAC" || !plan.Encrypted || plan.GainDB != -2 || plan.Refresh != nil {
		t.Fatalf("OfflinePlan(1) = %+v, %v", plan, ok)
	}
	for _, id := range []string{"2", "3", "", "9"} {
		if _, ok := OfflinePlan(id, mc); ok {
			t.Errorf("OfflinePlan(%q) must be false", id)
		}
	}
	if _, ok := OfflinePlan("1", nil); ok {
		t.Error("no cache, no plan")
	}

	got, ok := OfflineTrack("1", mc)
	if !ok || got.ID != "1" || got.Name != "Song" || got.ArtistLine() != "A, B" || got.DurationMS != 201000 {
		t.Fatalf("OfflineTrack(1) = %+v, %v", got, ok)
	}
	if _, ok := OfflineTrack("2", mc); ok {
		t.Error("OfflineTrack(2) must be false")
	}
	if ts := OfflineTracks(mc); len(ts) != 1 || ts[0].ID != "1" || ts[0].Name != "Song" {
		t.Fatalf("OfflineTracks = %+v", ts)
	}
	if OfflineTracks(nil) != nil {
		t.Error("OfflineTracks(nil) must be empty")
	}
}

func TestPlanMeta(t *testing.T) {
	full := &StreamPlan{CDNURL: "https://cdn/x", TrackID: "7", Format: "FLAC", GainDB: -5, Encrypted: true}
	m, ok := PlanMeta("7", full)
	if !ok || m.Format != "FLAC" || !m.Encrypted || m.GainDB != -5 || m.Preview {
		t.Fatalf("PlanMeta = %+v, %v", m, ok)
	}
	never := map[string]*StreamPlan{
		"nil plan":    nil,
		"from cache":  {TrackID: "7", Format: "FLAC", Encrypted: true},
		"preview":     {CDNURL: "u", TrackID: "7", Format: "MP3_128", Preview: true},
		"unencrypted": {CDNURL: "u", TrackID: "7", Format: "MP3_128"},
		"replacement": {CDNURL: "u", TrackID: "8", Format: "FLAC", Encrypted: true},
	}
	for name, plan := range never {
		if _, ok := PlanMeta("7", plan); ok {
			t.Errorf("%s must not be kept", name)
		}
	}
	if _, ok := PlanMeta("", full); ok {
		t.Error("an empty id must not be kept")
	}
}

// Without a session there is nobody to report a play as: no request at all.
func TestNowPlayingWithoutSessionAsksNothing(t *testing.T) {
	c := New("arl")
	c.SetTransport(rtFunc(func(r *http.Request) (*http.Response, error) {
		t.Errorf("unexpected request to %s", r.URL)
		return nil, errors.New("no network")
	}))
	if err := c.NowPlaying("42"); err != nil {
		t.Fatalf("NowPlaying = %v", err)
	}
}

func TestCachePlanCancellationAbortsPartialFile(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "128")
		_, _ = w.Write([]byte("part"))
		w.(http.Flusher).Flush()
		close(started)
		// Keep the response open. Only client cancellation should end the read.
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release)
	mc := offlineCache(t)
	done := make(chan error, 1)
	go func() {
		_, _, err := cachePlan(ctx, "dl1", fullPlan(srv.URL), mc)
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("request did not start")
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled save succeeded")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("media request ignored cancellation")
	}
	if rc, _, ok := mc.Get("dl1.MP3_128"); ok {
		rc.Close()
		t.Fatal("partial file committed")
	}
	if _, ok := mc.GetMetaForTrack("dl1"); ok {
		t.Fatal("partial metadata committed")
	}
}
