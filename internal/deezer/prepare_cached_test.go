package deezer

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/mediacache"
)

// cachedTracks stores a body and its metadata for tracks "1" and "2", as a
// finished stream or an offline download leaves them. Track 2 stays intact in
// every case, so the cache always has a valid index to load.
func cachedTracks(t *testing.T, dir string) *mediacache.Cache {
	t.Helper()
	mc, err := mediacache.New(dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"1.MP3_320", "2.MP3_320"} {
		if err := mc.Fill(key, strings.NewReader("ciphertext")); err != nil {
			t.Fatal(err)
		}
		if err := mc.PutMeta(key, mediacache.StreamMeta{Format: "MP3_320", Encrypted: true, GainDB: -3}); err != nil {
			t.Fatal(err)
		}
	}
	return mc
}

// removeBody deletes the data file of track 1 from the cache in dir, leaving
// the index as it was.
func removeBody(t *testing.T, dir string) {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(dir, hex.EncodeToString([]byte("1.MP3_320"))+"-*"))
	if len(files) != 1 {
		t.Fatalf("data files of track 1 = %v, want one", files)
	}
	if err := os.Remove(files[0]); err != nil {
		t.Fatal(err)
	}
}

// Metadata whose audio is gone used to yield a cache-only plan, which the
// player could only fail as "offline", every time, even with a connection.
func TestPrepareStreamCachedFallsBackWithoutBody(t *testing.T) {
	f := &fakeCatalog{
		songs:    map[string]string{"1": `{"SNG_ID":"1","TRACK_TOKEN":"tok-1","GAIN":"-6"}`},
		playable: map[string]bool{"tok-1": true},
	}

	t.Run("body and metadata", func(t *testing.T) {
		mc := cachedTracks(t, t.TempDir())
		plan, err := f.client(t).PrepareStreamCached("1", mc)
		if err != nil || plan.CDNURL != "" || plan.Format != "MP3_320" || plan.GainDB != -3 {
			t.Fatalf("plan = %+v, %v; want the cache-only plan", plan, err)
		}
	})

	t.Run("data file deleted while running", func(t *testing.T) {
		dir := t.TempDir()
		mc := cachedTracks(t, dir)
		removeBody(t, dir)
		f.lookups = nil
		plan, err := f.client(t).PrepareStreamCached("1", mc)
		if err != nil {
			t.Fatalf("PrepareStreamCached: %v", err)
		}
		if plan.CDNURL != "https://cdn/tok-1" || plan.Refresh == nil {
			t.Fatalf("plan = %+v, want the network plan", plan)
		}
		if len(f.lookups) != 1 {
			t.Errorf("song.getData lookups = %v, want one", f.lookups)
		}
		if _, ok := mc.GetMeta("1.MP3_320"); ok {
			t.Error("the stale metadata is still in the cache")
		}
	})

	t.Run("data file deleted before start", func(t *testing.T) {
		dir := t.TempDir()
		cachedTracks(t, dir)
		removeBody(t, dir)
		mc, err := mediacache.New(dir, 1<<20)
		if err != nil {
			t.Fatal(err)
		}
		plan, err := f.client(t).PrepareStreamCached("1", mc)
		if err != nil || plan.CDNURL != "https://cdn/tok-1" {
			t.Fatalf("plan = %+v, %v; want the network plan", plan, err)
		}
	})

	t.Run("metadata written without a body", func(t *testing.T) {
		// What 4.0.0 left behind after a stream that was interrupted and resumed:
		// track 1 is in "metas" and not in "entries".
		dir := t.TempDir()
		cachedTracks(t, dir)
		removeBody(t, dir)
		idxPath := filepath.Join(dir, "index.json")
		raw, err := os.ReadFile(idxPath)
		if err != nil {
			t.Fatal(err)
		}
		var idx map[string]any
		if err := json.Unmarshal(raw, &idx); err != nil {
			t.Fatal(err)
		}
		delete(idx["entries"].(map[string]any), "1.MP3_320")
		if _, ok := idx["metas"].(map[string]any)["1.MP3_320"]; !ok {
			t.Fatal("test setup: track 1 has no metadata in the index")
		}
		raw, _ = json.Marshal(idx)
		if err := os.WriteFile(idxPath, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		mc, err := mediacache.New(dir, 1<<20)
		if err != nil {
			t.Fatal(err)
		}
		plan, err := f.client(t).PrepareStreamCached("1", mc)
		if err != nil || plan.CDNURL != "https://cdn/tok-1" {
			t.Fatalf("plan = %+v, %v; want the network plan", plan, err)
		}
		if plan, err := f.client(t).PrepareStreamCached("2", mc); err != nil || plan.CDNURL != "" {
			t.Fatalf("intact track: plan = %+v, %v; want the cache-only plan", plan, err)
		}
	})
}
