// Package offline prepares and runs a single approved collection transfer.
// Frontends own the queue of jobs and cancel their context on profile changes.
package offline

import (
	"context"
	"errors"
	"maps"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/fetch"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/mediacache"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
)

var (
	ErrChanged  = errors.New("offline listener, quality or cache changed")
	ErrSize     = errors.New("cannot establish offline audio size")
	ErrTransfer = errors.New("incomplete offline audio transfer")
)

// Source identifies an online list. Liked Songs always uses the listener's
// profile ID. Title and Cover are the display metadata from the selected tile.
type Source struct {
	Kind  string `json:"kind"`
	ID    string `json:"id"`
	Title string `json:"title"`
	Cover string `json:"cover"`
}

// Estimate counts occurrences in Rows and distinct IDs everywhere else.
// Skipped IDs stay in the snapshot for a future repair, never as previews.
type Estimate struct {
	Rows        int      `json:"rows"`
	Cached      int      `json:"cached"`
	Missing     int      `json:"missing"`
	CachedBytes int64    `json:"cachedBytes"`
	Required    int64    `json:"required"`
	Available   int64    `json:"available"`
	Skipped     []string `json:"skipped"`
}

// Progress is delivered synchronously, outside all cache locks. Completed
// counts distinct IDs processed in the phase. InFlight resets at each track boundary.
type Progress struct {
	Phase      string `json:"phase"`
	TrackID    string `json:"trackId"`
	Total      int    `json:"total"`
	Completed  int    `json:"completed"`
	Skipped    int    `json:"skipped"`
	Estimated  int64  `json:"estimated"`
	Downloaded int64  `json:"downloaded"`
	InFlight   int64  `json:"inFlight"`
}

type Worker struct {
	cache             *mediacache.Cache
	listener, profile string
	current           func() bool
	rows              func(context.Context, string, string) ([]deezer.Track, error)
	resolve           func(context.Context, string) (*deezer.StreamPlan, error)
	http              *http.Client
}

// New checks the session.Owner key captured at selection and binds quality.
// current checks the controller's login generation and active cache, even on a
// same-user login. It runs on the worker goroutine. Cancel the job context
// before replacing the listener. Serialize Run per cache.
func New(c *deezer.Client, cache *mediacache.Cache, listener string, current func() bool) (*Worker, error) {
	if c == nil || cache == nil || current == nil {
		return nil, ErrChanged
	}
	reader := c.LibraryReader()
	quality := c.Quality()
	if listener == "" || listener != session.OwnerOf(c).Key() || !reader.Current() || !current() {
		return nil, ErrChanged
	}
	return &Worker{
		cache: cache, listener: listener, profile: reader.Profile(),
		rows: reader.CollectionTracks, resolve: reader.CollectionStream,
		current: func() bool { return current() && reader.Current() && c.Quality() == quality },
		http:    fetch.Client(5 * time.Minute),
	}, nil
}

// Plan contains no signed URLs. The same submitted quote cannot replace a
// more recent sync, even if the user approves an old confirmation twice.
type Plan struct {
	worker   *Worker
	version  uint64
	list     mediacache.Collection
	estimate Estimate
	sizes    map[string]int64
}

func (p *Plan) Estimate() Estimate {
	e := p.estimate
	e.Skipped = slices.Clone(e.Skipped)
	return e
}

func (w *Worker) check(ctx context.Context, version uint64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !w.current() {
		return ErrChanged
	}
	if w.cache.CollectionVersion() != version {
		return mediacache.ErrCollectionChanged
	}
	return nil
}

// Prepare never publishes membership or consumes space. Even an oversized
// plan can be inspected so a UI can show the shortfall before asking to save.
func (w *Worker) Prepare(ctx context.Context, src Source, notify func(Progress)) (*Plan, error) {
	version := w.cache.CollectionVersion()
	if err := w.check(ctx, version); err != nil {
		return nil, err
	}
	if src.Kind == "liked" {
		src.ID = w.profile
	}
	rows, err := w.rows(ctx, src.Kind, src.ID)
	if stale := w.check(ctx, version); stale != nil {
		return nil, stale
	}
	if err != nil {
		return nil, err
	}
	list := mediacache.Collection{Listener: w.listener, Kind: src.Kind, ID: src.ID, Title: src.Title, Cover: src.Cover, Tracks: make([]mediacache.CollectionTrack, len(rows))}
	for i, t := range rows {
		list.Tracks[i] = mediacache.CollectionTrack{ID: t.ID, Title: t.Name, Artist: t.ArtistLine(), Cover: t.ArtworkURL, DurationMS: t.DurationMS}
	}
	// Drop dead index entries before pricing, including bodies deleted while
	// the app was open. Repeated occurrences only need one disk probe.
	seen := make(map[string]bool)
	for _, t := range rows {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		if !seen[t.ID] {
			seen[t.ID] = true
			deezer.OfflinePlan(t.ID, w.cache)
		}
	}
	budget, err := w.cache.PlanCollection(list)
	if err != nil {
		return nil, err
	}
	p := &Plan{worker: w, version: version, list: list, sizes: make(map[string]int64)}
	e := &p.estimate
	e.Rows = len(rows)
	e.Cached = len(seen) - len(budget.Missing)
	e.CachedBytes = budget.CachedBytes
	e.Available = budget.Available
	e.Skipped = []string{}
	progress := Progress{Phase: "estimate", Total: len(budget.Missing)}
	for _, id := range budget.Missing {
		stream, err := w.full(ctx, version, id)
		if err != nil {
			return nil, err
		}
		var size int64
		if stream == nil {
			e.Skipped = append(e.Skipped, id)
		} else {
			size, err = w.price(ctx, stream.CDNURL)
			if stale := w.check(ctx, version); stale != nil {
				return nil, stale
			}
			if err != nil {
				return nil, err
			}
			if size > math.MaxInt64-e.Required {
				return nil, ErrSize
			}
			e.Required += size
			e.Missing++
		}
		p.sizes[id] = size
		progress.TrackID = id
		progress.Completed++
		progress.Skipped = len(e.Skipped)
		progress.Estimated = e.Required
		if err = w.report(ctx, version, progress, notify); err != nil {
			return nil, err
		}
	}
	if err = w.check(ctx, version); err != nil {
		return nil, err
	}
	return p, nil
}

func (w *Worker) report(ctx context.Context, version uint64, state Progress, notify func(Progress)) error {
	if err := w.check(ctx, version); err != nil {
		return err
	}
	if notify != nil {
		notify(state)
	}
	return w.check(ctx, version)
}

func (w *Worker) full(ctx context.Context, version uint64, id string) (*deezer.StreamPlan, error) {
	if err := w.check(ctx, version); err != nil {
		return nil, err
	}
	plan, err := w.resolve(ctx, id)
	if stale := w.check(ctx, version); stale != nil {
		return nil, stale
	}
	if deezer.IsUnavailable(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if plan == nil {
		return nil, ErrTransfer
	}
	if _, ok := deezer.PlanMeta(id, plan); !ok {
		return nil, nil
	}
	if plan.Format == "" || strings.Contains(plan.Format, ".") {
		return nil, ErrTransfer
	}
	return plan, nil
}

// Run installs the complete source order first. Cancellation keeps finished
// rows playable. A fresh Prepare resumes against the latest online membership.
func (p *Plan) Run(ctx context.Context, notify func(Progress)) error {
	w := p.worker
	if err := w.check(ctx, p.version); err != nil {
		return err
	}
	if p.estimate.Required > p.estimate.Available {
		return mediacache.ErrFull
	}
	version, err := w.cache.StartCollection(ctx, p.list, p.version, p.sizes)
	if err != nil {
		return err
	}
	progress := Progress{Phase: "download", Estimated: p.estimate.Required, Total: p.estimate.Missing, Skipped: len(p.estimate.Skipped)}
	if err := w.report(ctx, version, progress, notify); err != nil {
		return err
	}
	pending := maps.Clone(p.sizes)
	for _, row := range p.list.Tracks {
		size := pending[row.ID]
		if size == 0 {
			continue
		}
		delete(pending, row.ID)

		progress.TrackID = row.ID
		if _, ok := deezer.OfflinePlan(row.ID, w.cache); !ok {
			plan, err := w.full(ctx, version, row.ID)
			if err != nil {
				return err
			}
			if plan == nil {
				return deezer.ErrNotCacheable
			}
			err = w.transfer(ctx, version, row, plan, size, func(n int64) error {
				if progress.InFlight == n {
					return w.check(ctx, version)
				}
				progress.InFlight = n
				return w.report(ctx, version, progress, notify)
			})
			if stale := w.check(ctx, version); stale != nil {
				return stale
			}
			if err != nil {
				return err
			}
			progress.Downloaded += size
		}
		progress.Completed++
		progress.InFlight = 0
		if err := w.report(ctx, version, progress, notify); err != nil {
			return err
		}
	}
	progress.Phase = "complete"
	progress.TrackID = ""
	return w.report(ctx, version, progress, notify)
}
