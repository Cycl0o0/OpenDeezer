package impex

import (
	"encoding/json"
	"io"
	"strings"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
)

// BackupTrack is one track in a library file. It is not a deezer.Track:
// that type has no JSON fields, and a backup must not grow new ones by accident.
type BackupTrack struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Artist string `json:"artist,omitempty"`
	Album  string `json:"album,omitempty"`
}

// BackupPlaylist is one playlist in a library file.
type BackupPlaylist struct {
	Name   string        `json:"name"`
	Tracks []BackupTrack `json:"tracks"`
}

// Backup is liked songs plus playlists. Restoring it uses the stored ids.
type Backup struct {
	Likes     []BackupTrack    `json:"likes"`
	Playlists []BackupPlaylist `json:"playlists"`
}

// Line is one row a screen can show before it writes.
type Line struct {
	ID     string `json:"id,omitempty"`
	Title  string `json:"title"`
	Artist string `json:"artist,omitempty"`
	Album  string `json:"album,omitempty"`
}

// LibrarySource is the account listing an export reads. *deezer.Client
// satisfies it. Playlist tracks must come from the strict listing.
type LibrarySource interface {
	FavoritesStrict() ([]deezer.Track, error)
	Playlists() ([]deezer.Playlist, error)
	PlaylistTracksStrict(id string) ([]deezer.Track, error)
}

// LibraryWriter adds likes and creates playlists. It does not search.
type LibraryWriter interface {
	AddFavoriteTrack(id string) error
	CreatePlaylist(title string, trackIDs []string) (string, error)
}

func trackBackup(t deezer.Track) BackupTrack {
	return BackupTrack{ID: t.ID, Title: t.Name, Artist: t.ArtistLine(), Album: t.AlbumName}
}

// CollectBackup reads the account. A failed page returns an error and no
// backup, so the caller does not replace a file with a short copy.
func CollectBackup(src LibrarySource) (Backup, error) {
	likes, err := src.FavoritesStrict()
	if err != nil {
		return Backup{}, err
	}
	pls, err := src.Playlists()
	if err != nil {
		return Backup{}, err
	}
	b := Backup{Likes: make([]BackupTrack, 0, len(likes)), Playlists: make([]BackupPlaylist, 0, len(pls))}
	for _, t := range likes {
		b.Likes = append(b.Likes, trackBackup(t))
	}
	for _, p := range pls {
		if strings.TrimSpace(p.ID) == "" {
			continue
		}
		ts, err := src.PlaylistTracksStrict(p.ID)
		if err != nil {
			return Backup{}, err
		}
		tracks := make([]BackupTrack, 0, len(ts))
		for _, t := range ts {
			tracks = append(tracks, trackBackup(t))
		}
		b.Playlists = append(b.Playlists, BackupPlaylist{Name: p.Name, Tracks: tracks})
	}
	return b, nil
}

// WriteBackup writes b as indented JSON.
func WriteBackup(w io.Writer, b Backup) error {
	if b.Likes == nil {
		b.Likes = []BackupTrack{}
	}
	if b.Playlists == nil {
		b.Playlists = []BackupPlaylist{}
	}
	for i := range b.Playlists {
		if b.Playlists[i].Tracks == nil {
			b.Playlists[i].Tracks = []BackupTrack{}
		}
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(b)
}

// ReadBackup reads a file WriteBackup produced.
func ReadBackup(r io.Reader) (Backup, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxImportBytes+1))
	if err != nil {
		return Backup{}, err
	}
	if int64(len(data)) > maxImportBytes {
		return Backup{}, &Error{Code: "bad_file"}
	}
	var b Backup
	if err := json.Unmarshal(data, &b); err != nil {
		return Backup{}, &Error{Code: "bad_file"}
	}
	if b.Likes == nil && b.Playlists == nil {
		return Backup{}, &Error{Code: "bad_file"}
	}
	if b.Likes == nil {
		b.Likes = []BackupTrack{}
	}
	if b.Playlists == nil {
		b.Playlists = []BackupPlaylist{}
	}
	return b, nil
}

// RestorePlan is what a restore would write. Unmatched lines have no track
// id and are not written. Nothing here has been looked up on Deezer.
type RestorePlan struct {
	Likes     []BackupTrack
	Playlists []BackupPlaylist
	Unmatched []Line
}

// PlanRestore keeps a track only when its id is a Deezer track id. A line
// without one is unmatched. A playlist that then has no tracks is not created.
// An empty playlist name becomes "Playlist", which is the name that would be
// written.
func PlanRestore(b Backup) RestorePlan {
	var plan RestorePlan
	for _, t := range b.Likes {
		if line, ok := acceptedTrack(t); ok {
			plan.Likes = append(plan.Likes, line)
			continue
		}
		plan.Unmatched = append(plan.Unmatched, lineFromBackup(t))
	}
	for _, p := range b.Playlists {
		var keep []BackupTrack
		for _, t := range p.Tracks {
			if line, ok := acceptedTrack(t); ok {
				keep = append(keep, line)
				continue
			}
			plan.Unmatched = append(plan.Unmatched, lineFromBackup(t))
		}
		if len(keep) == 0 {
			continue
		}
		name := strings.TrimSpace(p.Name)
		if name == "" {
			name = "Playlist"
		}
		plan.Playlists = append(plan.Playlists, BackupPlaylist{Name: name, Tracks: keep})
	}
	if plan.Likes == nil {
		plan.Likes = []BackupTrack{}
	}
	if plan.Playlists == nil {
		plan.Playlists = []BackupPlaylist{}
	}
	if plan.Unmatched == nil {
		plan.Unmatched = []Line{}
	}
	return plan
}

func acceptedTrack(t BackupTrack) (BackupTrack, bool) {
	id := strings.TrimSpace(t.ID)
	if !knownTrackID(id) {
		return BackupTrack{}, false
	}
	t.ID = id
	return t, true
}

func lineFromBackup(t BackupTrack) Line {
	return Line{Title: t.Title, Artist: t.Artist, Album: t.Album}
}

func lineFromTrack(t BackupTrack) Line {
	return Line(t)
}

// CommitRestore writes plan, starting at the like and playlist indexes.
// A failure returns those indexes unchanged for the item that failed, so a
// retry does not add the earlier items again. It does not search.
func CommitRestore(w LibraryWriter, plan RestorePlan, likeAt, plAt int) (int, int, error) {
	if w == nil {
		return likeAt, plAt, &Error{Code: "not_ready"}
	}
	seen := map[string]bool{}
	for i := 0; i < likeAt && i < len(plan.Likes); i++ {
		seen[plan.Likes[i].ID] = true
	}
	for likeAt < len(plan.Likes) {
		id := plan.Likes[likeAt].ID
		if !seen[id] {
			if err := w.AddFavoriteTrack(id); err != nil {
				return likeAt, plAt, &Error{Code: "failed"}
			}
			seen[id] = true
		}
		likeAt++
	}
	for plAt < len(plan.Playlists) {
		p := plan.Playlists[plAt]
		ids := make([]string, len(p.Tracks))
		for i, t := range p.Tracks {
			ids[i] = t.ID
		}
		if _, err := w.CreatePlaylist(p.Name, ids); err != nil {
			return likeAt, plAt, &Error{Code: "failed"}
		}
		plAt++
	}
	return likeAt, plAt, nil
}
