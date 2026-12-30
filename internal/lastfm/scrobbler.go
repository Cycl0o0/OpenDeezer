package lastfm

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	odlog "github.com/Cycl0o0/OpenDeezer/v4/internal/log"
)

const (
	// maxAge: Last.fm refuses listens older than two weeks, so they are dropped
	// here instead of being sent.
	maxAge = 14 * 24 * time.Hour

	submitTimeout = 20 * time.Second
	retryFirst    = 30 * time.Second
	retryMax      = 30 * time.Minute
	// closeGrace is how long Close lets a request already on the wire finish.
	closeGrace = time.Second
)

// submitter is the part of Client the scrobbler needs.
type submitter interface {
	NowPlaying(context.Context, string, Scrobble) error
	Scrobble(ctx context.Context, sessionKey string, batch []Scrobble) (Result, error)
}

// Scrobbler watches local playback and submits each track once it has been
// listened to for half its length or four minutes. A nil *Scrobbler is valid
// and does nothing: that is what Start returns while scrobbling is off.
//
// Observe never blocks: scrobbles are queued, written to an owner-only file,
// and sent from a worker goroutine. One that cannot be sent (offline, Last.fm
// down) stays in the file and is retried, also after a restart.
type Scrobbler struct {
	api        submitter
	session    Session
	now        func() time.Time
	retryFirst time.Duration

	mu      sync.Mutex
	tr      PlaybackTracker
	live    Scrobble // newest unsent now-playing edge, never persisted
	pending []Scrobble
	dirty   bool // pending differs from the file
	refused bool // Last.fm rejected the credentials: keep the queue, stop sending

	wake   chan struct{} // buffered(1): there is something to save or send
	stop   chan struct{} // closed by Close
	exited chan struct{} // closed when the worker returns
	ctx    context.Context
	cancel context.CancelFunc
	once   sync.Once
}

// Start returns a running Scrobbler, or nil when scrobbling is off or not fully
// set up. With cfg.Enabled false it reads no file and opens no connection.
func Start(cfg config.Lastfm) *Scrobbler {
	if !cfg.Enabled {
		return nil
	}
	if !cfg.HasKey() {
		odlog.Warn("lastfm: scrobbling is on but no API key is set; add apiKey and apiSecret to lastfm.json")
		return nil
	}
	sess, ok := LoadSession()
	if !ok {
		odlog.Warn("lastfm: scrobbling is on but nobody is logged in; run: opendeezer -lastfm login")
		return nil
	}
	return StartFor(cfg, sess)
}

// StartFor pins startup and queue replay to the authorized session.
func StartFor(cfg config.Lastfm, sess Session) *Scrobbler {
	if current, ok := LoadSession(); !ok || current != sess || !cfg.Enabled || !cfg.HasKey() {
		return nil
	}
	s := newScrobbler(&Client{APIKey: cfg.APIKey, Secret: cfg.APISecret}, sess, loadQueue(sess.Name), time.Now, retryFirst)
	odlog.Info("lastfm: scrobbling enabled")
	return s
}

// newScrobbler starts the worker. now and firstRetry are parameters so tests
// can drive the clock and shorten the backoff.
func newScrobbler(api submitter, session Session, pending []Scrobble, now func() time.Time, firstRetry time.Duration) *Scrobbler {
	ctx, cancel := context.WithCancel(context.Background())
	s := &Scrobbler{
		api:        api,
		session:    session,
		now:        now,
		retryFirst: firstRetry,
		pending:    pending,
		wake:       make(chan struct{}, 1),
		stop:       make(chan struct{}),
		exited:     make(chan struct{}),
		ctx:        ctx,
		cancel:     cancel,
	}
	if len(pending) > 0 {
		s.wake <- struct{}{} // send what an earlier run could not
	}
	go s.run()
	return s
}

// Observe feeds one playback observation. Call it about once a second, from
// one goroutine or several. It returns at once.
func (s *Scrobbler) Observe(p Play) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.ctx.Err() != nil {
		s.mu.Unlock()
		return
	}
	if !s.tr.KeepsAnnouncement(p) {
		s.live = Scrobble{}
	}
	current, earned := s.tr.Observe(s.now(), p)
	if current.Timestamp != 0 {
		s.live = current
	}
	if earned.Timestamp != 0 {
		s.pending = append(s.pending, earned)
		s.dirty = true
	}
	s.mu.Unlock()
	if current.Timestamp != 0 || earned.Timestamp != 0 {
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
}

// Pause cancels in-flight HTTP immediately. Keep already earned public
// listens on disk for a future non-private session.
func (s *Scrobbler) Pause() {
	if s == nil {
		return
	}
	s.cancel()
	s.Close()
}

// announce drops transient failures. A now-playing update must neither become
// offline history nor force an early retry of a delayed scrobble batch.
func (s *Scrobbler) announce() {
	s.mu.Lock()
	current, refused := s.live, s.refused
	s.live = Scrobble{}
	s.mu.Unlock()
	if current.Timestamp == 0 || refused || s.ctx.Err() != nil || s.now().Unix()-current.Timestamp >= 15 {
		return
	}
	if currentSession, ok := LoadSession(); !ok || currentSession != s.session {
		return
	}
	ctx, cancel := context.WithTimeout(s.ctx, submitTimeout)
	defer cancel()
	if err := s.api.NowPlaying(ctx, s.session.Key, current); CredentialsRejected(err) {
		s.mu.Lock()
		s.refused = true
		s.mu.Unlock()
		odlog.Warn("lastfm: credentials rejected, submissions paused")
	}
}

// Close stops the worker. A request already on the wire gets a short grace
// period; whatever is still unsent stays in the queue file for the next run.
func (s *Scrobbler) Close() {
	if s == nil {
		return
	}
	s.once.Do(func() {
		close(s.stop)
		select {
		case <-s.exited:
		case <-time.After(closeGrace):
			s.cancel()
			<-s.exited
		}
		s.cancel()
	})
}

func (s *Scrobbler) run() {
	defer close(s.exited)
	defer s.cancel()
	var retry <-chan time.Time
	wait := time.Duration(0)
	for {
		select {
		case <-s.stop:
			s.persist()
			return
		default:
		}
		select {
		case <-s.stop:
			s.persist()
			return
		case <-s.wake:
			if !s.sameOwner() {
				return
			}
			s.announce()
			if retry != nil {
				s.persist()
				continue
			}
		case <-retry:
			if !s.sameOwner() {
				return
			}
		}
		retry = nil
		if s.flush() {
			wait = 0
			continue
		}
		// Back off: 30s, 1m, 2m ... 30m.
		if wait == 0 {
			wait = s.retryFirst
		} else if wait *= 2; wait > retryMax {
			wait = retryMax
		}
		retry = time.After(wait)
	}
}

// flush saves the queue and sends it batch by batch. It reports false when a
// batch failed in a way worth retrying later, or the queue could not be saved.
func (s *Scrobbler) flush() bool {
	for {
		if !s.sameOwner() {
			return true
		}
		s.persist()
		s.mu.Lock()
		n := min(len(s.pending), MaxBatch)
		batch := append([]Scrobble(nil), s.pending[:n]...)
		refused, saved := s.refused, !s.dirty
		s.mu.Unlock()
		if n == 0 || refused {
			return saved
		}
		select {
		case <-s.stop:
			return true // closing: leave the rest in the file
		default:
		}

		// A separate CLI process may have logged out or replaced the session.
		if current, ok := LoadSession(); !ok || current != s.session {
			return true
		}
		ctx, cancel := context.WithTimeout(s.ctx, submitTimeout)
		res, err := s.api.Scrobble(ctx, s.session.Key, batch)
		cancel()

		switch {
		case err == nil:
			odlog.Debug("lastfm: %d accepted, %d ignored", res.Accepted, res.Ignored)
		case CredentialsRejected(err):
			// Keep the queue: it goes out after the next successful login.
			odlog.Warn("lastfm: credentials rejected, run: opendeezer -lastfm login")
			s.mu.Lock()
			s.refused = true
			s.mu.Unlock()
			return true
		case Retryable(err):
			odlog.Debug("lastfm: scrobble failed, will retry")
			return false
		default:
			// Last.fm will never take this batch as it is; resending it forever
			// would block everything queued behind it.
			odlog.Warn("lastfm: dropping %d refused scrobbles", n)
		}
		// Only this goroutine removes entries and Observe appends at the tail,
		// so the batch is still the first n.
		s.mu.Lock()
		s.pending = s.pending[n:]
		s.dirty = true
		s.mu.Unlock()
	}
}

// persist drops scrobbles Last.fm would no longer take, enforces the size
// bound, and writes the queue to its file if it changed.
func (s *Scrobbler) persist() {
	s.mu.Lock()
	oldest := s.now().Add(-maxAge).Unix()
	kept := s.pending[:0:0]
	for _, sc := range s.pending {
		if sc.Timestamp >= oldest {
			kept = append(kept, sc)
		}
	}
	if len(kept) > maxPending {
		kept = kept[len(kept)-maxPending:]
	}
	if len(kept) != len(s.pending) {
		s.pending, s.dirty = kept, true
	}
	dirty := s.dirty
	s.dirty = false
	snapshot := append([]Scrobble(nil), s.pending...)
	s.mu.Unlock()
	if !dirty {
		return
	}
	if err := saveQueue(s.session, snapshot); err != nil {
		odlog.Debug("lastfm: saving the queue: %v", err)
		s.mu.Lock()
		s.dirty = true // try again with the next change, or in a while; see flush
		s.mu.Unlock()
	}
}

// A relogin to the same account may rotate its key. A logout or a
// different owner must permanently retire this tracker, including any
// observations made while another process was replacing the session.
func (s *Scrobbler) sameOwner() bool {
	current, ok := LoadSession()
	if ok && strings.EqualFold(current.Name, s.session.Name) {
		return true
	}
	s.cancel()
	s.mu.Lock()
	s.tr = PlaybackTracker{}
	s.live = Scrobble{}
	s.pending = nil
	s.dirty = false
	s.mu.Unlock()
	return false
}
