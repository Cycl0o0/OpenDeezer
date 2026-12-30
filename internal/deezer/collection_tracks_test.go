package deezer

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestCollectionTracksReadOnlyPlaylist(t *testing.T) {
	var count string
	var switchProfile bool
	var c *Client
	c, calls := collabClient(t, "42", func(method, body string) ([]byte, error) {
		switch method {
		case "deezer.pagePlaylist":
			return []byte(strings.Replace(string(gwPlaylistPage("900", "1", `"77"`)), `"NB_SONG":50`, `"NB_SONG":`+count, 1)), nil
		case "playlist.getSongs":
			if switchProfile {
				c.mu.Lock()
				c.userID = "43"
				c.mu.Unlock()
			}
			return gwTracksPage(10, 2), nil
		}
		t.Fatalf("unexpected method %s", method)
		return nil, nil
	})
	c.rootID = "40"
	reader := c.LibraryReader()
	count = "2"
	tracks, err := reader.CollectionTracks(t.Context(), "playlist", "900")
	if err != nil || len(tracks) != 2 || tracks[0].ID != "10" || tracks[1].ID != "11" {
		t.Fatal(tracks, err)
	}
	count = "3"
	if tracks, err = reader.CollectionTracks(t.Context(), "playlist", "900"); !errors.Is(err, ErrPlaylistChanged) || tracks != nil {
		t.Fatal(tracks, err)
	}
	switchProfile = true
	if tracks, err = reader.CollectionTracks(t.Context(), "playlist", "900"); err == nil || tracks != nil {
		t.Fatal("listener switch", tracks, err)
	}
	before := len(*calls)
	if _, err = reader.CollectionTracks(t.Context(), "playlist", "900"); err == nil || len(*calls) != before {
		t.Fatal("stale reader made a request")
	}
}

func TestCollectionTracksStrictAlbum(t *testing.T) {
	_, client := newFakeListeners(t, "42")
	reader := client.LibraryReader()
	body := `{"data":[{"id":7},{"id":7},{"id":6}],"total":3}`
	var calls int
	client.SetTransport(rtFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.Path != "/album/90/tracks" {
			t.Fatal(req.URL.Path)
		}
		return jsonResponse([]byte(body)), nil
	}))
	tracks, err := reader.CollectionTracks(t.Context(), "album", "90")
	if err != nil || len(tracks) != 3 || tracks[0].ID != "7" || tracks[1].ID != "7" || tracks[2].ID != "6" {
		t.Fatal(tracks, err)
	}
	for _, body = range []string{`{}`, `{"data":[{"id":1}],"total":2}`, `{"data":[{"id":0}]}`, `{"data":[{"id":1}],"next":"more"}`} {
		if rows, err := reader.CollectionTracks(t.Context(), "album", "90"); err == nil || rows != nil {
			t.Fatal(body, rows, err)
		}
	}
	before := calls
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, tc := range []struct{ kind, id string }{{"album", "90"}, {"playlist", "90"}, {"liked", "42"}} {
		if _, err := reader.CollectionTracks(ctx, tc.kind, tc.id); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	}
	if _, err := reader.CollectionTracks(t.Context(), "liked", "43"); err == nil || calls != before {
		t.Fatal("wrong listener reached service")
	}
}

func TestCollectionTracksLiked(t *testing.T) {
	_, client := newFakeListeners(t, "42")
	client.SetTransport(rtFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Query().Get("method") != "favorite_song.getList" {
			t.Fatal("unexpected method")
		}
		return jsonResponse(gwTracksPage(10, 2)), nil
	}))
	tracks, err := client.LibraryReader().CollectionTracks(t.Context(), "liked", "42")
	if err != nil || len(tracks) != 2 || tracks[0].ID != "10" || tracks[1].ID != "11" {
		t.Fatal(tracks, err)
	}
}

func TestCollectionLikedIncompleteCount(t *testing.T) {
	_, client := newFakeListeners(t, "42")
	for _, body := range []string{`{"error":[],"results":{"data":[],"total":2}}`, `{"error":[],"results":{"data":[{"SNG_ID":"7"}],"total":"0"}}`, `{"error":[],"results":{"data":[],"total":null}}`} {
		client.SetTransport(rtFunc(func(req *http.Request) (*http.Response, error) {
			return jsonResponse([]byte(body)), nil
		}))
		if rows, err := client.LibraryReader().CollectionTracks(t.Context(), "liked", "42"); err == nil || rows != nil {
			t.Fatalf("incomplete page %s: %v %v", body, rows, err)
		}
	}
}

func TestCollectionCancellationStopsPage(t *testing.T) {
	_, c := newFakeListeners(t, "42")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c.SetTransport(rtFunc(func(req *http.Request) (*http.Response, error) {
		cancel()
		select {
		case <-req.Context().Done():
			return nil, req.Context().Err()
		case <-time.After(2 * time.Second):
			t.Fatal("canceled job left a page fetch running")
			return nil, context.DeadlineExceeded
		}
	}))
	if rows, err := c.LibraryReader().CollectionTracks(ctx, "album", "91"); !errors.Is(err, context.Canceled) || rows != nil {
		t.Fatal(rows, err)
	}
}
