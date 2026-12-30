package bridge

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
)

func TestFromHomeWire(t *testing.T) {
	b, err := json.Marshal(FromHome([]deezer.HomeSection{{Title: "For you", Cards: []deezer.HomeCard{
		{Track: &deezer.Track{ID: "1", Name: "Song"}},
		{Album: &deezer.Album{ID: "2", Name: "South"}},
		{Artist: &deezer.ArtistInfo{ID: "3", Name: "Nina"}},
		{Playlist: &deezer.Playlist{ID: "4", Name: "Morning", OwnerID: "140"}},
		{Podcast: &deezer.Podcast{ID: "5", Name: "Science"}},
		{},
	}}}, "140"))
	if err != nil {
		t.Fatal(err)
	}
	var got []struct {
		Title string
		Cards []map[string]json.RawMessage
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Title != "For you" || len(got[0].Cards) != 5 {
		t.Fatalf("home = %s", b)
	}
	for i, kind := range []string{"track", "album", "artist", "playlist", "podcast"} {
		c := got[0].Cards[i]
		if string(c["type"]) != `"`+kind+`"` || len(c) != 2 || len(c[kind]) == 0 {
			t.Errorf("card %d = %s, want only a %s", i, c, kind)
		}
	}
	var own struct{ CanEdit bool }
	if err := json.Unmarshal(got[0].Cards[3]["playlist"], &own); err != nil || !own.CanEdit {
		t.Errorf("the listener's own playlist cannot be edited: %s", got[0].Cards[3]["playlist"])
	}
	mix := FromHome([]deezer.HomeSection{{Title: "Mixes", Cards: []deezer.HomeCard{{Track: &deezer.Track{ID: "1"}, Mix: true}}}}, "")
	if b, _ := json.Marshal(mix[0].Cards[0]); mix[0].Cards[0].Type != "track" || !bytes.Contains(b, []byte(`"mix":true`)) {
		t.Errorf("a card that starts a mix = %s", b)
	}
	if b, _ := json.Marshal(FromHome(nil, "")); string(b) != "[]" {
		t.Errorf("no sections = %s, want []", b)
	}
}
