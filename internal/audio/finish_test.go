package audio

import (
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
)

// startPlayer runs a player without an audio device. Its finishes arrive on the
// returned channel; pull plays what is decoded, as fast as it comes.
func startPlayer(t *testing.T) (p *Player, ends chan Finish) {
	t.Helper()
	p = &Player{out: &mockOutput{}, stopMgr: make(chan struct{})}
	p.lastErr.Store("")
	p.format.Store("")
	p.gainFac.Store(math.Float64bits(1))
	p.sleepGain.Store(math.Float64bits(1))
	p.gapless.Store(true)
	p.setVolume(1)
	ends = make(chan Finish, 4)
	p.SetOnFinish(func(f Finish) { ends <- f })
	go p.manage()
	t.Cleanup(p.Close)
	return p, ends
}

func pull(t *testing.T, p *Player) {
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	go func() {
		buf := make([]byte, 64*1024)
		for {
			select {
			case <-stop:
				return
			default:
				if p.readPCM(buf) == 0 {
					time.Sleep(time.Millisecond)
				}
			}
		}
	}()
}

func waitEnd(t *testing.T, ends chan Finish) Finish {
	t.Helper()
	select {
	case f := <-ends:
		return f
	// A whole file decoded under the race detector, next to ten others, takes more than
	// ten seconds on a small machine.
	case <-time.After(time.Minute):
		t.Fatal("the track did not end")
		return Finish{}
	}
}

// TestFinishTellsTheTracksApart: the outgoing track broke off after a minute and the
// preloaded one took over. The error and the position belong to the first, and the
// player must not show the error on the second.
func TestFinishTellsTheTracksApart(t *testing.T) {
	p, ends := startPlayer(t)
	a := newSource(&deezer.StreamPlan{Format: "MP3"}, 180000)
	defer a.kill()
	a.setErr(errors.New("connection lost"))
	a.decoded.Store(60 * bytesPerSec)
	a.eof.Store(true)
	b := newSource(&deezer.StreamPlan{Format: "FLAC"}, 200000)
	defer b.kill()
	p.played.Store(60 * bytesPerSec)
	p.next.Store(b)
	p.cur.Store(a)
	p.state.Store(int32(Playing))

	if f, want := waitEnd(t, ends), (Finish{Err: "connection lost", PlayedMS: 60000, Swapped: true}); f != want {
		t.Fatalf("finish = %+v, want %+v", f, want)
	}
	if p.State() != Playing || p.LastError() != "" || p.PositionMS() != 0 || p.DurationMS() != 200000 {
		t.Fatalf("the second track: state %v, error %q, position %d, duration %d",
			p.State(), p.LastError(), p.PositionMS(), p.DurationMS())
	}

	// The second one plays to its end.
	p.played.Store(200 * bytesPerSec)
	b.eof.Store(true)
	if f, want := waitEnd(t, ends), (Finish{PlayedMS: 200000}); f != want {
		t.Fatalf("finish = %+v, want %+v", f, want)
	}
	if p.State() != Stopped || p.LastError() != "" {
		t.Fatalf("after a natural end: state %v, error %q", p.State(), p.LastError())
	}
}

func TestFinishFailed(t *testing.T) {
	for _, tc := range []struct {
		name string
		f    Finish
		want bool
	}{
		{"natural end", Finish{PlayedMS: 200000}, false},
		{"natural end of an empty file", Finish{}, false},
		{"nothing played", Finish{Err: "CDN returned 403"}, true},
		{"broke off at once", Finish{Err: "bad frame", PlayedMS: 400}, true},
		{"broke off halfway", Finish{Err: "bad frame", PlayedMS: 90000}, false},
		{"broke off at once, the next one plays", Finish{Err: "bad frame", PlayedMS: 400, Swapped: true}, false},
	} {
		if got := tc.f.Failed(); got != tc.want {
			t.Errorf("%s: Failed() = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// mp3At48k is makeMP3 at 48 kHz, which the player has to resample.
func mp3At48k(nFrames int) []byte {
	b := make([]byte, 0, nFrames*384)
	for range nFrames {
		f := make([]byte, 384)
		copy(f, []byte{0xFF, 0xFB, 0x94, 0x00})
		b = append(b, f...)
	}
	return b
}

// TestBrokenTracks plays whole files through the decoders. One with a broken frame in
// the middle has to end with an error, at the place where it broke; one that merely
// carries something after its last frame has played to its end.
func TestBrokenTracks(t *testing.T) {
	// go-mp3 refuses this header, as it does when a tag happens to contain one.
	badMP3 := []byte{0xFF, 0xFB, 0x00, 0x00}
	overwrite := func(b []byte, at int, with ...byte) []byte { copy(b[at:], with); return b }
	tag := func(n int) []byte { return overwrite(make([]byte, n), n/2, badMP3...) }
	flacFile := func() []byte { return makeFLAC(108, 4096) } // 10 s
	mp3File := func() []byte { return makeMP3(460) }         // 12 s
	const mp3Frame = 417

	for _, tc := range []struct {
		name, format string
		body         []byte
		durMS        int64
		broken       bool
		playedMS     int64
	}{
		{"flac", "FLAC", flacFile(), 10000, false, 10031},
		{"flac, broken halfway", "FLAC", overwrite(flacFile(), len(flacFile())/2, 1, 2, 3, 4, 5, 6, 7, 8), 10000, true, 5000},
		{"flac, tag at the end", "FLAC", append(flacFile(), append([]byte("TAG"), make([]byte, 125)...)...), 10000, false, 10031},
		{"mp3", "MP3_128", mp3File(), 12000, false, 12016},
		{"mp3, broken halfway", "MP3_128", overwrite(mp3File(), 230*mp3Frame, badMP3...), 12000, true, 6000},
		{"mp3, tag at the end", "MP3_128", append(mp3File(), tag(4096)...), 12000, false, 12016},
		// An episode is longer than its listed duration when the host inserts ads.
		{"mp3, tag at the end, listed as longer", "MP3_128", append(mp3File(), tag(4096)...), 24000, false, 12016},
		{"mp3, large cover at the end", "MP3_128", append(mp3File(), tag(300_000)...), 12000, false, 12016},
		{"mp3, no listed duration", "MP3_128", overwrite(mp3File(), 230*mp3Frame, badMP3...), 0, true, 6000},
		{"resampled mp3", "MP3", mp3At48k(500), 12000, false, 12000},
		{"resampled mp3, broken halfway", "MP3", overwrite(mp3At48k(500), 250*384, badMP3...), 12000, true, 6000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write(tc.body)
			}))
			defer srv.Close()
			p, ends := startPlayer(t)
			pull(t, p)
			if err := p.Play(&deezer.StreamPlan{CDNURL: srv.URL, Format: tc.format}, tc.durMS); err != nil {
				t.Fatal(err)
			}
			f := waitEnd(t, ends)
			if (f.Err != "") != tc.broken || f.Swapped {
				t.Errorf("finish = %+v, want broken = %v", f, tc.broken)
			}
			if d := f.PlayedMS - tc.playedMS; d < -150 || d > 150 {
				t.Errorf("played %d ms, want about %d", f.PlayedMS, tc.playedMS)
			}
			if p.LastError() != f.Err {
				t.Errorf("LastError = %q, the finish says %q", p.LastError(), f.Err)
			}
		})
	}
}

// TestSeekForgetsTheBreak: the decoder stopped at a broken frame, then the user seeks
// past it. The rest plays, so the track ends like any other.
func TestSeekForgetsTheBreak(t *testing.T) {
	t.Parallel()
	body := makeMP3(460)                                 // 12 s
	copy(body[230*417:], []byte{0xFF, 0xFD, 0x90, 0x00}) // a Layer II frame halfway
	s := newSource(&deezer.StreamPlan{Format: "MP3_128"}, 12000)
	defer s.kill()
	s.sb.append(body)
	s.sb.finish(nil)
	go s.decode()

	buf := make([]byte, 64*1024)
	drain := func(from int64) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
			if s.ring.read(buf) == 0 {
				if s.decoded.Load() > from && s.eof.Load() && s.seekTo.Load() < 0 && s.ring.buffered() == 0 {
					return
				}
				time.Sleep(time.Millisecond)
			}
		}
		t.Fatal("the decoder did not come to an end")
	}
	drain(0)
	if s.lastErr() == "" {
		t.Fatal("the broken frame went unnoticed")
	}
	before := s.decoded.Load()
	s.requestSeek(8 * bytesPerSec)
	drain(before)
	if played := (s.decoded.Load() - before) / bytesPerSec; played < 3 || played > 5 {
		t.Fatalf("%d s played after the seek, want about 4", played)
	}
	if e := s.lastErr(); e != "" {
		t.Fatalf("the track still counts as broken: %q", e)
	}
}
