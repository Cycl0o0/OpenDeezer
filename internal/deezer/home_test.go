package deezer

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	odlog "github.com/Cycl0o0/OpenDeezer/v4/internal/log"
)

// homeClient answers page.get with the answers in turn and logins with a new
// token, and records the requests for the page.
func homeClient(t *testing.T, answers ...string) (*Client, *[]*http.Request) {
	t.Helper()
	c := New("dummy")
	loggedInPremium(c)
	var asked []*http.Request
	c.http = &http.Client{Transport: rtFunc(func(r *http.Request) (*http.Response, error) {
		switch q := r.URL.Query(); q.Get("method") {
		case "page.get":
			asked = append(asked, r)
			if len(answers) == 0 {
				return nil, fmt.Errorf("one request too many")
			}
			a := answers[0]
			answers = answers[1:]
			return jsonResponse([]byte(a)), nil
		case "deezer.getUserData":
			return loginResponseForTest(), nil
		default:
			return nil, fmt.Errorf("unexpected method %q", q.Get("method"))
		}
	})}
	return c, &asked
}

func homeAnswer(sections string) string {
	return `{"error":[],"results":{"version":"2.5","page_id":"home","sections":` + sections + `}}`
}

func TestHomeReadsSections(t *testing.T) {
	c, asked := homeClient(t, homeAnswer(`[
		{"layout":"horizontal-grid","title":"Made for you","hasMoreItems":true,"items":[
			{"type":"playlist","id":"11","title":"card title","data":{"PLAYLIST_ID":"11","TITLE":"Morning","NB_SONG":40,"PARENT_USERNAME":"Editor","PARENT_USER_ID":"140","STATUS":2,"PLAYLIST_PICTURE":"aa","PICTURE_TYPE":"cover"}},
			{"type":"album","data":{"ALB_ID":22,"ALB_TITLE":"South","ALB_PICTURE":"bb","ART_ID":"5","ART_NAME":"Nina"}},
			{"type":"artist","data":{"ART_ID":"5","ART_NAME":"Nina","ART_PICTURE":"cc","NB_FAN":"1200"}},
			{"type":"show","data":{"SHOW_ID":"33","SHOW_NAME":"Science","SHOW_DESCRIPTION":"Weekly","SHOW_ART_MD5":"dd"}},
			{"type":"track","data":{"SNG_ID":"44","SNG_TITLE":"Song","DURATION":"61","ART_ID":"5","ART_NAME":"Nina","ALB_TITLE":"South","ALB_PICTURE":"bb"}}
		]}]`))
	got, err := c.Home("fr-CA")
	if err != nil {
		t.Fatal(err)
	}
	pic := func(p string) string {
		return "https://e-cdns-images.dzcdn.net/images/" + p + "/250x250-000000-80-0-0.jpg"
	}
	nina := []Artist{{ID: "5", Name: "Nina"}}
	want := []HomeSection{{Title: "Made for you", Cards: []HomeCard{
		{Playlist: &Playlist{ID: "11", Name: "Morning", Owner: "Editor", OwnerID: "140", Collaborative: true, TrackCount: 40, ArtworkURL: pic("cover/aa")}},
		{Album: &Album{ID: "22", Name: "South", Artists: nina, ArtworkURL: pic("cover/bb")}},
		{Artist: &ArtistInfo{ID: "5", Name: "Nina", NbFans: 1200, ArtworkURL: pic("artist/cc")}},
		{Podcast: &Podcast{ID: "33", Name: "Science", Description: "Weekly", ArtworkURL: pic("talk/dd")}},
		{Track: &Track{ID: "44", Name: "Song", DurationMS: 61000, Artists: nina, AlbumName: "South", ArtworkURL: pic("cover/bb")}},
	}}}
	if !reflect.DeepEqual(got, want) {
		g, _ := json.Marshal(got)
		w, _ := json.Marshal(want)
		t.Errorf("Home:\n%s\nwant:\n%s", g, w)
	}

	r := (*asked)[0]
	if r.Method != http.MethodGet {
		t.Errorf("the page is asked for with %s", r.Method)
	}
	if r.Body != nil {
		if b, _ := io.ReadAll(r.Body); len(b) > 0 {
			t.Errorf("the request has a body: %s", b)
		}
	}
	var in struct {
		PAGE, LANG string
		SUPPORT    map[string][]string
	}
	if err := json.Unmarshal([]byte(r.URL.Query().Get("gateway_input")), &in); err != nil {
		t.Fatal(err)
	}
	if in.PAGE != "home" || in.LANG != "fr" || len(in.SUPPORT["horizontal-grid"]) == 0 {
		t.Errorf("input = %+v", in)
	}
}

// "Mixes inspired by…" holds songs, and each stands for a mix. A card that does
// not say clearly which song that is stays out.
func TestHomeCardsThatStartAMix(t *testing.T) {
	song := func(id, more string) string {
		return `{"type":"track","data":{"SNG_ID":"` + id + `","SNG_TITLE":"Song ` + id + `"}` + more + `}`
	}
	c, asked := homeClient(t, homeAnswer(`[
		{"layout":"horizontal-list","title":"Mixes inspired by…","items":[
			`+song("1", `,"id":"1","target":"/track/1?a=2&b=3"`)+`,
			`+song("2", ``)+`,
			`+song("3", `,"id":"card-3","target":{"odd":true}`)+`,
			`+song("4", `,"id":"40"`)+`,
			`+song("5", `,"id":"5","target":"/track/50?a=5"`)+`,
			{"type":"track","id":"6","title":"No song","target":"/track/6"},
			{"type":"smarttracklist","id":"inspired-by-7","title":"Another kind","data":{"SMARTTRACKLIST_ID":"inspired-by-7"},"target":"/smarttracklist/inspired-by-7"},
			{"type":"album","id":"8","title":"An album"}
		]},
		{"layout":"horizontal-grid","title":"Songs","items":[`+song("1", `,"id":"1","target":"/track/1"`)+`]},
		{"title":"No layout","items":[`+song("1", ``)+`]}]`))
	got, err := c.Home("en")
	if err != nil {
		t.Fatal(err)
	}
	var cards []string
	for _, s := range got {
		for _, card := range s.Cards {
			switch {
			case card.Track != nil:
				cards = append(cards, fmt.Sprint("song ", card.Track.ID, " ", card.Mix))
			case card.Album != nil:
				cards = append(cards, fmt.Sprint("album ", card.Album.ID, " ", card.Mix))
			}
		}
		cards = append(cards, "|")
	}
	if got, want := strings.Join(cards, ", "), "song 1 true, song 2 true, song 3 true, album 8 false, |, song 1 false, |, song 1 false, |"; got != want {
		t.Errorf("cards = %s\nwant    %s", got, want)
	}
	var in struct{ SUPPORT map[string][]string }
	if err := json.Unmarshal([]byte((*asked)[0].URL.Query().Get("gateway_input")), &in); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(in.SUPPORT["horizontal-list"], []string{"song", "track"}) {
		t.Errorf("SUPPORT = %v", in.SUPPORT)
	}
}

// Nothing on the page may cost the listener the rest of it.
func TestHomeLeavesOutWhatItDoesNotKnow(t *testing.T) {
	c, _ := homeClient(t, homeAnswer(`[
		null, "text", 7, {"title":["odd"],"items":[{"type":"album","id":"1","title":"A"}]},
		{"title":"Items of another shape","items":{"a":1}},
		{"title":"Only things the app cannot open","items":[{"type":"smarttracklist","id":"9","title":"Mix"},{"type":"external-link","title":"Offer"}]},
		{"title":"","items":[{"type":"album","id":"1","title":"No heading"}]},
		{"title":"Kept","items":[null, 3, {"type":{}},
			{"type":"album","title":"No id"},
			{"type":"album","id":"not-a-number","title":"Odd id"},
			{"type":"album","id":"2"},
			{"type":"track","id":"3","title":"No data"},
			{"type":"track","data":{"SNG_ID":"x","SNG_TITLE":"Odd"}},
			{"type":"playlist","id":4,"title":"From the card","data":null,"pictures":[{"md5":"ee","type":"playlist"}]},
			{"type":"playlist","id":"4","title":"Twice"},
			{"type":"show","id":"4","title":"Same id, another kind","data":[],"pictures":{"md5":"ff"}}
		]}]`))
	got, err := c.Home("")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Title != "Kept" || len(got[0].Cards) != 2 {
		b, _ := json.Marshal(got)
		t.Fatalf("Home = %s", b)
	}
	p := got[0].Cards[0].Playlist
	if p == nil || p.Name != "From the card" || !strings.Contains(p.ArtworkURL, "/playlist/ee/") {
		t.Errorf("playlist = %+v", p)
	}
	if s := got[0].Cards[1].Podcast; s == nil || s.ID != "4" || s.ArtworkURL != "" {
		t.Errorf("show = %+v", s)
	}
}

func TestHomeIsBounded(t *testing.T) {
	var items, sections []string
	for i := 1; i <= maxHomeCards+5; i++ {
		items = append(items, fmt.Sprintf(`{"type":"album","id":%d,"title":"A"}`, i))
	}
	for i := 0; i < maxHomeSections+5; i++ {
		sections = append(sections, `{"title":"S","items":[`+strings.Join(items, ",")+`]}`)
	}
	c, _ := homeClient(t, homeAnswer("["+strings.Join(sections, ",")+"]"))
	got, err := c.Home("en")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != maxHomeSections || len(got[0].Cards) != maxHomeCards {
		t.Errorf("%d sections of %d cards", len(got), len(got[0].Cards))
	}
}

func TestHomeWithoutSections(t *testing.T) {
	c, _ := homeClient(t, `{"error":[],"results":{}}`)
	if got, err := c.Home("en"); err != nil || len(got) != 0 {
		t.Errorf("Home = %v, %v", got, err)
	}
	c, _ = homeClient(t, `{"error":{"REQUEST_ERROR":"Wrong parameters"},"results":{}}`)
	if _, err := c.Home("en"); err == nil {
		t.Error("a refusal is not reported")
	}
}

func TestHomeSignsInAgainOnAStaleToken(t *testing.T) {
	c, asked := homeClient(t, `{"error":{"VALID_TOKEN_REQUIRED":"Invalid CSRF token"},"results":{}}`,
		homeAnswer(`[{"title":"S","items":[{"type":"album","id":"1","title":"A"}]}]`))
	got, err := c.Home("en")
	if err != nil || len(got) != 1 || len(*asked) != 2 {
		t.Errorf("Home = %v, %v after %d requests", got, err, len(*asked))
	}
}

// A page in a shape nobody has seen yet must leave a trace: the listener only
// sees the charts.
func TestHomeLogsWhenNothingIsUnderstood(t *testing.T) {
	var logged bytes.Buffer
	odlog.SetOutput(&logged)
	defer odlog.SetOutput(io.Discard)
	c, _ := homeClient(t, homeAnswer(`[{"title":"S","items":[{"kind":"album"}]}]`), homeAnswer(`[]`))
	if got, err := c.Home("en"); err != nil || len(got) != 0 {
		t.Fatalf("Home = %v, %v", got, err)
	}
	if !strings.Contains(logged.String(), "nothing understood in the 1 sections") {
		t.Errorf("log = %q", logged.String())
	}
	logged.Reset()
	if _, err := c.Home("en"); err != nil || logged.Len() > 0 {
		t.Errorf("an empty page: %v, log = %q", err, logged.String())
	}
}
