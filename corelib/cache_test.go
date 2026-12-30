package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/mediacache"
)

// TestOfflineErrCodes: the offline-download failures a GUI reacts to carry a
// stable code next to the message. The message is the one a front end shows as
// it comes, so the code stays out of it; every other failure has no code.
func TestOfflineErrCodes(t *testing.T) {
	mc, err := mediacache.New(t.TempDir(), 16)
	if err != nil {
		t.Fatal(err)
	}
	w, err := mc.Put("1.FLAC")
	if err != nil {
		t.Fatal(err)
	}
	_, busy := mc.Put("1.FLAC") // what a download gets while the player stores the track
	w.Abort()
	tooLarge := mc.Fill("1.FLAC", strings.NewReader(strings.Repeat("x", 17)))
	pinned, err := mediacache.New(t.TempDir(), 20)
	if err != nil {
		t.Fatal(err)
	}
	if err := pinned.FillPinned("keep.FLAC", strings.NewReader(strings.Repeat("p", 12))); err != nil {
		t.Fatal(err)
	}
	full := pinned.Fill("more.FLAC", strings.NewReader(strings.Repeat("m", 10)))

	cases := []struct {
		err  error
		code string
		msg  string
	}{
		{errCacheOff, "cache_off", "media cache disabled (set mediaCacheMB in media.json)"},
		{busy, "busy", "mediacache: put already in progress for 1.FLAC"},
		{tooLarge, "too_large", "mediacache: track is larger than the whole cache"},
		{full, "full", "mediacache: pinned tracks fill the cache"},
		{fmt.Errorf("%w (preview or unencrypted stream)", deezer.ErrNotCacheable), "not_cacheable", "track not eligible for offline (preview or unencrypted stream)"},
		{errors.New("CDN returned 503 Service Unavailable"), "", "CDN returned 503 Service Unavailable"},
		{fmt.Errorf("%w: no media source for this account", deezer.ErrUnavailable), "", "track unavailable: no media source for this account"},
		{errNotReady, "", errNotReady.Error()},
	}
	for _, c := range cases {
		got := offlineFailure(c.err)
		if got["error"] != c.msg {
			t.Errorf("offlineFailure(%v): error = %q, want %q", c.err, got["error"], c.msg)
		}
		code, has := got["code"]
		if code != c.code || has != (c.code != "") {
			t.Errorf("offlineFailure(%v): code = %q (present %v), want %q", c.err, code, has, c.code)
		}
	}
}

// TestCacheJSONStatus: next to the stored tracks, the status says how the cache
// is set up and what went wrong last, and keeps every field it had before.
func TestCacheJSONStatus(t *testing.T) {
	config.SetBaseDir(filepath.Join(t.TempDir(), "opendeezer"))
	mu.Lock()
	oldMC := mediaCache
	mediaCache = nil
	mu.Unlock()
	t.Cleanup(func() {
		mu.Lock()
		mediaCache = oldMC
		mu.Unlock()
		noteCacheError(nil)
		config.SetBaseDir("")
	})
	type status struct {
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
	read := func() status {
		t.Helper()
		raw, err := json.Marshal(cacheJSON())
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]json.RawMessage
		_ = json.Unmarshal(raw, &fields)
		for _, k := range []string{"enabled", "bytes", "tracks", "configuredMB", "attachedMB", "dir", "entries", "orphanBodies", "lastError"} {
			if _, ok := fields[k]; !ok {
				t.Fatalf("cacheJSON has no %q field: %s", k, raw)
			}
		}
		var st status
		if err := json.Unmarshal(raw, &st); err != nil {
			t.Fatalf("cacheJSON = %s: %v", raw, err)
		}
		return st
	}
	dir, _ := config.Dir()

	st := read()
	if st.Enabled || st.ConfiguredMB != 0 || st.AttachedMB != 0 || st.Entries != 0 || st.LastError != "" ||
		st.Tracks == nil || st.Dir != filepath.Join(dir, "mediacache") {
		t.Fatalf("status with the cache off = %+v", st)
	}

	// The setting was changed but this process has no cache: "set, not applied".
	if err := config.SaveMedia(config.Media{MediaCacheMB: 64}); err != nil {
		t.Fatal(err)
	}
	noteCacheError(errors.New("mkdir: permission denied"))
	st = read()
	if st.Enabled || st.ConfiguredMB != 64 || st.AttachedMB != 0 || st.LastError != "mkdir: permission denied" {
		t.Fatalf("status with the cache set but not opened = %+v", st)
	}

	mcDir := filepath.Join(t.TempDir(), "elsewhere")
	mc, err := mediacache.New(mcDir, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"1.FLAC", "2.FLAC", "3.MP3_320"} {
		if err := mc.Fill(key, strings.NewReader("body")); err != nil {
			t.Fatal(err)
		}
	}
	_ = mc.PutMeta("2.FLAC", mediacache.StreamMeta{Format: "FLAC", Encrypted: true, Title: "Two"})
	mu.Lock()
	mediaCache = mc
	mu.Unlock()
	noteCacheError(nil)
	st = read()
	if !st.Enabled || st.ConfiguredMB != 64 || st.AttachedMB != 8 || st.Dir != mcDir || st.Entries != 3 ||
		st.OrphanBodies != 2 || st.Bytes != 12 || len(st.Tracks) != 1 || st.Tracks[0].ID != "2" || st.LastError != "" {
		t.Fatalf("status of a working cache = %+v", st)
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
	got := lastCacheError()
	if strings.Contains(got, token) {
		t.Errorf("the last cache error kept the API token: %q", got)
	}
	if !strings.Contains(got, "no such host") || !strings.Contains(got, "song.getData") {
		t.Errorf("the last cache error lost the failure itself: %q", got)
	}
}
