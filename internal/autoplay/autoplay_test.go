package autoplay

import (
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/queue"
)

func TestDecide(t *testing.T) {
	base := End{}
	if got := Decide(base); got != Offer {
		t.Fatalf("first end with autoplay off = %v, want offer", got)
	}
	base.Offered = true
	if got := Decide(base); got != Stop {
		t.Fatalf("already answered = %v, want stop", got)
	}
	base.Enabled = true
	if got := Decide(base); got != Refill {
		t.Fatalf("enabled = %v, want refill", got)
	}
	for _, e := range []End{
		{Enabled: true, Repeat: queue.RepeatAll},
		{Enabled: true, Repeat: queue.RepeatOne},
		{Enabled: true, Episode: true},
		{Enabled: true, Casting: true},
		{Enabled: true, SleepStop: true},
		{Episode: true},
		{Casting: true},
		{SleepStop: true},
	} {
		if got := Decide(e); got != Stop {
			t.Fatalf("blocked end %+v = %v, want stop", e, got)
		}
	}
}

func TestFreshDropsSeedEpisodesAndDuplicates(t *testing.T) {
	have := []deezer.Track{{ID: "seed"}, {ID: "already"}}
	mix := []deezer.Track{
		{ID: "seed", Name: "seed"},
		{ID: "", Name: "blank"},
		{ID: "ep", Kind: "episode"},
		{ID: "already"},
		{ID: "new"},
		{ID: "new"},
	}
	got := Fresh(have, mix)
	if len(got) != 1 || got[0].ID != "new" {
		t.Fatalf("fresh = %+v, want [new]", got)
	}
	if Fresh(nil, nil) != nil && len(Fresh(nil, nil)) != 0 {
		t.Fatal("empty mix must stay empty")
	}
}
