// Package session stores where a listener left off: the queue, the current track
// and the position in it. Nothing is restored by itself; a frontend offers it as
// a Resume action.
//
// Each listener has an own file. The resume.json of versions before 4.0 does not
// say whose it is, so it is neither read nor deleted.
package session

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/bridge"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
)

const (
	// maxTracks bounds the file: a longer queue keeps the part around the current
	// track.
	maxTracks = 2000
	// minPositionMS is how far in a track must be for the position to matter.
	minPositionMS = 3000
)

// Owner identifies a listener: one profile of one Deezer account. The zero Owner
// is nobody, for whom nothing is saved or found.
type Owner struct{ file string }

// OwnerOf returns the listener c is logged in as.
func OwnerOf(c *deezer.Client) Owner {
	if c == nil {
		return Owner{}
	}
	return owner(c.Identity())
}

// FromIdentity derives the file name from the id of the account that logged in and the
// id of the profile in use. The former is hashed to keep it out of listings.
func FromIdentity(root, profile string) Owner {
	return owner(root, profile)
}

func owner(root, profile string) Owner {
	id, err := strconv.ParseUint(profile, 10, 64)
	if root == "" || root == "0" || err != nil || id == 0 {
		return Owner{}
	}
	sum := sha256.Sum256([]byte("opendeezer-session:" + root))
	return Owner{file: "session-" + hex.EncodeToString(sum[:16]) + "-" + strconv.FormatUint(id, 10) + ".json"}
}

// Key is the listener id other local stores use. Empty for nobody.
func (o Owner) Key() string {
	if o.file == "" {
		return ""
	}
	return strings.TrimSuffix(strings.TrimPrefix(o.file, "session-"), ".json")
}

// State is a saved session, in the track shape every frontend already reads.
type State struct {
	Tracks     []bridge.Track `json:"tracks"`
	Index      int            `json:"index"` // the current track, always valid
	PositionMS int64          `json:"positionMs"`
}

// New describes a queue. It returns nil when there is nothing to come back to.
func New(tracks []deezer.Track, index int, positionMS int64) *State {
	if index < 0 || index >= len(tracks) {
		return nil
	}
	if first := index - maxTracks/2; first > 0 && len(tracks) > maxTracks {
		first = min(first, len(tracks)-maxTracks)
		tracks, index = tracks[first:], index-first
	}
	if len(tracks) > maxTracks {
		tracks = tracks[:maxTracks]
	}
	if positionMS < minPositionMS {
		positionMS = 0
	}
	return &State{Tracks: bridge.FromTracks(tracks), Index: index, PositionMS: positionMS}
}

// Snapshot describes what an engine is playing. Without a current track nothing
// was played, and a queue that was merely filled must not replace a session worth
// resuming. The queue counts only while the current track is the one its cursor
// points at; a track played outside it is saved alone. Podcast episodes are not
// saved: they do not play as tracks.
func Snapshot(queue []deezer.Track, index int, current deezer.Track, episode bool, positionMS int64) *State {
	switch {
	case episode || current.ID == "":
		return nil
	case index >= 0 && index < len(queue) && queue[index].ID == current.ID:
		return New(queue, index, positionMS)
	}
	return New([]deezer.Track{current}, 0, positionMS)
}

// Queue returns the saved tracks in engine form.
func (s *State) Queue() []deezer.Track {
	out := make([]deezer.Track, len(s.Tracks))
	for i, t := range s.Tracks {
		out[i] = bridge.ToTrack(t)
	}
	return out
}

// Current returns the track to resume.
func (s *State) Current() bridge.Track { return s.Tracks[s.Index] }

// Save replaces o's session. A nil state keeps the previous one: quitting without
// having played anything must not lose it.
func Save(o Owner, s *State) error {
	if o.file == "" || s == nil {
		return nil
	}
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return config.WriteFile(o.file, string(b))
}

// Load returns o's session, or nil if there is none or it is damaged.
func Load(o Owner) *State {
	path := o.path()
	if path == "" {
		return nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var s State
	if json.Unmarshal(b, &s) != nil || s.Index < 0 || s.Index >= len(s.Tracks) || s.PositionMS < 0 {
		return nil
	}
	for _, t := range s.Tracks {
		if t.ID == "" {
			return nil
		}
	}
	return &s
}

// Clear deletes o's session.
func Clear(o Owner) error {
	path := o.path()
	if path == "" {
		return nil
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func (o Owner) path() string {
	dir, err := config.Dir()
	if err != nil || o.file == "" {
		return ""
	}
	return filepath.Join(dir, o.file)
}
