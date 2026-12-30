package bridge

import "github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"

// Theme is a genre or a themed radio on the native JSON wire.
type Theme struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	ArtworkURL string `json:"artworkUrl"`
}

// Explore is the page to browse without typing a search.
type Explore struct {
	Genres   []Theme `json:"genres"`
	Stations []Theme `json:"stations"`
	Albums   []Album `json:"albums"`
}

// FromExplore converts the Explore page to its native wire representation.
func FromExplore(p deezer.ExplorePage) Explore {
	out := Explore{
		Genres:   make([]Theme, len(p.Genres)),
		Stations: make([]Theme, len(p.Stations)),
		Albums:   FromAlbums(p.Albums),
	}
	for i, g := range p.Genres {
		out.Genres[i] = Theme(g)
	}
	for i, s := range p.Stations {
		out.Stations[i] = Theme(s)
	}
	return out
}
