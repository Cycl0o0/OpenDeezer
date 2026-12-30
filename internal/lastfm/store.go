package lastfm

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
)

// Both files live in the config dir and are written through config.WriteFile:
// atomically, readable by the current user only (0600 in a 0700 directory).
// config.TightenPermissions also covers them at startup.
const (
	// sessionFile is the Last.fm session key: a credential.
	sessionFile = "lastfm-session.json"
	// queueFile holds scrobbles not yet accepted by Last.fm (offline, Last.fm
	// down). It records what was played, so it is private too.
	queueFile = "lastfm-queue.json"
)

// maxPending bounds the queue. When it is full the oldest scrobbles are dropped.
//
// The queue file is shared by every OpenDeezer client on the machine but each
// running client keeps its own copy in memory. Two clients left running while
// offline can therefore each send the same waiting scrobble once the network
// is back. Writes are atomic, so the file itself is never damaged.
const maxPending = 1000

// LoadSession returns the stored session. ok is false when there is none or
// the file cannot be read.
func LoadSession() (s Session, ok bool) {
	b, err := readStored(sessionFile)
	if err != nil || json.Unmarshal(b, &s) != nil || s.Key == "" || s.Name == "" {
		return Session{}, false
	}
	return s, true
}

// SaveSession stores the session key in an owner-only file. Scrobbles still
// waiting are kept only when s is the account they were earned under: they must
// never reach somebody else's profile.
func SaveSession(s Session) error {
	if s.Key == "" || s.Name == "" {
		return errors.New("lastfm: missing session key or account name")
	}
	if old, ok := LoadSession(); !ok || !strings.EqualFold(old.Name, s.Name) {
		if err := removeStored(queueFile); err != nil {
			return err
		}
	}
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return config.WriteFile(sessionFile, string(b))
}

// ClearSession removes the stored session and any scrobbles still waiting to
// be sent with it. Nothing is left on disk.
func ClearSession() error {
	return errors.Join(removeStored(sessionFile), removeStored(queueFile))
}

// Pending is how many scrobbles are waiting on disk to be sent.
func Pending() int {
	s, ok := LoadSession()
	if !ok {
		return 0
	}
	return len(loadQueue(s.Name))
}

// A desktop player may still be saving its queue while the CLI switches
// accounts. Verify ownership in the file itself, even after a successful login.
// An unlabelled queue has no trustworthy owner and cannot be submitted.
type storedQueue struct {
	Owner  string     `json:"owner"`
	Tracks []Scrobble `json:"tracks"`
}

// loadQueue returns the scrobbles waiting on disk; a missing or damaged file
// means none.
func loadQueue(owner string) []Scrobble {
	var q storedQueue
	b, err := readStored(queueFile)
	if err != nil || json.Unmarshal(b, &q) != nil || owner == "" || !strings.EqualFold(owner, q.Owner) {
		return nil
	}
	return q.Tracks
}

// saveQueue replaces the queue on disk; an empty queue removes the file.
func saveQueue(s Session, q []Scrobble) error {
	// Reauthorizing the same account rotates its key. Keep earning listens
	// for that account until the player restarts with the new key.
	if current, ok := LoadSession(); !ok || !strings.EqualFold(current.Name, s.Name) {
		return nil // a stale player must not replace or clear the current queue
	}
	if len(q) == 0 {
		return removeStored(queueFile)
	}
	b, err := json.Marshal(storedQueue{Owner: s.Name, Tracks: q})
	if err != nil {
		return err
	}
	return config.WriteFile(queueFile, string(b))
}

func readStored(name string) ([]byte, error) {
	dir, err := config.Dir()
	if err != nil {
		return nil, err
	}
	return os.ReadFile(filepath.Join(dir, name))
}

func removeStored(name string) error {
	dir, err := config.Dir()
	if err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
