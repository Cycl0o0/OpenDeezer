package ui

import (
	"io"

	"github.com/charmbracelet/bubbles/list"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/discovery"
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
	rowCached  // a track that plays from the stream cache alone (cached-tracks list)
)

// menuAction is the action a rowMenu triggers.
type menuAction int

const (
	actNone menuAction = iota
	actLiked
	actPlaylists
	actAlbums
	actArtists
	actSearch
	actCharts
	actResume
	actFlow
	actRecommendations
	actContentFilter
	actPodcasts
	actPodcastSearch
	actPodcastFeed
	actRemote
	actRemoteManual     // enter a device address by hand
	actWebRemote        // phone web remote (QR + pairing code)
	actLanguage         // cycle the UI language
	actProfiles         // Deezer Family profile picker
	actRetryProfileSave // store the choice of the active profile again
	actNewPlaylist      // "New playlist…" entry in the add-to-playlist picker
	actStats            // local listening stats (history + top tracks/artists)
	actStatsPeriod      // stats screen: the next period
	actStatsExport      // stats screen: save the history of that period
	actSettings         // the settings page
	actKey              // settings page: what the shortcut in row.key does
	actEqualizer        // the ten bands of the equalizer
	actEQBand           // one of them; ← and → change it
	actCacheSize        // settings page: the next size of the stream cache
	actDownloadDir      // settings page: type another download folder
	actExplore
	actGenre      // Explore: the charts of the genre in row.key
	actStation    // Explore: start the radio in row.key
	actSearchAll  // search results: a page with all of one type
	actSearchMore // on that page: the next results
	actForYou
	actCached      // cached tracks: what plays without a connection
	actReconnect   // offline home: try the login again
	actExportLikes // home: write liked songs to a path
	actBackupLibrary
	actImportPlaylist // home: preview a playlist file, then save
	actRestoreLibrary // home: preview a library file, then write
	actSaved
	actDownloads
)

// row is a single list entry. It implements bubbles/list.Item.
type row struct {
	exportID   uint64
	savedIndex int // row in the offline shelf or the playable subset

	kind     rowKind
	title    string
	desc     string
	tuner    *deezer.FlowTuner
	action   menuAction        // for rowMenu
	track    deezer.Track      // for rowTrack and rowCached
	mix      bool              // for rowTrack: enter starts the mix of track
	playlist deezer.Playlist   // for rowPlaylist
	album    deezer.Album      // for rowAlbum
	artist   deezer.ArtistInfo // for rowArtist
	podcast  deezer.Podcast    // for rowPodcast
	episode  deezer.Episode    // for rowEpisode, and rowHistory when it was one
	deviceID string            // for rowDevice ("" = system default)
	profile  deezer.Profile    // for rowProfile
	peerAddr string            // for rowPeer (host:port)
	histID   string            // for rowHistory (Deezer track id; "" for an episode)
	key      string            // for actKey, actGenre, actStation, actSearchAll, actSearchMore
	query    string            // for actSearchAll, actSearchMore
	next     int               // for the same: the index the next results start at
	band     int               // for actEQBand (-1 = preamp)

	fromLibrary bool // F removes a saved or followed item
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
const likedMark = " ♥"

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
		title += " [E]" // explicit; after the title, like likedMark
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
	desc := i18n.T("album")
	if len(a.Artists) > 0 {
		desc += " · " + a.Artists[0].Name
	}
	return row{kind: rowAlbum, title: a.Name, desc: desc, album: a}
}

func artistRow(a deezer.ArtistInfo) row {
	return row{kind: rowArtist, title: a.Name, desc: i18n.T("artist"), artist: a}
}

func podcastRow(p deezer.Podcast) row {
	return row{kind: rowPodcast, title: p.Name, desc: i18n.T("podcast"), podcast: p}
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

// peerRow only displays public discovery metadata.
func peerRow(d discovery.Device) row {
	desc := deviceTypeLabel(d.Client)
	if d.Version != "" {
		desc += " · v" + d.Version
	}
	desc += " · " + d.Addr
	return row{kind: rowPeer, title: d.Name, desc: desc, peerAddr: d.Addr}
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
