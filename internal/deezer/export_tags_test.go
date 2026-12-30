package deezer

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/bogem/id3v2/v2"
	"github.com/go-flac/flacvorbis"
	flac "github.com/go-flac/go-flac"
)

func TestExportTagsRoundTrip(t *testing.T) {
	c := New("test")
	loggedInPremium(c)
	requests := 0
	c.http.Transport = rtFunc(func(r *http.Request) (*http.Response, error) {
		requests++
		if r.URL.Path == "/track/42" {
			return jsonResponse([]byte(`{"id":42,"disk_number":"2","track_position":5,"release_date":"2020-06-01","isrc":"AAABC2000001","album":{"title":"Collection","artist":{"name":"Various"},"genres":{"data":[{"name":"Rock"}]}}}`)), nil
		}
		b, _ := io.ReadAll(r.Body)
		if r.URL.Query().Get("method") != "song.getLyrics" || string(b) != `{"sng_id":"42"}` {
			t.Fatalf("unexpected request %s %s", r.URL.Path, b)
		}
		return jsonResponse([]byte(`{"error":{},"results":{"LYRICS_TEXT":"Synthetic fixture γ","LYRICS_SYNC_JSON":[]}}`)), nil
	})
	tr := Track{ID: "42", Name: "Demo", Artists: []Artist{{Name: "Solo"}}}
	tags := c.exportTags(t.Context(), tr, DownloadOptions{FetchMetadata: true, IncludeLyrics: true})
	if requests != 2 || tags.TrackNumber != 5 || tags.Year != "2020" || tags.AlbumName != "Collection" {
		t.Fatal(requests, tags)
	}
	dir := t.TempDir()
	mp := filepath.Join(dir, "song.mp3.part")
	if err := os.WriteFile(mp, make([]byte, 250), 0600); err != nil {
		t.Fatal(err)
	}
	if err := tagFile(t.Context(), mp, tags, "", nil); err != nil {
		t.Fatal(err)
	}
	tag, err := id3v2.Open(mp, id3v2.Options{Parse: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tag.Close() }()
	for id, want := range map[string]string{"TPE1": "Solo", "TPE2": "Various", "TCON": "Rock", "TSRC": "AAABC2000001", "TPOS": "2"} {
		if got := tag.GetTextFrame(id).Text; got != want {
			t.Errorf("%s = %q", id, got)
		}
	}
	l, ok := tag.GetLastFrame("USLT").(id3v2.UnsynchronisedLyricsFrame)
	if !ok || l.Lyrics != "Synthetic fixture γ" {
		t.Fatal(l)
	}
	path := filepath.Join(dir, "song.flac.part")
	audio, err := base64.StdEncoding.DecodeString(flacAudioB64)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, audio, 0600); err != nil {
		t.Fatal(err)
	}
	if err := tagFile(t.Context(), path, tags, "", nil); err != nil {
		t.Fatal(err)
	}
	f, err := flac.ParseFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range f.Meta {
		if m.Type != flac.VorbisComment {
			continue
		}
		v, err := flacvorbis.ParseFromMetaDataBlock(*m)
		if err != nil {
			t.Fatal(err)
		}
		for k, want := range map[string]string{"ALBUMARTIST": "Various", "ARTIST": "Solo", "GENRE": "Rock", "ISRC": "AAABC2000001", "DISCNUMBER": "2", "LYRICS": "Synthetic fixture γ"} {
			vals, err := v.Get(k)
			if err != nil || len(vals) != 1 || vals[0] != want {
				t.Errorf("%s = %q %v", k, vals, err)
			}
		}
		return
	}
	t.Fatal("missing comments")
}

func TestExportTagsOptional(t *testing.T) {
	c := New("test")
	loggedInPremium(c)
	calls := 0
	c.http.Transport = rtFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Path == "/track/42" {
			return jsonResponse([]byte(`{"id":43,"isrc":"wrong"}`)), nil
		}
		return jsonResponse([]byte(`{"error":{},"results":{"LYRICS_SYNC_JSON":[{"milliseconds":10,"line":"Row A"},{"milliseconds":30,"line":"Row B"}]}}`)), nil
	})
	tr := Track{ID: "42", TrackNumber: 8, Year: "2022"}
	opts := DownloadOptions{IncludeLyrics: true, FetchMetadata: true}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	c.exportTags(ctx, tr, opts)
	c.exportTags(t.Context(), tr, DownloadOptions{})
	if calls != 0 {
		t.Fatal(calls)
	}
	tags := c.exportTags(t.Context(), tr, opts)
	if tags.lyrics != "Row A\nRow B" || tags.isrc != "" || tags.TrackNumber != 8 || tags.Year != "2022" {
		t.Fatal(tags)
	}
}

func TestExportTagsReplacementAndCancel(t *testing.T) {
	audio := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(make([]byte, 250)) }))
	defer audio.Close()
	c := New("test")
	tr := Track{ID: "10", Name: "Requested"}
	plan := &StreamPlan{TrackID: "42", CDNURL: audio.URL, Format: "MP3_320"}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	c.http.Transport = rtFunc(func(r *http.Request) (*http.Response, error) {
		if "http://"+r.URL.Host == audio.URL {
			return http.DefaultTransport.RoundTrip(r)
		}
		if r.URL.Path != "/track/42" {
			t.Fatalf("metadata path %s", r.URL.Path)
		}
		calls++
		if calls == 2 {
			cancel()
			if r.Context().Err() == nil {
				t.Error("metadata request ignored cancel")
			}
			return nil, context.Canceled
		}
		return jsonResponse([]byte(`{"id":42,"isrc":"AAABC2000002","album":{"cover_medium":"https://example.invalid/250x250.jpg"}}`)), nil
	})
	art := 0
	opts := DownloadOptions{FetchMetadata: true, ArtworkFetcher: func(ctx context.Context, u string) ([]byte, error) {
		art++
		if u != "https://example.invalid/500x500.jpg" {
			t.Fatal(u)
		}
		return nil, nil
	}}
	path := filepath.Join(t.TempDir(), "Requested [10].mp3")
	if _, err := c.writeTrackProgress(ctx, tr, path, plan, opts, nil); err != nil {
		t.Fatal(err)
	}
	tag, err := id3v2.Open(path, id3v2.Options{Parse: true})
	if err != nil {
		t.Fatal(err)
	}
	got := tag.GetTextFrame("TSRC").Text
	_ = tag.Close()
	if got != "AAABC2000002" || art != 1 {
		t.Fatal(got, art)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.writeTrackProgress(ctx, tr, path, plan, opts, nil); err != context.Canceled {
		t.Fatal(err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) || art != 1 {
		t.Fatal("canceled replacement changed saved track", err, art)
	}
}

func TestExportKeepFileCreatedDuringTagging(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "Song [42].mp3")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(make([]byte, 250))
	}))
	defer server.Close()
	track := Track{ID: "42", Name: "Song", ArtworkURL: "https://example.invalid/cover.jpg"}
	plan := &StreamPlan{TrackID: track.ID, CDNURL: server.URL, Format: "MP3_320"}
	opts := DownloadOptions{SkipExisting: true, ArtworkFetcher: func(context.Context, string) ([]byte, error) {
		// Another export finishes after the initial check but before publication.
		if err := os.WriteFile(path, []byte("first export"), 0600); err != nil {
			t.Fatal(err)
		}
		return nil, nil
	}}
	got, err := New("dummy").writeTrackProgress(t.Context(), track, path, plan, opts, nil)
	if err != nil || got != path {
		t.Fatal(got, err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "first export" {
		t.Fatal("late file was overwritten", err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Fatal("temporary file left behind", files, err)
	}
}
