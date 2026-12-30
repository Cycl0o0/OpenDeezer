package bridge

import "github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"

// HomeCard is one card of a Home section. Type names the field that is set:
// "track", "album", "artist", "playlist" or "podcast". A track with Mix stands
// for the mix that starts with it.
type HomeCard struct {
	Type     string      `json:"type"`
	Track    *Track      `json:"track,omitempty"`
	Mix      bool        `json:"mix,omitempty"`
	Album    *Album      `json:"album,omitempty"`
	Artist   *ArtistInfo `json:"artist,omitempty"`
	Playlist *Playlist   `json:"playlist,omitempty"`
	Podcast  *Podcast    `json:"podcast,omitempty"`
}

// HomeSection is one titled row of cards on Home.
type HomeSection struct {
	Title string     `json:"title"`
	Cards []HomeCard `json:"cards"`
}

// FromHome converts the sections of Home to their native wire representation,
// with CanEdit of each playlist worked out for the Deezer user userID.
func FromHome(sections []deezer.HomeSection, userID string) []HomeSection {
	out := make([]HomeSection, len(sections))
	for i, s := range sections {
		out[i] = HomeSection{Title: s.Title, Cards: make([]HomeCard, 0, len(s.Cards))}
		for _, c := range s.Cards {
			var w HomeCard
			switch {
			case c.Track != nil:
				v := FromTrack(*c.Track)
				w = HomeCard{Type: "track", Track: &v, Mix: c.Mix}
			case c.Album != nil:
				v := FromAlbum(*c.Album)
				w = HomeCard{Type: "album", Album: &v}
			case c.Artist != nil:
				v := FromArtistInfo(*c.Artist)
				w = HomeCard{Type: "artist", Artist: &v}
			case c.Playlist != nil:
				v := FromPlaylistFor(*c.Playlist, userID)
				w = HomeCard{Type: "playlist", Playlist: &v}
			case c.Podcast != nil:
				v := FromPodcast(*c.Podcast)
				w = HomeCard{Type: "podcast", Podcast: &v}
			default:
				continue
			}
			out[i].Cards = append(out[i].Cards, w)
		}
	}
	return out
}
