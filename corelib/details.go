package main

import "C"

import (
	"github.com/Cycl0o0/OpenDeezer/v4/internal/bridge"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
)

func signedInClient() *deezer.Client {
	mu.Lock()
	defer mu.Unlock()
	return client
}

// DZAlbumDetailsJSON returns an album's type, date, label, genres and length:
// {id,name,artists,artworkUrl,type,releaseDate,label,genres,trackCount,
// durationMs,explicit}. type is "album", "ep", "single" or "compile".
//
//export DZAlbumDetailsJSON
func DZAlbumDetailsJSON(id *C.char) *C.char {
	c := signedInClient()
	if c == nil {
		return jsonStr(nil, errNotReady)
	}
	d, err := c.AlbumDetails(C.GoString(id))
	if err != nil {
		return jsonStr(nil, err)
	}
	return jsonStr(bridge.FromAlbumDetails(*d), nil)
}

// DZTrackDetailsJSON returns a track's usual fields plus albumId, trackNumber,
// discNumber, releaseDate and credits:[{role,names}].
//
//export DZTrackDetailsJSON
func DZTrackDetailsJSON(id *C.char) *C.char {
	c := signedInClient()
	if c == nil {
		return jsonStr(nil, errNotReady)
	}
	d, err := c.TrackDetails(C.GoString(id))
	if err != nil {
		return jsonStr(nil, err)
	}
	return jsonStr(bridge.FromTrackDetails(*d), nil)
}

// DZDiscographyJSON returns an artist's releases, the newest first:
// {releases:[{id,name,artists,artworkUrl,type,releaseDate}]}.
//
//export DZDiscographyJSON
func DZDiscographyJSON(artistID *C.char) *C.char {
	c := signedInClient()
	if c == nil {
		return jsonStr(nil, errNotReady)
	}
	rs, err := c.Discography(C.GoString(artistID))
	return jsonStr(map[string]any{"releases": bridge.FromReleases(rs)}, err)
}
