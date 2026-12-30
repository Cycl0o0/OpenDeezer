package deezer

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// This file holds write operations against the user's library/playlists. All go
// through gw-light and require a logged-in session. The exact gw method+param
// shapes follow the long-standing community/deemix conventions; they cannot be
// exercised without a live Premium account, so treat them as needing real-world
// validation before relying on them.

// AddFavoriteTrack likes a track (adds it to Liked Songs).
func (c *Client) AddFavoriteTrack(trackID string) error {
	return c.trackFavorite(c.current(), trackID, true)
}

// RemoveFavoriteTrack unlikes a track.
func (c *Client) RemoveFavoriteTrack(trackID string) error {
	return c.trackFavorite(c.current(), trackID, false)
}

func (c *Client) trackFavorite(listener session, trackID string, on bool) error {
	method := "favorite_song.remove"
	if on {
		method = "favorite_song.add"
	}
	_, err := c.gwFor(listener, method, fmt.Sprintf(`{"SNG_ID":%s}`, jsonEsc(trackID)))
	return err
}

// ErrPlaylistReadOnly is returned (wrapped) by AddToPlaylist and
// RemoveFromPlaylist when Deezer refuses the change because the signed-in
// account may not edit that playlist: it belongs to someone else and is not
// collaborative, or Deezer denied permission outright. Test with
// errors.Is(err, ErrPlaylistReadOnly).
var ErrPlaylistReadOnly = errors.New("playlist can't be edited by this account")

// CanEditPlaylist reports whether the signed-in profile may add or remove
// tracks in p, going by what Deezer said about it: the playlist is the
// profile's own, or it is collaborative. Use it on a Playlist from Playlists or
// PlaylistInfo; search and chart results don't carry the collaborative flag, so
// someone else's collaborative playlist reads as not editable there until
// PlaylistInfo is asked.
func (c *Client) CanEditPlaylist(p Playlist) bool {
	return p.EditableBy(c.uid())
}

// AddToPlaylist appends a track to a playlist: one of the user's own, or a
// collaborative one. Deezer decides; a refusal on a playlist the account may
// not edit comes back as ErrPlaylistReadOnly.
func (c *Client) AddToPlaylist(playlistID, trackID string) error {
	return c.addToPlaylist(c.current(), playlistID, trackID)
}

func (c *Client) addToPlaylist(listener session, playlistID, trackID string) error {
	_, err := c.gwFor(listener, "playlist.addSongs",
		fmt.Sprintf(`{"playlist_id":%s,"songs":[[%s,0]]}`, jsonEsc(playlistID), jsonEsc(trackID)))
	return c.playlistWriteErr(playlistID, err)
}

// RemoveFromPlaylist removes a track from a playlist, under the same rule as
// AddToPlaylist.
func (c *Client) RemoveFromPlaylist(playlistID, trackID string) error {
	return c.removeFromPlaylist(c.current(), playlistID, trackID)
}

func (c *Client) removeFromPlaylist(listener session, playlistID, trackID string) error {
	_, err := c.gwFor(listener, "playlist.deleteSongs",
		fmt.Sprintf(`{"playlist_id":%s,"songs":[[%s,0]]}`, jsonEsc(playlistID), jsonEsc(trackID)))
	return c.playlistWriteErr(playlistID, err)
}

// playlistWriteErr turns a refused playlist write into ErrPlaylistReadOnly when
// the refusal is about permission. The write is always sent first, so Deezer
// stays the judge of who may edit and a wrong guess here can't block a change
// it would have accepted.
//
// Only an answer from Deezer is classified (a network or login failure passes
// through). gw names a denial PERMISSION_ERROR on reads; whether writes use the
// same key is not established, so any other refusal is checked against the
// playlist itself: someone else's, not collaborative, means read-only. A
// refusal on a playlist the account may edit (say, a track already in it) is
// returned as Deezer gave it.
func (c *Client) playlistWriteErr(playlistID string, err error) error {
	var ge *gwAPIError
	if err == nil || !errors.As(err, &ge) {
		return err
	}
	if !strings.Contains(ge.detail, "PERMISSION") {
		p, ierr := c.PlaylistInfo(playlistID)
		if ierr != nil || p.OwnerID == "" || c.CanEditPlaylist(p) {
			return err
		}
	}
	return fmt.Errorf("%w: %w", ErrPlaylistReadOnly, err)
}

// songsArray builds a gw "songs" payload: [["id",0],["id",0],...].
func songsArray(trackIDs []string) string {
	if len(trackIDs) == 0 {
		return "[]"
	}
	parts := make([]string, len(trackIDs))
	for i, id := range trackIDs {
		parts[i] = fmt.Sprintf(`[%s,0]`, jsonEsc(id))
	}
	return "[" + strings.Join(parts, ",") + "]"
}

// CreatePlaylist creates a new playlist (optionally seeded with tracks) and
// returns its id.
func (c *Client) CreatePlaylist(title string, trackIDs []string) (string, error) {
	return c.createPlaylist(c.current(), title, trackIDs)
}

// LibraryWriter changes the library of the listener it was made for, and refuses
// once somebody else is listening. A change that had to wait, or a long run of
// them such as a restored backup, then cannot reach another profile.
type LibraryWriter struct{ listener LibraryReader }

// LibraryWriter captures the current account and profile identifiers.
func (c *Client) LibraryWriter() LibraryWriter { return LibraryWriter{listener: c.LibraryReader()} }

// Profile returns the listener it was made for.
func (w LibraryWriter) Profile() string { return w.listener.profile }

// AddFavoriteTrack is Client.AddFavoriteTrack for that listener.
func (w LibraryWriter) AddFavoriteTrack(trackID string) error {
	return w.trackFavorite(trackID, true)
}

// RemoveFavoriteTrack is Client.RemoveFavoriteTrack for that listener.
func (w LibraryWriter) RemoveFavoriteTrack(trackID string) error {
	return w.trackFavorite(trackID, false)
}

func (w LibraryWriter) trackFavorite(trackID string, on bool) error {
	s, err := w.listener.snapshot()
	if err != nil {
		return err
	}
	return w.listener.client.trackFavorite(s, trackID, on)
}

// RemoveFromPlaylist is Client.RemoveFromPlaylist for that listener.
func (w LibraryWriter) RemoveFromPlaylist(playlistID, trackID string) error {
	s, err := w.listener.snapshot()
	if err != nil {
		return err
	}
	return w.listener.client.removeFromPlaylist(s, playlistID, trackID)
}

// DeletePlaylist is Client.DeletePlaylist for that listener.
func (w LibraryWriter) DeletePlaylist(playlistID string) error {
	s, err := w.listener.snapshot()
	if err != nil {
		return err
	}
	return w.listener.client.deletePlaylist(s, playlistID)
}

// NowPlaying is Client.NowPlaying for that listener, whose history it goes into.
func (w LibraryWriter) NowPlaying(trackID string) error {
	s, err := w.listener.snapshot()
	if err != nil {
		return err
	}
	return w.listener.client.nowPlaying(s, trackID)
}

// CreatePlaylist is Client.CreatePlaylist for that listener.
func (w LibraryWriter) CreatePlaylist(title string, trackIDs []string) (string, error) {
	s, err := w.listener.snapshot()
	if err != nil {
		return "", err
	}
	return w.listener.client.createPlaylist(s, title, trackIDs)
}

func (c *Client) createPlaylist(listener session, title string, trackIDs []string) (string, error) {
	t, _ := json.Marshal(title) // JSON-escape the title
	body := fmt.Sprintf(`{"title":%s,"description":"","songs":%s,"status":0}`,
		t, songsArray(trackIDs))
	b, err := c.gwFor(listener, "playlist.create", body)
	if err != nil {
		return "", err
	}
	// gw returns the new playlist id as results (a bare number) or an object.
	var r struct {
		Results json.RawMessage `json:"results"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return "", err
	}
	s := strings.Trim(strings.TrimSpace(string(r.Results)), `"`)
	if s == "" || s == "null" {
		return "", fmt.Errorf("playlist.create: no id returned")
	}
	return s, nil
}

// RenamePlaylist changes a playlist's title.
func (c *Client) RenamePlaylist(playlistID, title string) error {
	return c.renamePlaylist(c.current(), playlistID, title)
}

func (c *Client) renamePlaylist(listener session, playlistID, title string) error {
	t, _ := json.Marshal(title)
	_, err := c.gwFor(listener, "playlist.update",
		fmt.Sprintf(`{"playlist_id":%s,"title":%s}`, jsonEsc(playlistID), t))
	return err
}

// DeletePlaylist deletes a playlist the user owns.
func (c *Client) DeletePlaylist(playlistID string) error {
	return c.deletePlaylist(c.current(), playlistID)
}

func (c *Client) deletePlaylist(listener session, playlistID string) error {
	_, err := c.gwFor(listener, "playlist.delete", fmt.Sprintf(`{"playlist_id":%s}`, jsonEsc(playlistID)))
	return err
}

// EditPlaylistFor pins a delayed native action to the session that passed
// the identity check. A profile switch cannot retarget the gateway request.
func (c *Client) EditPlaylistFor(root, profile, action, id, value string) error {
	listener := c.current()
	if root == "" || !libraryID(profile) || listener.rootID != root || listener.userID != profile {
		return errListenerChanged
	}
	switch action {
	case "create":
		var tracks []string
		if value != "" {
			if !libraryID(value) {
				return errors.New("invalid initial track")
			}
			tracks = []string{value}
		}
		_, err := c.createPlaylist(listener, id, tracks)
		return err
	case "add", "remove":
		if libraryID(id) && libraryID(value) {
			if action == "add" {
				return c.addToPlaylist(listener, id, value)
			}
			return c.removeFromPlaylist(listener, id, value)
		}
	case "rename":
		if libraryID(id) {
			return c.renamePlaylist(listener, id, value)
		}
	case "delete":
		if libraryID(id) {
			return c.deletePlaylist(listener, id)
		}
	}
	return errors.New("invalid playlist edit")
}
