package main

import "C"

import "github.com/Cycl0o0/OpenDeezer/v4/internal/bridge"

// DZExploreJSON returns the genres, the themed radios and the editors' picks,
// with names in lang ("fr"): {genres,stations:[{id,name,artworkUrl}],albums}.
//
//export DZExploreJSON
func DZExploreJSON(lang *C.char) *C.char {
	c := signedInClient()
	if c == nil {
		return jsonStr(nil, errNotReady)
	}
	p, err := c.Explore(C.GoString(lang))
	if err != nil {
		return jsonStr(nil, err)
	}
	return jsonStr(bridge.FromExplore(*p), nil)
}

// DZGenreChartsJSON returns the charts of a genre, in the shape of
// DZChartsJSON.
//
//export DZGenreChartsJSON
func DZGenreChartsJSON(genreID *C.char) *C.char {
	c := signedInClient()
	if c == nil {
		return jsonStr(nil, errNotReady)
	}
	ch, err := c.Charts(C.GoString(genreID))
	if err != nil {
		return jsonStr(nil, err)
	}
	return jsonStr(map[string]any{
		"tracks":    bridge.FromTracks(ch.Tracks),
		"albums":    bridge.FromAlbums(ch.Albums),
		"artists":   bridge.FromArtistInfos(ch.Artists),
		"playlists": bridge.FromPlaylistsFor(ch.Playlists, c.UserID()),
	}, nil)
}

// DZStationTracksJSON returns a new set of songs from a themed radio:
// {tracks:[...]}.
//
//export DZStationTracksJSON
func DZStationTracksJSON(id *C.char) *C.char {
	c := signedInClient()
	if c == nil {
		return jsonStr(nil, errNotReady)
	}
	ts, err := c.StationTracks(C.GoString(id))
	return jsonStr(map[string]any{"tracks": bridge.FromTracks(ts)}, err)
}
