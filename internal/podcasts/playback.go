package podcasts

import (
	"sync"
	"sync/atomic"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
)

// A desktop can replace its displayed title before the new stream resolves.
// Publish the change only after the outgoing position is on disk. A process
// counter carries no listener data. Clients reread only their own local shelf.
var finalProgress atomic.Uint64

// FinalProgressVersion excludes periodic checkpoints and explicit library edits.
// They do not end playback and must not keep rebuilding the episode list.
func FinalProgressVersion() uint64 { return finalProgress.Load() }

// Playback serializes a periodic checkpoint with the final stop/finish write.
// A delayed checkpoint must never replace a played marker or a later replay.
type Playback struct {
	store    Store
	id       string
	mu       sync.Mutex
	closed   bool
	revision atomic.Uint64
}

func (s Store) Begin(id string) *Playback {
	if s.file == "" || !validID(id) {
		return nil
	}
	return &Playback{store: s, id: id}
}

// Resume reads after the preceding play has saved its final position.
func (p *Playback) Resume(durationMS int64) int64 {
	if p == nil {
		return 0
	}
	library, err := p.store.Read()
	if err != nil {
		return 0
	}
	return library.Episodes[p.id].Resume(durationMS)
}

// Checkpoint captures ordering on the playback thread. Workers may run
// out of order, especially if a listener seeks backwards before a write.
func (p *Playback) Checkpoint(pos int64) func() error {
	if p == nil || pos < 0 {
		return nil
	}
	revision := p.revision.Add(1)
	return func() error {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.closed || p.revision.Load() != revision {
			return nil
		}
		return p.store.Save(p.id, Progress{PositionMS: pos})
	}
}

func (p *Playback) End(pos int64, complete bool) error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil
	}
	// An explicit checkpoint at zero records a rewind. With no checkpoints,
	// stopping before the first decoded frame should preserve the old marker.
	if p.revision.Add(1) == 1 && pos <= 0 && !complete {
		p.closed = true
		return nil
	}
	err := p.store.Save(p.id, Progress{PositionMS: pos, Played: complete})
	if err == nil {
		p.closed = true
		finalProgress.Add(1)
	}
	return err
}

// Feed asks only for the recent page of each subscription. Opening one show
// still retrieves its entire archive. Partial results survive one failed show.
func Feed(shows []Show, fetch func(string) ([]deezer.Episode, error)) ([]deezer.Episode, int) {
	var all []deezer.Episode
	missing := 0
	for _, show := range shows {
		if !validID(show.ID) {
			continue
		}
		entries, err := fetch(show.ID)
		if err != nil {
			missing++
			continue
		}
		for _, e := range entries {
			e.PodcastName = show.Name
			if e.ArtworkURL == "" {
				e.ArtworkURL = show.ArtworkURL
			}
			all = append(all, e)
		}
	}
	return all, missing
}
