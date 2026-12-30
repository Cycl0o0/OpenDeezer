package deezer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer/pipe"
)

var errUnknownFavorite = errors.New("favorite change was not confirmed")

func libraryID(s string) bool {
	n, err := strconv.ParseUint(s, 10, 64)
	return err == nil && n > 0 && strconv.FormatUint(n, 10) == s
}

// profileRows keeps the paging offset tied to the raw rows, including
// unavailable items. An ignored index must not loop over the same page forever.
func profileRows[T any](c *Client, listener session, tab string, decode func(json.RawMessage) (string, T)) ([]T, error) {
	if !libraryID(listener.userID) {
		return nil, pipe.ErrUnauthorized
	}
	const size = 100
	var out []T
	var previousPage string
	seen := map[string]bool{}
	for index := 0; ; {
		if index >= maxTracks {
			return nil, errors.New("profile shelf exceeds paging limit")
		}
		req := fmt.Sprintf(`{"user_id":%s,"tab":%s,"nb":%d,"index":%d}`, listener.userID, jsonEsc(tab), size, index)
		current := c.current()
		if !listener.sameListener(current) {
			return nil, errListenerChanged
		}
		b, err := c.gwFor(current, "deezer.pageProfile", req)
		if err != nil {
			return nil, err
		}
		var reply struct {
			Results struct {
				Tab map[string]struct {
					Data  json.RawMessage `json:"data"`
					Total gwLoose         `json:"total"`
				} `json:"TAB"`
			} `json:"results"`
		}
		if json.Unmarshal(b, &reply) != nil {
			return nil, errors.New("invalid profile response")
		}
		page := reply.Results.Tab[tab]
		if len(page.Data) == 0 || string(page.Data) == "null" {
			return nil, errors.New("missing profile shelf")
		}
		var rows []json.RawMessage
		if json.Unmarshal(page.Data, &rows) != nil {
			return nil, errors.New("invalid profile page")
		}
		if len(rows) > 0 && previousPage == string(page.Data) {
			return nil, errors.New("repeated profile page")
		}
		previousPage = string(page.Data)
		for _, raw := range rows {
			id, v := decode(raw)
			if libraryID(id) && !seen[id] {
				seen[id] = true
				out = append(out, v)
			}
		}
		index += len(rows)
		total, _ := strconv.Atoi(string(page.Total))
		// A partial shelf cannot establish that an item is absent.
		if len(rows) == 0 && index < total {
			return nil, errors.New("incomplete profile shelf")
		}
		if total > 0 && index >= total || total <= 0 && len(rows) < size {
			break
		}
	}
	if !listener.sameListener(c.current()) {
		return nil, errListenerChanged
	}
	return out, nil
}

// FavoriteAlbums returns saved albums of the active listener.
func (c *Client) FavoriteAlbums() ([]Album, error) {
	return c.favoriteAlbums(c.current())
}

func (c *Client) favoriteAlbums(listener session) ([]Album, error) {
	return profileRows(c, listener, "albums", func(raw json.RawMessage) (string, Album) {
		var d struct {
			ID         gwLoose `json:"ALB_ID"`
			Title      string  `json:"ALB_TITLE"`
			Picture    string  `json:"ALB_PICTURE"`
			ArtistID   gwLoose `json:"ART_ID"`
			ArtistName string  `json:"ART_NAME"`
		}
		if json.Unmarshal(raw, &d) != nil {
			return "", Album{}
		}
		a := Album{ID: string(d.ID), Name: d.Title, ArtworkURL: gwCover(d.Picture)}
		if d.ArtistName != "" {
			a.Artists = []Artist{{ID: string(d.ArtistID), Name: d.ArtistName}}
		}
		return a.ID, a
	})
}

// FavoriteArtists returns the listener's followed artists.
func (c *Client) FavoriteArtists() ([]ArtistInfo, error) {
	return c.favoriteArtists(c.current())
}

func (c *Client) favoriteArtists(listener session) ([]ArtistInfo, error) {
	return profileRows(c, listener, "artists", func(raw json.RawMessage) (string, ArtistInfo) {
		var d struct {
			ID      gwLoose `json:"ART_ID"`
			Name    string  `json:"ART_NAME"`
			Picture string  `json:"ART_PICTURE"`
			Fans    gwLoose `json:"NB_FAN"`
		}
		if json.Unmarshal(raw, &d) != nil {
			return "", ArtistInfo{}
		}
		a := ArtistInfo{ID: string(d.ID), Name: d.Name}
		if d.Picture != "" {
			a.ArtworkURL = strings.Replace(gwCover(d.Picture), "/cover/", "/artist/", 1)
		}
		a.NbFans, _ = strconv.Atoi(string(d.Fans))
		return a.ID, a
	})
}

// SetFavoriteAlbum changes the active listener's saved albums.
func (c *Client) SetFavoriteAlbum(id string, on bool) error {
	return c.albumFavorite(c.current(), id, on)
}

func (c *Client) albumFavorite(listener session, id string, on bool) error {
	if !libraryID(id) {
		return errors.New("invalid album id")
	}
	method := "album.deleteFavorite"
	if on {
		method = "album.addFavorite"
	}
	b, err := c.gwFor(listener, method, fmt.Sprintf(`{"ALB_ID":"%s","CTXT":{"id":"%s","t":"album_page"}}`, id, id))
	if err != nil {
		return err
	}
	var ack struct {
		Results gwLoose `json:"results"`
	}
	if json.Unmarshal(b, &ack) != nil || ack.Results != "true" {
		return errUnknownFavorite
	}
	return nil
}

// SetFavoriteArtist follows or unfollows an artist.
func (c *Client) SetFavoriteArtist(id string, on bool) error {
	return c.artistFavorite(c.current(), id, on)
}

func (c *Client) artistFavorite(listener session, id string, on bool) error {
	op, field := "RemoveArtistFromFavorite", "removeArtistFromFavorite"
	if on {
		op, field = "AddArtistFavorite", "addArtistToFavorite"
	}
	return c.favorite(listener, "artist", id, on, op, field)
}

// SetFavoritePlaylist changes the follow relationship, leaving the playlist intact.
func (c *Client) SetFavoritePlaylist(id string, on bool) error {
	return c.playlistFavorite(c.current(), id, on)
}

func (c *Client) playlistFavorite(listener session, id string, on bool) error {
	op, field := "RemovePlaylistFromFavorite", "removePlaylistFromFavorite"
	if on {
		op, field = "AddPlaylistToFavorite", "addPlaylistToFavorite"
	}
	return c.favorite(listener, "playlist", id, on, op, field)
}

func (c *Client) favorite(listener session, kind, id string, on bool, name, field string) error {
	if !libraryID(id) {
		return fmt.Errorf("invalid %s id", kind)
	}
	key := kind + "Id"
	extra := ""
	if name == "AddArtistFavorite" {
		extra = "favoritedAt"
	}
	// The operation, field and variable names are all constants of this package.
	// The selected resource ID travels only in variables.
	doc := fmt.Sprintf(`mutation %s($%s: String!) { %s(%s: $%s) { %s %s { id isFavorite __typename } __typename } }`, name, key, field, key, key, extra, kind)
	var data map[string]map[string]json.RawMessage
	err := c.graphFor(context.Background(), listener, pipe.Request{OperationName: name, Query: doc, Variables: map[string]any{key: id}}, &data)
	if err != nil {
		return err
	}
	var result struct {
		ID       gwLoose `json:"id"`
		Favorite *bool   `json:"isFavorite"`
	}
	if json.Unmarshal(data[field][kind], &result) != nil || string(result.ID) != id || result.Favorite == nil || *result.Favorite != on {
		return errUnknownFavorite
	}
	return nil
}

// SetLibraryFavorite binds a native selection to the account and profile that
// displayed it. Use the checked snapshot even if a switch races dispatch.
func (c *Client) SetLibraryFavorite(root, profile, kind, id string, on bool) error {
	listener := c.current()
	if root == "" || !libraryID(profile) || listener.rootID != root || listener.userID != profile {
		return errListenerChanged
	}
	var err error
	switch kind {
	case "track":
		if !libraryID(strings.TrimPrefix(id, "-")) { // negative: a song the listener uploaded
			return errors.New("invalid track id")
		}
		err = c.trackFavorite(listener, id, on)
	case "album":
		err = c.albumFavorite(listener, id, on)
	case "artist":
		err = c.artistFavorite(listener, id, on)
	case "playlist":
		err = c.playlistFavorite(listener, id, on)
	default:
		return errors.New("unknown library item")
	}
	if !listener.sameListener(c.current()) {
		return errListenerChanged
	}
	return err
}

// LibraryShelves uses one listener across all three tabs. A nil slice denotes
// an unavailable tab, while a confirmed empty tab has a non-nil empty slice.
type LibraryShelves struct {
	Albums    []Album
	Artists   []ArtistInfo
	Playlists []Playlist
}

func (c *Client) LibraryShelves(root, profile string) (LibraryShelves, error) {
	listener := c.current()
	if root == "" || listener.rootID != root || listener.userID != profile {
		return LibraryShelves{}, errListenerChanged
	}
	var out LibraryShelves
	if albums, err := c.favoriteAlbums(listener); err == nil {
		out.Albums = append([]Album{}, albums...)
	}
	if artists, err := c.favoriteArtists(listener); err == nil {
		out.Artists = append([]ArtistInfo{}, artists...)
	}
	lists, err := c.libraryPlaylists(listener)
	if err == nil {
		out.Playlists = append([]Playlist{}, lists...)
	}
	if !listener.sameListener(c.current()) {
		return LibraryShelves{}, errListenerChanged
	}
	return out, nil
}

// LibraryPlaylists preserves missing creator information. Membership alone
// cannot establish permission to rename or delete a playlist.
func (c *Client) LibraryPlaylists() ([]Playlist, error) {
	return c.libraryPlaylists(c.current())
}

func (c *Client) libraryPlaylists(listener session) ([]Playlist, error) {
	return profileRows(c, listener, "playlists", func(raw json.RawMessage) (string, Playlist) {
		var d gwPlaylistDTO
		if json.Unmarshal(raw, &d) != nil {
			return "", Playlist{}
		}
		p := d.toPlaylist()
		return p.ID, p
	})
}

// A missing page cannot establish which tracks are absent, even after
// earlier pages worked. Use the same session for each request.
func (c *Client) favoriteTracksStrict(listener session) ([]Track, error) {
	if !libraryID(listener.userID) {
		return nil, pipe.ErrUnauthorized
	}
	extra := fmt.Sprintf(`"user_id":%s`, jsonEsc(listener.userID))
	total := -1
	tracks, err := collectTrackPagesStrict(func(start, nb int) ([]Track, error) {
		if !listener.sameListener(c.current()) {
			return nil, errListenerChanged
		}
		return c.readTrackPage(listener, "favorite_song.getList", extra, start, nb, &total)
	})
	if !listener.sameListener(c.current()) {
		return nil, errListenerChanged
	}
	if err == nil && total >= 0 && len(tracks) != total {
		return nil, errors.New("incomplete liked songs")
	}
	return tracks, err
}

// LibraryReader binds independent shelf requests to the identity selected
// before authorization. It keeps IDs only and never retains a session token.
type LibraryReader struct {
	client        *Client
	root, profile string
}

// LibraryReader takes a snapshot before a controller's grant is checked.
func (c *Client) LibraryReader() LibraryReader {
	root, profile := c.Identity()
	return LibraryReader{client: c, root: root, profile: profile}
}

// Profile returns the selected listener for playlist permission checks.
func (r LibraryReader) Profile() string { return r.profile }

// Current reports whether the original listener is still signed in.
func (r LibraryReader) Current() bool {
	if r.client == nil || r.root == "" || !libraryID(r.profile) {
		return false
	}
	root, profile := r.client.Identity()
	return root == r.root && profile == r.profile
}

func (r LibraryReader) snapshot() (session, error) {
	if r.client == nil || r.root == "" || !libraryID(r.profile) {
		return session{}, errListenerChanged
	}
	s := r.client.current()
	if s.rootID != r.root || s.userID != r.profile {
		return session{}, errListenerChanged
	}
	return s, nil
}

func (r LibraryReader) Albums() ([]Album, error) {
	s, err := r.snapshot()
	if err != nil {
		return nil, err
	}
	return r.client.favoriteAlbums(s)
}

func (r LibraryReader) Artists() ([]ArtistInfo, error) {
	s, err := r.snapshot()
	if err != nil {
		return nil, err
	}
	return r.client.favoriteArtists(s)
}

func (r LibraryReader) Playlists() ([]Playlist, error) {
	s, err := r.snapshot()
	if err != nil {
		return nil, err
	}
	return r.client.libraryPlaylists(s)
}

func (r LibraryReader) Tracks() ([]Track, error) {
	s, err := r.snapshot()
	if err != nil {
		return nil, err
	}
	return r.client.favoriteTracksStrict(s)
}
