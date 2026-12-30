package lastfm

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"testing"
	"time"
)

func TestAnnounceOnceWithoutReplaying(t *testing.T) {
	tempConfig(t)
	sess := loginTestSession(t, "test-session")
	c := &clock{now: t0}
	calls := make(chan url.Values, 16)
	api := fakeAPI(t, func(w http.ResponseWriter, f url.Values) {
		live := f.Get("method") == "track.updateNowPlaying"
		calls <- f
		if live {
			w.WriteHeader(503)
			return
		}
		_, _ = io.WriteString(w, `{"scrobbles":{"@attr":{"accepted":"1","ignored":"0"}}}`)
	})
	s := newScrobbler(api, sess, nil, c.Now, time.Hour)
	defer s.Close()
	p := song(100000)
	p.Playing = true
	s.Observe(Play{Playing: true, TrackID: "short", Artist: "test", Title: "skip", DurationMS: 30000})
	s.Observe(Play{Playing: true, TrackID: "p", Artist: "test", Title: "skip", Preview: true})
	s.Observe(p)
	take := func() url.Values {
		select {
		case form := <-calls:
			return form
		case <-time.After(2 * time.Second):
			t.Fatal("missing submission")
			return nil
		}
	}
	f := take()
	sig := f.Get("api_sig")
	f.Del("api_sig")
	if sig != sign(f, "SECRET") || f.Get("method") != "track.updateNowPlaying" || f.Get("artist") != "Air" || f.Get("track") != "Sexy Boy" || f.Get("album") != "Moon Safari" || f.Get("duration") != "100" || f.Get("sk") != sess.Key || f.Has("timestamp") || f.Has("track[0]") {
		t.Fatal("incorrect live signature or metadata")
	}
	p.Playing = false
	s.Observe(p)
	listen(s, c, p, 50*time.Second)
	if form := take(); form.Get("method") != "track.scrobble" {
		t.Fatal("failed announcement retried before durable listen")
	}
	eventually(t, "accepted listen", func() bool { return Pending() == 0 })
	s.Close()
	if len(calls) != 0 || Pending() != 0 {
		t.Fatal("live activity queued or repeated")
	}
}

type blockedLive struct {
	*fakeSubmitter
	started chan struct{}
}

func (b blockedLive) NowPlaying(ctx context.Context, _ string, _ Scrobble) error {
	close(b.started)
	<-ctx.Done()
	return ctx.Err()
}
func TestPrivatePauseCancelsInFlightNowPlaying(t *testing.T) {
	tempConfig(t)
	api := blockedLive{newFakeSubmitter(), make(chan struct{})}
	c := &clock{now: t0}
	s := newScrobbler(api, loginTestSession(t, "private"), nil, c.Now, time.Hour)
	defer s.Pause()
	p := song(180000)
	p.Playing = true
	s.Observe(p)
	select {
	case <-api.started:
	case <-time.After(time.Second):
		t.Fatal("worker never started")
	}
	listen(s, c, p, 90*time.Second)
	done := make(chan struct{})
	go func() { s.Pause(); close(done) }()
	select {
	case <-done:
	case <-time.After(800 * time.Millisecond):
		t.Fatal("private switch waited for graceful network completion")
	}
	if Pending() != 1 || len(api.attempts()) != 0 {
		t.Fatal("expected exactly one previously earned listen saved locally")
	}
}

func TestNowPlayingDeclinesRedirect(t *testing.T) {
	api := fakeAPI(t, func(w http.ResponseWriter, f url.Values) {
		if f.Get("method") != "track.updateNowPlaying" {
			t.Error("wrong method")
		}
		w.Header().Set("Location", "/moved")
		w.WriteHeader(http.StatusTemporaryRedirect)
	})
	if err := api.NowPlaying(t.Context(), "sk", Scrobble{Artist: "Air", Track: "Test"}); err == nil {
		t.Fatal("redirect accepted")
	}
}
