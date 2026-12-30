package nativelibrary

import (
	"crypto/rand"
	"encoding/hex"
	"sync/atomic"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
)

// Native pickers have one active confirmation. Keep the actual plan here:
// a later tap cannot substitute a different album, queue or destination.
type confirmation struct {
	editor deezer.PlaylistEditor
	token  string
	apply  func() PlaylistResult
}

var pending atomic.Pointer[confirmation]

func ask(editor deezer.PlaylistEditor, repeats int, apply func() PlaylistResult) PlaylistResult {
	var nonce [16]byte
	rand.Read(nonce[:])
	q := &confirmation{editor, hex.EncodeToString(nonce[:]), apply}
	pending.Store(q)
	// Don't retain a signed-out client indefinitely if a window disappears.
	token := q.token
	time.AfterFunc(5*time.Minute, func() {
		if current := pending.Load(); current != nil && current.token == token {
			pending.CompareAndSwap(current, nil)
		}
	})
	return PlaylistResult{Status: "duplicates", Repeats: repeats, Token: token}
}

func finishAddition(editor deezer.PlaylistEditor, token string, confirm bool) PlaylistResult {
	q := pending.Load()
	if q == nil || q.token != token || q.editor != editor || !pending.CompareAndSwap(q, nil) {
		return PlaylistResult{Status: "changed"}
	}
	if !confirm {
		return PlaylistResult{Status: "cancelled"}
	}
	return q.apply()
}

func selection(editor deezer.PlaylistEditor, req playlistRequest) ([]string, error) {
	if req.Album != "" {
		if req.Tracks != nil {
			return nil, deezer.ErrPlaylistChanged
		}
		return editor.AlbumTrackIDs(req.Album)
	}
	return req.Tracks, nil
}

func prepareAddition(editor deezer.PlaylistEditor, req playlistRequest) PlaylistResult {
	ids, err := selection(editor, req)
	if err != nil {
		return PlaylistResult{Status: "unavailable"}
	}
	plan, err := editor.PrepareAppend(req.ID, ids)
	if err != nil {
		return playlistWriteResult(req.ID, err)
	}
	if n := plan.Duplicates(); n > 0 {
		return ask(editor, n, func() PlaylistResult { return playlistWriteResult(req.ID, plan.Apply(true)) })
	}
	return playlistWriteResult(req.ID, plan.Apply(false))
}

func prepareCreation(editor deezer.PlaylistEditor, settings deezer.PlaylistSettings, req playlistRequest) PlaylistResult {
	ids, err := selection(editor, req)
	if err != nil {
		return PlaylistResult{Status: "unavailable"}
	}
	repeats, err := deezer.InspectTracks(ids)
	if err != nil {
		return PlaylistResult{Status: "invalid"}
	}
	create := func() PlaylistResult {
		id, err := editor.CreateWithTracks(settings, ids, repeats > 0)
		if id != "" && err != nil {
			return PlaylistResult{Status: "created", ID: id}
		}
		return playlistWriteResult(id, err)
	}
	if repeats > 0 {
		return ask(editor, repeats, create)
	}
	return create()
}
