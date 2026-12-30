// Package sync carries a listener's saved session, that is the queue, the current
// track and the position in it, from one device to another.
//
// What travels is a snapshot. It names the listener it belongs to, one profile of
// one Deezer account, and a device takes it only while it is logged in as that
// same listener. Importing replaces the session package session keeps for that
// listener. As there, nothing plays by itself: a frontend offers it as a Resume
// action.
//
// The names in a snapshot are digests, so that it does not spell out an account
// id. They identify a listener and prove nothing: whoever moves a snapshot
// between devices has to authenticate both ends.
//
// The package shares its name with the standard library's. Import it under
// another one where both are needed.
package sync

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/fetch"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
)

const (
	// Version is the snapshot format this build writes and reads.
	Version = 1
	// MaxBytes bounds a snapshot. The control API accepts a queue of this size.
	MaxBytes = 8 << 20
	// maxDevice bounds a device label, in runes.
	maxDevice = 64
)

var (
	// ErrNobody means no listener is logged in.
	ErrNobody = errors.New("not logged in")
	// ErrNoSession means the listener has nothing saved to send.
	ErrNoSession = errors.New("no saved session")
	// ErrInvalid means the data is not a snapshot, or a damaged one.
	ErrInvalid = errors.New("not a valid queue snapshot")
	// ErrVersion means a newer version made the snapshot.
	ErrVersion = errors.New("the queue snapshot needs a newer version")
	// ErrTooLarge means the snapshot is over MaxBytes.
	ErrTooLarge = errors.New("the queue snapshot is too large")
	// ErrOtherAccount means the snapshot belongs to another Deezer account.
	ErrOtherAccount = errors.New("the queue snapshot belongs to another account")
	// ErrOtherProfile means the snapshot belongs to another profile of the account.
	ErrOtherProfile = errors.New("the queue snapshot belongs to another profile")
)

// Listener is one profile of one Deezer account, as a snapshot names it. The
// zero Listener is nobody: it exports and imports nothing.
type Listener struct {
	owner   session.Owner
	account string // digest of the account that logged in
	profile string // digest of that account and the profile in use
}

// ListenerOf returns the listener c is logged in as.
func ListenerOf(c *deezer.Client) Listener { return listenerFor(session.OwnerOf(c)) }

// listenerFor names o. Both digests come from the one key of o, so a profile
// switch in between cannot pair one listener's name with another's session. The
// profile digest covers the whole key and is the one a match depends on; the
// account digest only tells which of the two errors a mismatch is.
func listenerFor(o session.Owner) Listener {
	key := o.Key()
	i := strings.LastIndexByte(key, '-') // "<account>-<profile id>"
	if i <= 0 {
		return Listener{}
	}
	return Listener{owner: o, account: digest("account", key[:i]), profile: digest("profile", key)}
}

func digest(kind, v string) string {
	sum := sha256.Sum256([]byte("opendeezer-sync:" + kind + ":" + v))
	return hex.EncodeToString(sum[:16])
}

// Snapshot is a saved session on its way to another device. Its tracks, index
// and positionMs are those of session.State, in the same JSON shape.
type Snapshot struct {
	Version    int    `json:"version"`
	Account    string `json:"account"`          // digest, see Listener
	Profile    string `json:"profile"`          // digest, see Listener
	Device     string `json:"device,omitempty"` // label of the device it comes from
	ExportedAt int64  `json:"exportedAt"`       // Unix time in milliseconds
	session.State
}

// Export returns l's saved session as a snapshot. device labels this device for
// the one that receives it and may be empty. A frontend that is playing saves
// its session first: Export reads what is on disk.
func Export(l Listener, device string) ([]byte, error) {
	if l == (Listener{}) {
		return nil, ErrNobody
	}
	s := session.Load(l.owner)
	if s == nil {
		return nil, ErrNoSession
	}
	return Encode(l, s, device, time.Now())
}

// Import checks data as Decode does, then makes it l's saved session, replacing
// the previous one. It returns what was imported.
func Import(l Listener, data []byte) (*Snapshot, error) {
	snap, err := Decode(l, data)
	if err != nil {
		return nil, err
	}
	if err := session.Save(l.owner, &snap.State); err != nil {
		return nil, err
	}
	return snap, nil
}

// Encode writes s as a snapshot of l made at the time at. It touches no file.
func Encode(l Listener, s *session.State, device string, at time.Time) ([]byte, error) {
	switch {
	case l == (Listener{}):
		return nil, ErrNobody
	case s == nil:
		return nil, ErrNoSession
	}
	s, err := bounded(s)
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(Snapshot{
		Version: Version, Account: l.account, Profile: l.profile,
		Device: label(device), ExportedAt: at.UnixMilli(), State: *s,
	})
	if err != nil {
		return nil, err
	}
	if len(b) > MaxBytes {
		return nil, ErrTooLarge
	}
	return b, nil
}

// Decode reads a snapshot and returns it if it belongs to l and holds a session
// that can be resumed. It touches no file, so a frontend can show what would
// arrive before Import replaces anything.
func Decode(l Listener, data []byte) (*Snapshot, error) {
	switch {
	case l == (Listener{}):
		return nil, ErrNobody
	case len(data) > MaxBytes:
		return nil, ErrTooLarge
	}
	var snap Snapshot
	if json.Unmarshal(data, &snap) != nil {
		return nil, ErrInvalid
	}
	switch {
	case snap.Version < 1:
		return nil, ErrInvalid
	case snap.Version > Version:
		return nil, ErrVersion
	case snap.Account == "" || snap.Profile == "":
		return nil, ErrInvalid
	case !same(snap.Account, l.account):
		return nil, ErrOtherAccount
	case !same(snap.Profile, l.profile):
		return nil, ErrOtherProfile
	}
	s, err := bounded(&snap.State)
	if err != nil {
		return nil, err
	}
	snap.State, snap.Device = *s, label(snap.Device)
	return &snap, nil
}

func same(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// bounded checks s the way session.Load checks a file, then gives it the bounds
// of a session saved on this device and drops artwork a frontend must not load.
// A snapshot comes from another device, so none of it is taken for granted.
func bounded(s *session.State) (*session.State, error) {
	if s.Index < 0 || s.Index >= len(s.Tracks) || s.PositionMS < 0 {
		return nil, ErrInvalid
	}
	for _, t := range s.Tracks {
		if strings.TrimSpace(t.ID) == "" || t.DurationMS < 0 {
			return nil, ErrInvalid
		}
	}
	tracks := s.Queue()
	for i := range tracks {
		tracks[i].ArtworkURL = fetch.PublicImageURL(tracks[i].ArtworkURL)
	}
	return session.New(tracks, s.Index, s.PositionMS), nil
}

// label makes a device name safe to show: one line, printable, bounded.
func label(s string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, s))
	if r := []rune(s); len(r) > maxDevice {
		s = strings.TrimSpace(string(r[:maxDevice]))
	}
	return s
}
