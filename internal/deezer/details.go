package deezer

import (
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"
)

// The kinds of release Deezer tells apart.
const (
	ReleaseAlbum       = "album"
	ReleaseEP          = "ep"
	ReleaseSingle      = "single"
	ReleaseCompilation = "compile"
)

// Release is an album as an artist's discography lists it.
type Release struct {
	Album
	Type        string // one of the Release constants
	ReleaseDate string // "2001-03-07"; "" when Deezer does not know it
}

// AlbumDetails is what an album's page says besides its tracks.
type AlbumDetails struct {
	Release
	Label      string
	Genres     []string
	TrackCount int
	DurationMS int64
	Explicit   bool
}

// Credit names the people behind one part of a track. Role is one of
// "composer", "author", "producer", "vocals", "mixing" and "mastering".
type Credit struct {
	Role  string
	Names []string
}

// TrackDetails is a track with its album's id, every artist and its credits.
type TrackDetails struct {
	Track
	AlbumID     string
	DiscNumber  int
	ReleaseDate string
	Credits     []Credit
}

type restReleaseDTO struct {
	restAlbumDTO
	RecordType  string `json:"record_type"`
	ReleaseDate string `json:"release_date"`
}

func (r restReleaseDTO) toRelease() Release {
	out := Release{Album: r.toAlbum(), Type: strings.ToLower(r.RecordType), ReleaseDate: knownDate(r.ReleaseDate)}
	switch out.Type {
	case ReleaseEP, ReleaseSingle, ReleaseCompilation:
	default:
		out.Type = ReleaseAlbum
	}
	if r.Artist.Name == "" { // an artist's own list does not repeat the artist
		out.Artists = nil
	}
	return out
}

// knownDate drops the "0000-00-00" that stands for an unknown date.
func knownDate(date string) string {
	if y := yearFromDate(date); y == "" || y == "0000" {
		return ""
	}
	return date
}

// AlbumDetails fetches an album's type, date, label, genres and length (public
// REST).
func (c *Client) AlbumDetails(id string) (*AlbumDetails, error) {
	b, err := c.restGet("/album/" + url.PathEscape(id))
	if err != nil {
		return nil, err
	}
	var r struct {
		restReleaseDTO
		Label        string       `json:"label"`
		NbTracks     int          `json:"nb_tracks"`
		Duration     int64        `json:"duration"`
		Explicit     bool         `json:"explicit_lyrics"`
		Contributors []restArtist `json:"contributors"`
		Genres       struct {
			Data []struct {
				Name string `json:"name"`
			} `json:"data"`
		} `json:"genres"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	if r.ID.String() == "" {
		return nil, fmt.Errorf("album %s: not found", id)
	}
	out := &AlbumDetails{
		Release:    r.toRelease(),
		Label:      r.Label,
		TrackCount: r.NbTracks,
		DurationMS: r.Duration * 1000,
		Explicit:   r.Explicit,
	}
	if len(r.Contributors) > 0 {
		out.Artists = nil
		for _, a := range r.Contributors {
			out.Artists = append(out.Artists, Artist{ID: a.ID.String(), Name: a.Name})
		}
	}
	for _, g := range r.Genres.Data {
		out.Genres = append(out.Genres, g.Name)
	}
	return out, nil
}

// maxReleases bounds a discography: "Various Artists" has no end.
const maxReleases = 1000

// Discography lists an artist's releases, the newest first (public REST). When
// a later page fails, the releases read so far are returned.
func (c *Client) Discography(artistID string) ([]Release, error) {
	var out []Release
	seen := map[string]bool{}
	for index := 0; index < maxReleases; index += albumPageSize {
		b, err := c.restGet(fmt.Sprintf("/artist/%s/albums?limit=%d&index=%d", url.PathEscape(artistID), albumPageSize, index))
		var r struct {
			Data []restReleaseDTO `json:"data"`
			Next string           `json:"next"`
		}
		if err == nil {
			err = json.Unmarshal(b, &r)
		}
		if err != nil {
			if len(out) > 0 {
				break
			}
			return nil, err
		}
		for _, a := range r.Data {
			if id := a.ID.String(); !seen[id] {
				seen[id] = true
				out = append(out, a.toRelease())
			}
		}
		if len(r.Data) == 0 || r.Next == "" {
			break
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ReleaseDate > out[j].ReleaseDate })
	return out, nil
}

// looseText reads a string or a number, and takes anything else for "".
type looseText string

func (t *looseText) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) != nil {
		var n json.Number
		if json.Unmarshal(b, &n) == nil {
			s = n.String()
		}
	}
	*t = looseText(strings.TrimSpace(s))
	return nil
}

func (t looseText) number() int {
	n, _ := json.Number(t).Int64()
	return int(n)
}

// creditRoles are the roles worth showing, in the order to show them. The
// artists themselves are in Track.Artists.
var creditRoles = []struct{ key, role string }{
	{"composer", "composer"},
	{"author", "author"},
	{"producer", "producer"},
	{"leadvocalist", "vocals"},
	{"mixingengineer", "mixing"},
	{"masteringengineer", "mastering"},
}

// parseCredits reads SNG_CONTRIBUTORS: names by role, or an empty list when
// there are none. Unknown roles and shapes are skipped.
func parseCredits(b json.RawMessage) []Credit {
	var raw map[string]json.RawMessage
	if json.Unmarshal(b, &raw) != nil {
		return nil
	}
	byRole := map[string][]string{}
	for key, v := range raw {
		var names []string
		if json.Unmarshal(v, &names) == nil {
			byRole[strings.NewReplacer("_", "", " ", "").Replace(strings.ToLower(key))] = names
		}
	}
	var out []Credit
	for _, r := range creditRoles {
		if names := byRole[r.key]; len(names) > 0 {
			out = append(out, Credit{Role: r.role, Names: names})
		}
	}
	return out
}

// TrackDetails fetches a track with its album's id, its artists and its credits
// (gw song.getData).
func (c *Client) TrackDetails(id string) (*TrackDetails, error) {
	b, err := c.gw("song.getData", fmt.Sprintf(`{"sng_id":%s}`, jsonEsc(id)))
	if err != nil {
		return nil, err
	}
	var r struct {
		Results struct {
			gwTrackDTO
			AlbID        looseText       `json:"ALB_ID"`
			TrackNumber  looseText       `json:"TRACK_NUMBER"`
			DiskNumber   looseText       `json:"DISK_NUMBER"`
			Physical     looseText       `json:"PHYSICAL_RELEASE_DATE"`
			Digital      looseText       `json:"DIGITAL_RELEASE_DATE"`
			Artists      json.RawMessage `json:"ARTISTS"`
			Contributors json.RawMessage `json:"SNG_CONTRIBUTORS"`
		} `json:"results"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	d := r.Results
	out := &TrackDetails{
		Track:       d.toTrack(),
		DiscNumber:  d.DiskNumber.number(),
		ReleaseDate: knownDate(string(d.Physical)),
		Credits:     parseCredits(d.Contributors),
	}
	if out.ID == "" {
		return nil, fmt.Errorf("track %s: not found", id)
	}
	if d.AlbID != "0" { // a song the listener uploaded has no album
		out.AlbumID = string(d.AlbID)
	}
	if out.ReleaseDate == "" {
		out.ReleaseDate = knownDate(string(d.Digital))
	}
	out.TrackNumber = d.TrackNumber.number()
	out.Year = yearFromDate(out.ReleaseDate)
	var artists []struct {
		ID   looseText `json:"ART_ID"`
		Name string    `json:"ART_NAME"`
	}
	if json.Unmarshal(d.Artists, &artists) == nil && len(artists) > 0 {
		out.Artists = nil
		for _, a := range artists {
			out.Artists = append(out.Artists, Artist{ID: string(a.ID), Name: a.Name})
		}
	}
	return out, nil
}
