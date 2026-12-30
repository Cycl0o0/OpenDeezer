package deezer

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
)

// DownloadJob is a point-in-time view. IDs are unique within this process. State is
// queued, running, completed, failed or canceled. Rows appear after listing.
type DownloadJob struct {
	ID                        uint64
	Kind, SourceID, Directory string
	Quality                   int
	State                     string
	Err                       error
	Rows                      []DownloadRow
}

// DownloadRow keeps the original position even when a song appears twice.
// Total is zero when the server does not advertise a length. Path is populated
// for both existing and newly saved files.
type DownloadRow struct {
	TrackID, Title, State, Path string
	Bytes, Total                int64
	Err                         error
}

type exportJob struct {
	DownloadJob
	options DownloadOptions
	tracks  []Track
	ctx     context.Context
	cancel  context.CancelFunc
	stop    func() bool
}

// A delayed bridge command must never match another profile's first job.
var nextExportID atomic.Uint64

// DownloadQueue runs one collection at a time, using the existing bounded
// batch workers within each collection. The 64 slots include settled jobs until dismissed.
type DownloadQueue struct {
	client  *Client
	mu      sync.Mutex
	closed  bool
	jobs    []*exportJob
	pending []*exportJob
	active  *exportJob
	changed chan struct{}
}

// Downloads returns the current listener's in-memory file export queue.
// A login or Family switch retires the old handle, even on failure.
func (c *Client) Downloads() *DownloadQueue {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.switchingDownloads {
		return &DownloadQueue{closed: true}
	}
	if c.downloads == nil {
		c.downloads = &DownloadQueue{client: c, changed: make(chan struct{})}
	}
	return c.downloads
}

func (q *DownloadQueue) notify() {
	// Workers can finish unwinding after the listener has left.
	if q.closed {
		return
	}
	close(q.changed)
	q.changed = make(chan struct{})
}

// Snapshot returns independent rows and a channel closed on the next change.
// Read again after notification. A nil channel means the queue has closed.
func (q *DownloadQueue) Snapshot() ([]DownloadJob, <-chan struct{}) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return nil, nil
	}
	out := make([]DownloadJob, len(q.jobs))
	for i, j := range q.jobs {
		out[i] = j.DownloadJob
		out[i].Rows = slices.Clone(j.Rows)
	}
	return out, q.changed
}

// Enqueue accepts track, album or playlist. The context must remain valid
// through the transfer (including time waiting for earlier jobs). Progress
// callbacks run on batch workers and must return promptly. At most eight
// transfers run concurrently. Retries report only unfinished rows, with original
// row numbers and totals. Check Snapshot for job completion.
func (q *DownloadQueue) Enqueue(ctx context.Context, kind, id, dir string, opts DownloadOptions) (uint64, error) {
	if (kind != "track" && kind != "album" && kind != "playlist") || !libraryID(id) || dir == "" {
		return 0, errors.New("invalid download source or directory")
	}
	if err := opts.validate(); err != nil {
		return 0, err
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return 0, errListenerChanged
	}
	if len(q.jobs) >= 64 {
		return 0, errors.New("download queue full")
	}
	quality := q.client.Quality()
	if opts.Quality != nil {
		quality = *opts.Quality
	}
	opts.Quality = &quality
	opts.Concurrency = min(opts.Concurrency, 8)
	j := &exportJob{DownloadJob: DownloadJob{ID: nextExportID.Add(1), Kind: kind, SourceID: id, Directory: dir, Quality: quality}, options: opts}
	if err := q.schedule(ctx, j); err != nil {
		return 0, err
	}
	q.jobs = append(q.jobs, j)
	return j.ID, nil
}

func (q *DownloadQueue) schedule(parent context.Context, j *exportJob) error {
	if err := parent.Err(); err != nil {
		return err
	}
	account := q.client.Account()
	if !account.LoggedIn {
		return errors.New("not logged in")
	}
	if !account.Premium {
		return ErrPremiumRequired
	}
	j.State, j.Err = "queued", nil
	for i, r := range j.Rows {
		if r.State != "completed" {
			j.Rows[i] = DownloadRow{TrackID: r.TrackID, Title: r.Title, State: "queued"}
		}
	}
	j.ctx, j.cancel = context.WithCancel(parent)
	attempt := j.ctx
	j.stop = context.AfterFunc(attempt, func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		if j.ctx == attempt && j.State == "queued" {
			q.cancel(j)
		}
	})
	q.pending = append(q.pending, j)
	q.nextJob()
	q.notify()
	return nil
}

func (q *DownloadQueue) nextJob() {
	if q.active != nil || q.closed || len(q.pending) == 0 {
		return
	}
	j := q.pending[0]
	q.pending[0] = nil
	q.pending = q.pending[1:]
	q.active = j
	j.State = "running"
	go q.run(j)
}

func (q *DownloadQueue) find(id uint64) *exportJob {
	for _, j := range q.jobs {
		if j.ID == id {
			return j
		}
	}
	return nil
}

// Retry uses a fresh admission context and keeps the original listing, quality,
// directory and pattern. A listing failure retries discovery.
func (q *DownloadQueue) Retry(ctx context.Context, id uint64) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return errListenerChanged
	}
	j := q.find(id)
	if j == nil || (j.State != "failed" && j.State != "canceled") {
		return errors.New("download is not retryable")
	}
	return q.schedule(ctx, j)
}

// Cancel interrupts an active transfer or removes a waiting job immediately.
// Completed files remain on disk. A running job settles after workers exit.
func (q *DownloadQueue) Cancel(id uint64) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	j := q.find(id)
	if j == nil || (j.State != "queued" && j.State != "running") || j.ctx.Err() != nil {
		return false
	}
	q.cancel(j)
	return true
}

func (q *DownloadQueue) cancel(j *exportJob) {
	if j.State == "queued" {
		q.pending = slices.DeleteFunc(q.pending, func(p *exportJob) bool { return j == p })
		q.finish(j, context.Canceled)
	} else {
		j.cancel()
	}
}

// Remove dismisses a settled job without deleting any files.
func (q *DownloadQueue) Remove(id uint64) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	j := q.find(id)
	if j == nil || j.State == "running" || j.State == "queued" {
		return false
	}
	q.jobs = slices.DeleteFunc(q.jobs, func(p *exportJob) bool { return p == j })
	q.notify()
	return true
}

// Close cancels all jobs and forgets the listener's history.
func (q *DownloadQueue) Close() {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return
	}
	q.closed = true
	for _, j := range q.jobs {
		if j.cancel != nil {
			j.stop()
			j.cancel()
		}
	}
	q.jobs, q.pending, q.active = nil, nil, nil
	close(q.changed)
	q.client.mu.Lock()
	if q.client.downloads == q {
		q.client.downloads = nil
	}
	q.client.mu.Unlock()
}

func (q *DownloadQueue) finish(j *exportJob, err error) {
	j.stop()
	j.Err = err
	j.State = "completed"
	if err != nil {
		j.State = "failed"
		if cause := j.ctx.Err(); cause != nil {
			j.State, j.Err = "canceled", cause
		} else if errors.Is(err, context.Canceled) {
			j.State = "canceled"
		}
		for i := range j.Rows {
			r := &j.Rows[i]
			if r.State == "queued" || r.State == "running" {
				r.State, r.Err = j.State, j.Err
			}
		}
	}
	j.cancel()
	j.stop, j.cancel, j.ctx = nil, nil, nil
	q.notify()
}

func (q *DownloadQueue) list(j *exportJob, c *Client) ([]Track, error) {
	switch j.Kind {
	case "track":
		t, err := c.Track(j.SourceID)
		if err != nil {
			return nil, err
		}
		return []Track{t}, nil
	case "album":
		return c.exportAlbumTracks(j.ctx, j.SourceID, j.options, true)
	default:
		return c.PlaylistTracksStrict(j.SourceID)
	}
}

func (q *DownloadQueue) run(j *exportJob) {
	// Bind listing, plan resolution and metadata to this attempt. Route
	// revocation must also stop requests that start before the CDN transfer.
	c, err := q.client.DownloadClient(j.ctx)
	var tracks []Track
	if err == nil && j.tracks == nil {
		tracks, err = q.list(j, c)
	}
	q.mu.Lock()
	if err == nil {
		err = j.ctx.Err()
	}
	if err == nil && j.tracks == nil {
		for _, t := range tracks {
			if !libraryID(t.ID) {
				err = errors.New("invalid download track id")
				break
			}
		}
	}
	if err == nil && j.tracks == nil {
		j.tracks = tracks
		for _, t := range tracks {
			j.Rows = append(j.Rows, DownloadRow{TrackID: t.ID, Title: t.Name, State: "queued"})
		}
		q.notify()
	}
	q.mu.Unlock()
	if err == nil && len(j.tracks) > 0 {
		err = q.transfer(j, c)
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.active = nil
	if !q.closed {
		// Cancellation can arrive after the final rename. Nothing needs
		// retrying if every original row is already committed.
		if err != nil && len(j.Rows) > 0 && j.ctx.Err() != nil && !slices.ContainsFunc(j.Rows, func(r DownloadRow) bool { return r.State != "completed" }) {
			err = nil
		}
		q.finish(j, err)
		q.nextJob()
	}
}

func (q *DownloadQueue) transfer(j *exportJob, c *Client) error {
	var tracks []Track
	var positions []int
	for i, t := range j.tracks {
		if j.Rows[i].State == "queued" {
			tracks = append(tracks, t)
			positions = append(positions, i)
		}
	}
	opts := j.options
	if report := opts.Progress; report != nil {
		opts.Progress = func(p DownloadProgress) {
			p.Index = positions[p.Index-1] + 1
			p.Total = len(j.tracks)
			report(p)
		}
	}
	opts.started = func(index int) {
		q.mu.Lock()
		defer q.mu.Unlock()
		j.Rows[positions[index]].State = "running"
		q.notify()
	}
	opts.transferred = func(index int, done, total int64) {
		q.mu.Lock()
		defer q.mu.Unlock()
		r := &j.Rows[positions[index]]
		// Limit snapshot churn on large playlists. The last write and final
		// state are always visible, even with no declared content length.
		publish := r.Bytes == 0 || r.Total != total || done == total || r.Bytes>>17 != done>>17
		r.Bytes, r.Total = done, total
		if publish {
			q.notify()
		}
	}
	opts.finished = func(index int, path string, err error) {
		q.mu.Lock()
		defer q.mu.Unlock()
		r := &j.Rows[positions[index]]
		if err == nil {
			r.State, r.Path = "completed", path
		} else if j.ctx.Err() != nil {
			r.State, r.Err = "canceled", j.ctx.Err()
		} else {
			r.State, r.Err = "failed", err
		}
		q.notify()
	}
	_, err := c.saveBatch(j.ctx, tracks, j.Directory, opts)
	return err
}
