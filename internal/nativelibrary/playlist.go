package nativelibrary

import (
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
)

// PlaylistResult never returns transport errors or another listener's details.
type PlaylistResult struct {
	Order   []string                `json:"order,omitempty"`
	Repeats int                     `json:"repeats,omitempty"`
	Token   string                  `json:"token,omitempty"`
	Status  string                  `json:"status"`
	ID      string                  `json:"id,omitempty"`
	Details *deezer.PlaylistDetails `json:"details,omitempty"`
}

// An omitted or null description must not silently erase the existing one.
type formSettings struct {
	Title       string                    `json:"title"`
	Description *string                   `json:"description"`
	Visibility  deezer.PlaylistVisibility `json:"visibility"`
}

type playlistRequest struct {
	From     *int                    `json:"from"`
	To       *int                    `json:"to"`
	Tracks   []string                `json:"tracks"`
	Album    string                  `json:"album"`
	Token    string                  `json:"token"`
	Action   string                  `json:"action"`
	ID       string                  `json:"id"`
	Before   *deezer.PlaylistDetails `json:"before"`
	Settings *formSettings           `json:"settings"`
}

// PlaylistForm accepts details + id, create + settings, or update + the original
// details and new settings. Pass the listener captured when the form opened.
// The ordered append and createWithTracks requests use the same listener guard.
// Only a token returned with duplicates may confirm a previously reviewed plan.
func PlaylistForm(current func() *deezer.Client, listener, raw string) PlaylistResult {
	changed := PlaylistResult{Status: "listener"}
	c := current()
	if c == nil || listener == "" || session.OwnerOf(c).Key() != listener {
		return changed
	}
	editor := c.PlaylistEditor()
	root, profile := editor.Identity()
	active := func() bool {
		return c == current() && session.OwnerOf(c).Key() == listener
	}
	if session.FromIdentity(root, profile).Key() != listener || !active() {
		return changed
	}
	var req playlistRequest
	if !utf8.ValidString(raw) || json.Unmarshal([]byte(raw), &req) != nil {
		return PlaylistResult{Status: "invalid"}
	}
	out := runPlaylistForm(editor, profile, req, active)
	if !active() {
		return changed
	}
	return out
}

func runPlaylistForm(editor deezer.PlaylistEditor, profile string, req playlistRequest, active func() bool) PlaylistResult {
	invalid := PlaylistResult{Status: "invalid"}
	// Repeated tracks cannot be moved, even with duplicate approval.
	if req.Action == "move" {
		if req.From == nil || req.To == nil || req.ID == "" || req.Token != "" || req.Before != nil || req.Settings != nil || req.Album != "" ||
			*req.From < 0 || *req.To < 0 || *req.From >= len(req.Tracks) || *req.To >= len(req.Tracks) || *req.From == *req.To {
			return invalid
		}
		order, err := editor.MoveTrack(req.ID, req.Tracks, *req.From, *req.To, active)
		out := playlistWriteResult(req.ID, err)
		out.Order = order
		switch {
		case errors.Is(err, deezer.ErrPlaylistOrderDiffers):
			out.Status = "differs"
		case errors.Is(err, deezer.ErrPlaylistOrderLimit):
			out.Status = "limit"
		case errors.Is(err, deezer.ErrPlaylistDuplicates):
			out.Status = "repeated"
		}
		return out
	}
	if req.From != nil || req.To != nil {
		return invalid
	}
	if req.Action == "confirm" || req.Action == "cancel" {
		if req.Token == "" || req.ID != "" || req.Before != nil || req.Settings != nil || req.Album != "" || req.Tracks != nil {
			return invalid
		}
		return finishAddition(editor, req.Token, req.Action == "confirm")
	}
	if req.Token != "" {
		return invalid
	}
	if req.Action == "append" && req.ID != "" && req.Before == nil && req.Settings == nil {
		return prepareAddition(editor, req)
	}
	if req.Action != "createWithTracks" && (req.Tracks != nil || req.Album != "") {
		return invalid
	}
	if req.Action == "details" && req.ID != "" && req.Before == nil && req.Settings == nil {
		d, err := editor.Details(req.ID)
		if err != nil {
			return PlaylistResult{Status: "unavailable"}
		}
		if profile == "" || d.OwnerID != profile {
			return PlaylistResult{Status: "readonly"}
		}
		return PlaylistResult{Status: "ok", Details: &d}
	}
	if req.Settings == nil || req.Settings.Description == nil || req.ID != "" || strings.TrimSpace(req.Settings.Title) == "" {
		return invalid
	}
	switch req.Settings.Visibility {
	case deezer.PlaylistPublic, deezer.PlaylistPrivate, deezer.PlaylistCollaborative:
	default:
		return invalid
	}
	settings := deezer.PlaylistSettings{Title: req.Settings.Title, Description: *req.Settings.Description, Visibility: req.Settings.Visibility}
	var id string
	var err error
	switch {
	case req.Action == "createWithTracks" && req.Before == nil:
		return prepareCreation(editor, settings, req)
	case req.Action == "create" && req.Before == nil:
		id, err = editor.Create(settings)
	case req.Action == "update" && req.Before != nil && req.Before.ID != "":
		if profile == "" || req.Before.OwnerID != profile {
			return PlaylistResult{Status: "readonly"}
		}
		id = req.Before.ID
		err = editor.Update(*req.Before, settings)
	default:
		return invalid
	}
	return playlistWriteResult(id, err)
}

func playlistWriteResult(id string, err error) PlaylistResult {
	switch {
	case errors.Is(err, deezer.ErrPlaylistChanged):
		return PlaylistResult{Status: "changed"}
	case errors.Is(err, deezer.ErrPlaylistReadOnly):
		return PlaylistResult{Status: "readonly"}
	case err != nil || id == "":
		return PlaylistResult{Status: "unconfirmed"}
	default:
		return PlaylistResult{Status: "ok", ID: id}
	}
}
