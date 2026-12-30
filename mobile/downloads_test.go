package odmobile

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/mediacache"
)

func fakePremiumDownloadClient(t *testing.T, rootID, cdnURL string) *deezer.Client {
	t.Helper()
	sidUser := map[string]string{}
	c := deezer.New("arl-" + rootID)
	c.SetTransport(mobileRTFunc(func(r *http.Request) (*http.Response, error) {
		var body []byte
		if r.Body != nil {
			body, _ = io.ReadAll(r.Body)
		}
		sid := ""
		for _, part := range strings.Split(r.Header.Get("Cookie"), "; ") {
			if v, ok := strings.CutPrefix(part, "sid="); ok {
				sid = v
			}
		}
		h := make(http.Header)
		h.Set("Content-Type", "application/json")
		q := r.URL.RawQuery
		switch {
		case strings.Contains(q, "method=deezer.getUserData"):
			if sid == "" {
				sid = "dl" + rootID
				sidUser[sid] = rootID
				h.Add("Set-Cookie", "sid="+sid+"; Path=/")
			}
			uid := sidUser[sid]
			return &http.Response{
				StatusCode: 200, Status: "200 OK", Header: h,
				Body: io.NopCloser(strings.NewReader(`{"error":{},"results":{"checkForm":"tok-` + uid +
					`","USER":{"USER_ID":"` + uid + `","BLOG_NAME":"M` + uid +
					`","OPTIONS":{"license_token":"lic","web_hq":true}}}}`)),
			}, nil
		case strings.Contains(q, "method=playlist.getSongs"):
			return &http.Response{
				StatusCode: 200, Status: "200 OK", Header: h,
				Body: io.NopCloser(strings.NewReader(`{"error":{},"results":{"data":[` +
					`{"SNG_ID":"101","SNG_TITLE":"One","ART_NAME":"Band","ALB_TITLE":"LP","DURATION":"180","TRACK_TOKEN":"tt101"}` +
					`]}}`)),
			}, nil
		case strings.Contains(q, "method=song.getData"):
			return &http.Response{
				StatusCode: 200, Status: "200 OK", Header: h,
				Body: io.NopCloser(strings.NewReader(`{"error":{},"results":` +
					`{"SNG_ID":"101","SNG_TITLE":"One","ART_NAME":"Band","ALB_TITLE":"LP","DURATION":"180","TRACK_TOKEN":"tt101"}}`)),
			}, nil
		case strings.Contains(r.URL.Host, "media.deezer.com"):
			return &http.Response{
				StatusCode: 200, Status: "200 OK", Header: h,
				Body: io.NopCloser(strings.NewReader(`{"data":[{"media":[{"media_type":"FULL","cipher":{"type":"BF_CBC_STRIPE"},"format":"MP3_128","sources":[{"url":"` + cdnURL + `","provider":"ak"}]}]}]}`)),
			}, nil
		case strings.Contains(q, "method=user.loginMulti"):
			var in struct {
				AccountID json.Number `json:"account_id"`
			}
			_ = json.Unmarshal(body, &in)
			sidUser[sid] = in.AccountID.String()
			return &http.Response{
				StatusCode: 200, Status: "200 OK", Header: h,
				Body: io.NopCloser(strings.NewReader(`{"error":[],"results":true}`)),
			}, nil
		default:
			return &http.Response{
				StatusCode: 200, Status: "200 OK", Header: h,
				Body: io.NopCloser(strings.NewReader(`{"error":{},"results":{}}`)),
			}, nil
		}
	}))
	if err := c.Login(); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestLogoutCancelsInFlightPlaylistDownload(t *testing.T) {
	config.SetBaseDir(filepath.Join(t.TempDir(), "opendeezer"))
	t.Cleanup(func() { config.SetBaseDir("") })

	started := make(chan struct{})
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100000")
		_, _ = w.Write([]byte("partial-encrypted-audio"))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		select {
		case <-started:
		default:
			close(started)
		}
		<-r.Context().Done()
	}))
	defer cdn.Close()

	c := fakePremiumDownloadClient(t, "700", cdn.URL)
	oldC := curClient()
	setClient(c)
	t.Cleanup(func() {
		setClient(oldC)
		resetEngineQueue()
		setCurrentTrack(deezer.Track{})
	})

	outDir := t.TempDir()
	resCh := make(chan string, 1)
	go func() {
		resCh <- DownloadPlaylistTo("999", outDir)
	}()

	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("playlist download never reached CDN")
	}

	Logout()

	var raw string
	select {
	case raw = <-resCh:
	case <-time.After(3 * time.Second):
		t.Fatal("DownloadPlaylistTo did not abort after Logout")
	}

	var summary struct {
		Saved  int      `json:"saved"`
		Failed int      `json:"failed"`
		Paths  []string `json:"paths"`
		Error  string   `json:"error"`
	}
	if err := json.Unmarshal([]byte(raw), &summary); err != nil {
		t.Fatalf("bad batch json %s: %v", raw, err)
	}
	if summary.Saved != 0 || len(summary.Paths) != 0 {
		t.Fatalf("cancelled download saved tracks: %+v", summary)
	}
	if !strings.Contains(summary.Error, context.Canceled.Error()) {
		t.Fatalf("summary error = %q, want context canceled", summary.Error)
	}
	entries, err := os.ReadDir(outDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("cancelled download left files in %s: %v", outDir, entries)
	}
	if gotC, gotCtx := downloadSession(); gotC != nil || gotCtx != nil {
		t.Fatalf("downloadSession after Logout = (%v, %v), want (nil, nil)", gotC, gotCtx)
	}
}

func TestLogoutCancelsOfflineDownloadWithoutRecordingCacheError(t *testing.T) {
	config.SetBaseDir(filepath.Join(t.TempDir(), "opendeezer"))
	t.Cleanup(func() { config.SetBaseDir("") })

	started := make(chan struct{})
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100000")
		_, _ = w.Write([]byte("partial-ciphertext"))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		select {
		case <-started:
		default:
			close(started)
		}
		<-r.Context().Done()
	}))
	defer cdn.Close()

	mc, err := mediacache.New(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	c := fakePremiumDownloadClient(t, "701", cdn.URL)
	oldC := curClient()
	setClient(c)
	mu.Lock()
	oldMC := mediaCache
	mediaCache = mc
	mu.Unlock()
	noteCacheError(nil)
	t.Cleanup(func() {
		setClient(oldC)
		mu.Lock()
		mediaCache = oldMC
		mu.Unlock()
		noteCacheError(nil)
		resetEngineQueue()
		setCurrentTrack(deezer.Track{})
	})

	resCh := make(chan string, 1)
	go func() {
		resCh <- DownloadForOffline("101")
	}()

	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("DownloadForOffline never reached CDN")
	}

	Logout()

	var raw string
	select {
	case raw = <-resCh:
	case <-time.After(3 * time.Second):
		t.Fatal("DownloadForOffline did not abort after Logout")
	}
	if !strings.Contains(raw, context.Canceled.Error()) {
		t.Fatalf("DownloadForOffline reply = %s, want context canceled", raw)
	}
	if n, b := mc.Stats(); n != 0 || b != 0 {
		t.Fatalf("cancelled offline download left %d entries (%d bytes)", n, b)
	}
	if got := lastCacheError(); got != "" {
		t.Fatalf("logout cancellation polluted lastCacheError = %q", got)
	}
}

func TestSwitchProfileCancelsOutgoingDownloads(t *testing.T) {
	config.SetBaseDir(filepath.Join(t.TempDir(), "opendeezer"))
	t.Cleanup(func() { config.SetBaseDir("") })

	c := fakeMobileClient(t, "702")
	oldC := curClient()
	setClient(c)
	t.Cleanup(func() {
		setClient(oldC)
		resetEngineQueue()
		setCurrentTrack(deezer.Track{})
	})

	_, ctxBefore := downloadSession()
	if ctxBefore == nil || ctxBefore.Err() != nil {
		t.Fatalf("expected active download context before switch, got %v", ctxBefore)
	}
	// Switching to the already-active profile must keep active downloads alive.
	if rc := SwitchProfile("702"); rc != 1 {
		t.Fatalf("SwitchProfile(702) = %d, want 1", rc)
	}
	if ctxBefore.Err() != nil {
		t.Fatalf("same-profile switch cancelled active downloads: %v", ctxBefore.Err())
	}
	if rc := SwitchProfile("7021"); rc != 1 {
		t.Fatalf("SwitchProfile(7021) = %d, want 1", rc)
	}
	if ctxBefore.Err() != context.Canceled {
		t.Fatalf("outgoing profile download ctx err = %v, want context.Canceled", ctxBefore.Err())
	}
	_, ctxAfter := downloadSession()
	if ctxAfter == nil || ctxAfter.Err() != nil {
		t.Fatalf("expected fresh download context after switch, got %v", ctxAfter)
	}
}
