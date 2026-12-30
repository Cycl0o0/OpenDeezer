package odmobile

import (
	"github.com/Cycl0o0/OpenDeezer/v4/internal/bridge"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
)

// HomeSections returns the sections Deezer picks for the listener, with titles
// in lang ("fr"): {sections:[{title,cards:[{type,<type>:{...}}]}]}. The type is
// "track", "album", "artist", "playlist" or "podcast". A track card with
// "mix":true starts TrackMixJSON of its track, not the songs of its section. On an
// error or without sections, show Home alone.
func HomeSections(lang string) string {
	return withClient(func(c *deezer.Client) (any, error) {
		s, err := c.Home(lang)
		if err != nil {
			return nil, err
		}
		return map[string]any{"sections": bridge.FromHome(s, c.UserID())}, nil
	})
}
