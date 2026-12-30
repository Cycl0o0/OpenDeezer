package deezer

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// PlaylistMoveLimit is the longest playlist this client reads, see maxTracks. The
// move has no limit of its own.
const PlaylistMoveLimit = maxTracks

// ErrPlaylistOrderLimit means the playlist is too long to be read as a whole.
var ErrPlaylistOrderLimit = errors.New("playlist exceeds the move limit")

// ErrPlaylistOrderDiffers means that Deezer accepted a move and then showed another
// order than the one sent. It is an ErrPlaylistChanged.
var ErrPlaylistOrderDiffers = fmt.Errorf("the order on Deezer may differ: %w", ErrPlaylistChanged)

const (
	// orderPage is how many songs the web player loads at a time. The list it sends
	// for a move is all it has loaded: whole pages, or the whole playlist.
	orderPage = 40
	// orderRows is what the web player asks for to read a whole playlist. Rows from
	// one answer belong together, those of several may not.
	orderRows = 10000
)

// MoveTrack moves one row between distinct zero-based positions in the complete
// displayed order. Deezer is sent the beginning of the playlist, up to and past both
// positions. The songs after it keep their places, which is checked by reading the
// playlist again. active, when supplied, also checks the host's client slot.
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
		}{id, "0", order[:min(len(order), (max(from, to)/orderPage+1)*orderPage)]})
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
		if errors.Is(readErr, ErrPlaylistDuplicates) {
			readErr = nil // not the order that was sent, which has every song once
		}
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
			return actual, ErrPlaylistOrderDiffers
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
	ids := make([]string, 0, p.TrackCount)
	for total := -1; len(ids) < p.TrackCount; {
		s, err = e.listener.snapshot()
		if err != nil {
			return nil, err
		}
		tracks, err := c.readTrackPage(s, "playlist.getSongs", `"playlist_id":`+jsonEsc(id), len(ids), orderRows, &total)
		if !e.listener.Current() {
			return nil, errListenerChanged
		}
		if err != nil {
			return nil, err
		}
		if len(tracks) == 0 || len(ids)+len(tracks) > p.TrackCount || total >= 0 && total != p.TrackCount {
			return nil, ErrPlaylistChanged
		}
		for _, t := range tracks {
			if !libraryID(t.ID) {
				return nil, ErrPlaylistUnconfirmed
			}
			ids = append(ids, t.ID)
		}
	}
	if repeatedTracks(nil, ids) > 0 {
		return ids, ErrPlaylistDuplicates
	}
	return ids, nil
}
