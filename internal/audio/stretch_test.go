package audio

import (
	"bytes"
	"math"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
)

// voice is s16 stereo that behaves like a speaker: periods that slowly change in length,
// each with a few resonances that die out. The right channel is half as loud.
func voice(seconds, pitch float64) []byte {
	n := int(seconds * sampleRate)
	mono := make([]float64, n)
	for at := 0.0; at < float64(n); {
		f := pitch * (1 + 0.02*math.Sin(2*math.Pi*at/sampleRate))
		for i := 0; i < sampleRate/60 && int(at)+i < n; i++ {
			t := float64(i) / sampleRate
			mono[int(at)+i] += math.Exp(-90*t)*math.Sin(2*math.Pi*600*t) + 0.5*math.Exp(-120*t)*math.Sin(2*math.Pi*1700*t)
		}
		at += sampleRate / f
	}
	b := make([]byte, n*frameBytes)
	s := pcm16(b)
	for i, v := range mono {
		s[2*i], s[2*i+1] = int16(9000*v), int16(4500*v)
	}
	return b
}

// pitchOf is the median pitch of the left channel, by autocorrelation.
func pitchOf(b []byte) float64 {
	s := pcm16(b)
	const window, step = 2048, 8192
	var hist [1000]int
	total := 0
	for at := 0; (at+2*window)*2 < len(s); at += step {
		top, best := 0.0, 0
		for lag := sampleRate / 400; lag < sampleRate/70; lag++ {
			var dot, energy float64
			for i := 0; i < window; i++ {
				x, y := float64(s[2*(at+i)]), float64(s[2*(at+i+lag)])
				dot += x * y
				energy += y * y
			}
			if v := dot / math.Sqrt(energy+1); v > top {
				top, best = v, lag
			}
		}
		hist[best]++
		total++
	}
	for lag, seen := 0, 0; lag < len(hist); lag++ {
		if seen += hist[lag]; seen > total/2 {
			return sampleRate / float64(lag)
		}
	}
	return 0
}

// playAll drains a source that is already whole.
func playAll(in []byte, speed float64) (out []byte, episode int64) {
	ring := newPCMRing(len(in))
	ring.write(in, ring.seq())
	st := newStretcher()
	p := make([]byte, 4096)
	for {
		n, e := st.read(ring, p, speed, true)
		out, episode = append(out, p[:n]...), episode+e
		if n == 0 {
			return out, episode
		}
	}
}

func steepest(b []byte) (top int) {
	s := pcm16(b)
	for i := 2; i < len(s); i++ {
		top = max(top, int(s[i])-int(s[i-2]), int(s[i-2])-int(s[i]))
	}
	return top
}

func TestStretchKeepsTheVoice(t *testing.T) {
	for _, pitch := range []float64{95, 210} {
		in := voice(6, pitch)
		want := pitchOf(in)
		for _, speed := range EpisodeSpeeds() {
			out, episode := playAll(in, speed)
			if episode != int64(len(in)) {
				t.Errorf("%v Hz at %v: counted %d of %d bytes", pitch, speed, episode, len(in))
			}
			if got := float64(len(in)) / float64(len(out)); math.Abs(got-speed) > speed*0.02 {
				t.Errorf("%v Hz at %v: played at %.3f", pitch, speed, got)
			}
			if got := pitchOf(out); math.Abs(got-want) > want*0.03 {
				t.Errorf("%v Hz at %v: pitch %.1f, want %.1f", pitch, speed, got, want)
			}
			if got, limit := steepest(out), steepest(in)*11/10; got > limit {
				t.Errorf("%v Hz at %v: a click, %d > %d", pitch, speed, got, limit)
			}
			for i, s := 0, pcm16(out); i < len(s); i += 2 {
				if d := int(s[i]) - 2*int(s[i+1]); d < -4 || d > 4 {
					t.Fatalf("%v Hz at %v: the channels came apart at %d", pitch, speed, i/2)
				}
			}
		}
	}
	in := voice(1, 120)
	if out, _ := playAll(in, 1); !bytes.Equal(in, out) {
		t.Error("speed 1 is not the input itself")
	}
}

// The speed changes at any moment, the device asks for any amount and the ring runs dry:
// the position still counts every byte of the episode once.
func TestStretchCountsEverything(t *testing.T) {
	in := voice(8, 130)
	for seed := int64(0); seed < 20; seed++ {
		r := rand.New(rand.NewSource(seed))
		ring := newPCMRing(len(in))
		st := newStretcher()
		var written int
		var episode int64
		speed := 1.0
		p := make([]byte, 20000)
		for dry := 0; dry < 3; {
			if k := min(r.Intn(12000)&^3, len(in)-written); k > 0 {
				ring.write(in[written:written+k], ring.seq())
				written += k
			}
			if r.Intn(5) == 0 {
				speed = MinEpisodeSpeed + float64(r.Intn(151))/100
			}
			eof := written == len(in)
			n, e := st.read(ring, p[:r.Intn(5000)*frameBytes], speed, eof)
			episode += e
			if episode > int64(written) {
				t.Fatalf("seed %d: %d bytes heard of %d", seed, episode, written)
			}
			if eof && n == 0 && st.empty.Load() {
				dry++
			}
		}
		if episode != int64(len(in)) || ring.buffered() != 0 {
			t.Fatalf("seed %d: %d of %d bytes", seed, episode, len(in))
		}
	}
}

func TestStretchForgetsAfterSeek(t *testing.T) {
	loud, quiet := voice(1, 120), make([]byte, sampleRate*frameBytes)
	ring := newPCMRing(len(loud))
	ring.write(loud, ring.seq())
	st := newStretcher()
	p := make([]byte, 4000)
	if n, _ := st.read(ring, p, 1.5, false); n != len(p) || st.empty.Load() {
		t.Fatal(n)
	}
	ring.write(quiet, ring.flush())
	n, _ := st.read(ring, p, 1.5, false)
	if n != len(p) || !bytes.Equal(p, quiet[:n]) {
		t.Fatal("sound from before the seek")
	}
	ring.flush()
	if n, e := st.read(ring, p, 1.5, true); n != 0 || e != 0 || !st.empty.Load() {
		t.Fatal(n, e)
	}
	// The audio callback must not allocate.
	ring.write(loud, ring.seq())
	if got := testing.AllocsPerRun(20, func() { st.read(ring, p, 1.5, false) }); got != 0 {
		t.Fatal("allocations:", got)
	}
}

func FuzzStretch(f *testing.F) {
	f.Add([]byte{1, 2, 3, 4, 5}, 1.5)
	f.Add(voice(0.2, 200), 0.5)
	f.Fuzz(func(t *testing.T, in []byte, speed float64) {
		in = in[:len(in)&^3]
		if len(in) == 0 {
			return
		}
		if _, episode := playAll(in, episodeSpeed(speed)); episode != int64(len(in)) {
			t.Fatal(episode, len(in))
		}
	})
}

func TestEpisodeSpeed(t *testing.T) {
	const seconds = 13
	body := makeMP3(seconds * 44100 / 1152)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }))
	defer server.Close()
	play := func(episode bool, speed float64) (played int, f Finish) {
		p, ends := startPlayer(t)
		p.SetEpisodeSpeed(speed)
		if err := p.Play(&deezer.StreamPlan{CDNURL: server.URL, Format: "MP3", Episode: episode}, seconds*1000); err != nil {
			t.Fatal(err)
		}
		want := 1.0
		if episode {
			want = speed
		}
		if p.Speed() != want || p.EpisodeSpeed() != speed {
			t.Fatal(p.Speed(), p.EpisodeSpeed())
		}
		buf := make([]byte, 32*1024)
		for {
			select {
			case f = <-ends:
				return played, f
			default:
				n := p.readPCM(buf)
				if played += n; n == 0 {
					time.Sleep(time.Millisecond)
				}
			}
		}
	}
	music, f := play(false, 2)
	if f.Err != "" || f.PlayedMS != int64(music)*1000/bytesPerSec {
		t.Fatal("music", music, f)
	}
	for _, speed := range []float64{0.5, 1, 1.75} {
		n, f := play(true, speed)
		if f.Err != "" || f.PlayedMS != int64(music)*1000/bytesPerSec {
			t.Errorf("at %v: ended at %d ms: %q", speed, f.PlayedMS, f.Err)
		}
		if got := float64(music) / float64(n); math.Abs(got-speed) > speed*0.02 {
			t.Errorf("at %v: played at %.3f", speed, got)
		}
	}
}

func TestEpisodeSpeedPosition(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(makeMP3(2400)) }))
	defer server.Close()
	p, _ := startPlayer(t)
	p.SetEpisodeSpeed(2)
	p.SetSleepTimer(0, true)
	if err := p.Play(&deezer.StreamPlan{CDNURL: server.URL, Format: "MP3", Episode: true}, 60000); err != nil {
		t.Fatal(err)
	}
	second := make([]byte, bytesPerSec)
	take := func() {
		t.Helper()
		for got, end := 0, time.Now().Add(time.Minute); got < len(second); {
			if time.Now().After(end) {
				t.Fatal("no sound")
			}
			n := p.readPCM(second[got:])
			if got += n; n == 0 {
				time.Sleep(time.Millisecond)
			}
		}
	}
	near := func(what string, got, want int64) {
		t.Helper()
		if got < want-40 || got > want+40 {
			t.Fatalf("%s: %d, want %d", what, got, want)
		}
	}
	take()
	near("a second at 2", p.PositionMS(), 2000)
	near("time until the end", p.SleepRemainingMS(), 29000)
	p.SetEpisodeSpeed(0.5)
	take()
	near("and one at 0.5", p.PositionMS(), 2500)
	p.Pause()
	p.SeekMS(30000)
	near("after a seek", p.PositionMS(), 30000)
	p.Resume()
	take()
	near("half a second later", p.PositionMS(), 30500)
}

func TestEpisodeSpeedSaved(t *testing.T) {
	for in, want := range map[float64]float64{1.5: 1.5, 0: 0.5, 9: 2, 1.256: 1.26, math.NaN(): 1} {
		p := &Player{}
		p.SetEpisodeSpeed(in)
		again := &Player{}
		again.loadSpeed()
		if p.EpisodeSpeed() != want || again.EpisodeSpeed() != want {
			t.Errorf("%v: %v, then %v", in, p.EpisodeSpeed(), again.EpisodeSpeed())
		}
	}
	if err := config.SaveEpisodeSpeed(7); err != nil {
		t.Fatal(err)
	}
	p := &Player{}
	if p.loadSpeed(); p.EpisodeSpeed() != MaxEpisodeSpeed {
		t.Error(p.EpisodeSpeed())
	}
}
