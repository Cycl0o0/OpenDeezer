package audio

import (
	"math"
	"sync/atomic"
	"unsafe"
)

const (
	hopFrames    = sampleRate * 15 / 1000 // sound made at a time, and the length of each crossfade
	seekFrames   = sampleRate * 10 / 1000 // how far from its place a piece may be taken, either way
	coarse       = 8                      // the first search looks at averages of this many frames
	stretchInMax = 4*hopFrames + 4*seekFrames
)

// stretcher plays the sound of an episode faster or slower and keeps its pitch. It is a
// WSOLA: the output is made of short pieces of the input, crossfaded into each other.
// Each piece is looked for around the place the speed asks for, where it continues the
// one before it best, so that the periods of a voice stay whole.
//
// It sits between the ring and the device. The ring, the decoder and the position stay in
// the episode's own time, and a new speed is heard at once. Only the audio callback
// touches it, except empty. It allocates nothing after newStretcher.
type stretcher struct {
	in   []byte // input that is still needed, oldest first
	size int    // bytes in it
	seq  uint64 // the ring's sequence: a seek makes all of this stale

	tail  int     // frame in the input that continues the last piece
	place float64 // frame in the input the speed has reached

	out     [hopFrames * channels]int16 // made but not yet played
	outAt   int                         // frames of it already played
	outLen  int
	perOut  float64 // input frames that each frame of out stands for
	carry   float64 // fraction of an input frame not yet reported
	drained bool    // out is the last of the input

	// empty: nothing read from the ring is still to be heard. Read by manage.
	empty atomic.Bool

	fade         [hopFrames]float32
	want, search [(hopFrames + 2*seekFrames) / coarse]float32
}

func newStretcher() *stretcher {
	st := &stretcher{in: make([]byte, stretchInMax*frameBytes)}
	for i := range st.fade {
		st.fade[i] = float32(0.5 - 0.5*math.Cos(math.Pi*(float64(i)+0.5)/hopFrames))
	}
	st.reset(0)
	return st
}

func (st *stretcher) reset(seq uint64) {
	st.seq, st.size, st.tail, st.place = seq, 0, 0, 0
	st.outAt, st.outLen, st.carry, st.drained = 0, 0, 0, false
	st.empty.Store(true)
}

func (st *stretcher) frames() int { return st.size / frameBytes }

// samples is the input as interleaved s16.
func (st *stretcher) samples() []int16 {
	return unsafe.Slice((*int16)(unsafe.Pointer(&st.in[0])), len(st.in)/2)
}

// read fills p with sound at the given speed. It returns the bytes written and how many
// bytes of the episode they stand for. eof says that the ring will not grow, and has to
// be read before the ring is.
func (st *stretcher) read(ring *pcmRing, p []byte, speed float64, eof bool) (n int, episode int64) {
	if seq := ring.seq(); seq != st.seq {
		st.reset(seq)
	}
	out := pcm16(p)
	for len(out) >= channels {
		if st.outAt == st.outLen && !st.next(ring, speed, eof) {
			break
		}
		frames := min(len(out)/channels, st.outLen-st.outAt)
		copy(out, st.out[st.outAt*channels:(st.outAt+frames)*channels])
		out = out[frames*channels:]
		st.outAt += frames
		n += frames * frameBytes
		st.carry += float64(frames) * st.perOut
	}
	if st.drained && st.outAt == st.outLen {
		st.empty.Store(true)
	}
	whole := math.Floor(st.carry + 1e-6)
	st.carry -= whole
	return n, int64(whole) * frameBytes
}

// fill reads from the ring until frame `end` of the input is there.
func (st *stretcher) fill(ring *pcmRing, end int) bool {
	if missing := end*frameBytes - st.size; missing > 0 {
		st.empty.Store(false) // before the ring can be seen empty
		st.size += ring.read(st.in[st.size:min(st.size+missing, len(st.in))])
	}
	return st.frames() >= end
}

// next makes the next piece of output. It returns false when the input for it is missing.
func (st *stretcher) next(ring *pcmRing, speed float64, eof bool) bool {
	if st.drained {
		return false
	}
	st.drop()
	place := st.place + hopFrames*(speed-1)
	from, to := int(place)-seekFrames, int(place)+seekFrames
	if speed == 1 {
		from, to = st.tail, st.tail // the input itself, untouched
	}
	from = max(from, 0)
	to = max(to, from)
	if !st.fill(ring, max(to, st.tail)+2*hopFrames) {
		if !eof || ring.buffered() > 0 {
			return false
		}
		return st.last()
	}
	at := from
	if to > from {
		at = st.best(from, to)
	}
	in := st.samples()
	if at == st.tail {
		copy(st.out[:], in[at*channels:(at+hopFrames)*channels])
	} else {
		old, new := in[st.tail*channels:], in[at*channels:]
		for i := range st.fade {
			f := st.fade[i]
			for c := 0; c < channels; c++ {
				s := i*channels + c
				st.out[s] = int16(math.Round(float64(float32(old[s])*(1-f) + float32(new[s])*f)))
			}
		}
	}
	st.outAt, st.outLen, st.perOut = 0, hopFrames, speed
	st.tail = at + hopFrames
	st.place = place + hopFrames
	return true
}

// last plays what is left of the input as it is: less than a tenth of a second.
func (st *stretcher) last() bool {
	left := min(st.frames()-st.tail, hopFrames)
	if left <= 0 {
		st.drained = true
		st.outAt, st.outLen = 0, 0
		st.carry += max(0, float64(st.frames())-st.place)
		st.place = float64(st.frames())
		st.empty.Store(true)
		return false
	}
	in := st.samples()
	copy(st.out[:], in[st.tail*channels:(st.tail+left)*channels])
	st.tail += left
	st.outAt, st.outLen = 0, left
	st.perOut = min(1, max(0, float64(st.tail)-st.place)/float64(left))
	st.place += st.perOut * float64(left)
	return true
}

// drop forgets the input that no piece can use any more.
func (st *stretcher) drop() {
	old := min(st.tail, int(st.place)-hopFrames-seekFrames, st.frames())
	if old <= 0 {
		return
	}
	copy(st.in, st.in[old*frameBytes:st.size])
	st.size -= old * frameBytes
	st.tail -= old
	st.place -= float64(old)
}

// best finds the piece starting in from..to that is most like the sound that would have
// come next: first roughly, on averages, then exactly.
func (st *stretcher) best(from, to int) int {
	in := st.samples()
	average := func(dst []float32, at int) {
		for i := range dst {
			var sum int32
			for _, s := range in[(at+i*coarse)*channels : (at+(i+1)*coarse)*channels] {
				sum += int32(s)
			}
			dst[i] = float32(sum)
		}
	}
	want := st.want[:hopFrames/coarse]
	average(want, st.tail)
	steps := (to - from) / coarse
	search := st.search[:len(want)+steps]
	average(search, from)
	top, at := math.Inf(-1), 0
	for i := 0; i <= steps; i++ {
		var dot, energy float32
		for j, s := range search[i : i+len(want)] {
			dot += want[j] * s
			energy += s * s
		}
		if v := likeness(dot, energy); v > top {
			top, at = v, i
		}
	}
	mid := from + at*coarse
	top, at = math.Inf(-1), mid
	old := in[st.tail*channels : (st.tail+hopFrames)*channels]
	for i := max(from, mid-coarse+1); i <= min(to, mid+coarse-1); i++ {
		var dot, energy float32
		for j, s := range in[i*channels : (i+hopFrames)*channels] {
			dot += float32(old[j]) * float32(s)
			energy += float32(s) * float32(s)
		}
		if v := likeness(dot, energy); v > top {
			top, at = v, i
		}
	}
	return at
}

// likeness compares pieces of different loudness.
func likeness(dot, energy float32) float64 {
	return float64(dot) / math.Sqrt(float64(energy)+1)
}
