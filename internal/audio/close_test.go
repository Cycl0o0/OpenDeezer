package audio

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
)

// stalledPodcast serves a stream that starts and never ends, and returns a plan
// for it. Its spill files go to a folder of the test, listed by spills.
func stalledPodcast(t *testing.T) (plan *deezer.StreamPlan, spills func() []string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	t.Setenv("TMP", dir)
	ctx, stop := context.WithCancel(context.Background())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(make([]byte, 1024))
		w.(http.Flusher).Flush()
		select {
		case <-ctx.Done():
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(stop)
	return &deezer.StreamPlan{CDNURL: srv.URL, Format: "MP3_128"}, func() []string {
		files, _ := filepath.Glob(filepath.Join(dir, "*"))
		return files
	}
}

func assertNothingLeft(t *testing.T, p *Player, spills func() []string) {
	t.Helper()
	if p.cur.Load() != nil || p.next.Load() != nil {
		t.Error("a closed player holds a source that nothing will ever drain")
	}
	if files := spills(); len(files) != 0 {
		t.Errorf("spill files left behind: %v", files)
	}
}

// Play waits for the outgoing track to fade before it installs the new one.
// Close runs inside that wait here, so the new source arrives after the drain.
func TestCloseDuringPlayStrandsNoSource(t *testing.T) {
	plan, spills := stalledPodcast(t)
	p := &Player{out: &mockOutput{}, stopMgr: make(chan struct{})}
	p.state.Store(int32(Playing)) // nothing pulls PCM: the fade takes its full 250 ms

	played := make(chan error, 1)
	go func() { played <- p.Play(plan, 60_000) }()
	for !p.fadeOutArmed.Load() {
		time.Sleep(time.Millisecond)
	}
	p.Close()
	if err := <-played; err == nil {
		t.Error("Play reported success on a player that was closed meanwhile")
	}
	if s := p.State(); s != Stopped {
		t.Errorf("state is %v, want %v", s, Stopped)
	}
	assertNothingLeft(t, p, spills)
}

func TestClosedPlayerStartsNothing(t *testing.T) {
	plan, spills := stalledPodcast(t)
	p := &Player{out: &mockOutput{}, stopMgr: make(chan struct{})}
	p.gapless.Store(true)
	p.Close()
	p.Close() // twice is harmless
	if err := p.Play(plan, 60_000); err == nil {
		t.Error("Play on a closed player reported success")
	}
	p.Preload(plan, 60_000)
	assertNothingLeft(t, p, spills)
}

// The decoder of a playing track is parked and its download is stalled: Close
// ends both before it returns.
func TestCloseWaitsForWorkers(t *testing.T) {
	plan, spills := stalledPodcast(t)
	p := &Player{out: &mockOutput{}, stopMgr: make(chan struct{})}
	p.gapless.Store(true)
	if err := p.Play(plan, 60_000); err != nil {
		t.Fatal(err)
	}
	p.Preload(plan, 60_000)
	if n := len(spills()); n != 2 {
		t.Fatalf("%d spill files while playing, want 2", n)
	}
	start := time.Now()
	p.Close()
	if took := time.Since(start); took >= closeWait {
		t.Errorf("Close gave up on the workers after %v", took)
	}
	assertNothingLeft(t, p, spills)
}
