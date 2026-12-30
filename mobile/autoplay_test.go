package odmobile

import (
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
)

func TestAutoplayPreferenceStaysOffUntilSet(t *testing.T) {
	config.SetBaseDir(t.TempDir())
	t.Cleanup(func() { config.SetBaseDir("") })

	if Autoplay() || AutoplayOffered() {
		t.Fatal("a missing setting is off and has not been asked")
	}
	MarkAutoplayOffered()
	if Autoplay() || !AutoplayOffered() {
		t.Fatal("declining must leave the switch off and remember the answer")
	}
	SetAutoplay(true)
	if !Autoplay() || !AutoplayOffered() {
		t.Fatal("turning the switch on must remember the answer")
	}
	SetAutoplay(false)
	if Autoplay() || !AutoplayOffered() {
		t.Fatal("turning the switch off must not ask again")
	}
}
