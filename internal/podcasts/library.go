// Package podcasts keeps subscriptions and progress local to one signed-in
// listener. No music ID, queue snapshot or provider favourite is a podcast key.
package podcasts

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
)

type Progress struct {
	PositionMS int64 `json:"positionMs,omitempty"`
	Played     bool  `json:"played,omitempty"`
}

// Resume returns zero for a replay and for outdated offsets past the new end.
func (p Progress) Resume(durationMS int64) int64 {
	if p.Played || p.PositionMS < 0 || durationMS > 0 && p.PositionMS >= durationMS {
		return 0
	}
	return p.PositionMS
}

type Show struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	ArtworkURL string `json:"artworkUrl,omitempty"`
}

type Library struct {
	Shows    []Show              `json:"shows"`
	Episodes map[string]Progress `json:"episodes"`
}

func (l Library) Follows(id string) bool {
	return slices.ContainsFunc(l.Shows, func(s Show) bool { return s.ID == id })
}

// Store captures the owner before playback starts. A delayed flush after
// switching Family profiles must still write to the outgoing listener.
type Store struct{ file string }

func For(c *deezer.Client) Store {
	key := session.OwnerOf(c).Key()
	if key == "" {
		return Store{}
	}
	return Store{file: "podcasts-" + key + ".json"}
}

var ErrNoProfile = errors.New("sign in to save podcasts")
var ErrBusy = errors.New("podcast library busy, try again")
var mu sync.Mutex

func validID(id string) bool {
	n, err := strconv.ParseUint(id, 10, 64)
	return err == nil && n > 0 && strconv.FormatUint(n, 10) == id
}

func (s Store) Read() (Library, error) {
	var l Library
	if s.file == "" {
		return l, ErrNoProfile
	}
	dir, err := config.Dir()
	if err != nil {
		return l, err
	}
	data, err := os.ReadFile(filepath.Join(dir, s.file))
	if os.IsNotExist(err) {
		return l, nil
	}
	if err != nil {
		return l, err
	}
	if json.Unmarshal(data, &l) != nil || l.Episodes == nil {
		return Library{}, errors.New("cannot read saved podcasts")
	}
	return l, nil
}

func (s Store) edit(change func(*Library)) error {
	if s.file == "" {
		return ErrNoProfile
	}
	mu.Lock()
	defer mu.Unlock()
	dir, err := config.Dir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	path := filepath.Join(dir, s.file+".lock")
	lock, err := config.TryLockFile(path)
	// A second player may be completing an atomic rename as we stop.
	// Wait briefly for its lock without spinning or blocking indefinitely.
	for attempts := 0; err != nil && attempts < 5; attempts++ {
		time.Sleep(10 * time.Millisecond)
		lock, err = config.TryLockFile(path)
	}
	if err != nil {
		return ErrBusy
	}
	defer func() { _ = lock.Close() }()
	l, err := s.Read()
	if err != nil {
		return err
	}
	if l.Episodes == nil {
		l.Episodes = make(map[string]Progress)
	}
	change(&l)
	b, err := json.Marshal(l)
	if err != nil {
		return err
	}
	return config.WriteFile(s.file, string(b))
}

func (s Store) Follow(show Show, on bool) error {
	show.Name = strings.TrimSpace(show.Name)
	if !validID(show.ID) || on && show.Name == "" {
		return errors.New("invalid podcast")
	}
	return s.edit(func(l *Library) {
		l.Shows = slices.DeleteFunc(l.Shows, func(p Show) bool { return p.ID == show.ID })
		if on {
			l.Shows = append([]Show{show}, l.Shows...)
		}
	})
}

func (s Store) Save(id string, p Progress) error {
	if !validID(id) || p.PositionMS < 0 || p.PositionMS > 1<<40 {
		return errors.New("invalid episode position")
	}
	if p.Played {
		p.PositionMS = 0
	}
	return s.edit(func(l *Library) {
		if p == (Progress{}) {
			delete(l.Episodes, id)
		} else {
			l.Episodes[id] = p
		}
	})
}

// Latest combines successful show responses once per episode. Ignore missing
// dates when ordering dated entries and keep provider order within a day.
func Latest(episodes []deezer.Episode, states map[string]Progress) []deezer.Episode {
	seen := make(map[string]bool)
	out := make([]deezer.Episode, 0, len(episodes))
	for _, e := range episodes {
		if !validID(e.ID) || seen[e.ID] {
			continue
		}
		seen[e.ID] = true
		out = append(out, e)
	}
	slices.SortStableFunc(out, func(a, b deezer.Episode) int {
		if states[a.ID].Played != states[b.ID].Played {
			if states[a.ID].Played {
				return 1
			}
			return -1
		}
		return strings.Compare(b.ReleaseDate, a.ReleaseDate)
	})
	return out
}
