package odmobile

import (
	"fmt"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/bridge"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
)

// Explore returns the genres, the themed radios and the editors' picks, with
// names in lang ("fr"): {genres,stations:[{id,name,artworkUrl}],albums}.
func Explore(lang string) string {
	return withClient(func(c *deezer.Client) (any, error) {
		p, err := c.Explore(lang)
		if err != nil {
			return nil, err
		}
		return bridge.FromExplore(*p), nil
	})
}

// GenreCharts returns the charts of a genre, in the shape of Charts.
func GenreCharts(genreID string) string {
	c := curClient()
	if c == nil {
		return jstr(nil, fmt.Errorf("not logged in"))
	}
	ch, err := c.Charts(genreID)
	if err != nil {
		return jstr(nil, err)
	}
	return searchJSON(c.UserID(), ch.Tracks, ch.Albums, ch.Artists, ch.Playlists)
}

// StationTracks returns a new set of songs from a themed radio: {tracks:[...]}.
func StationTracks(id string) string {
	return withClient(func(c *deezer.Client) (any, error) {
		ts, err := c.StationTracks(id)
		return map[string]any{"tracks": bridge.FromTracks(ts)}, err
	})
}
