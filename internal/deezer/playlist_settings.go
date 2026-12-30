package deezer

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer/pipe"
)

// PlaylistVisibility is explicit so a missing selection cannot publish a private list.
type PlaylistVisibility string

const (
	PlaylistPublic        PlaylistVisibility = "public"
	PlaylistPrivate       PlaylistVisibility = "private"
	PlaylistCollaborative PlaylistVisibility = "collaborative"
)

// PlaylistSettings groups the fields written together by the playlist form.
type PlaylistSettings struct {
	Title       string             `json:"title"`
	Description string             `json:"description"`
	Visibility  PlaylistVisibility `json:"visibility"`
}

// PlaylistDetails is the original form state. Retain it unchanged until Update.
type PlaylistDetails struct {
	ID       string           `json:"id"`
	OwnerID  string           `json:"ownerId"`
	Settings PlaylistSettings `json:"settings"`
}

var (
	// ErrPlaylistChanged asks the editor to refresh before overwriting another edit.
	ErrPlaylistChanged = errors.New("playlist details changed while editing")
	// ErrPlaylistUnconfirmed means the server did not confirm the requested fields.
	ErrPlaylistUnconfirmed = errors.New("playlist details unconfirmed")
)

// PlaylistEditor keeps queued operations with the Family listener who opened the form.
type PlaylistEditor struct{ listener LibraryReader }

// PlaylistEditor captures the current account and profile identifiers.
func (c *Client) PlaylistEditor() PlaylistEditor { return PlaylistEditor{listener: c.LibraryReader()} }

// Identity returns the account and profile captured by the editor together.
func (e PlaylistEditor) Identity() (root, profile string) {
	return e.listener.root, e.listener.profile
}

// Only request the fields needed by the form. Artwork is never changed by an edit.
const playlistQuery = `query PlaylistById($ids: [String!]!) {
 playlistsByIds(ids: $ids) { id owner { id } title description isPrivate isCollaborative }
}`
const createPlaylistMutation = `mutation CreatePlaylist($input: PlaylistCreateMutationInput!) {
 createPlaylist(input: $input) { playlist { id title description isPrivate isCollaborative } }
}`
const updatePlaylistMutation = `mutation UpdatePlaylist($input: PlaylistUpdateMutationInput!) {
 updatePlaylist(input: $input) { playlist { id title description isPrivate isCollaborative } }
}`

type playlistFields struct {
	ID    json.Number `json:"id"`
	Owner struct {
		ID json.Number `json:"id"`
	} `json:"owner"`
	Title         string          `json:"title"`
	Description   json.RawMessage `json:"description"`
	Private       *bool           `json:"isPrivate"`
	Collaborative *bool           `json:"isCollaborative"`
}

func (f playlistFields) details() (PlaylistDetails, error) {
	var description string
	if !libraryID(f.ID.String()) || strings.TrimSpace(f.Title) == "" ||
		json.Unmarshal(f.Description, &description) != nil || f.Private == nil || f.Collaborative == nil ||
		(*f.Private && *f.Collaborative) {
		return PlaylistDetails{}, ErrPlaylistUnconfirmed
	}
	visibility := PlaylistPublic
	if *f.Private {
		visibility = PlaylistPrivate
	}
	if *f.Collaborative {
		visibility = PlaylistCollaborative
	}
	return PlaylistDetails{
		ID:       f.ID.String(),
		OwnerID:  f.Owner.ID.String(),
		Settings: PlaylistSettings{Title: f.Title, Description: description, Visibility: visibility},
	}, nil
}

// Details reads the title, description, creator and visibility for an edit.
func (e PlaylistEditor) Details(id string) (PlaylistDetails, error) {
	if !libraryID(id) {
		return PlaylistDetails{}, errors.New("invalid playlist id")
	}
	s, err := e.listener.snapshot()
	if err != nil {
		return PlaylistDetails{}, err
	}
	op := pipe.Request{OperationName: "PlaylistById", Query: playlistQuery, Variables: map[string]any{"ids": []string{id}}}
	var data struct {
		Lists []playlistFields `json:"playlistsByIds"`
	}
	if err := e.listener.client.graphFor(context.Background(), s, op, &data); err != nil {
		return PlaylistDetails{}, err
	}
	if !e.listener.Current() {
		return PlaylistDetails{}, errListenerChanged
	}
	if len(data.Lists) != 1 || data.Lists[0].ID.String() != id {
		return PlaylistDetails{}, ErrPlaylistUnconfirmed
	}
	return data.Lists[0].details()
}

func (settings PlaylistSettings) input() (map[string]any, error) {
	if strings.TrimSpace(settings.Title) == "" || !utf8.ValidString(settings.Title) || !utf8.ValidString(settings.Description) {
		return nil, errors.New("invalid playlist title or description")
	}
	switch settings.Visibility {
	case PlaylistPublic, PlaylistPrivate, PlaylistCollaborative:
	default:
		return nil, errors.New("invalid playlist visibility")
	}
	return map[string]any{
		"title": settings.Title, "description": settings.Description,
		"isPrivate":       settings.Visibility == PlaylistPrivate,
		"isCollaborative": settings.Visibility == PlaylistCollaborative,
	}, nil
}

// Create makes an empty playlist with explicit visibility. On an uncertain
// response refresh the library before deciding whether to create another list.
func (e PlaylistEditor) Create(settings PlaylistSettings) (string, error) {
	return e.save(nil, settings)
}

// Update checks the creator and original values again before submitting.
// The service does not expose a conditional write, so this is a best-effort check.
func (e PlaylistEditor) Update(before PlaylistDetails, settings PlaylistSettings) error {
	_, err := e.save(&before, settings)
	return err
}

func (e PlaylistEditor) save(before *PlaylistDetails, settings PlaylistSettings) (string, error) {
	input, err := settings.input()
	if err != nil {
		return "", err
	}
	op := pipe.Request{OperationName: "CreatePlaylist", Query: createPlaylistMutation, Variables: map[string]any{"input": input}}
	field := "createPlaylist"
	if before != nil {
		current, err := e.Details(before.ID)
		if err != nil {
			return "", err
		}
		if current.OwnerID != e.listener.Profile() {
			return "", ErrPlaylistReadOnly
		}
		if current != *before {
			return "", ErrPlaylistChanged
		}
		if current.Settings == settings {
			return current.ID, nil
		}
		field = "updatePlaylist"
		op.OperationName = "UpdatePlaylist"
		op.Query = updatePlaylistMutation
		input["playlistId"] = current.ID
	}
	listener, err := e.listener.snapshot()
	if err != nil {
		return "", err
	}
	var data map[string]struct {
		Playlist playlistFields `json:"playlist"`
	}
	if err := e.listener.client.graphFor(context.Background(), listener, op, &data); err != nil {
		return "", err
	}
	if !e.listener.Current() {
		return "", errListenerChanged
	}
	confirmed, err := data[field].Playlist.details()
	if err != nil || confirmed.Settings != settings || (before != nil && before.ID != confirmed.ID) {
		return "", ErrPlaylistUnconfirmed
	}
	return confirmed.ID, nil
}
