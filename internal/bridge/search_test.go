package bridge

import (
	"encoding/json"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
)

func TestSearchWire(t *testing.T) {
	b, err := json.Marshal(FromSearch(deezer.SearchPage{
		Podcasts: []deezer.Podcast{{ID: "9", Name: "Show"}},
		Next:     map[string]int{deezer.KindPodcast: 20},
	}, "42"))
	want := `{"tracks":[],"albums":[],"artists":[],"playlists":[],"podcasts":[{"id":"9","name":"Show","description":"","artworkUrl":"","episodeCount":0}],"next":{"podcast":20}}`
	if err != nil || string(b) != want {
		t.Errorf("wire = %s, %v\nwant %s", b, err, want)
	}
}
