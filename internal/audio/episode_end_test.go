package audio

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
)

func TestEndMarkerRequiresCleanEOF(t *testing.T) {
	for _, tc := range []struct {
		name          string
		sleep, failed bool
	}{{"end", false, false}, {"sleep", true, false}, {"partial failure", false, true}, {"failed at sleep", true, true}} {
		t.Run(tc.name, func(t *testing.T) {
			p := &Player{out: &mockOutput{}, stopMgr: make(chan struct{})}
			p.state.Store(int32(Stopped))
			p.gainFac.Store(math.Float64bits(1))
			p.sleepGain.Store(math.Float64bits(1))
			p.lastErr.Store("")
			p.format.Store("")
			p.setVolume(1)
			defer p.Close()
			if tc.sleep {
				p.SetSleepTimer(0, true)
			}
			src := newSource(&deezer.StreamPlan{Format: "MP3"}, 90000)
			defer src.kill()
			src.decoded.Store(44100)
			if tc.failed {
				src.setErr(errors.New("stream interrupted"))
			}
			src.eof.Store(true)
			p.cur.Store(src)
			p.state.Store(int32(Playing))
			go p.manage()
			deadline := time.Now().Add(2 * time.Second)
			for p.State() != Stopped && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			if p.State() != Stopped || p.EndedCleanly() == tc.failed {
				t.Fatalf("expected clean=%v, got %v", !tc.failed, p.EndedCleanly())
			}
			p.Stop()
			if p.EndedCleanly() {
				t.Fatal("explicit stop still claims a natural end")
			}
		})
	}
}
