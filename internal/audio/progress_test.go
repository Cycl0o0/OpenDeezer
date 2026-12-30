package audio

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
)

type testProgress struct {
	start int64
	saved chan int64
	ended chan int64
}

func (b *testProgress) Resume(int64) int64 { return b.start }
func (b *testProgress) Checkpoint(pos int64) func() error {
	return func() error { b.saved <- pos; return nil }
}
func (b *testProgress) End(pos int64, clean bool) error {
	if clean {
		pos = -1
	}
	b.ended <- pos
	return nil
}

func TestEpisodeResumeAndReplacement(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(mp3At48k(500)) }))
	defer server.Close()
	plan := &deezer.StreamPlan{CDNURL: server.URL, Format: "MP3"}
	p, ends := startPlayer(t)
	b := &testProgress{4000, make(chan int64, 10), make(chan int64, 3)}
	if err := p.PlayWithProgress(plan, 12000, b); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for p.State() == Loading && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if p.State() != Playing || p.PositionMS() != 4000 {
		t.Fatal(p.State(), p.PositionMS())
	}
	if p.readPCM(make([]byte, frameBytes*128)) == 0 {
		t.Fatal("no resumed audio")
	}
	p.Pause()
	p.SeekMS(1500)
	select {
	case pos := <-b.saved:
		if pos != 1500 {
			t.Fatal(pos)
		}
	case <-time.After(time.Second):
		t.Fatal("no paused seek checkpoint")
	}
	if err := p.Play(plan, 12000); err != nil {
		t.Fatal(err)
	}
	select {
	case pos := <-b.ended:
		if pos != 1500 || p.PositionMS() != 0 {
			t.Fatal(pos, p.PositionMS())
		}
	default:
		t.Fatal("replacement returned before saving the outgoing position")
	}
	pull(t, p)
	waitEnd(t, ends)
	if len(b.ended) != 0 {
		t.Fatal("song finished outgoing episode")
	}
}

func TestEpisodeProgressAtEOF(t *testing.T) {
	for _, failed := range []bool{false, true} {
		p, ends := startPlayer(t)
		b := &testProgress{0, make(chan int64, 10), make(chan int64, 2)}
		s := newSource(&deezer.StreamPlan{Format: "MP3"}, 90000)
		s.progress = b
		s.audible.Store(true)
		s.decoded.Store(30 * bytesPerSec)
		if failed {
			s.setErr(io.ErrUnexpectedEOF)
		} else {
			p.SetSleepTimer(0, true)
		}
		s.eof.Store(true)
		p.played.Store(30 * bytesPerSec)
		p.cur.Store(s)
		p.state.Store(int32(Playing))
		select {
		case pos := <-b.ended:
			if failed && pos != 30000 || !failed && pos != -1 {
				t.Fatal(failed, pos)
			}
		case <-time.After(time.Second):
			t.Fatal("missing final progress")
		}
		if failed {
			waitEnd(t, ends)
		}
	}
}

// A manager tick may have sampled the outgoing source before a listener
// switch. Neither its checkpoint nor its EOF can apply to the incoming play.
func TestEpisodeStopRejectsStaleTick(t *testing.T) {
	p := &Player{out: &mockOutput{}}
	b := &testProgress{4000, make(chan int64, 4), make(chan int64, 3)}
	old := newSource(&deezer.StreamPlan{Format: "MP3"}, 90000)
	old.progress = b
	old.audible.Store(true)
	p.cur.Store(old)
	p.played.Store(16 * bytesPerSec)
	p.checkpoint(old, false)
	select {
	case pos := <-b.saved:
		if pos != 16000 {
			t.Fatal(pos)
		}
	case <-time.After(time.Second):
		t.Fatal("no periodic save")
	}
	p.played.Store(19 * bytesPerSec)
	p.SaveProgress()
	if len(b.saved) != 1 || <-b.saved != 19000 {
		t.Fatal("background save returned before checkpoint")
	}
	p.stopSources()
	if len(b.ended) != 1 || <-b.ended != 19000 {
		t.Fatal("stop lost position")
	}
	incoming := newSource(&deezer.StreamPlan{Format: "MP3"}, 90000)
	defer incoming.kill()
	p.cur.Store(incoming)
	p.played.Store(46 * bytesPerSec)
	p.checkpoint(old, true)
	if p.advance(old, nil, Finish{}) || p.cur.Load() != incoming || len(b.ended) != 0 || len(b.saved) != 0 {
		t.Fatal("stale manager tick admitted")
	}
}

// History opens episodes without a duration. A host may also shorten an
// episode between plays, so even a bookmark inside the catalog can be stale.
func TestEpisodeResumePastActualAudio(t *testing.T) {
	for _, tc := range []struct {
		name               string
		duration, override int64
	}{
		{"history", 0, 0},
		{"shorter file", 90000, 0},
		{"manual seek while loading", 90000, 1000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ready := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				select {
				case <-ready:
					_, _ = w.Write(mp3At48k(100)) // 2.4 seconds, resampled from 48 kHz
				case <-r.Context().Done():
				}
			}))
			defer server.Close()
			p, ends := startPlayer(t)
			b := &testProgress{60000, make(chan int64, 4), make(chan int64, 1)}
			plan := &deezer.StreamPlan{CDNURL: server.URL, Format: "MP3"}
			err := p.PlayWithProgress(plan, tc.duration, b)
			if tc.override > 0 {
				p.SeekMS(tc.override)
			}
			close(ready)
			if err != nil {
				t.Fatal(err)
			}
			deadline := time.Now().Add(3 * time.Second)
			for p.State() == Loading && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			if p.State() != Playing || p.PositionMS() != tc.override {
				t.Fatalf("resume started at %d ms in state %v", p.PositionMS(), p.State())
			}
			if p.readPCM(make([]byte, frameBytes*128)) == 0 {
				t.Fatal("restart produced no audio")
			}
			p.Stop()
			select {
			case pos := <-b.ended:
				if pos != tc.override+128*1000/sampleRate {
					t.Fatalf("saved stale position %d", pos)
				}
			default:
				t.Fatal("stop returned without a checkpoint")
			}
			if len(ends) != 0 {
				t.Fatal("stale bookmark skipped the episode")
			}
		})
	}
}
