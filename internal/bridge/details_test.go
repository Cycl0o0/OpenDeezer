package bridge

import (
	"encoding/json"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
)

func TestDetailsWire(t *testing.T) {
	release := deezer.Release{Album: deezer.Album{ID: "1", Name: "Discovery"}, Type: "album", ReleaseDate: "2001-03-07"}
	for _, tt := range []struct {
		name string
		v    any
		want string
	}{
		{"album", FromAlbumDetails(deezer.AlbumDetails{Release: release, DurationMS: 5}),
			`{"id":"1","name":"Discovery","artists":[],"artworkUrl":"","type":"album","releaseDate":"2001-03-07","label":"","genres":[],"trackCount":0,"durationMs":5,"explicit":false}`},
		{"discography", FromReleases([]deezer.Release{release}),
			`[{"id":"1","name":"Discovery","artists":[],"artworkUrl":"","type":"album","releaseDate":"2001-03-07"}]`},
		{"no releases", FromReleases(nil), `[]`},
		{"track", FromTrackDetails(deezer.TrackDetails{Track: deezer.Track{ID: "2", Name: "Aerodynamic", TrackNumber: 2}, AlbumID: "1", Credits: []deezer.Credit{{Role: "composer", Names: []string{"A"}}}}),
			`{"id":"2","name":"Aerodynamic","durationMs":0,"artists":[],"artistLine":"","albumName":"","artworkUrl":"","explicit":false,"albumId":"1","trackNumber":2,"discNumber":0,"releaseDate":"","credits":[{"role":"composer","names":["A"]}]}`},
		{"track without credits", FromTrackDetails(deezer.TrackDetails{}).Credits, `[]`},
	} {
		if b, err := json.Marshal(tt.v); err != nil || string(b) != tt.want {
			t.Errorf("%s = %s, %v\nwant %s", tt.name, b, err, tt.want)
		}
	}
}
