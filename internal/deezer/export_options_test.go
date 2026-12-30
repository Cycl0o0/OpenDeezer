package deezer

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExportQualityRefresh(t *testing.T) {
	f := fakeCatalog{songs: map[string]string{"1": `{"TRACK_TOKEN":"song"}`}, playable: map[string]bool{"song": true}}
	c := f.client(t)
	c.SetQuality(QualityHigh)
	requests := 0
	c.http.Transport = rtFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "media.deezer.com" {
			requests++
			body, err := io.ReadAll(r.Body)
			if err != nil || bytes.Contains(body, []byte("MP3_320")) || !bytes.Contains(body, []byte("MP3_128")) || c.Quality() != QualityHigh {
				t.Fatalf("wrong quality: %s %v", body, err)
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
		}
		return f.roundTrip(r)
	})
	q := QualityNormal
	resolve := c.exportResolver(DownloadOptions{Quality: &q})
	q = QualityHigh
	plan, err := resolve("1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := plan.Refresh(); err != nil || requests != 2 || c.Quality() != QualityHigh {
		t.Fatal(err, requests, c.Quality())
	}
}

func TestExportPattern(t *testing.T) {
	dir := t.TempDir()
	tr := Track{ID: "42", Name: "{album}/A", Artists: []Artist{{Name: "Band"}}, TrackNumber: 2, AlbumName: "Record"}
	opts := DownloadOptions{Pattern: "{artist}/{album}/{number} {title}", SkipExisting: true}
	if err := opts.validate(); err != nil {
		t.Fatal(err)
	}
	plan := &StreamPlan{Format: "FLAC"}
	path, err := exportPath(dir, opts.Pattern, tr, plan)
	if err != nil || path != filepath.Join(dir, "Band", "Record", "02 {album}_A [42].flac") {
		t.Fatal(path, err)
	}
	if err := os.WriteFile(path, []byte("saved"), 0600); err != nil {
		t.Fatal(err)
	}
	opts.planResolver = func(string) (*StreamPlan, error) { return plan, nil }
	paths, err := New("dummy").saveBatch(t.Context(), []Track{tr}, dir, opts)
	if err != nil || len(paths) != 1 || paths[0] != path {
		t.Fatal(paths, err)
	}
}

func TestExportBoundaries(t *testing.T) {
	c := New("dummy")
	for _, pattern := range []string{"../song", "a/../song", "/abs", "a//b", "C:/folder", `..\x`, "{typo}", ".../a"} {
		if err := (DownloadOptions{Pattern: pattern}).validate(); err == nil {
			t.Fatal(pattern)
		}
	}
	q := -1
	if err := (DownloadOptions{Quality: &q}).validate(); err == nil {
		t.Fatal("invalid quality")
	}
	dir := t.TempDir()
	tr := Track{ID: "42", AlbumName: "../../outside", Name: strings.Repeat("a", 250)}
	path, err := exportPath(dir, "{album}/{title}", tr, &StreamPlan{})
	if err != nil || filepath.Dir(filepath.Dir(path)) != dir || !strings.HasSuffix(path, " [42].mp3") {
		t.Fatal(path, err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "link")); err != nil {
		t.Skip(err)
	}
	if _, err := exportPath(dir, "link/{title}", tr, &StreamPlan{}); err == nil {
		t.Fatal("escaped through link")
	}
	var calls int
	_, err = c.SaveTrackWithOptions(t.Context(), "42", dir, DownloadOptions{Progress: func(p DownloadProgress) {
		if p.Err == nil || p.TrackID != "42" {
			t.Error(p)
		}
		calls++
	}})
	if err == nil || calls != 1 {
		t.Fatal(err, calls)
	}
}

func TestExportAlbumMissingAlbumObject(t *testing.T) {
	f := fakeCatalog{songs: map[string]string{"42": `{"SNG_ID":"42","ALB_TITLE":"Record"}`}}
	c := f.client(t)
	c.http.Transport = rtFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/album/7/tracks" {
			return jsonResponse([]byte(`{"data":[{"id":42,"title":"Song"},{"id":43,"title":"Song"}]}`)), nil
		}
		return f.roundTrip(r)
	})
	dir := t.TempDir()
	opts := DownloadOptions{Pattern: "{album}/{title}", SkipExisting: true, planResolver: func(string) (*StreamPlan, error) { return &StreamPlan{Format: "MP3_128"}, nil }}
	if err := os.Mkdir(filepath.Join(dir, "Record"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"42", "43"} {
		if err := os.WriteFile(filepath.Join(dir, "Record", "Song ["+id+"].mp3"), []byte("existing"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	paths, err := c.SaveAlbum(t.Context(), "7", dir, opts)
	if err != nil || len(paths) != 2 || len(f.lookups) != 1 {
		t.Fatal(paths, err, f.lookups)
	}
}
