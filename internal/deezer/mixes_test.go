package deezer

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestParseGwTrackListObjectEnvelope(t *testing.T) {
	body := []byte(`{"error":{},"results":{"data":[
		{"SNG_ID":"3135556","SNG_TITLE":"Harder, Better, Faster, Stronger",
		 "DURATION":"224","ART_ID":"27","ART_NAME":"Daft Punk",
		 "ALB_TITLE":"Discovery","ALB_PICTURE":"abc123","EXPLICIT_LYRICS":"0"},
		{"SNG_ID":916424,"SNG_TITLE":"One More Time","DURATION":320,
		 "ART_ID":27,"ART_NAME":"Daft Punk","ALB_TITLE":"Discovery",
		 "ALB_PICTURE":"abc123","EXPLICIT_LYRICS":"1"}
	]}}`)
	got := parseGwTrackList(body)
	if len(got) != 2 {
		t.Fatalf("got %d tracks, want 2", len(got))
	}
	if got[0].ID != "3135556" || got[0].Name != "Harder, Better, Faster, Stronger" {
		t.Errorf("track 0 = %q/%q", got[0].ID, got[0].Name)
	}
	if got[0].DurationMS != 224000 {
		t.Errorf("track 0 duration = %d, want 224000", got[0].DurationMS)
	}
	if got[0].Explicit {
		t.Error("track 0 should not be explicit")
	}
	// Numeric ids/durations (gw mixes string and number types) must decode too.
	if got[1].ID != "916424" || got[1].DurationMS != 320000 || !got[1].Explicit {
		t.Errorf("track 1 = %+v", got[1])
	}
	if len(got[1].Artists) != 1 || got[1].Artists[0].Name != "Daft Punk" {
		t.Errorf("track 1 artists = %+v", got[1].Artists)
	}
}

func TestParseGwTrackListBareArrayEnvelope(t *testing.T) {
	body := []byte(`{"error":[],"results":[
		{"SNG_ID":"1","SNG_TITLE":"A","DURATION":"10","ART_ID":"2","ART_NAME":"X"}
	]}`)
	got := parseGwTrackList(body)
	if len(got) != 1 || got[0].ID != "1" || got[0].Name != "A" {
		t.Fatalf("got %+v, want one track id=1", got)
	}
}

func TestParseGwTrackListEmpty(t *testing.T) {
	for _, body := range []string{
		`{"error":{},"results":{"data":[]}}`,
		`{"error":{},"results":[]}`,
		`{"error":{},"results":null}`,
		`not json`,
	} {
		if got := parseGwTrackList([]byte(body)); got != nil {
			t.Errorf("parseGwTrackList(%q) = %+v, want nil", body, got)
		}
	}
}

func TestMixesRequireLogin(t *testing.T) {
	c := New("dummy")
	if _, err := c.TrackMix("3135556"); err == nil {
		t.Error("TrackMix on a logged-out client should fail")
	}
	if _, err := c.ArtistMix("27"); err == nil {
		t.Error("ArtistMix on a logged-out client should fail")
	}
}

// The request is the recorded one, and whatever comes back is the mix: fewer
// songs, none, or without the song it was asked for.
func TestTrackMix(t *testing.T) {
	song := func(id string) string { return `{"SNG_ID":"` + id + `","SNG_TITLE":"S` + id + `","DURATION":"9"}` }
	for _, tt := range []struct{ name, results, want string }{
		{"the seed first", `{"data":[` + song("7") + `,` + song("8") + `],"count":2,"total":2,"version":"totalreco","clearRemainingTracks":true}`, "7 8"},
		{"without the seed", `{"data":[` + song("8") + `]}`, "8"},
		{"no songs", `{"data":[],"count":0}`, ""},
		{"nothing", `[]`, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := New("dummy")
			loggedInPremium(c)
			var asked []string
			c.http = &http.Client{Transport: rtFunc(func(r *http.Request) (*http.Response, error) {
				b, _ := io.ReadAll(r.Body)
				asked = append(asked, r.Method+" "+r.URL.Query().Get("method")+" "+string(b))
				return jsonResponse([]byte(`{"error":[],"results":` + tt.results + `}`)), nil
			})}
			got, err := c.TrackMix("7")
			if err != nil {
				t.Fatal(err)
			}
			var ids []string
			for _, s := range got {
				ids = append(ids, s.ID)
			}
			if strings.Join(ids, " ") != tt.want {
				t.Errorf("songs = %v, want %q", ids, tt.want)
			}
			const start = "POST song.getSearchTrackMix "
			var body map[string]any
			if len(asked) != 1 || !strings.HasPrefix(asked[0], start) || json.Unmarshal([]byte(asked[0][len(start):]), &body) != nil ||
				fmt.Sprint(body) != fmt.Sprint(map[string]any{"sng_id": "7", "start_with_input_track": true}) || body["sng_id"] != "7" {
				t.Errorf("asked %q", asked)
			}
		})
	}
}

func TestTrackMixWithoutASong(t *testing.T) {
	c := New("dummy")
	loggedInPremium(c)
	c.http = &http.Client{Transport: rtFunc(func(*http.Request) (*http.Response, error) {
		t.Error("Deezer is asked")
		return nil, fmt.Errorf("no network")
	})}
	for _, id := range []string{"", "inspired-by"} {
		if _, err := c.TrackMix(id); err == nil {
			t.Errorf("a mix of %q", id)
		}
	}
}
