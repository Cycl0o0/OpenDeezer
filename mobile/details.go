package odmobile

import (
	"github.com/Cycl0o0/OpenDeezer/v4/internal/bridge"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
)

// AlbumDetails returns an album's type, date, label, genres and length.
func AlbumDetails(id string) string {
	return withClient(func(c *deezer.Client) (any, error) {
		d, err := c.AlbumDetails(id)
		if err != nil {
			return nil, err
		}
		return bridge.FromAlbumDetails(*d), nil
	})
}

// TrackDetails returns a track with its album's id, all its artists and its
// credits.
func TrackDetails(id string) string {
	return withClient(func(c *deezer.Client) (any, error) {
		d, err := c.TrackDetails(id)
		if err != nil {
			return nil, err
		}
		return bridge.FromTrackDetails(*d), nil
	})
}

// Discography returns an artist's releases with their type, the newest first:
// {releases:[...]}.
func Discography(artistID string) string {
	return withClient(func(c *deezer.Client) (any, error) {
		rs, err := c.Discography(artistID)
		return map[string]any{"releases": bridge.FromReleases(rs)}, err
	})
}
