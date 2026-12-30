package deezer

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

// PlaylistMoveLimit bounds a full replacement to one playlist browse page.
const PlaylistMoveLimit = 40

// ErrPlaylistOrderLimit means the playlist is too long to reorder safely.
var ErrPlaylistOrderLimit = errors.New("playlist exceeds the move limit")

// MoveTrack moves one row between distinct zero-based positions in the complete
// displayed order. active, when supplied, also checks the host's client slot.
// The result is the server order, including on an unconfirmed write when known.
// Reload on failure. Never automatically resubmit an unconfirmed move.
func (e PlaylistEditor) MoveTrack(id string, displayed []string, from, to int, active func() bool) ([]string, error) {
	if len(displayed) > PlaylistMoveLimit {
		return nil, ErrPlaylistOrderLimit
	}
	if !libraryID(id) || from < 0 || from >= len(displayed) || to < 0 || to >= len(displayed) || from == to {
		return nil, ErrPlaylistChanged
	}
	before := slices.Clone(displayed)
	duplicates, err := InspectTracks(before)
	if err != nil {
		return nil, ErrPlaylistUnconfirmed
	}
	if duplicates != 0 {
		return nil, ErrPlaylistDuplicates
	}

	c := e.listener.client
	current := func() bool { return e.listener.Current() && (active == nil || active()) }
	for attempt := 0; ; attempt++ {
		if !current() {
			return nil, errListenerChanged
		}
		order, err := e.readOrder(id, true)
		if err != nil {
			return nil, err
		}
		if !current() {
			return nil, errListenerChanged
		}
		if !slices.Equal(order, before) {
			return order, ErrPlaylistChanged
		}
		track := order[from]
		order = slices.Insert(slices.Delete(order, from, from+1), to, track)
		body, err := json.Marshal(struct {
			Playlist string   `json:"playlist_id"`
			Position string   `json:"position"`
			Order    []string `json:"order"`
		}{id, "0", order})
		if err != nil {
			return nil, err
		}
		// There is no conditional write. Another client can still edit between
		// the last read and this POST. gwFor would replay ambiguous token errors.
		s, err := e.listener.snapshot()
		if err != nil || !current() {
			return nil, errListenerChanged
		}
		reply, detail, failure := c.gwRaw(s, "playlist.updateOrder", string(body))
		if !current() {
			return nil, errListenerChanged
		}
		if attempt == 0 && failure == nil && orderTokenRejected(reply, detail) {
			if _, err := c.renew(s); err != nil {
				return nil, err
			}
			// Refresh permissions and the entire order before a second attempt.
			continue
		}
		actual, readErr := e.readOrder(id, false)
		if !current() {
			return nil, errListenerChanged
		}
		if strings.Contains(detail, "PERMISSION") {
			return actual, ErrPlaylistReadOnly
		}
		var ack struct {
			Results bool `json:"results"`
		}
		if failure != nil || detail != "" || json.Unmarshal(reply, &ack) != nil || !ack.Results || readErr != nil {
			return actual, ErrPlaylistUnconfirmed
		}
		if !slices.Equal(actual, order) {
			return actual, ErrPlaylistChanged
		}
		return actual, nil
	}
}

// Only a sole explicit token rejection with no claimed result permits renewal.
func orderTokenRejected(body []byte, detail string) bool {
	if detail == "" {
		return false
	}
	var reply struct {
		Error   map[string]string `json:"error"`
		Results json.RawMessage   `json:"results"`
	}
	if json.Unmarshal(body, &reply) != nil || len(reply.Error) != 1 ||
		reply.Error["VALID_TOKEN_REQUIRED"] == "" && !strings.EqualFold(reply.Error["GATEWAY_ERROR"], staleTokenText) {
		return false
	}
	switch string(reply.Results) {
	case "", "{}", "[]", "false", "null":
		return true
	}
	return false
}

func (e PlaylistEditor) readOrder(id string, checkRights bool) ([]string, error) {
	s, err := e.listener.snapshot()
	if err != nil {
		return nil, err
	}
	c := e.listener.client
	p, err := c.playlistInfoFor(s, id, true)
	if err != nil {
		return nil, err
	}
	if checkRights && !p.EditableBy(s.userID) {
		return nil, ErrPlaylistReadOnly
	}
	if p.TrackCount > PlaylistMoveLimit {
		return nil, ErrPlaylistOrderLimit
	}
	s, err = e.listener.snapshot()
	if err != nil {
		return nil, err
	}
	total := -1
	tracks, err := c.readTrackPage(s, "playlist.getSongs", `"playlist_id":`+jsonEsc(id), 0, PlaylistMoveLimit, &total)
	if !e.listener.Current() {
		return nil, errListenerChanged
	}
	if err != nil {
		return nil, err
	}
	if len(tracks) != p.TrackCount || total >= 0 && total != len(tracks) {
		return nil, ErrPlaylistChanged
	}
	ids := make([]string, len(tracks))
	for i, t := range tracks {
		if !libraryID(t.ID) {
			return nil, ErrPlaylistUnconfirmed
		}
		ids[i] = t.ID
	}
	if repeatedTracks(nil, ids) > 0 {
		return nil, ErrPlaylistDuplicates
	}
	return ids, nil
}
