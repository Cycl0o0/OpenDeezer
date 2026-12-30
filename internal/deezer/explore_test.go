package deezer

import (
	"fmt"
	"net/http"
	"reflect"
	"testing"
)

func TestExplore(t *testing.T) {
	down := map[string]bool{}
	c := restClient(t, func(w http.ResponseWriter, r *http.Request) {
		if down[r.URL.Path] {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		lang := r.Header.Get("Accept-Language")
		switch r.URL.Path {
		case "/genre":
			if lang != "ru, en;q=0.5" {
				t.Errorf("genres asked in %q", lang)
			}
			fmt.Fprint(w, `{"data":[{"id":0,"name":"All"},{"id":132,"name":"Pop","picture_medium":"http://p/132"}]}`)
		case "/radio/lists":
			if lang != "ru, en;q=0.5" {
				t.Errorf("stations asked in %q", lang)
			}
			fmt.Fprint(w, `{"data":[{"id":"37151","title":"Hits","picture_medium":"http://p/r"}],"total":1}`)
		case "/editorial/0/selection":
			fmt.Fprint(w, `{"data":[{"id":7,"title":"South","cover_medium":"http://c/7","record_type":"ep","artist":{"id":1,"name":"A"}}]}`)
		case "/radio/37151/tracks":
			fmt.Fprint(w, `{"data":[{"id":5,"title":"Song","duration":196,"artist":{"id":1,"name":"A"},"album":{"title":"South"}}]}`)
		default:
			t.Errorf("unexpected request %s", r.URL)
		}
	})
	want := &ExplorePage{
		Genres:   []Genre{{"132", "Pop", "http://p/132"}},
		Stations: []Station{{"37151", "Hits", "http://p/r"}},
		Albums:   []Album{{ID: "7", Name: "South", Artists: []Artist{{"1", "A"}}, ArtworkURL: "http://c/7"}},
	}
	got, err := c.Explore("ru")
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Explore = %+v, %v\nwant %+v", got, err, want)
	}
	if ts, err := c.StationTracks("37151"); err != nil || len(ts) != 1 || ts[0].ID != "5" || ts[0].DurationMS != 196000 {
		t.Errorf("StationTracks = %+v, %v", ts, err)
	}

	down["/genre"], down["/editorial/0/selection"] = true, true
	if got, err := c.Explore("ru"); err != nil || len(got.Stations) != 1 || got.Genres != nil {
		t.Errorf("with two lists missing = %+v, %v; want the third", got, err)
	}
	down["/radio/lists"] = true
	if _, err := c.Explore("ru"); err == nil {
		t.Error("nothing could be read and there is no error")
	}
}

func TestPublicRequestsNameNoLanguageUnlessAsked(t *testing.T) {
	c := restClient(t, func(w http.ResponseWriter, r *http.Request) {
		if l, ok := r.Header["Accept-Language"]; ok {
			t.Errorf("Accept-Language = %q", l)
		}
		fmt.Fprint(w, `{"data":[]}`)
	})
	if _, err := c.ArtistTop("1"); err != nil {
		t.Fatal(err)
	}
}
