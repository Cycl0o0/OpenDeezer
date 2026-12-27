package ui

import (
	"io"

	"github.com/charmbracelet/bubbles/list"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/i18n"
)

// rowKind identifies what a list row represents.
type rowKind int

const (
	rowMenu rowKind = iota
	rowTrack
	rowPlaylist
	rowAlbum
	rowArtist
	rowPodcast
	rowEpisode
	rowDevice
	rowProfile // a Deezer Family profile in the profile picker
	rowPeer    // a discovered OpenDeezer Connect device
	rowSection // non-activatable section header (artist page)
	rowHistory // a history entry on the stats screen (playable by track id)
	rowInfo    // non-activatable info line (stats totals, top artists)
)

// menuAction is the action a rowMenu triggers.
type menuAction int

const (
	actLiked menuAction = iota
	actPlaylists
	actSearch
	actCharts
	actResume
	actFlow
	actPodcasts
	actRemote
	actRemoteManual // enter a device address by hand
	actWebRemote    // phone web remote (QR + pairing code)
	actLanguage     // cycle the UI language
	actProfiles     // Deezer Family profile picker
	actNewPlaylist  // "New playlist…" entry in the add-to-playlist picker
	actStats        // local listening stats (history + top tracks/artists)
)

// row is a single list entry. It implements bubbles/list.Item.
type row struct {
	kind     rowKind
	title    string
	desc     string
	action   menuAction        // for rowMenu
	track    deezer.Track      // for rowTrack
	playlist deezer.Playlist   // for rowPlaylist
	album    deezer.Album      // for rowAlbum
	artist   deezer.ArtistInfo // for rowArtist
	podcast  deezer.Podcast    // for rowPodcast
	episode  deezer.Episode    // for rowEpisode
	deviceID string            // for rowDevice ("" = system default)
	profile  deezer.Profile    // for rowProfile
	peerAddr string            // for rowPeer (host:port)
	histID   string            // for rowHistory (Deezer track id; may be "")
}

func (r row) Title() string       { return r.title }
func (r row) Description() string { return r.desc }

// FilterValue matches the local list filter (ctrl+f) against the title AND the
// description, so tracks are findable by artist/album too. Section headers
// never match — filtering an artist page should surface entries, not dividers.
func (r row) FilterValue() string {
	if r.kind == rowSection {
		return ""
	}
	if r.desc == "" {
		return r.title
	}
	return r.title + " " + r.desc
}

// sectionRow renders a non-activatable header separating artist-page sections.
func sectionRow(title string) row {
	return row{kind: rowSection, title: "── " + title + " ──"}
}

// likedMark is appended to the title of a track that is in Liked Songs.
const likedMark = " ❤"

// likedDelegate draws list rows with the default delegate, appending
// likedMark to the rows of liked tracks. The liked set changes after rows are
// built (the 'f' toggle, the background seed at login, a rolled-back toggle),
// so the mark is applied at draw time rather than baked into row titles. It
// goes after the title so the filter's match highlighting, which indexes the
// title's runes, stays aligned.
type likedDelegate struct {
	list.DefaultDelegate
	liked func(id string) bool
}

func (d likedDelegate) Render(w io.Writer, m list.Model, index int, item list.Item) {
	if r, ok := item.(row); ok && r.kind == rowTrack && d.liked != nil && d.liked(r.track.ID) {
		r.title += likedMark
		item = r
	}
	d.DefaultDelegate.Render(w, m, index, item)
}

func trackRow(t deezer.Track) row {
	title := t.Name
	if t.Explicit {
		title = "🅴 " + title // explicit-content badge
	}
	return row{kind: rowTrack, title: title, desc: t.ArtistLine() + " · " + t.AlbumName, track: t}
}

func playlistRow(p deezer.Playlist) row {
	d := p.Owner
	if d == "" {
		d = i18n.T("playlist")
	}
	return row{kind: rowPlaylist, title: p.Name, desc: d, playlist: p}
}

func albumRow(a deezer.Album) row {
	name := ""
	if len(a.Artists) > 0 {
		name = a.Artists[0].Name
	}
	return row{kind: rowAlbum, title: "💿 " + a.Name, desc: name, album: a}
}

func artistRow(a deezer.ArtistInfo) row {
	return row{kind: rowArtist, title: "♪ " + a.Name, desc: i18n.T("artist"), artist: a}
}

func podcastRow(p deezer.Podcast) row {
	return row{kind: rowPodcast, title: "🎙 " + p.Name, desc: i18n.T("podcast"), podcast: p}
}

func episodeRow(e deezer.Episode) row {
	d := e.ReleaseDate
	if d == "" {
		d = i18n.T("episode")
	}
	return row{kind: rowEpisode, title: e.Title, desc: d, episode: e}
}

func deviceRow(id, name string, current bool) row {
	title := name
	desc := i18n.T("output device")
	if current {
		title = "● " + name
		desc = i18n.T("current")
	}
	return row{kind: rowDevice, title: title, desc: desc, deviceID: id}
}

func profileRow(p deezer.Profile) row {
	title := p.Name
	if title == "" {
		title = p.UserID
	}
	if p.IsKid {
		title += " · " + i18n.T("Kids")
	}
	if p.Current {
		title = "● " + title
	}
	var desc string
	switch {
	case p.IsAdmin:
		desc = i18n.T("Admin")
	case p.IsKid:
		desc = i18n.T("Kids profile")
	default:
		desc = i18n.T("Member")
	}
	if p.Current {
		desc += " · " + i18n.T("current")
	}
	return row{kind: rowProfile, title: title, desc: desc, profile: p}
}

// peerRow renders a discovered Connect device, with its client/version and (if
// known) what it's currently playing.
func peerRow(p peerDevice) row {
	desc := deviceTypeLabel(p.dev.Client)
	if p.dev.Version != "" {
		desc += " · v" + p.dev.Version
	}
	if p.nowPlaying != "" {
		desc += " · ▶ " + p.nowPlaying
	}
	desc += " · " + p.dev.Addr
	return row{kind: rowPeer, title: "🔊 " + p.dev.Name, desc: desc, peerAddr: p.dev.Addr}
}

// deviceTypeLabel maps a client id to a friendly device type.
func deviceTypeLabel(client string) string {
	switch client {
	case "tui":
		return i18n.T("Terminal")
	case "darwin", "macos":
		return "macOS"
	case "windows":
		return "Windows"
	case "linux", "gnome", "kde":
		return "Linux"
	case "":
		return "OpenDeezer"
	default:
		return client
	}
}
