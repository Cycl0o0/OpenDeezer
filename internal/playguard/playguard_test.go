package playguard

import (
	"errors"
	"sync"
	"testing"
	"time"
)

func start(t *testing.T, g *Guard) uint64 {
	t.Helper()
	p := g.Begin()
	defer p.End()
	if err := p.Commit(func() error { return nil }); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	return g.Playing()
}

func moved() bool { return true }

func mustNotRun(t *testing.T, what string) func() {
	return func() { t.Helper(); t.Errorf("%s ran although it was superseded", what) }
}

// TestNewestRequestWins: A is asked for first and resolves last. It must not
// replace B, whichever of the two commits first.
func TestNewestRequestWins(t *testing.T) {
	for _, slowFirst := range []bool{false, true} {
		g := New()
		a, b := g.Begin(), g.Begin()
		playing := ""
		commitA := func() {
			if err := a.Commit(func() error { playing = "A"; return nil }); !errors.Is(err, ErrSuperseded) {
				t.Errorf("slowFirst=%v: A's Commit = %v, want ErrSuperseded", slowFirst, err)
			}
		}
		if slowFirst {
			commitA()
		}
		if err := b.Commit(func() error { playing = "B"; return nil }); err != nil {
			t.Fatalf("B's Commit = %v", err)
		}
		if !slowFirst {
			commitA()
		}
		if playing != "B" {
			t.Errorf("slowFirst=%v: playing %q, want B", slowFirst, playing)
		}
	}
}

func TestHaltDropsPending(t *testing.T) {
	g := New()
	p, n := g.Begin(), g.BeginNext()
	stopped := false
	g.Halt(func() { stopped = true })
	if !stopped {
		t.Fatal("Halt did not run stop")
	}
	if !p.Superseded() {
		t.Error("a pending play survived Halt")
	}
	if err := p.Do(mustNotRun(t, "Do")); !errors.Is(err, ErrSuperseded) {
		t.Errorf("Do after Halt = %v", err)
	}
	if err := p.Commit(func() error { mustNotRun(t, "start")(); return nil }); !errors.Is(err, ErrSuperseded) {
		t.Errorf("Commit after Halt = %v", err)
	}
	// Even a queue that agrees can't bring back a preload from before the Halt: it
	// may have been resolved for another listener.
	if err := n.Commit(func() Verdict { return Follows }, mustNotRun(t, "arm")); !errors.Is(err, ErrSuperseded) {
		t.Errorf("preload after Halt = %v", err)
	}
}

// TestHaltIfRefusedChangesNothing: a halt that turns out to be out of date must
// leave a pending play, a pending preload and the playing track alone.
func TestHaltIfRefusedChangesNothing(t *testing.T) {
	g := New()
	ended := start(t, g)
	n, p := g.BeginNext(), g.Begin()
	if g.HaltIf(func() bool { return false }, mustNotRun(t, "stop")) {
		t.Fatal("HaltIf halted although cond refused")
	}
	if p.Superseded() {
		t.Error("the pending play was dropped")
	}
	p.End()
	if err := n.Commit(func() Verdict { return Follows }, func() {}); err != nil {
		t.Errorf("the pending preload was dropped: %v", err)
	}
	if q, void := g.Advance(ended, moved); q == nil || void {
		t.Errorf("Advance = (%v, void=%v): the playing track counts as stopped", q, void)
	}
	if !g.HaltIf(func() bool { return true }, func() {}) {
		t.Error("HaltIf did not halt although cond agreed")
	}
}

// TestAdvanceYieldsToARequest: the previous track ending while a pick resolves
// must not cancel the pick.
func TestAdvanceYieldsToARequest(t *testing.T) {
	g := New()
	ended := start(t, g)
	pick := g.Begin()
	p, void := g.Advance(ended, func() bool { mustNotRun(t, "move")(); return true })
	if p != nil || !void {
		t.Fatalf("Advance during a pick = (%v, void=%v), want (nil, true)", p, void)
	}
	if g.AfterEnd(ended, mustNotRun(t, "AfterEnd")) {
		t.Fatal("AfterEnd ran during a pick")
	}
	if err := pick.Commit(func() error { return nil }); err != nil {
		t.Fatalf("the pick was cancelled by the queue's own advance: %v", err)
	}
}

// TestFinishDuringAStart: the old track ends while the swap to a new one is under
// way. The callback must neither wait for the swap to read what was playing, nor
// take the new track for the one that ended.
func TestFinishDuringAStart(t *testing.T) {
	g := New()
	ended := start(t, g)
	p := g.Begin()
	defer p.End()
	seen := make(chan uint64, 1)
	if err := p.Commit(func() error {
		go func() { seen <- g.Playing() }()
		select {
		case n := <-seen:
			seen <- n
		case <-time.After(5 * time.Second):
			t.Error("Playing waited for the start in progress")
			seen <- 0
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if n := <-seen; n != ended {
		t.Fatalf("Playing during a start = %d, want the ending track's %d", n, ended)
	}
	if p, void := g.Advance(ended, moved); p != nil || !void {
		t.Fatalf("Advance = (%v, void=%v), want (nil, true)", p, void)
	}
}

func TestAdvance(t *testing.T) {
	g := New()
	ended := start(t, g)

	if p, void := g.Advance(ended, func() bool { return false }); p != nil || void {
		t.Fatalf("Advance at the end of the queue = (%v, void=%v), want (nil, false)", p, void)
	}
	p, void := g.Advance(ended, moved)
	if p == nil || void {
		t.Fatalf("Advance = (%v, void=%v)", p, void)
	}
	// A pick made while the next track resolves replaces it.
	start(t, g)
	if err := p.Commit(func() error { mustNotRun(t, "start")(); return nil }); !errors.Is(err, ErrSuperseded) {
		t.Fatalf("stale advance Commit = %v", err)
	}
	// The finish belongs to a track that was replaced since: void.
	if p, void := g.Advance(ended, moved); p != nil || !void {
		t.Fatalf("Advance for a replaced track = (%v, void=%v), want (nil, true)", p, void)
	}
	if g.AfterEnd(ended, mustNotRun(t, "AfterEnd")) {
		t.Fatal("AfterEnd accepted a replaced track")
	}
	// Stopped since: void too.
	ended = g.Playing()
	if !g.AfterEnd(ended, func() {}) {
		t.Fatal("AfterEnd refused the track that ended")
	}
	g.Halt(func() {})
	if p, void := g.Advance(ended, moved); p != nil || !void {
		t.Fatalf("Advance after Halt = (%v, void=%v), want (nil, true)", p, void)
	}
}

// TestBeginWithNothingToMoveTo: Next at the end of the queue does nothing, so it
// must not cancel what is resolving either.
func TestBeginWithNothingToMoveTo(t *testing.T) {
	g := New()
	p := g.Begin()
	if q := g.BeginWith(func() bool { return false }); q != nil {
		t.Fatal("BeginWith returned a play without a move")
	}
	if p.Superseded() {
		t.Fatal("a request that did nothing superseded a pending play")
	}
}

// TestFailedStartKeepsTheRequest: a queue skips a dead track and tries the next
// one under the same request.
func TestFailedStartKeepsTheRequest(t *testing.T) {
	g := New()
	p := g.Begin()
	dead := errors.New("dead track")
	if err := p.Commit(func() error { return dead }); !errors.Is(err, dead) {
		t.Fatalf("Commit = %v, want the start's error", err)
	}
	if err := p.Commit(func() error { return nil }); err != nil {
		t.Fatalf("second Commit = %v", err)
	}
	if err := p.Do(func() {}); err != nil {
		t.Fatalf("Do after the start = %v", err)
	}
}

func TestNextAsksTheQueue(t *testing.T) {
	ask := func(v Verdict) func() Verdict { return func() Verdict { return v } }
	for _, tc := range []struct {
		name    string
		verdict Verdict
		changed bool
		armed   bool
	}{
		{"unsynced queue, nothing changed", Unknown, false, true},
		{"unsynced queue, edited", Unknown, true, false},
		{"still next", Follows, false, true},
		{"edited, and still next", Follows, true, true},
		{"no longer next", Differs, true, false},
		{"was never next", Differs, false, false},
	} {
		g := New()
		start(t, g)
		n := g.BeginNext()
		if tc.changed {
			g.ChangeNext(func() {})
		}
		armed := false
		err := n.Commit(ask(tc.verdict), func() { armed = true })
		if armed != tc.armed || (err == nil) != tc.armed {
			t.Errorf("%s: armed=%v err=%v, want armed=%v", tc.name, armed, err, tc.armed)
		}
	}
}

// TestNextWaitsForThePlayBeforeIt: clients ask for a track and for the one after
// it at the same time. The preload resolves first and must be installed after the
// start, which would discard it.
func TestNextWaitsForThePlayBeforeIt(t *testing.T) {
	t.Run("request", func(t *testing.T) {
		g := New()
		testNextWaits(t, g, g.Begin())
	})
	t.Run("advance", func(t *testing.T) {
		g := New()
		p, _ := g.Advance(start(t, g), moved)
		testNextWaits(t, g, p)
	})
}

func testNextWaits(t *testing.T, g *Guard, p *Play) {
	n := g.BeginNext()
	var mu sync.Mutex
	var order []string
	note := func(s string) { mu.Lock(); order = append(order, s); mu.Unlock() }
	done := make(chan error, 1)
	go func() { done <- n.Commit(func() Verdict { return Unknown }, func() { note("next") }) }()
	select {
	case err := <-done:
		t.Fatalf("the preload did not wait: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	if err := p.Commit(func() error { note("play"); return nil }); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("preload = %v", err)
	}
	if len(order) != 2 || order[0] != "play" {
		t.Fatalf("order = %v, want [play next]", order)
	}
}

// TestWaitingNextIsReleased: a play that fails or is halted must not leave the
// preload waiting forever.
func TestWaitingNextIsReleased(t *testing.T) {
	for name, release := range map[string]func(*Guard, *Play){
		"End":  func(_ *Guard, p *Play) { p.End() },
		"Halt": func(g *Guard, _ *Play) { g.Halt(func() {}) },
	} {
		g := New()
		p := g.Begin()
		n := g.BeginNext()
		done := make(chan struct{})
		go func() {
			_ = n.Commit(func() Verdict { return Differs }, mustNotRun(t, "arm"))
			close(done)
		}()
		release(g, p)
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s left a preload waiting", name)
		}
	}
}

// TestConcurrentRequests: whatever the interleaving, what plays at the end is the
// newest request.
func TestConcurrentRequests(t *testing.T) {
	g := New()
	var wg sync.WaitGroup
	var playing uint64
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p := g.Begin()
			defer p.End()
			_ = p.Commit(func() error { playing = p.n; return nil })
		}()
	}
	wg.Wait()
	last := g.Begin()
	defer last.End()
	if err := last.Commit(func() error { playing = last.n; return nil }); err != nil {
		t.Fatal(err)
	}
	if playing != last.n || g.Playing() != last.n {
		t.Fatalf("playing %d, guard says %d, want %d", playing, g.Playing(), last.n)
	}
}

func TestConditionalQueueChangeKeepsUnknownPreloadOnRejection(t *testing.T) {
	g := New()
	start(t, g)
	for _, changed := range []bool{false, true} {
		candidate := g.BeginNext()
		g.ChangeNextIf(func() bool { return changed })
		armed := false
		err := candidate.Commit(func() Verdict { return Unknown }, func() { armed = true })
		if changed && (!errors.Is(err, ErrSuperseded) || armed) || !changed && (err != nil || !armed) {
			t.Fatalf("changed=%v: armed=%v err=%v", changed, armed, err)
		}
	}
}
