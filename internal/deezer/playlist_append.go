package deezer

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
)

// ErrPlaylistDuplicates means the proposed addition needs explicit approval.
var ErrPlaylistDuplicates = errors.New("playlist contains repeated tracks")

// PlaylistAddition binds one ordered selection to its destination and listener.
// Copies share the same submission guard. Do not retain it across screen changes.
type PlaylistAddition struct {
	editor    PlaylistEditor
	id        string
	ids       []string
	existing  []string
	repeats   int
	submitted *atomic.Bool
}

// Duplicates counts added occurrences already in the playlist or earlier in this selection.
func (a PlaylistAddition) Duplicates() int { return a.repeats }

func repeatedTracks(existing, ids []string) int {
	seen := make(map[string]bool, len(existing)+len(ids))
	for _, id := range existing {
		seen[id] = true
	}
	repeats := 0
	for _, id := range ids {
		if seen[id] {
			repeats++
		}
		seen[id] = true
	}
	return repeats
}

// InspectTracks validates a queue or album before opening a new playlist
// and counts the occurrences that will need approval before creation.
func InspectTracks(ids []string) (int, error) {
	if err := validateTrackIDs(ids); err != nil {
		return 0, err
	}
	return repeatedTracks(nil, ids), nil
}

func validateTrackIDs(ids []string) error {
	if len(ids) == 0 || len(ids) > maxTracks {
		return errors.New("invalid number of tracks")
	}
	for _, id := range ids {
		if !libraryID(id) {
			return errors.New("invalid track id")
		}
	}
	return nil
}

// AlbumTrackIDs loads the full album in release order. Never use a partial
// browse result as the source for a whole-album write.
func (e PlaylistEditor) AlbumTrackIDs(id string) ([]string, error) {
	if !libraryID(id) {
		return nil, errors.New("invalid album id")
	}
	if !e.listener.Current() {
		return nil, errListenerChanged
	}
	tracks, err := e.listener.client.albumTracks(id, true)
	if err != nil {
		return nil, err
	}
	if !e.listener.Current() {
		return nil, errListenerChanged
	}
	ids := make([]string, len(tracks))
	for i, t := range tracks {
		ids[i] = t.ID
	}
	return ids, validateTrackIDs(ids)
}

// PrepareAppend checks edit access and reads every occurrence, even on private
// lists. The ordered input is copied before the first network call.
func (e PlaylistEditor) PrepareAppend(id string, ids []string) (*PlaylistAddition, error) {
	if !libraryID(id) {
		return nil, errors.New("invalid playlist id")
	}
	if err := validateTrackIDs(ids); err != nil {
		return nil, err
	}
	batch := slices.Clone(ids)
	existing, err := e.membership(id)
	if err != nil {
		return nil, err
	}
	if len(existing)+len(batch) > maxTracks {
		return nil, errors.New("playlist exceeds track limit")
	}
	return &PlaylistAddition{
		editor: e, id: id, ids: batch, existing: existing,
		repeats: repeatedTracks(existing, batch), submitted: new(atomic.Bool),
	}, nil
}

func (e PlaylistEditor) membership(id string) ([]string, error) {
	s, err := e.listener.snapshot()
	if err != nil {
		return nil, err
	}
	c := e.listener.client
	p, err := c.playlistInfoFor(s, id, true)
	if err != nil {
		return nil, err
	}
	if !p.EditableBy(s.userID) {
		return nil, ErrPlaylistReadOnly
	}
	tracks, err := e.listener.playlistRows(id, p.TrackCount)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(tracks))
	for i, t := range tracks {
		if !libraryID(t.ID) {
			return nil, ErrPlaylistUnconfirmed
		}
		ids[i] = t.ID
	}
	return ids, nil
}

// Downloading a public playlist only requires read access. Keep the edit
// permission check in membership, before it calls this shared strict reader.
func (r LibraryReader) playlistRows(id string, count int) ([]Track, error) {
	tracks, err := collectTrackPagesStrict(func(start, nb int) ([]Track, error) {
		listener, err := r.snapshot()
		if err != nil {
			return nil, err
		}
		return r.client.trackPageFor(listener, "playlist.getSongs", `"playlist_id":`+jsonEsc(id), start, nb)
	})
	if err != nil {
		return nil, err
	}
	if !r.Current() {
		return nil, errListenerChanged
	}
	if len(tracks) != count {
		return nil, ErrPlaylistChanged
	}
	return tracks, nil
}

// Apply submits at most once. A duplicate warning leaves the plan pending.
// Recheck the reviewed snapshot after confirmation. The gateway has no
// conditional append, so a concurrent external edit can still win the race.
func (a *PlaylistAddition) Apply(allowDuplicates bool) error {
	if a == nil || a.submitted == nil || a.submitted.Load() {
		return ErrPlaylistChanged
	}
	if a.repeats > 0 && !allowDuplicates {
		return ErrPlaylistDuplicates
	}
	if !a.submitted.CompareAndSwap(false, true) {
		return ErrPlaylistChanged
	}
	if a.repeats > 0 {
		current, err := a.editor.membership(a.id)
		if err != nil {
			return err
		}
		if !slices.Equal(current, a.existing) {
			return ErrPlaylistChanged
		}
	}
	return a.editor.appendSongs(a.id, a.ids)
}

// CreateWithTracks creates a list and then appends the ordered queue. A nonempty
// id with an error means creation succeeded but seeding was not confirmed. Check
// the list before trying again. Repeated occurrences are never discarded.
func (e PlaylistEditor) CreateWithTracks(settings PlaylistSettings, ids []string, allowDuplicates bool) (string, error) {
	repeats, err := InspectTracks(ids)
	if err != nil {
		return "", err
	}
	if !allowDuplicates && repeats > 0 {
		return "", ErrPlaylistDuplicates
	}
	batch := slices.Clone(ids)
	id, err := e.Create(settings)
	if err != nil {
		return "", err
	}
	return id, e.appendSongs(id, batch)
}

func (e PlaylistEditor) appendSongs(id string, ids []string) error {
	listener, err := e.listener.snapshot()
	if err != nil {
		return err
	}
	// Never replay an ambiguous write. Only a positive acknowledgement counts.
	body := fmt.Sprintf(`{"playlist_id":%s,"songs":%s,"offset":-1}`, jsonEsc(id), songsArray(ids))
	reply, detail, err := e.listener.client.gwRaw(listener, "playlist.addSongs", body)
	if !e.listener.Current() {
		return errListenerChanged
	}
	if err != nil {
		return fmt.Errorf("%w: %w", ErrPlaylistUnconfirmed, err)
	}
	if detail != "" {
		if strings.Contains(detail, "PERMISSION") {
			return ErrPlaylistReadOnly
		}
		return ErrPlaylistUnconfirmed
	}
	var ack struct {
		Results gwLoose `json:"results"`
	}
	if json.Unmarshal(reply, &ack) != nil || ack.Results != "true" {
		return ErrPlaylistUnconfirmed
	}
	return nil
}
