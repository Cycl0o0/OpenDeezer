package odmobile

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/audio"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	odlog "github.com/Cycl0o0/OpenDeezer/v4/internal/log"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/mediacache"
)

// fakeStreamClient is a logged-in client whose every track resolves to a full
// encrypted MP3_320 stream at cdnURL. Track "404" has no full stream, only a
// 30-second preview; track "410" has nothing at all.
func fakeStreamClient(t *testing.T, cdnURL string) *deezer.Client {
	t.Helper()
	c := deezer.New("arl-stream")
	reply := func(body string) (*http.Response, error) {
		h := make(http.Header)
		h.Set("Content-Type", "application/json")
		return &http.Response{StatusCode: 200, Status: "200 OK", Header: h, Body: io.NopCloser(strings.NewReader(body))}, nil
	}
	c.SetTransport(mobileRTFunc(func(r *http.Request) (*http.Response, error) {
		var body []byte
		if r.Body != nil {
			body, _ = io.ReadAll(r.Body)
		}
		q := r.URL.RawQuery
		switch {
		case strings.Contains(q, "method=deezer.getUserData"):
			return reply(`{"error":{},"results":{"checkForm":"tok","USER":{"USER_ID":"1","BLOG_NAME":"M","OPTIONS":{"license_token":"lic","web_hq":true,"mobile_hq":true}},"OFFERS":[{"title":"P"}]}}`)
		case strings.Contains(q, "method=song.getData"):
			var in struct {
				SngID json.Number `json:"sng_id"`
			}
			_ = json.Unmarshal(body, &in)
			id := in.SngID.String()
			return reply(`{"error":{},"results":{"SNG_ID":"` + id + `","TRACK_TOKEN":"tok-` + id + `","GAIN":"-6"}}`)
		case r.URL.Host == "media.deezer.com":
			var in struct {
				TrackTokens []string `json:"track_tokens"`
			}
			_ = json.Unmarshal(body, &in)
			if len(in.TrackTokens) == 1 && in.TrackTokens[0] != "tok-404" && in.TrackTokens[0] != "tok-410" {
				return reply(`{"data":[{"media":[{"format":"MP3_320","sources":[{"url":"` + cdnURL + `"}]}]}]}`)
			}
			return reply(`{"data":[{"errors":[{"code":2002,"message":"Track token has no sufficient rights on requested media"}]}]}`)
		case strings.HasSuffix(r.URL.Path, "/track/404"):
			return reply(`{"id":404,"preview":"` + cdnURL + `"}`)
		}
		return reply(`{"error":{},"results":{}}`)
	}))
	if err := c.Login(); err != nil {
		t.Fatal(err)
	}
	return c
}

// useCache installs mc and c as the engine's cache and client for one test, with
// the engine's files in a temporary directory.
func useCache(t *testing.T, mc *mediacache.Cache, c *deezer.Client) {
	t.Helper()
	config.SetBaseDir(filepath.Join(t.TempDir(), "opendeezer"))
	mu.Lock()
	oldMC, oldC := mediaCache, client
	mediaCache, client = mc, c
	mu.Unlock()
	t.Cleanup(func() {
		mu.Lock()
		mediaCache, client = oldMC, oldC
		mu.Unlock()
		metaMu.Lock()
		pendingMetas = map[string]mediacache.StreamMeta{}
		metaMu.Unlock()
		setCurrentTrack(deezer.Track{})
		config.SetBaseDir("")
	})
}

// TestResumedDownloadLeavesNoMeta: a track that played to its end without its
// audio reaching the cache (the stream was cut and resumed) must not be marked
// as cached. It used to be, and every later play then failed as "offline".
func TestResumedDownloadLeavesNoMeta(t *testing.T) {
	mc, err := mediacache.New(filepath.Join(t.TempDir(), "mc"), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	c := fakeStreamClient(t, "https://cdn.example/full")
	useCache(t, mc, c)

	finish := func(f audio.Finish) {
		t.Helper()
		plan, err := preparePlan(c, "77")
		if err != nil || plan.CDNURL == "" {
			t.Fatalf("preparePlan = %+v, %v; want a network plan", plan, err)
		}
		setCurrentTrack(deezer.Track{ID: "77", Name: "Song", DurationMS: 180000})
		noteTrackFinished(f)
	}

	whole := audio.Finish{PlayedMS: 180000}
	finish(whole) // nothing was stored: the play was not cacheable
	if m, ok := mc.GetMeta("77.MP3_320"); ok {
		t.Fatalf("metadata %+v was saved for a track whose audio is not cached", m)
	}
	if n := len(mc.Tracks()); n != 0 {
		t.Fatalf("%d tracks listed as cached, want 0", n)
	}

	// The same finish with the audio stored makes the track playable offline.
	if err := mc.Fill("77.MP3_320", strings.NewReader("ciphertext")); err != nil {
		t.Fatal(err)
	}
	finish(audio.Finish{Err: "bad frame", PlayedMS: 60000})
	if _, ok := mc.GetMeta("77.MP3_320"); ok {
		t.Fatal("a copy that breaks off was kept for offline")
	}
	finish(whole)
	m, ok := mc.GetMeta("77.MP3_320")
	if !ok || m.Title != "Song" || m.Format != "MP3_320" {
		t.Fatalf("metadata after a stored play = %+v, %v", m, ok)
	}
	plan, err := preparePlan(c, "77")
	if err != nil || plan.CDNURL != "" {
		t.Fatalf("preparePlan = %+v, %v; want the cache-only plan", plan, err)
	}
}

// TestOfflineFinishIsSkippable: a finish that failed because the cached audio
// was gone counts for the app's auto-advance, so the queue moves on. Any other
// failure still stops it: the next track would fail the same way.
func TestOfflineFinishIsSkippable(t *testing.T) {
	resetEngineQueue()
	t.Cleanup(resetEngineQueue)
	before := FinishedCount()
	for _, msg := range []string{"", "CDN returned 403 Forbidden", "dial tcp: no route to host", "offline"} {
		if skipOfflineMiss(guard.Playing(), msg) {
			t.Errorf("skipOfflineMiss(%q) = true, want false", msg)
		}
	}
	if got := FinishedCount(); got != before {
		t.Fatalf("finished counter moved from %d to %d on unrelated errors", before, got)
	}
	if !skipOfflineMiss(guard.Playing(), audio.ErrOffline.Error()) {
		t.Fatal("skipOfflineMiss(ErrOffline) = false")
	}
	if got := FinishedCount(); got != before+1 {
		t.Fatalf("finished counter = %d after an offline miss, want %d", got, before+1)
	}
}

// TestOfflineMissAdvancesThroughPlayer drives the same case through PlayTrack
// and a real player: the cache had the song when the plan was made, the audio is
// gone when the player opens it and the network can't supply the same stream.
// That ends in ErrOffline, which onFinish turns into one step of the finished
// counter. The step lands before an app gets to read the counter after its play
// call, so the baseline it is told to use must not include it.
func TestOfflineMissAdvancesThroughPlayer(t *testing.T) {
	p, err := audio.NewPlayer()
	if err != nil {
		t.Skip("no audio output in this environment")
	}
	planned, err := mediacache.New(filepath.Join(t.TempDir(), "planned"), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if err := planned.Fill("1.FLAC", strings.NewReader("ciphertext")); err != nil {
		t.Fatal(err)
	}
	if err := planned.PutMeta("1.FLAC", mediacache.StreamMeta{Format: "FLAC", Encrypted: true}); err != nil {
		t.Fatal(err)
	}
	emptied, err := mediacache.New(filepath.Join(t.TempDir(), "emptied"), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	p.SetStreamCache(emptied) // what the player finds: the audio is gone
	// Online the account gets MP3_320, not the FLAC that was cached: no way back.
	useCache(t, planned, fakeStreamClient(t, "https://cdn.invalid/full"))
	mu.Lock()
	oldP := player
	player = p
	mu.Unlock()
	t.Cleanup(func() {
		p.SetOnFinish(nil)
		p.Close() // Stop would leave the output device and the manager goroutine
		mu.Lock()
		player = oldP
		mu.Unlock()
	})
	p.SetOnFinish(onFinish)

	before := FinishedCount()
	if got := PlayTrack("1", 180000); got != PlayStarted {
		t.Fatalf("PlayTrack = %d, want PlayStarted", got)
	}
	deadline := time.Now().Add(5 * time.Second)
	for FinishedCount() == before && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := FinishedCount(); got != before+1 {
		t.Fatalf("finished counter = %d, want %d (state %v, error %q)", got, before+1, p.State(), p.LastError())
	}
	if p.LastError() != audio.ErrOffline.Error() {
		t.Fatalf("LastError = %q, want the offline miss", p.LastError())
	}
	if got := PlayFinishedBase(); got != before {
		t.Fatalf("PlayFinishedBase = %d, want %d: a baseline that includes the skip loses it", got, before)
	}
}

// TestPlayFinishedBaseFollowsEveryPlay: the baseline is taken again by each play
// call, started or not, so it never dates from an earlier track.
func TestPlayFinishedBaseFollowsEveryPlay(t *testing.T) {
	mu.Lock()
	oldC, oldP, oldFinished, oldBase := client, player, finished, playBase
	client, player = nil, nil
	mu.Unlock()
	t.Cleanup(func() {
		mu.Lock()
		client, player, finished, playBase = oldC, oldP, oldFinished, oldBase
		mu.Unlock()
	})
	for name, play := range map[string]func(){
		"PlayTrack":     func() { PlayTrack("1", 1000) },
		"PlayEpisodeMS": func() { PlayEpisodeMS("1", 1000) },
	} {
		mu.Lock()
		finished += 3 // tracks that ended since the last play call
		mu.Unlock()
		play()
		if base, n := PlayFinishedBase(), FinishedCount(); base != n {
			t.Errorf("%s: PlayFinishedBase = %d, want the current count %d", name, base, n)
		}
	}
}

// unsetenv removes keys from the environment for one test.
func unsetenv(t *testing.T, keys ...string) {
	t.Helper()
	for _, k := range keys {
		t.Setenv(k, "") // registers the restore
		if err := os.Unsetenv(k); err != nil {
			t.Fatal(err)
		}
	}
}

// useDataDir gives the engine a data directory as an Android or iOS host does,
// in an environment without the variables a desktop config directory comes from.
func useDataDir(t *testing.T) string {
	t.Helper()
	unsetenv(t, "HOME", "XDG_CONFIG_HOME", "AppData", "home")
	if dir, err := os.UserConfigDir(); err == nil {
		t.Fatalf("test setup: os.UserConfigDir still resolves to %s", dir)
	}
	root := t.TempDir()
	mu.Lock()
	oldMC := mediaCache
	mediaCache = nil
	mu.Unlock()
	t.Cleanup(func() {
		odlog.SetOutput(io.Discard)
		mu.Lock()
		f := engineLog
		engineLog, mediaCache = nil, oldMC
		mu.Unlock()
		if f != nil {
			_ = f.Close() // or Windows can't remove the temporary directory
		}
		noteCacheError(nil)
		config.SetBaseDir("")
	})
	SetDataDir(root)
	return root
}

type cacheStatus struct {
	Enabled      bool                     `json:"enabled"`
	Bytes        int64                    `json:"bytes"`
	Tracks       []mediacache.CachedTrack `json:"tracks"`
	ConfiguredMB int                      `json:"configuredMB"`
	AttachedMB   int                      `json:"attachedMB"`
	Dir          string                   `json:"dir"`
	Entries      int                      `json:"entries"`
	OrphanBodies int                      `json:"orphanBodies"`
	LastError    string                   `json:"lastError"`
}

func readCacheStatus(t *testing.T) cacheStatus {
	t.Helper()
	var raw map[string]json.RawMessage
	js := CacheJSON()
	if err := json.Unmarshal([]byte(js), &raw); err != nil {
		t.Fatalf("CacheJSON = %s: %v", js, err)
	}
	for _, k := range []string{"enabled", "bytes", "tracks", "configuredMB", "attachedMB", "dir", "entries", "orphanBodies", "lastError"} {
		if _, ok := raw[k]; !ok {
			t.Fatalf("CacheJSON has no %q field: %s", k, js)
		}
	}
	var st cacheStatus
	if err := json.Unmarshal([]byte(js), &st); err != nil {
		t.Fatalf("CacheJSON = %s: %v", js, err)
	}
	return st
}

// TestSetDataDirRoundTrip follows the path Android takes: no HOME and no
// XDG_CONFIG_HOME, only the directory the app hands over. The setting, the
// cache and the engine log must all land under it.
func TestSetDataDirRoundTrip(t *testing.T) {
	root := useDataDir(t)
	base := filepath.Join(root, "opendeezer")

	if !SetMediaCacheMB(16) {
		t.Fatal("SetMediaCacheMB failed")
	}
	raw, err := os.ReadFile(filepath.Join(base, "media.json"))
	if err != nil {
		t.Fatalf("media.json is not under the data directory: %v", err)
	}
	if !strings.Contains(string(raw), `"mediaCacheMB": 16`) || MediaCacheMB() != 16 {
		t.Fatalf("media.json = %s, MediaCacheMB() = %d; want 16", raw, MediaCacheMB())
	}

	// Set but not attached yet: the status says so.
	st := readCacheStatus(t)
	if st.Enabled || st.ConfiguredMB != 16 || st.AttachedMB != 0 || st.Dir != filepath.Join(base, "mediacache") {
		t.Fatalf("status before attaching = %+v", st)
	}

	var sink cacheSink
	mu.Lock()
	applyMediaCache(&sink, MediaCacheMB())
	mu.Unlock()
	if sink.got == nil || curMediaCache() == nil {
		t.Fatal("the cache was not attached")
	}
	if fi, err := os.Stat(filepath.Join(base, "mediacache")); err != nil || !fi.IsDir() {
		t.Fatalf("no mediacache directory under the data directory: %v", err)
	}
	st = readCacheStatus(t)
	if !st.Enabled || st.ConfiguredMB != 16 || st.AttachedMB != 16 || st.Dir != filepath.Join(base, "mediacache") || st.LastError != "" {
		t.Fatalf("status after attaching = %+v", st)
	}

	log, err := os.ReadFile(filepath.Join(base, "opendeezer.log"))
	if err != nil {
		t.Fatalf("SetDataDir opened no engine log: %v", err)
	}
	for _, want := range []string{"data directory " + base, "media cache on (16 MB)"} {
		if !strings.Contains(string(log), want) {
			t.Errorf("engine log lacks %q:\n%s", want, log)
		}
	}

	// A second call (the host process outlives its activities) must not leave
	// the log pointing at a closed file.
	SetDataDir(root)
	odlog.Warn("still logging")
	if log, _ = os.ReadFile(filepath.Join(base, "opendeezer.log")); !strings.Contains(string(log), "still logging") {
		t.Errorf("the engine log stopped after a second SetDataDir:\n%s", log)
	}
}

// TestCacheJSONStatus: the status tells apart a cache that is off, one that
// could not be opened, and one that works, and counts what it holds.
func TestCacheJSONStatus(t *testing.T) {
	root := useDataDir(t)
	base := filepath.Join(root, "opendeezer")

	st := readCacheStatus(t)
	if st.Enabled || st.ConfiguredMB != 0 || st.AttachedMB != 0 || st.Entries != 0 || st.LastError != "" || st.Tracks == nil {
		t.Fatalf("status with the cache off = %+v", st)
	}

	// The cache directory can't be created: a file is in its place.
	if !SetMediaCacheMB(32) {
		t.Fatal("SetMediaCacheMB failed")
	}
	if err := os.WriteFile(filepath.Join(base, "mediacache"), []byte("in the way"), 0o600); err != nil {
		t.Fatal(err)
	}
	var sink cacheSink
	mu.Lock()
	applyMediaCache(&sink, MediaCacheMB())
	mu.Unlock()
	st = readCacheStatus(t)
	if st.Enabled || st.ConfiguredMB != 32 || st.AttachedMB != 0 || st.LastError == "" {
		t.Fatalf("status after a failed open = %+v, want the setting, no cache and the error", st)
	}
	log, _ := os.ReadFile(filepath.Join(base, "opendeezer.log"))
	if !strings.Contains(string(log), "[WARN] media cache: ") {
		t.Errorf("the failed open is not in the engine log:\n%s", log)
	}

	// Once the way is clear it opens, and the old error is gone.
	if err := os.Remove(filepath.Join(base, "mediacache")); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	applyMediaCache(&sink, MediaCacheMB())
	mu.Unlock()
	mc := curMediaCache()
	if mc == nil {
		t.Fatal("the cache was not attached")
	}
	for _, key := range []string{"1.FLAC", "2.FLAC", "3.MP3_320"} {
		if err := mc.Fill(key, strings.NewReader("body")); err != nil {
			t.Fatal(err)
		}
	}
	_ = mc.PutMeta("2.FLAC", mediacache.StreamMeta{Format: "FLAC", Encrypted: true, Title: "Two"})
	st = readCacheStatus(t)
	if !st.Enabled || st.AttachedMB != 32 || st.Entries != 3 || st.OrphanBodies != 2 || st.Bytes != 12 ||
		len(st.Tracks) != 1 || st.Tracks[0].ID != "2" || st.LastError != "" {
		t.Fatalf("status of a working cache = %+v", st)
	}
}

// TestDownloadForOfflineErrorCodes: the failures the app reacts to carry a
// stable code next to the message, and the message itself stays the plain one
// that front ends show as it comes; every other failure has no code.
func TestDownloadForOfflineErrorCodes(t *testing.T) {
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(make([]byte, 100))
	}))
	defer cdn.Close()
	c := fakeStreamClient(t, cdn.URL)
	codes := []string{"cache_off", "busy", "too_large", "full", "not_cacheable"}
	failure := func(id string) (code, msg string) {
		t.Helper()
		var out struct {
			Error string `json:"error"`
			Code  string `json:"code"`
		}
		js := DownloadForOffline(id)
		if err := json.Unmarshal([]byte(js), &out); err != nil || out.Error == "" {
			t.Fatalf("DownloadForOffline(%s) = %s, want an error", id, js)
		}
		for _, c := range codes {
			if strings.HasPrefix(out.Error, c+":") {
				t.Errorf("DownloadForOffline(%s): the message %q carries the code", id, out.Error)
			}
		}
		return out.Code, out.Error
	}
	open := func(maxBytes int64) *mediacache.Cache {
		t.Helper()
		mc, err := mediacache.New(filepath.Join(t.TempDir(), "mc"), maxBytes)
		if err != nil {
			t.Fatal(err)
		}
		return mc
	}

	useCache(t, nil, c)
	t.Cleanup(func() { noteCacheError(nil) })
	if code, msg := failure("1"); code != "cache_off" || msg != "media cache disabled" {
		t.Errorf("no cache attached: code %q, error %q", code, msg)
	}
	if got := lastCacheError(); got != "" {
		t.Errorf("a refused download with the cache off overwrote the last cache error with %q", got)
	}

	small := open(16) // the CDN serves 100 bytes
	mu.Lock()
	mediaCache = small
	mu.Unlock()
	if code, msg := failure("1"); code != "too_large" {
		t.Errorf("track larger than the cache: code %q, error %q", code, msg)
	}

	mc := open(1 << 20)
	mu.Lock()
	mediaCache = mc
	mu.Unlock()
	w, err := mc.Put("1.MP3_320") // the player is storing this very track
	if err != nil {
		t.Fatal(err)
	}
	code, busy := failure("1")
	w.Abort()
	if code != "busy" {
		t.Errorf("track being stored: code %q, error %q", code, busy)
	}
	if got := readCacheStatus(t).LastError; got != busy {
		t.Errorf("lastError = %q, want the failure just returned (%q)", got, busy)
	}

	if code, msg := failure("404"); code != "not_cacheable" {
		t.Errorf("preview-only track: code %q, error %q", code, msg)
	}

	// Not one of the stable codes: the message alone, no code.
	if code, msg := failure("410"); code != "" {
		t.Errorf("track Deezer can't serve: error %q carries the code %q", msg, code)
	}

	// And a download that works still does.
	js := DownloadForOffline("1")
	if !strings.Contains(js, `"status":"cached"`) {
		t.Fatalf("DownloadForOffline(1) = %s, want it cached", js)
	}

	// 100 bytes already pinned, budget 150: the next 100-byte track fits the
	// budget and still cannot sit beside the pin. That is "full", not "too_large".
	tight := open(150)
	if err := tight.FillPinned("9.MP3_320", strings.NewReader(strings.Repeat("x", 100))); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	mediaCache = tight
	mu.Unlock()
	if code, msg := failure("2"); code != "full" || strings.Contains(msg, "full:") {
		t.Errorf("pinned tracks leave no room: code = %q, error = %q", code, msg)
	}
}

// TestCacheErrorIsRedacted: a network error quotes the gateway URL, api_token
// included. The copy kept for the settings screen must not carry the token.
func TestCacheErrorIsRedacted(t *testing.T) {
	t.Cleanup(func() { noteCacheError(nil) })
	const token = "dummy-api-token-0123456789"
	noteCacheError(fmt.Errorf("offline download: %w", &url.Error{
		Op:  "Post",
		URL: "https://www.deezer.com/ajax/gw-light.php?method=song.getData&input=3&api_token=" + token,
		Err: errors.New("dial tcp: lookup www.deezer.com: no such host"),
	}))
	got := readCacheStatus(t).LastError
	if strings.Contains(got, token) {
		t.Errorf("lastError kept the API token: %q", got)
	}
	if !strings.Contains(got, "no such host") || !strings.Contains(got, "song.getData") {
		t.Errorf("lastError lost the failure itself: %q", got)
	}
}
