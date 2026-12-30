package deezer

import (
	"encoding/json"
	"errors"
	"net/url"
	"sync"
)

// Genre is one of Deezer's genres; its id is what Charts and EditorialAlbums
// take.
type Genre struct {
	ID         string
	Name       string
	ArtworkURL string
}

// Station is a themed radio: a mix of songs that is new each time.
type Station struct {
	ID         string
	Name       string
	ArtworkURL string
}

// Genres lists the genres with their names in lang ("fr"). The entry that
// stands for all of them is left out: its charts are the global ones.
func (c *Client) Genres(lang string) ([]Genre, error) {
	b, err := c.restGetIn("/genre", lang)
	if err != nil {
		return nil, err
	}
	var r struct {
		Data []struct {
			ID            json.Number `json:"id"`
			Name          string      `json:"name"`
			PictureMedium string      `json:"picture_medium"`
		} `json:"data"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	var out []Genre
	for _, g := range r.Data {
		if id := g.ID.String(); id != "" && id != "0" {
			out = append(out, Genre{ID: id, Name: g.Name, ArtworkURL: g.PictureMedium})
		}
	}
	return out, nil
}

// Stations lists the themed radios Deezer keeps up to date, with their names in
// lang. (/radio also lists its tests and years of past events.)
func (c *Client) Stations(lang string) ([]Station, error) {
	b, err := c.restGetIn("/radio/lists?limit=100", lang)
	if err != nil {
		return nil, err
	}
	var r struct {
		Data []struct {
			ID            json.Number `json:"id"`
			Title         string      `json:"title"`
			PictureMedium string      `json:"picture_medium"`
		} `json:"data"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	var out []Station
	for _, s := range r.Data {
		if id := s.ID.String(); id != "" {
			out = append(out, Station{ID: id, Name: s.Title, ArtworkURL: s.PictureMedium})
		}
	}
	return out, nil
}

// StationTracks draws a new set of songs from a themed radio.
func (c *Client) StationTracks(id string) ([]Track, error) {
	b, err := c.restGet("/radio/" + url.PathEscape(id) + "/tracks")
	if err != nil {
		return nil, err
	}
	var r struct {
		Data []restTrackDTO `json:"data"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	out := make([]Track, 0, len(r.Data))
	for _, t := range r.Data {
		out = append(out, t.toTrack())
	}
	return out, nil
}

// EditorialAlbums lists the albums Deezer's editors picked in a genre ("0" for
// all of them).
func (c *Client) EditorialAlbums(genreID string) ([]Album, error) {
	if genreID == "" {
		genreID = "0"
	}
	b, err := c.restGet("/editorial/" + url.PathEscape(genreID) + "/selection")
	if err != nil {
		return nil, err
	}
	var r struct {
		Data []restAlbumDTO `json:"data"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	out := make([]Album, 0, len(r.Data))
	for _, a := range r.Data {
		out = append(out, a.toAlbum())
	}
	return out, nil
}

// ExplorePage is what there is to browse without typing a search.
type ExplorePage struct {
	Genres   []Genre
	Stations []Station
	Albums   []Album // the editors' picks
}

// Explore fetches the three lists at the same time. One that fails is left
// empty; it is an error when there is nothing at all to show.
func (c *Client) Explore(lang string) (*ExplorePage, error) {
	var (
		p    ExplorePage
		errs [3]error
		wg   sync.WaitGroup
	)
	wg.Add(3)
	go func() { defer wg.Done(); p.Genres, errs[0] = c.Genres(lang) }()
	go func() { defer wg.Done(); p.Stations, errs[1] = c.Stations(lang) }()
	go func() { defer wg.Done(); p.Albums, errs[2] = c.EditorialAlbums("0") }()
	wg.Wait()
	if len(p.Genres)+len(p.Stations)+len(p.Albums) == 0 {
		if err := errors.Join(errs[:]...); err != nil {
			return nil, err
		}
	}
	return &p, nil
}
