package bridge

import "github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"

// Search is what a search found on the native JSON wire. Next has the index
// where the results of a type ("track", "album", "artist", "playlist",
// "podcast") go on; a type without more results is not in it.
type Search struct {
	Tracks    []Track        `json:"tracks"`
	Albums    []Album        `json:"albums"`
	Artists   []ArtistInfo   `json:"artists"`
	Playlists []Playlist     `json:"playlists"`
	Podcasts  []Podcast      `json:"podcasts"`
	Next      map[string]int `json:"next"`
}

// FromSearch converts search results to their native wire representation, for
// the Deezer user userID.
func FromSearch(p deezer.SearchPage, userID string) Search {
	return Search{
		Tracks:    FromTracks(p.Tracks),
		Albums:    FromAlbums(p.Albums),
		Artists:   FromArtistInfos(p.Artists),
		Playlists: FromPlaylistsFor(p.Playlists, userID),
		Podcasts:  FromPodcasts(p.Podcasts),
		Next:      p.Next,
	}
}
