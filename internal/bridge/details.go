package bridge

import "github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"

// Release is an album in a discography: type is "album", "ep", "single" or
// "compile", and releaseDate is "2001-03-07" or "" when unknown.
type Release struct {
	Album
	Type        string `json:"type"`
	ReleaseDate string `json:"releaseDate"`
}

// AlbumDetails is what an album's page says besides its tracks.
type AlbumDetails struct {
	Release
	Label      string   `json:"label"`
	Genres     []string `json:"genres"`
	TrackCount int      `json:"trackCount"`
	DurationMS int64    `json:"durationMs"`
	Explicit   bool     `json:"explicit"`
}

// Credit names the people behind one part of a track: role is "composer",
// "author", "producer", "vocals", "mixing" or "mastering".
type Credit struct {
	Role  string   `json:"role"`
	Names []string `json:"names"`
}

// TrackDetails is a track with its album, its place in it and its credits.
// trackNumber and discNumber are 0, and albumId is "", when unknown.
type TrackDetails struct {
	Track
	AlbumID     string   `json:"albumId"`
	TrackNumber int      `json:"trackNumber"`
	DiscNumber  int      `json:"discNumber"`
	ReleaseDate string   `json:"releaseDate"`
	Credits     []Credit `json:"credits"`
}

// FromRelease converts a Deezer release to its native wire representation.
func FromRelease(r deezer.Release) Release {
	return Release{Album: FromAlbum(r.Album), Type: r.Type, ReleaseDate: r.ReleaseDate}
}

// FromReleases converts Deezer releases to their native wire representation.
func FromReleases(releases []deezer.Release) []Release {
	out := make([]Release, len(releases))
	for i, r := range releases {
		out[i] = FromRelease(r)
	}
	return out
}

// FromAlbumDetails converts album details to their native wire representation.
func FromAlbumDetails(d deezer.AlbumDetails) AlbumDetails {
	return AlbumDetails{
		Release:    FromRelease(d.Release),
		Label:      d.Label,
		Genres:     append([]string{}, d.Genres...),
		TrackCount: d.TrackCount,
		DurationMS: d.DurationMS,
		Explicit:   d.Explicit,
	}
}

// FromTrackDetails converts track details to their native wire representation.
func FromTrackDetails(d deezer.TrackDetails) TrackDetails {
	credits := make([]Credit, len(d.Credits))
	for i, c := range d.Credits {
		credits[i] = Credit{Role: c.Role, Names: c.Names}
	}
	return TrackDetails{
		Track:       FromTrack(d.Track),
		AlbumID:     d.AlbumID,
		TrackNumber: d.TrackNumber,
		DiscNumber:  d.DiscNumber,
		ReleaseDate: d.ReleaseDate,
		Credits:     credits,
	}
}
