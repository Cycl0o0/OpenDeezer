package deezer

import (
	"context"
	"errors"
	"io"
	"net/http"
)

// CollectionTracks returns a complete ordered snapshot, including duplicates.
// Failed pages and unidentifiable songs must never erase a saved list.
func (r LibraryReader) CollectionTracks(ctx context.Context, kind, id string) ([]Track, error) {
	c, err := r.collectionClient(ctx)
	if err != nil {
		return nil, err
	}
	if !libraryID(id) {
		return nil, errors.New("invalid offline collection id")
	}
	bound := c.LibraryReader()
	listener := c.current()
	var tracks []Track
	switch kind {
	case "album":
		tracks, err = c.albumTracks(id, true)
	case "playlist":
		var playlist Playlist
		playlist, err = c.playlistInfoFor(listener, id, true)
		if err == nil {
			tracks, err = bound.playlistRows(id, playlist.TrackCount)
		}
	case "liked":
		if id != r.profile {
			return nil, errListenerChanged
		}
		tracks, err = c.favoriteTracksStrict(listener)
	default:
		return nil, errors.New("unknown offline collection kind")
	}
	if !r.Current() {
		return nil, errListenerChanged
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	for _, t := range tracks {
		if !libraryID(t.ID) {
			return nil, errors.New("invalid offline track id")
		}
	}
	return tracks, nil
}

// Offline pricing and fetching can be separated by a confirmation dialog.
// Resolve the song data, license and fallback chain against the same profile
// even if a Family switch happens between those requests. The private copy
// can renew its own session without ever changing the player's active one.
func (r LibraryReader) collectionClient(ctx context.Context) (*Client, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	listener, err := r.snapshot()
	if err != nil {
		return nil, err
	}
	c := New(listener.arl)
	c.setSession(listener)
	c.SetQuality(r.client.Quality())
	c.restURLOverride = r.client.restURLOverride
	c.SetTransport(collectionTransport{ctx, r, r.client.http.Transport})
	return c, nil
}

// CollectionStream resolves full media for the listener who requested it.
// The caller still rejects substitute IDs and previews before storage.
func (r LibraryReader) CollectionStream(ctx context.Context, id string) (*StreamPlan, error) {
	if !libraryID(id) {
		return nil, ErrUnavailable
	}
	c, err := r.collectionClient(ctx)
	if err != nil {
		return nil, err
	}
	plan, err := c.PrepareStream(id)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if !r.Current() {
		return nil, errListenerChanged
	}
	return plan, err
}

// Keep the client's timeouts and redirect policy. The job may also interrupt
// a slow page or media lookup while the caller waits for response headers.
type collectionTransport struct {
	ctx   context.Context
	owner LibraryReader
	base  http.RoundTripper
}

func (t collectionTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := t.ctx.Err(); err != nil {
		return nil, err
	}
	if !t.owner.Current() {
		return nil, errListenerChanged
	}
	rt := t.base
	if rt == nil {
		rt = http.DefaultTransport
	}
	ctx, cancel := context.WithCancel(req.Context())
	stop := context.AfterFunc(t.ctx, cancel)
	release := func() { stop(); cancel() }
	resp, err := rt.RoundTrip(req.WithContext(ctx))
	if err != nil {
		release()
		return nil, err
	}
	resp.Body = &collectionBody{resp.Body, release}
	return resp, nil
}

type collectionBody struct {
	io.ReadCloser
	release func()
}

func (body *collectionBody) Close() error {
	defer body.release()
	return body.ReadCloser.Close()
}
