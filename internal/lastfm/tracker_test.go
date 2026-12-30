package lastfm

import (
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
)

var t0 = time.Unix(1_700_000_000, 0)

// sim drives a tracker the way a host does: one observation a second, with a
// clock and a playback position that the test moves.
type sim struct {
	t   *testing.T
	tr  tracker
	now time.Time
	p   Play
	out []Scrobble
}

func newSim(t *testing.T, p Play) *sim {
	return &sim{t: t, now: t0, p: p}
}

func (s *sim) observe() {
	if sc, ok := s.tr.observe(s.now, s.p); ok {
		s.out = append(s.out, sc)
	}
}

// play advances audio and clock together for d, observing every second.
func (s *sim) play(d time.Duration) {
	s.p.Playing = true
	s.observe()
	for ; d > 0; d -= time.Second {
		s.now = s.now.Add(time.Second)
		s.p.PositionMS += 1000
		s.observe()
	}
}

// idle lets the clock run for d without audio (paused, loading, stopped).
func (s *sim) idle(d time.Duration) {
	s.p.Playing = false
	s.observe()
	for ; d > 0; d -= time.Second {
		s.now = s.now.Add(time.Second)
		s.observe()
	}
}

func (s *sim) want(n int) {
	s.t.Helper()
	if len(s.out) != n {
		s.t.Fatalf("%d scrobbles, want %d: %+v", len(s.out), n, s.out)
	}
}

func song(durationMS int64) Play {
	return Play{TrackID: "1", Artist: "Air", Title: "Sexy Boy", Album: "Moon Safari", DurationMS: durationMS}
}

func TestNeedMS(t *testing.T) {
	cases := []struct {
		durationMS, need int64
		ok               bool
	}{
		{0, 240_000, true},         // unknown length: four minutes
		{30_000, 0, false},         // 30 seconds is not "longer than 30 seconds"
		{30_001, 15_000, true},     // just long enough: half
		{180_000, 90_000, true},    // half
		{480_000, 240_000, true},   // half is exactly four minutes
		{3_600_000, 240_000, true}, // four minutes comes first
	}
	for _, c := range cases {
		if need, ok := needMS(c.durationMS); need != c.need || ok != c.ok {
			t.Errorf("needMS(%d) = %d, %v; want %d, %v", c.durationMS, need, ok, c.need, c.ok)
		}
	}
}

func TestScrobblesAtHalf(t *testing.T) {
	s := newSim(t, song(180_000))
	s.play(89 * time.Second)
	s.want(0)
	s.play(time.Second)
	s.want(1)
	want := Scrobble{Artist: "Air", Track: "Sexy Boy", Album: "Moon Safari", Timestamp: t0.Unix(), DurationSec: 180}
	if s.out[0] != want {
		t.Fatalf("scrobble = %+v, want %+v", s.out[0], want)
	}
	s.play(90 * time.Second) // the rest of the track: still one scrobble
	s.want(1)
}

func TestScrobblesAtFourMinutes(t *testing.T) {
	s := newSim(t, song(20*60*1000))
	s.play(239 * time.Second)
	s.want(0)
	s.play(time.Second)
	s.want(1)
	s.play(16 * time.Minute)
	s.want(1)
}

func TestNeverScrobblesAPreview(t *testing.T) {
	// A 50-second track whose preview plays for 30 seconds: more than half the
	// track's length is heard, and it still must not count.
	p := song(50_000)
	p.Preview = true
	s := newSim(t, p)
	s.play(30 * time.Second)
	s.want(0)
	// Even looping the preview for ten minutes changes nothing.
	for range 20 {
		s.p.PositionMS = 0
		s.play(30 * time.Second)
	}
	s.want(0)
}

func TestPreviewTimeIsNotCredited(t *testing.T) {
	// Time heard as a preview must not carry over if the flag later clears:
	// 30 seconds of preview plus 60 of the track is 60 seconds listened, not 90.
	p := song(180_000)
	p.Preview = true
	s := newSim(t, p)
	s.play(30 * time.Second)
	s.p.Preview = false
	s.play(60 * time.Second)
	s.want(0)
	s.play(30 * time.Second)
	s.want(1)
}

func TestPreviewIsRefusedEvenWithEnoughTime(t *testing.T) {
	// Enough listening is already counted (the title arrives late), but what
	// is playing when it could be scrobbled is a preview: nothing goes out.
	s := newSim(t, Play{TrackID: "1"})
	s.play(5 * time.Minute)
	s.want(0)
	s.p.Artist, s.p.Title, s.p.DurationMS, s.p.Preview = "Air", "Sexy Boy", 400_000, true
	s.play(time.Minute)
	s.want(0)
}

func TestNeverScrobblesAShortTrack(t *testing.T) {
	s := newSim(t, song(30_000))
	s.play(30 * time.Second)
	s.want(0)
}

func TestSeekingAheadEarnsNothing(t *testing.T) {
	s := newSim(t, song(180_000))
	s.play(10 * time.Second)
	s.p.PositionMS = 170_000 // jump to the end
	s.play(9 * time.Second)
	s.want(0) // 19 seconds heard
	// Repeated jumps do not add up either.
	for range 50 {
		s.p.PositionMS = 60_000
		s.now = s.now.Add(time.Second)
		s.observe()
		s.p.PositionMS = 150_000
		s.now = s.now.Add(time.Second)
		s.observe()
	}
	if s.tr.playedMS > 70_000 {
		t.Fatalf("seeking credited %d ms", s.tr.playedMS)
	}
}

func TestPauseEarnsNothing(t *testing.T) {
	s := newSim(t, song(180_000))
	s.play(60 * time.Second)
	s.idle(10 * time.Minute)
	s.want(0)
	s.play(28 * time.Second) // 88 seconds heard (one tick is lost to the pause)
	s.want(0)
	s.play(3 * time.Second)
	s.want(1)
	if s.out[0].Timestamp != t0.Unix() {
		t.Fatalf("timestamp = %d, want the start of playback %d", s.out[0].Timestamp, t0.Unix())
	}
}

func TestSuspendedMachineEarnsNothing(t *testing.T) {
	s := newSim(t, song(180_000))
	s.play(10 * time.Second)
	// The laptop sleeps for an hour; the position barely moved.
	s.now = s.now.Add(time.Hour)
	s.p.PositionMS += 500
	s.observe()
	s.want(0)
	if s.tr.playedMS > 11_000 {
		t.Fatalf("sleep credited %d ms", s.tr.playedMS)
	}
}

func TestSkipBeforeHalf(t *testing.T) {
	s := newSim(t, song(180_000))
	s.play(80 * time.Second)
	s.p = Play{TrackID: "2", Artist: "Air", Title: "Kelly Watch the Stars", DurationMS: 200_000}
	s.play(99 * time.Second) // the first track's 80 seconds must not carry over
	s.want(0)
	s.play(time.Second)
	s.want(1)
	if s.out[0].Track != "Kelly Watch the Stars" || s.out[0].Timestamp != t0.Add(80*time.Second).Unix() {
		t.Fatalf("scrobble = %+v", s.out[0])
	}
}

func TestRepeatScrobblesEachPlay(t *testing.T) {
	s := newSim(t, song(180_000))
	s.play(180 * time.Second)
	s.want(1)
	s.p.PositionMS = 0 // repeat-one: the same track starts over
	s.play(180 * time.Second)
	s.want(2)
	if s.out[1].Timestamp != t0.Add(180*time.Second).Unix() {
		t.Fatalf("second play timestamp = %d", s.out[1].Timestamp)
	}
}

func TestRestartBeforeHalfCountsFromZero(t *testing.T) {
	s := newSim(t, song(180_000))
	s.play(80 * time.Second)
	s.p.PositionMS = 0
	s.play(80 * time.Second) // neither play reached half
	s.want(0)
	s.play(10 * time.Second)
	s.want(1)
	if s.out[0].Timestamp != t0.Add(80*time.Second).Unix() {
		t.Fatalf("timestamp = %d, want the restart", s.out[0].Timestamp)
	}
}

func TestSeekingBackAfterScrobbleDoesNotRepeat(t *testing.T) {
	s := newSim(t, song(180_000))
	s.play(120 * time.Second)
	s.want(1)
	s.p.PositionMS = 60_000 // back a minute, not a restart
	s.play(120 * time.Second)
	s.want(1)
}

func TestWaitsForMetadata(t *testing.T) {
	// A GUI that plays by id learns the title a moment later.
	s := newSim(t, Play{TrackID: "1"})
	s.play(5 * time.Minute)
	s.want(0)
	s.p.Artist, s.p.Title, s.p.DurationMS = "Air", "Sexy Boy", 400_000
	s.play(time.Second)
	s.want(1)
	if s.out[0].Artist != "Air" || s.out[0].Track != "Sexy Boy" || s.out[0].DurationSec != 400 {
		t.Fatalf("scrobble = %+v", s.out[0])
	}
}

func TestUnknownLengthNeedsFourMinutes(t *testing.T) {
	p := song(0)
	s := newSim(t, p)
	s.play(239 * time.Second)
	s.want(0)
	s.play(time.Second)
	s.want(1)
}

func TestZeroPlayResets(t *testing.T) {
	s := newSim(t, song(180_000))
	s.play(80 * time.Second)
	saved := s.p
	s.p = Play{} // an episode, or playback moved to another device
	s.idle(time.Second)
	s.p = saved
	s.play(80 * time.Second)
	s.want(0)
	// Position-only observations with no track never scrobble.
	s.p = Play{Playing: true, PositionMS: 1}
	s.play(10 * time.Minute)
	s.want(0)
}

func TestPlayOf(t *testing.T) {
	tr := deezer.Track{
		ID: "3135556", Name: "Harder, Better, Faster, Stronger", AlbumName: "Discovery", DurationMS: 224_000,
		Artists: []deezer.Artist{{Name: "Daft Punk"}, {Name: "Someone Else"}},
	}
	want := Play{
		TrackID: "3135556", Artist: "Daft Punk", Title: "Harder, Better, Faster, Stronger", Album: "Discovery",
		DurationMS: 224_000, PositionMS: 1500, Playing: true, Preview: true,
	}
	if got := PlayOf(tr, true, 1500, true); got != want {
		t.Fatalf("PlayOf = %+v, want %+v", got, want)
	}
	// A track known only by its id (a GUI plays first, looks it up after).
	if got := PlayOf(deezer.Track{ID: "1"}, false, 0, false); got != (Play{TrackID: "1"}) {
		t.Fatalf("PlayOf(id only) = %+v", got)
	}
}
