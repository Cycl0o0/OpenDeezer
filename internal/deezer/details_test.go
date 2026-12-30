package deezer

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func restClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	c := New("dummy")
	c.restURLOverride = ts.URL
	return c
}

func TestAlbumDetails(t *testing.T) {
	c := restClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/album/1":
			fmt.Fprint(w, `{"id":1,"title":"Discovery","label":"Virgin","nb_tracks":14,"duration":3662,"release_date":"2001-03-07",
				"record_type":"album","explicit_lyrics":true,"cover_medium":"http://c/1","artist":{"id":27,"name":"Daft Punk"},
				"contributors":[{"id":27,"name":"Daft Punk","role":"Main"},{"id":28,"name":"Romanthony","role":"Featured"}],
				"genres":{"data":[{"id":106,"name":"Electro"},{"id":113,"name":"Dance"}]},"new_field":{"a":[1]}}`)
		case "/album/2": // as little as Deezer may say
			fmt.Fprint(w, `{"id":2,"title":"Demo","release_date":"0000-00-00","record_type":"mixtape","artist":{"id":27,"name":"Daft Punk"}}`)
		default:
			fmt.Fprint(w, `{"error":{"type":"DataException","message":"no data","code":800}}`)
		}
	})
	got, err := c.AlbumDetails("1")
	if err != nil {
		t.Fatal(err)
	}
	want := &AlbumDetails{
		Release: Release{
			Album: Album{ID: "1", Name: "Discovery", ArtworkURL: "http://c/1", Artists: []Artist{{"27", "Daft Punk"}, {"28", "Romanthony"}}},
			Type:  ReleaseAlbum, ReleaseDate: "2001-03-07",
		},
		Label: "Virgin", Genres: []string{"Electro", "Dance"}, TrackCount: 14, DurationMS: 3662000, Explicit: true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("AlbumDetails = %+v\nwant %+v", got, want)
	}
	got, err = c.AlbumDetails("2")
	if err != nil || got.ReleaseDate != "" || got.Type != ReleaseAlbum || len(got.Artists) != 1 || got.Artists[0].Name != "Daft Punk" {
		t.Errorf("sparse album = %+v, %v; want no date, type album and its artist", got, err)
	}
	if _, err := c.AlbumDetails("3"); err == nil {
		t.Error("an album that does not exist gave no error")
	}
}

func TestDiscography(t *testing.T) {
	fail := false
	c := restClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch q := r.URL.Query().Get("index"); {
		case r.URL.Path != "/artist/27/albums":
			t.Errorf("unexpected request %s", r.URL)
		case q == "0":
			fmt.Fprint(w, `{"data":[{"id":1,"title":"Old","release_date":"1997-01-20","record_type":"album"},
				{"id":2,"title":"New","release_date":"2023-11-17","record_type":"single"},
				{"id":3,"title":"Undated","release_date":"0000-00-00","record_type":"ep"}],"next":"http://more"}`)
		case fail:
			w.WriteHeader(http.StatusBadGateway)
		default: // a page may repeat a release when the list moved
			fmt.Fprint(w, `{"data":[{"id":2,"title":"New","release_date":"2023-11-17","record_type":"single"},
				{"id":4,"title":"Hits","release_date":"2006-04-03","record_type":"compile"}]}`)
		}
	})
	read := func() string {
		t.Helper()
		rs, err := c.Discography("27")
		if err != nil {
			t.Fatal(err)
		}
		var s []string
		for _, r := range rs {
			s = append(s, r.Name+" "+r.Type)
		}
		return strings.Join(s, ", ")
	}
	if got, want := read(), "New single, Hits compile, Old album, Undated ep"; got != want {
		t.Errorf("discography = %q, want %q", got, want)
	}
	fail = true
	if got, want := read(), "New single, Old album, Undated ep"; got != want {
		t.Errorf("with a page missing = %q, want %q", got, want)
	}
}

func TestTrackDetails(t *testing.T) {
	f := &fakeCatalog{songs: map[string]string{
		"1": `{"SNG_ID":"1","SNG_TITLE":"One More Time","DURATION":"320","ART_ID":"27","ART_NAME":"Daft Punk","ALB_ID":"302127",
			"ALB_TITLE":"Discovery","TRACK_NUMBER":"1","DISK_NUMBER":1,"PHYSICAL_RELEASE_DATE":"0000-00-00","DIGITAL_RELEASE_DATE":"2001-03-07",
			"ARTISTS":[{"ART_ID":"27","ART_NAME":"Daft Punk"},{"ART_ID":"28","ART_NAME":"Romanthony"}],
			"SNG_CONTRIBUTORS":{"main_artist":["Daft Punk"],"author":["C"],"composer":["A","B"],"mixing engineer":["D"],"x":"odd","producer":[]}}`,
		// Nothing but the song: an upload, with PHP's empty list for "no credits".
		"2": `{"SNG_ID":"2","SNG_TITLE":"Mine","DURATION":"1","ALB_ID":0,"TRACK_NUMBER":"","ARTISTS":false,"SNG_CONTRIBUTORS":[]}`,
	}}
	c := f.client(t)
	got, err := c.TrackDetails("1")
	if err != nil {
		t.Fatal(err)
	}
	if got.AlbumID != "302127" || got.TrackNumber != 1 || got.DiscNumber != 1 || got.ReleaseDate != "2001-03-07" || got.Year != "2001" || got.ArtistLine() != "Daft Punk, Romanthony" {
		t.Errorf("TrackDetails = %+v", got)
	}
	if want := []Credit{{"composer", []string{"A", "B"}}, {"author", []string{"C"}}, {"mixing", []string{"D"}}}; !reflect.DeepEqual(got.Credits, want) {
		t.Errorf("credits = %+v, want %+v", got.Credits, want)
	}
	got, err = c.TrackDetails("2")
	if err != nil || got.AlbumID != "" || got.TrackNumber != 0 || got.ReleaseDate != "" || got.Credits != nil {
		t.Errorf("an uploaded song = %+v, %v; want it without an album, a date or credits", got, err)
	}
	if _, err := c.TrackDetails("3"); err == nil {
		t.Error("a track that does not exist gave no error")
	}
}
