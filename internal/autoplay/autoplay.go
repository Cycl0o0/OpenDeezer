// Package autoplay decides what happens when a queue reaches its end.
package autoplay

import (
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/queue"
)

// Action is what the player should do after the last track of a queue.
type Action int

const (
	// Stop leaves playback stopped.
	Stop Action = iota
	// Refill appends similar tracks and plays the first new one.
	Refill
	// Offer asks once whether to keep going. It does not start audio.
	Offer
)

// End is the situation at a natural end of the queue.
type End struct {
	Enabled   bool
	Offered   bool
	Repeat    queue.Repeat
	Episode   bool
	Casting   bool
	SleepStop bool
}

// Decide reports what to do. Repeat, an episode, casting, and a sleep timer
// that stops at the end of the track never continue and never ask. Otherwise
// an enabled preference refills, a question that has not been asked yet is
// offered once, and anything else stops.
func Decide(e End) Action {
	if e.Episode || e.Casting || e.SleepStop || e.Repeat != queue.RepeatOff {
		return Stop
	}
	if e.Enabled {
		return Refill
	}
	if !e.Offered {
		return Offer
	}
	return Stop
}

// Fresh drops mix rows that are empty, episodes, or already in have, including
// the seed the mix repeats at the front. The same id is kept once.
func Fresh(have, mix []deezer.Track) []deezer.Track {
	seen := make(map[string]struct{}, len(have)+len(mix))
	for _, t := range have {
		if t.ID != "" {
			seen[t.ID] = struct{}{}
		}
	}
	out := make([]deezer.Track, 0, len(mix))
	for _, t := range mix {
		if t.ID == "" || t.Kind == "episode" {
			continue
		}
		if _, ok := seen[t.ID]; ok {
			continue
		}
		seen[t.ID] = struct{}{}
		out = append(out, t)
	}
	return out
}
