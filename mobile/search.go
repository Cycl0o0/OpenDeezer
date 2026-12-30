package odmobile

import (
	"github.com/Cycl0o0/OpenDeezer/v4/internal/bridge"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/recent"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
)

// SearchMore returns further results of one type ("track", "album", "artist",
// "playlist", "podcast"), from the index "next" had for it. The shape is that of
// Search, with the other lists empty.
func SearchMore(q, kind string, index int) string {
	return withClient(func(c *deezer.Client) (any, error) {
		r, err := c.SearchMore(q, kind, index)
		if err != nil {
			return nil, err
		}
		return bridge.FromSearch(*r, c.UserID()), nil
	})
}

// RecentSearches returns the searches the listener kept, the last one first:
// {searches:["..."]}.
func RecentSearches() string {
	return jstr(map[string]any{"searches": recent.Searches(session.OwnerOf(curClient()).Key())}, nil)
}

// AddRecentSearch keeps a search for the listener logged in now. Call it when
// they press Enter or open a result, not for every letter typed.
func AddRecentSearch(q string) bool {
	return ok(recent.Add(session.OwnerOf(curClient()).Key(), q))
}

// ClearRecentSearches deletes the listener's searches.
func ClearRecentSearches() bool { return ok(recent.Clear(session.OwnerOf(curClient()).Key())) }

// The next three take the LibraryListener key the page was opened with, for work that
// had to wait: what one listener looked for is neither kept for, nor shown to, nor
// deleted with that of the next one.

// RecentSearchesFor is RecentSearches for that listener. The list is empty when
// somebody else is logged in by now.
func RecentSearchesFor(listener string) string {
	owner, _ := ownerIf(listener)
	return jstr(map[string]any{"searches": recent.Searches(owner.Key())}, nil)
}

// AddRecentSearchFor is AddRecentSearch for that listener. Returns false when saving
// failed or somebody else is logged in by now.
func AddRecentSearchFor(listener, q string) bool {
	owner, is := ownerIf(listener)
	return is && ok(recent.Add(owner.Key(), q))
}

// ClearRecentSearchesFor is ClearRecentSearches for that listener. Returns false when
// deleting failed or somebody else is logged in by now.
func ClearRecentSearchesFor(listener string) bool {
	owner, is := ownerIf(listener)
	return is && ok(recent.Clear(owner.Key()))
}
