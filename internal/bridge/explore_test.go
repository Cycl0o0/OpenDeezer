package bridge

import (
	"encoding/json"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
)

func TestExploreWire(t *testing.T) {
	for _, tt := range []struct {
		page deezer.ExplorePage
		want string
	}{
		{deezer.ExplorePage{}, `{"genres":[],"stations":[],"albums":[]}`},
		{deezer.ExplorePage{Genres: []deezer.Genre{{ID: "132", Name: "Pop", ArtworkURL: "u"}}, Stations: []deezer.Station{{ID: "1", Name: "Hits"}}},
			`{"genres":[{"id":"132","name":"Pop","artworkUrl":"u"}],"stations":[{"id":"1","name":"Hits","artworkUrl":""}],"albums":[]}`},
	} {
		if b, err := json.Marshal(FromExplore(tt.page)); err != nil || string(b) != tt.want {
			t.Errorf("explore = %s, %v\nwant %s", b, err, tt.want)
		}
	}
}
