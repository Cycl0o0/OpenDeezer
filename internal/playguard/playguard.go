// Package playguard decides which of several overlapping requests may change
// what a player plays. Starting a track takes a network round-trip, so a pick, a
// Stop, a queue edit and the queue's own advance can all be under way at once and
// finish in any order. Without a referee the slowest one wins: the user picks A,
// then B, and A interrupts B when its stream finally resolves.
//
// The rules:
//
//   - The newest request wins, in the order the requests were made. An older one
//     still resolving is dropped when it tries to start (ErrSuperseded).
//   - Halt (Stop, a change of listener, handing playback to another device) drops
//     everything that is still resolving.
//   - The queue's own step to the next track (Advance) is not a request. It never
//     displaces a pick that is still resolving, and it is void when the player was
//     stopped or restarted since the track that ended.
//   - A preload (Next) is only installed for the track that really comes next.
//
// Resolving happens outside the guard; only the short swap runs under its lock,
// so the final check, the swap and the bookkeeping of a start are one step. The
// functions passed in must not call back into the guard.
//
// Both engine bridges (corelib and mobile) use it, so they can't drift apart.
package playguard

import (
	"errors"
	"sync"
	"sync/atomic"
)

// ErrSuperseded reports that a play or a preload was dropped because something
// newer took over the player. It is not a playback failure.
var ErrSuperseded = errors.New("superseded by a newer request")

// Guard orders the requests of one player. Use New.
type Guard struct {
	mu      sync.Mutex
	settled *sync.Cond // signalled when pending goes back to 0

	latest  uint64 // number of the newest play
	pending uint64 // the newest play while it is still resolving, else 0
	request bool   // pending is a request, not the queue's own step
	halted  bool   // nothing has started since the last Halt
	halts   uint64 // counts Halt calls
	changes uint64 // counts whatever may have changed the track that comes next

	// playing is the play that last started. Written with mu held; atomic because
	// Playing must not wait for a start in progress.
	playing atomic.Uint64
}

// New returns a guard for a player that has not played anything yet.
func New() *Guard {
	g := &Guard{}
	g.settled = sync.NewCond(&g.mu)
	return g
}

// Play is one attempt to start a track. Whoever holds it must call End when done,
// started or not.
type Play struct {
	g *Guard
	n uint64
}

// Begin registers a request to play something, superseding every earlier one.
// Call it when the request arrives, before any network work, so that the order of
// the requests decides and not the speed of the lookups.
func (g *Guard) Begin() *Play {
	return g.BeginWith(func() bool { return true })
}

// BeginWith is Begin for a request that also moves the queue's cursor (Next,
// Previous, a jump): move runs in the same step, so the cursor and the newest
// request always agree. It returns nil, and nothing is superseded, when move
// reports that there was nothing to move to.
func (g *Guard) BeginWith(move func() bool) *Play {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !move() {
		return nil
	}
	return g.newPlay(true)
}

// Advance registers the queue's own step to the next track after the play
// numbered ended (see Playing) reached its end; move takes that step. The finish
// is void, and move doesn't run, when it no longer matters: a pick is still
// resolving, or the player was stopped or restarted meanwhile. Otherwise p is nil
// when move had nowhere to go.
func (g *Guard) Advance(ended uint64, move func() bool) (p *Play, void bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.void(ended) {
		return nil, true
	}
	if !move() {
		return nil, false
	}
	return g.newPlay(false), false
}

// AfterEnd runs fn, which accounts for the end of the play numbered ended without
// starting anything, and reports whether it did: not when the finish is void, as
// for Advance.
func (g *Guard) AfterEnd(ended uint64, fn func()) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.void(ended) {
		return false
	}
	fn()
	return true
}

// void reports whether the end of the play numbered ended no longer matters. Call
// it with the lock held.
func (g *Guard) void(ended uint64) bool {
	return g.halted || g.playing.Load() != ended || (g.pending != 0 && g.request)
}

// newPlay numbers a play that starts resolving. Call it with the lock held.
func (g *Guard) newPlay(request bool) *Play {
	g.latest++
	g.changes++
	g.pending, g.request = g.latest, request
	return &Play{g: g, n: g.latest}
}

// Superseded reports whether a newer request or a Halt has replaced p, so that
// the caller can stop resolving early.
func (p *Play) Superseded() bool {
	p.g.mu.Lock()
	defer p.g.mu.Unlock()
	return p.g.latest != p.n
}

// Do runs fn unless p has been superseded, in one step with that check. Use it
// for what belongs to p besides the start itself: loading its queue before, or
// seeking into the track after.
func (p *Play) Do(fn func()) error {
	p.g.mu.Lock()
	defer p.g.mu.Unlock()
	if p.g.latest != p.n {
		return ErrSuperseded
	}
	fn()
	return nil
}

// Commit starts the track: start runs unless p has been superseded, and nothing
// else can start, stop or preload meanwhile. A failed start leaves p usable, so a
// queue can try its next track with the same request.
func (p *Play) Commit(start func() error) error {
	p.g.mu.Lock()
	defer p.g.mu.Unlock()
	if p.g.latest != p.n {
		return ErrSuperseded
	}
	if err := start(); err != nil {
		return err
	}
	p.g.playing.Store(p.n)
	p.g.halted = false
	p.settle()
	return nil
}

// End marks p as finished with. It may be called more than once and after Commit.
func (p *Play) End() {
	p.g.mu.Lock()
	defer p.g.mu.Unlock()
	p.settle()
}

// settle ends the wait for p, unless a newer request is the one being waited for.
// Call it with the lock held.
func (p *Play) settle() {
	if p.g.pending == p.n {
		p.g.pending = 0
		p.g.settled.Broadcast()
	}
}

// Playing returns the number of the play that last started, for Advance and
// AfterEnd. A finish callback reads it first thing: if another start is under way,
// the number is still that of the track that ended, and the finish turns out void.
func (g *Guard) Playing() uint64 { return g.playing.Load() }

// Halt drops every play and preload still resolving, then runs stop.
func (g *Guard) Halt(stop func()) { g.HaltIf(func() bool { return true }, stop) }

// HaltIf is Halt for a caller whose own request may be out of date by now: when
// cond, which runs in the same step, reports false, stop doesn't run, nothing is
// dropped and what is playing still counts as playing. Reports whether it halted.
func (g *Guard) HaltIf(cond func() bool, stop func()) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !cond() {
		return false
	}
	g.latest++
	g.halts++
	g.changes++
	g.pending = 0
	g.halted = true
	stop()
	g.settled.Broadcast()
	return true
}

// ChangeNext runs change, which may alter the track that comes next: a queue
// edit, a new repeat or shuffle mode, a preload being discarded.
func (g *Guard) ChangeNext(change func()) {
	g.ChangeNextIf(func() bool {
		change()
		return true
	})
}

// ChangeNextIf orders a conditional edit with pending preloads. A stale
// request that did not touch the queue leaves a valid preload alone.
func (g *Guard) ChangeNextIf(change func() bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if change() {
		g.changes++
	}
}

// Next is one attempt to preload the track that comes next.
type Next struct {
	g              *Guard
	halts, changes uint64
}

// BeginNext registers a preload. Call it before resolving the stream.
func (g *Guard) BeginNext() *Next {
	g.mu.Lock()
	defer g.mu.Unlock()
	return &Next{g: g, halts: g.halts, changes: g.changes}
}

// Verdict is what the queue says about a track that wants to be preloaded.
type Verdict int

const (
	Unknown Verdict = iota // the queue doesn't cover what is playing
	Follows                // the track comes next
	Differs                // something else, or nothing certain, comes next
)

// Commit installs the preload: arm runs if the track still comes next. A play that
// is still resolving is waited for first, since the preload is meant for the track
// after that one and starting it would discard an earlier preload.
//
// check asks the queue. When the queue has no opinion, the preload is installed
// only if nothing changed since BeginNext. Nothing is installed when the player
// was halted since then, or still is.
func (n *Next) Commit(check func() Verdict, arm func()) error {
	n.g.mu.Lock()
	defer n.g.mu.Unlock()
	for n.g.pending != 0 && n.g.halts == n.halts {
		n.g.settled.Wait()
	}
	if n.g.halts != n.halts || n.g.halted {
		return ErrSuperseded
	}
	switch check() {
	case Follows:
	case Unknown:
		if n.g.changes != n.changes {
			return ErrSuperseded
		}
	default:
		return ErrSuperseded
	}
	arm()
	return nil
}
