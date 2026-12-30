package main

import "C"

import "github.com/Cycl0o0/OpenDeezer/v4/internal/bridge"

// DZHomeSectionsJSON returns the sections Deezer picks for the listener, with
// titles in lang ("fr"): {sections:[{title,cards:[{type,<type>:{...}}]}]}. The
// type is "track", "album", "artist", "playlist" or "podcast". A track card with
// "mix":true starts DZTrackMixJSON of its track, not the songs of its section. On
// an error or without sections, show DZHomeJSON alone.
//
//export DZHomeSectionsJSON
func DZHomeSectionsJSON(lang *C.char) *C.char {
	c := signedInClient()
	if c == nil {
		return jsonStr(nil, errNotReady)
	}
	s, err := c.Home(C.GoString(lang))
	if err != nil {
		return jsonStr(nil, err)
	}
	return jsonStr(map[string]any{"sections": bridge.FromHome(s, c.UserID())}, nil)
}
