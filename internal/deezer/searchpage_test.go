package deezer

import (
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSearchAll(t *testing.T) {
	var mu sync.Mutex
	down := map[string]bool{}
	c := restClient(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if q := r.URL.Query(); q.Get("q") != "daft & punk" || q.Get("index") != "0" {
			t.Errorf("asked for %s", r.URL)
		}
		if down[r.URL.Path] {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		switch r.URL.Path {
		case "/search/track": // a row twice, one without id, a short page with more to come
			fmt.Fprint(w, `{"data":[{"id":5,"title":"Song","duration":196,"artist":{"id":1,"name":"A"},"album":{"title":"South"}},{"id":5,"title":"Song"},{"title":"?"}],"total":300,"next":"https://x/?index=40"}`)
		case "/search/album":
			fmt.Fprint(w, `{"data":[{"id":7,"title":"South","cover_medium":"http://c/7","artist":{"id":1,"name":"A"}}],"next":"https://x/?index=20"}`)
		case "/search/artist":
			fmt.Fprint(w, `{"data":[{"id":1,"name":"A","picture_medium":"http://p/1","nb_fan":9}],"total":1}`)
		case "/search/playlist":
			fmt.Fprint(w, `{"data":[{"id":"44","title":"Mix","user":{"name":"O"},"nb_tracks":3,"picture_medium":"http://p/44"}]}`)
		case "/search/podcast":
			fmt.Fprint(w, `{"data":[{"id":"99","title":"Show","description":"About","picture_medium":"http://p/99"}]}`)
		default:
			t.Errorf("unexpected request %s", r.URL)
		}
	})
	by := []Artist{{"1", "A"}}
	want := &SearchPage{
		Tracks:    []Track{{ID: "5", Name: "Song", DurationMS: 196000, Artists: by, AlbumName: "South"}},
		Albums:    []Album{{ID: "7", Name: "South", Artists: by, ArtworkURL: "http://c/7"}},
		Artists:   []ArtistInfo{{ID: "1", Name: "A", ArtworkURL: "http://p/1", NbFans: 9}},
		Playlists: []Playlist{{ID: "44", Name: "Mix", Owner: "O", TrackCount: 3, ArtworkURL: "http://p/44"}},
		Podcasts:  []Podcast{{ID: "99", Name: "Show", Description: "About", ArtworkURL: "http://p/99"}},
		Next:      map[string]int{KindTrack: 40, KindAlbum: 20},
	}
	if got, err := c.SearchAll("daft & punk"); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("SearchAll = %+v, %v\nwant %+v", got, err, want)
	}

	for _, kind := range []string{"track", "album", "artist", "playlist"} {
		down["/search/"+kind] = true
	}
	if got, err := c.SearchAll("daft & punk"); err != nil || len(got.Podcasts) != 1 || got.Tracks != nil {
		t.Errorf("with four types missing = %+v, %v; want the fifth", got, err)
	}
	down["/search/podcast"] = true
	if got, err := c.SearchAll("daft & punk"); err == nil {
		t.Errorf("nothing could be read and there is no error: %+v", got)
	}
}

func TestSearchMoreFollowsDeezersOwnPages(t *testing.T) {
	c := restClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.RequestURI() {
		case "/search/album?q=a&index=20&limit=100": // short, and not the last
			fmt.Fprint(w, `{"data":[{"id":8,"title":"North"}],"next":"https://x/?index=120"}`)
		case "/search/album?q=a&index=120&limit=100":
			fmt.Fprint(w, `{"data":[{"id":9,"title":"East"}],"prev":"https://x/?index=20"}`)
		case "/search/album?q=a&index=220&limit=100": // a next that leads nowhere
			fmt.Fprint(w, `{"data":[],"next":"https://x/?index=320"}`)
		default:
			t.Errorf("unexpected request %s", r.URL)
		}
	})
	for _, tc := range []struct {
		index int
		id    string
		next  map[string]int
	}{{20, "8", map[string]int{KindAlbum: 120}}, {120, "9", map[string]int{}}, {220, "", map[string]int{}}} {
		got, err := c.SearchMore("a", KindAlbum, tc.index)
		if err != nil {
			t.Fatal(err)
		}
		id := ""
		if len(got.Albums) == 1 {
			id = got.Albums[0].ID
		}
		if id != tc.id || !reflect.DeepEqual(got.Next, tc.next) {
			t.Errorf("from %d: %+v, want album %q and next %v", tc.index, got, tc.id, tc.next)
		}
	}
	for _, bad := range []struct {
		kind  string
		index int
	}{{"user", 0}, {"", 0}, {"../chart", 0}, {KindAlbum, -1}} {
		if _, err := c.SearchMore("a", bad.kind, bad.index); err == nil {
			t.Errorf("SearchMore accepts %q from %d", bad.kind, bad.index)
		}
	}
}

func TestSearchAsksAgainAfterTooManyRequests(t *testing.T) {
	old := quotaPauses
	quotaPauses = []time.Duration{0, 0}
	defer func() { quotaPauses = old }()

	refusals, asked := 2, 0
	c := restClient(t, func(w http.ResponseWriter, r *http.Request) {
		if asked++; asked <= refusals {
			fmt.Fprint(w, `{"error":{"type":"Exception","message":"Quota limit exceeded","code":4}}`)
			return
		}
		fmt.Fprint(w, `{"data":[{"id":1,"name":"A"}]}`)
	})
	if got, err := c.SearchMore("a", KindArtist, 0); err != nil || len(got.Artists) != 1 {
		t.Errorf("after two refusals = %+v, %v", got, err)
	}
	refusals, asked = 99, 0
	_, err := c.SearchMore("a", KindArtist, 0)
	if !errors.Is(err, errQuota) || !strings.Contains(err.Error(), "Quota limit exceeded") || asked != 3 {
		t.Errorf("refused every time: %v after %d requests, want the refusal after 3", err, asked)
	}
}
