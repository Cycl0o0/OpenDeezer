package audio

import (
	"math"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
)

// Podcast episodes can be played faster or slower without changing the voice (see
// stretch.go). Music always plays at its own speed. Position, duration, seeking and the
// bookmark stay in the episode's own time. Like the volume, the speed is saved here, so
// every client starts with the last one.

// The slowest and the fastest an episode is played.
const (
	MinEpisodeSpeed = 0.5
	MaxEpisodeSpeed = 2.0
)

// EpisodeSpeeds are the steps that clients offer.
func EpisodeSpeeds() []float64 { return []float64{0.5, 0.75, 1, 1.25, 1.5, 1.75, 2} }

// EpisodeSpeed is the speed for podcast episodes, whatever is playing now.
func (p *Player) EpisodeSpeed() float64 {
	if v := math.Float64frombits(p.speed.Load()); v != 0 {
		return v
	}
	return 1
}

// SetEpisodeSpeed changes the speed of the current episode and of later ones, and saves
// it. It is kept within MinEpisodeSpeed and MaxEpisodeSpeed.
func (p *Player) SetEpisodeSpeed(v float64) {
	if v = episodeSpeed(v); v != math.Float64frombits(p.speed.Swap(math.Float64bits(v))) {
		_ = config.SaveEpisodeSpeed(v)
	}
}

// Speed is how fast the position moves: the episode speed during an episode, else 1.
func (p *Player) Speed() float64 {
	if cur := p.cur.Load(); cur != nil && cur.stretch != nil {
		return p.EpisodeSpeed()
	}
	return 1
}

func (p *Player) loadSpeed() {
	v, ok := config.LoadEpisodeSpeed()
	if !ok {
		v = 1
	}
	p.speed.Store(math.Float64bits(episodeSpeed(v)))
}

func episodeSpeed(v float64) float64 {
	if math.IsNaN(v) {
		return 1
	}
	return math.Round(math.Max(MinEpisodeSpeed, math.Min(MaxEpisodeSpeed, v))*100) / 100
}
