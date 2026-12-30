package deezer

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sync"
	"time"
)

// The types of search results, as SearchMore and SearchPage.Next name them.
const (
	KindTrack    = "track"
	KindAlbum    = "album"
	KindArtist   = "artist"
	KindPlaylist = "playlist"
	KindPodcast  = "podcast"
)

// searchFirst is how many results of each type SearchAll asks for.
var searchFirst = map[string]int{KindTrack: 40, KindAlbum: 20, KindArtist: 20, KindPlaylist: 20, KindPodcast: 20}

// searchMoreSize is how many results SearchMore asks for, the most Deezer gives.
const searchMoreSize = 100

// SearchPage is what a search found.
type SearchPage struct {
	Tracks    []Track
	Albums    []Album
	Artists   []ArtistInfo
	Playlists []Playlist
	Podcasts  []Podcast
	// Next has the index where SearchMore goes on, for each type with more results.
	Next map[string]int
}

// SearchAll finds the first results of every type. A type that fails is left
// out; only when all of them fail is that an error.
func (c *Client) SearchAll(query string) (*SearchPage, error) {
	out := &SearchPage{Next: map[string]int{}}
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		errs []error
	)
	for kind, n := range searchFirst {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b, err := c.searchPage(query, kind, 0, n)
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				err = out.add(kind, b, n)
			}
			if err != nil {
				errs = append(errs, err)
			}
		}()
	}
	wg.Wait()
	if len(errs) == len(searchFirst) {
		return nil, errs[0]
	}
	return out, nil
}

// SearchMore finds further results of one type, from an index SearchPage.Next
// gave. Deezer's pages overlap: a result can be in two of them.
func (c *Client) SearchMore(query, kind string, index int) (*SearchPage, error) {
	if searchFirst[kind] == 0 || index < 0 {
		return nil, fmt.Errorf("search: no %q results from %d", kind, index)
	}
	b, err := c.searchPage(query, kind, index, searchMoreSize)
	if err != nil {
		return nil, err
	}
	out := &SearchPage{Next: map[string]int{}}
	if err := out.add(kind, b, index+searchMoreSize); err != nil {
		return nil, err
	}
	return out, nil
}

// quotaCode is Deezer's error code for too many requests.
const quotaCode = 4

var errQuota = errors.New("too many requests")

// quotaPauses are the waits before asking again when Deezer refuses for too many
// requests. It allows 50 in 5 seconds, and results while typing come near that.
var quotaPauses = []time.Duration{time.Second, 2 * time.Second}

func (c *Client) searchPage(query, kind string, index, limit int) ([]byte, error) {
	path := fmt.Sprintf("/search/%s?q=%s&index=%d&limit=%d", kind, url.QueryEscape(query), index, limit)
	b, err := c.restGet(path)
	for _, pause := range quotaPauses {
		if !errors.Is(err, errQuota) {
			break
		}
		time.Sleep(pause)
		b, err = c.restGet(path)
	}
	return b, err
}

// add decodes one page of results. next is the index after it. A page can hold
// less than was asked for with more to come, so only Deezer's own link to the
// next one tells whether this was the last.
func (p *SearchPage) add(kind string, b []byte, next int) error {
	var r struct {
		Data []json.RawMessage `json:"data"`
		Next string            `json:"next"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return err
	}
	var err error
	switch kind {
	case KindTrack:
		p.Tracks, err = decodeResults(r.Data, restTrackDTO.toTrack, func(t Track) string { return t.ID })
	case KindAlbum:
		p.Albums, err = decodeResults(r.Data, restAlbumDTO.toAlbum, func(a Album) string { return a.ID })
	case KindArtist:
		p.Artists, err = decodeResults(r.Data, restArtistDTO.toArtistInfo, func(a ArtistInfo) string { return a.ID })
	case KindPlaylist:
		p.Playlists, err = decodeResults(r.Data, foundPlaylist.toPlaylist, func(l Playlist) string { return l.ID })
	case KindPodcast:
		p.Podcasts, err = decodeResults(r.Data, foundPodcast.toPodcast, func(s Podcast) string { return s.ID })
	}
	if err == nil && r.Next != "" && len(r.Data) > 0 {
		p.Next[kind] = next
	}
	return err
}

// decodeResults leaves out what has no id and what the page already had.
func decodeResults[D, T any](data []json.RawMessage, convert func(D) T, id func(T) string) ([]T, error) {
	out := make([]T, 0, len(data))
	seen := map[string]bool{"": true, "0": true}
	for _, raw := range data {
		var d D
		if err := json.Unmarshal(raw, &d); err != nil {
			return nil, err
		}
		if t := convert(d); !seen[id(t)] {
			seen[id(t)] = true
			out = append(out, t)
		}
	}
	return out, nil
}

type foundPlaylist struct {
	ID            json.Number           `json:"id"`
	Title         string                `json:"title"`
	User          struct{ Name string } `json:"user"`
	NbTracks      int                   `json:"nb_tracks"`
	PictureMedium string                `json:"picture_medium"`
}

func (p foundPlaylist) toPlaylist() Playlist {
	return Playlist{ID: p.ID.String(), Name: p.Title, Owner: p.User.Name, TrackCount: p.NbTracks, ArtworkURL: p.PictureMedium}
}

type foundPodcast struct {
	ID            json.Number `json:"id"`
	Title         string      `json:"title"`
	Description   string      `json:"description"`
	PictureMedium string      `json:"picture_medium"`
	NbEpisodes    int         `json:"nb_episodes"`
}

func (p foundPodcast) toPodcast() Podcast {
	return Podcast{
		ID: p.ID.String(), Name: p.Title, Description: p.Description,
		ArtworkURL: p.PictureMedium, EpisodeCount: p.NbEpisodes,
	}
}
