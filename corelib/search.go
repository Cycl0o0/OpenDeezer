package main

import "C"

import (
	"github.com/Cycl0o0/OpenDeezer/v4/internal/bridge"
	odlog "github.com/Cycl0o0/OpenDeezer/v4/internal/log"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/recent"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
)

// DZSearchMoreJSON returns further results of one type ("track", "album",
// "artist", "playlist", "podcast"), from the index "next" had for it. The shape
// is that of DZSearchJSON, with the other lists empty.
//
//export DZSearchMoreJSON
func DZSearchMoreJSON(q, kind *C.char, index C.int) *C.char {
	c := signedInClient()
	if c == nil {
		return jsonStr(nil, errNotReady)
	}
	r, err := c.SearchMore(C.GoString(q), C.GoString(kind), int(index))
	if err != nil {
		return jsonStr(nil, err)
	}
	return jsonStr(bridge.FromSearch(*r, c.UserID()), nil)
}

// DZRecentSearchesJSON returns the searches the listener kept, the last one
// first: {searches:["..."]}.
//
//export DZRecentSearchesJSON
func DZRecentSearchesJSON() *C.char {
	return jsonStr(map[string]any{"searches": recent.Searches(session.OwnerOf(curClient()).Key())}, nil)
}

// DZRecentSearchAdd keeps a search for the listener logged in now. Call it when
// they press Enter or open a result, not for every letter typed. Returns 1
// unless saving failed.
//
//export DZRecentSearchAdd
func DZRecentSearchAdd(q *C.char) C.int {
	if err := recent.Add(session.OwnerOf(curClient()).Key(), C.GoString(q)); err != nil {
		odlog.Warn("save recent search: %v", err)
		return 0
	}
	return 1
}

// DZRecentSearchesClear deletes the listener's searches. Returns 1 unless
// deleting failed.
//
//export DZRecentSearchesClear
func DZRecentSearchesClear() C.int {
	if err := recent.Clear(session.OwnerOf(curClient()).Key()); err != nil {
		odlog.Warn("clear recent searches: %v", err)
		return 0
	}
	return 1
}

// The next three take the DZListenerKey the page was opened with, for work that had
// to wait: what one listener looked for is neither kept for, nor shown to, nor
// deleted with that of the next one.

// DZRecentSearchesForJSON is DZRecentSearchesJSON for that listener. The list is
// empty when somebody else is logged in by now.
//
//export DZRecentSearchesForJSON
func DZRecentSearchesForJSON(listener *C.char) *C.char {
	owner, _ := ownerIf(C.GoString(listener))
	return jsonStr(map[string]any{"searches": recent.Searches(owner.Key())}, nil)
}

// DZRecentSearchAddFor is DZRecentSearchAdd for that listener. Returns 0 when
// saving failed or somebody else is logged in by now.
//
//export DZRecentSearchAddFor
func DZRecentSearchAddFor(listener, q *C.char) C.int {
	owner, is := ownerIf(C.GoString(listener))
	if !is {
		return 0
	}
	return ok(recent.Add(owner.Key(), C.GoString(q)))
}

// DZRecentSearchesClearFor is DZRecentSearchesClear for that listener. Returns 0
// when deleting failed or somebody else is logged in by now.
//
//export DZRecentSearchesClearFor
func DZRecentSearchesClearFor(listener *C.char) C.int {
	owner, is := ownerIf(C.GoString(listener))
	if !is {
		return 0
	}
	return ok(recent.Clear(owner.Key()))
}
