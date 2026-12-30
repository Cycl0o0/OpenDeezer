package scrobble

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/lastfm"
	odlog "github.com/Cycl0o0/OpenDeezer/v4/internal/log"
)

const (
	queueName  = "listenbrainz-queue.json"
	maxListens = 1000
)

type queue struct {
	Owner   [32]byte          `json:"owner"`
	Listens []lastfm.Scrobble `json:"listens"`
}

// Player has one writer. The playback thread only updates the tracker and
// signals the worker. A new play supersedes any unsent playing_now message.
type Player struct {
	token     string
	ctx       context.Context
	cancel    context.CancelFunc
	done      chan struct{}
	wake      chan struct{}
	transport http.RoundTripper
	now       func() time.Time

	mu      sync.Mutex
	tracker lastfm.PlaybackTracker
	current lastfm.Scrobble
	earned  []lastfm.Scrobble
}

func Start() *Player {
	return start(config.ListenBrainzToken(), nil, time.Now)
}

func start(token string, tr http.RoundTripper, now func() time.Time) *Player {
	if token == "" {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := &Player{token: token, ctx: ctx, cancel: cancel, done: make(chan struct{}), wake: make(chan struct{}, 1), transport: tr, now: now}
	go p.run()
	return p
}

func (p *Player) Observe(play lastfm.Play) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ctx.Err() != nil {
		return
	}
	if !p.tracker.KeepsAnnouncement(play) {
		p.current = lastfm.Scrobble{}
	}
	current, earned := p.tracker.Observe(p.now(), play)
	if current.Timestamp != 0 {
		p.current = current
	}
	if earned.Timestamp != 0 {
		p.earned = append(p.earned, earned)
		if len(p.earned) > maxListens {
			p.earned = p.earned[1:]
		}
	}
	if current.Timestamp != 0 || earned.Timestamp != 0 {
		select {
		case p.wake <- struct{}{}:
		default:
		}
	}
}

func (p *Player) Close() {
	if p == nil {
		return
	}
	p.cancel()
	<-p.done
}

func (p *Player) collect(q *queue) (lastfm.Scrobble, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	added := len(p.earned) > 0
	q.Listens = append(q.Listens, p.earned...)
	p.earned = nil
	if len(q.Listens) > maxListens {
		q.Listens = q.Listens[len(q.Listens)-maxListens:]
	}
	current := p.current
	p.current = lastfm.Scrobble{}
	return current, added
}

func (p *Player) save(q queue) error {
	if config.ListenBrainzToken() != p.token {
		return context.Canceled
	}
	data, err := json.Marshal(q)
	if err != nil {
		return err
	}
	return config.WriteFile(queueName, string(data))
}

func (p *Player) run() {
	defer close(p.done)
	defer p.cancel()
	dir, err := config.Dir()
	if err != nil {
		return
	}
	lock, err := config.TryLockFile(filepath.Join(dir, queueName+".lock"))
	if err != nil {
		odlog.Warn("ListenBrainz: queue unavailable or in use by another player, submissions paused")
		return
	}
	defer func() { _ = lock.Close() }()
	owner := sha256.Sum256([]byte(p.token))
	var q queue
	b, err := os.ReadFile(filepath.Join(dir, queueName))
	if err != nil && !os.IsNotExist(err) {
		odlog.Warn("ListenBrainz: cannot read the offline queue, submissions paused")
		return
	}
	if err == nil && json.Unmarshal(b, &q) != nil {
		odlog.Warn("ListenBrainz: unreadable queue, submissions paused")
		return
	}
	if err == nil && q.Owner != owner {
		if config.ListenBrainzToken() != p.token {
			return
		}
		if err := os.Remove(filepath.Join(dir, queueName)); err != nil {
			return
		}
		q = queue{}
	}
	q.Owner = owner
	dirty := len(q.Listens) > maxListens
	var retryAt <-chan time.Time
	backoff := 30 * time.Second
	paused := false
	for {
		// Snapshot cancellation before collecting. Close may race the
		// final observation, which must be drained before leaving.
		stopping := p.ctx.Err() != nil
		// A disabled or replaced credential retires this worker. Never move
		// listens from the disabled interval into the durable queue.
		if config.ListenBrainzToken() != p.token {
			return
		}
		current, added := p.collect(&q)
		dirty = dirty || added
		if stopping {
			if dirty {
				_ = p.save(q)
			}
			return
		}
		if dirty {
			if e := p.save(q); e != nil {
				odlog.Warn("ListenBrainz: cannot save offline listens")
			} else {
				dirty = false
			}
		}

		if retryAt == nil && !paused {
			switch {
			case current.Timestamp != 0 && p.now().Unix()-current.Timestamp < 15:
				switch submit(p.ctx, p.transport, p.token, current, true) {
				case rejected:
					paused = true
					odlog.Warn("ListenBrainz: check the user token and restart to resume submissions")
				case retry:
					retryAt = time.After(backoff)
				default:
					continue
				}
			case len(q.Listens) > 0:
				switch submit(p.ctx, p.transport, p.token, q.Listens[0], false) {
				case sent, invalid:
					q.Listens = q.Listens[1:]
					dirty = true
					backoff = 30 * time.Second
					continue
				case rejected:
					odlog.Warn("ListenBrainz: check the user token and restart to resume submissions")
					paused = true
				case retry:
					retryAt = time.After(backoff)
					backoff = min(backoff*2, 30*time.Minute)
				}
			}
		}
		select {
		case <-p.ctx.Done():
		case <-p.wake:
		case <-retryAt:
			retryAt = nil
		}
	}
}
