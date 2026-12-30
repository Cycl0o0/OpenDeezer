// Package nativelibrary is what the native apps read of the account: its
// shelves, and the changes they make to a playlist.
package nativelibrary

import (
	"errors"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/bridge"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
)

// Library is the shelves of one listener. Missing shelves are unavailable. A
// successfully read empty shelf is [].
// Owned playlists are included for browsing, but never offer an unfollow action.
type Library struct {
	Listener  string              `json:"listener"`
	Albums    []bridge.Album      `json:"albums"`
	Artists   []bridge.ArtistInfo `json:"artists"`
	Playlists []bridge.Playlist   `json:"playlists"`
}

var errLibraryListener = errors.New("library listener unavailable or changed")

func ReadLibrary(c *deezer.Client) (Library, error) {
	if c == nil {
		return Library{}, errLibraryListener
	}
	root, profile := c.Identity()
	owner := session.FromIdentity(root, profile).Key()
	if owner == "" {
		return Library{}, errLibraryListener
	}
	rows, err := c.LibraryShelves(root, profile)
	if err != nil {
		return Library{}, err
	}
	l := Library{Listener: owner}
	if rows.Albums != nil {
		l.Albums = bridge.FromAlbums(rows.Albums)
	}
	if rows.Artists != nil {
		l.Artists = bridge.FromArtistInfos(rows.Artists)
	}
	if rows.Playlists != nil {
		l.Playlists = bridge.FromPlaylistsFor(rows.Playlists, profile)
	}
	return l, nil
}

func SetLibraryFavorite(c *deezer.Client, owner, kind, id string, on bool) error {
	if c == nil || owner == "" {
		return errLibraryListener
	}
	root, profile := c.Identity()
	if session.FromIdentity(root, profile).Key() != owner {
		return errLibraryListener
	}
	return c.SetLibraryFavorite(root, profile, kind, id, on)
}
