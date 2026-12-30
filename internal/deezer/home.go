package deezer

import (
	"encoding/json"
	"strings"

	odlog "github.com/Cycl0o0/OpenDeezer/v4/internal/log"
)

// HomeCard is one thing to open or play on Home. The field of its kind is set,
// the others are nil.
type HomeCard struct {
	Track    *Track
	Mix      bool // the card starts the mix of Track (TrackMix), not the songs of its section
	Album    *Album
	Artist   *ArtistInfo
	Playlist *Playlist
	Podcast  *Podcast
}

// HomeSection is one titled row of cards on Home.
type HomeSection struct {
	Title string
	Cards []HomeCard
}

const (
	pageMethod = "page.get"

	maxHomeSections = 20
	maxHomeCards    = 30 // in one section

	// layoutMixes is the layout of "Mixes inspired by…". Its cards are songs, and
	// each of them stands for the mix that starts with it.
	layoutMixes = "horizontal-list"
)

// homeInput asks for Home with the layouts and the kinds of card that are read
// below, and titles in lang.
func homeInput(lang string) string {
	if i := strings.IndexAny(lang, "-_"); i >= 0 {
		lang = lang[:i] // "zh-Hans"
	}
	if lang == "" {
		lang = "en"
	}
	cards := []string{"album", "artist", "playlist", "show", "track"}
	b, _ := json.Marshal(map[string]any{
		"PAGE":    "home",
		"VERSION": "2.5",
		"SUPPORT": map[string][]string{
			"grid":                      cards,
			"grid-preview-one":          cards,
			"grid-preview-two":          cards,
			"horizontal-grid":           cards,
			layoutMixes:                 {"song", "track"},
			"large-card":                {"album", "playlist", "show"},
			"long-card-horizontal-grid": cards,
		},
		"LANG":    lang,
		"OPTIONS": []string{},
	})
	return string(b)
}

// Home returns the sections Deezer picks for the listener, with titles in lang
// ("fr"). Deezer changes this page without notice, so what is not understood is
// left out: a kind of card the app cannot open, a card without an id or a name,
// a section without a title or without cards. No sections is not an error; the
// caller shows its own Home then.
func (c *Client) Home(lang string) ([]HomeSection, error) {
	b, err := c.gw(pageMethod, homeInput(lang))
	if err != nil {
		return nil, err
	}
	var r struct {
		Results struct {
			Sections []json.RawMessage `json:"sections"`
		} `json:"results"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	var out []HomeSection
	for _, raw := range r.Results.Sections {
		if s, ok := homeSection(raw); ok {
			out = append(out, s)
		}
		if len(out) == maxHomeSections {
			break
		}
	}
	if n := len(r.Results.Sections); n > 0 && len(out) == 0 {
		odlog.Warn("home: nothing understood in the %d sections Deezer sent", n)
	}
	return out, nil
}

func homeSection(raw json.RawMessage) (HomeSection, bool) {
	var in struct {
		Layout looseText         `json:"layout"`
		Title  looseText         `json:"title"`
		Items  []json.RawMessage `json:"items"`
	}
	if json.Unmarshal(raw, &in) != nil {
		return HomeSection{}, false
	}
	out := HomeSection{Title: strings.TrimSpace(string(in.Title))}
	seen := map[string]bool{}
	mixes := 0
	for _, item := range in.Items {
		card, key := homeCard(item)
		if key == "" || seen[key] {
			continue
		}
		if in.Layout == layoutMixes && card.Track != nil {
			if !isSeed(item, card.Track.ID) {
				continue
			}
			card.Mix = true
			mixes++
		}
		seen[key] = true
		out.Cards = append(out.Cards, card)
		if len(out.Cards) == maxHomeCards {
			break
		}
	}
	odlog.Debug("home: a section %q with %d of %d cards, %d of them mixes", in.Layout, len(out.Cards), len(in.Items), mixes)
	return out, out.Title != "" && len(out.Cards) > 0
}

// isSeed reports whether a card opens the mix of the song id. The card names its
// song up to three times: in its data, as its own id and in its link. When they
// disagree, nobody knows which mix it means.
func isSeed(raw json.RawMessage, id string) bool {
	var in struct {
		ID     looseText `json:"id"`
		Target looseText `json:"target"`
	}
	_ = json.Unmarshal(raw, &in)
	for _, other := range []looseText{in.ID, in.Target} {
		if o := TrackIDOf(string(other)); o != "" && o != id {
			return false
		}
	}
	return true
}

// homeCard reads one card. The key tells it from the others of its section; it
// is "" for a card to leave out.
func homeCard(raw json.RawMessage) (card HomeCard, key string) {
	var in struct {
		Type     looseText       `json:"type"`
		ID       looseText       `json:"id"`
		Title    looseText       `json:"title"`
		Data     json.RawMessage `json:"data"`
		Pictures []struct {
			MD5  looseText `json:"md5"`
			Type looseText `json:"type"`
		} `json:"pictures"`
	}
	_ = json.Unmarshal(raw, &in) // a field of another shape does not cost the card
	var d struct {
		AlbID       looseText `json:"ALB_ID"`
		AlbTitle    looseText `json:"ALB_TITLE"`
		AlbPicture  looseText `json:"ALB_PICTURE"`
		ArtID       looseText `json:"ART_ID"`
		ArtName     looseText `json:"ART_NAME"`
		ArtPicture  looseText `json:"ART_PICTURE"`
		Fans        looseText `json:"NB_FAN"`
		PlaylistID  looseText `json:"PLAYLIST_ID"`
		Title       looseText `json:"TITLE"`
		Songs       looseText `json:"NB_SONG"`
		Picture     looseText `json:"PLAYLIST_PICTURE"`
		PictureType looseText `json:"PICTURE_TYPE"`
		Owner       looseText `json:"PARENT_USERNAME"`
		OwnerID     looseText `json:"PARENT_USER_ID"`
		Status      looseText `json:"STATUS"`
		ShowID      looseText `json:"SHOW_ID"`
		ShowName    looseText `json:"SHOW_NAME"`
		ShowAbout   looseText `json:"SHOW_DESCRIPTION"`
		ShowPicture looseText `json:"SHOW_ART_MD5"`
	}
	_ = json.Unmarshal(in.Data, &d) // without it, the card's own id and title are left

	id := func(own looseText) string { return TrackIDOf(orElse(own, in.ID)) }
	name := func(own looseText) string { return orElse(own, in.Title) }
	picture := func(folder string, own looseText) string {
		if own == "" && len(in.Pictures) > 0 {
			folder, own = orElse(in.Pictures[0].Type, looseText(folder)), in.Pictures[0].MD5
		}
		if own == "" {
			return ""
		}
		return "https://e-cdns-images.dzcdn.net/images/" + folder + "/" + string(own) + "/250x250-000000-80-0-0.jpg"
	}

	var cardName string
	switch in.Type {
	case "song", "track":
		var g gwTrackDTO
		if json.Unmarshal(in.Data, &g) != nil {
			return card, ""
		}
		t := g.toTrack()
		card.Track, key, cardName = &t, t.ID, t.Name
	case "album":
		a := Album{ID: id(d.AlbID), Name: name(d.AlbTitle), ArtworkURL: picture("cover", d.AlbPicture)}
		if d.ArtName != "" {
			a.Artists = []Artist{{ID: TrackIDOf(string(d.ArtID)), Name: string(d.ArtName)}}
		}
		card.Album, key, cardName = &a, a.ID, a.Name
	case "artist":
		a := ArtistInfo{ID: id(d.ArtID), Name: name(d.ArtName), ArtworkURL: picture("artist", d.ArtPicture), NbFans: d.Fans.number()}
		card.Artist, key, cardName = &a, a.ID, a.Name
	case "playlist":
		p := Playlist{ID: id(d.PlaylistID), Name: name(d.Title), Owner: string(d.Owner), OwnerID: string(d.OwnerID),
			TrackCount: d.Songs.number(), ArtworkURL: picture(orElse(d.PictureType, "playlist"), d.Picture),
			Collaborative: d.Status == gwPlaylistCollaborative}
		card.Playlist, key, cardName = &p, p.ID, p.Name
	case "show":
		p := Podcast{ID: id(d.ShowID), Name: name(d.ShowName), Description: string(d.ShowAbout), ArtworkURL: picture("talk", d.ShowPicture)}
		card.Podcast, key, cardName = &p, p.ID, p.Name
	}
	if key == "" || cardName == "" {
		return HomeCard{}, ""
	}
	return card, string(in.Type) + key
}

func orElse(t, other looseText) string {
	if t == "" {
		t = other
	}
	return string(t)
}
