package nativelibrary

import (
	"encoding/json"
	"errors"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/bridge"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/podcasts"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
)

// PodcastShelf keeps local subscriptions available even when one or more
// shows cannot be refreshed. Only feed requests populate Latest.
type PodcastShelf struct {
	Listener string `json:"listener"`
	podcasts.Library
	Latest  []bridge.Episode `json:"latest,omitempty"`
	Missing int              `json:"missing"`
}

// PodcastLibrary accepts library, feed, follow/unfollow with show, or
// played/unplayed with id. Callers must discard results after a profile change.
func PodcastLibrary(current func() *deezer.Client, listener, request string) (PodcastShelf, error) {
	var req struct {
		Action string        `json:"action"`
		Show   podcasts.Show `json:"show"`
		ID     string        `json:"id"`
	}
	if json.Unmarshal([]byte(request), &req) != nil {
		return PodcastShelf{}, errors.New("invalid podcast request")
	}
	c := current()
	if c == nil || listener == "" || session.OwnerOf(c).Key() != listener {
		return PodcastShelf{}, errLibraryListener
	}
	store := podcasts.For(c)
	active := func() bool { return current() == c && session.OwnerOf(c).Key() == listener && podcasts.For(c) == store }
	if !active() {
		return PodcastShelf{}, errLibraryListener
	}
	var err error
	switch req.Action {
	case "library", "feed":
	case "follow", "unfollow":
		err = store.Follow(req.Show, req.Action == "follow")
	case "played", "unplayed":
		err = store.Save(req.ID, podcasts.Progress{Played: req.Action == "played"})
	default:
		return PodcastShelf{}, errors.New("unknown podcast action")
	}
	if err != nil {
		return PodcastShelf{}, err
	}
	library, err := store.Read()
	if err != nil {
		return PodcastShelf{}, err
	}
	if library.Shows == nil {
		library.Shows = []podcasts.Show{}
	}
	if library.Episodes == nil {
		library.Episodes = map[string]podcasts.Progress{}
	}
	shelf := PodcastShelf{Listener: listener, Library: library}
	if req.Action == "feed" {
		episodes, missing := podcasts.Feed(library.Shows, func(id string) ([]deezer.Episode, error) {
			if !active() {
				return nil, errLibraryListener
			}
			return c.RecentEpisodes(id)
		})
		shelf.Missing = missing
		for _, episode := range podcasts.Latest(episodes, library.Episodes) {
			shelf.Latest = append(shelf.Latest, bridge.FromEpisode(episode))
		}
	}
	if !active() {
		return PodcastShelf{}, errLibraryListener
	}
	return shelf, nil
}
