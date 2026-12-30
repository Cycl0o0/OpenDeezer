package secret

import (
	"errors"
	"testing"
)

func TestNoneIsUnavailable(t *testing.T) {
	s := None()
	if _, err := s.Get("arl"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("Get: %v, want ErrUnavailable", err)
	}
	if err := s.Set("arl", "value"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("Set: %v, want ErrUnavailable", err)
	}
	if err := s.Delete("arl"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("Delete: %v, want ErrUnavailable", err)
	}
}

// prompting is a store that can be made quiet.
type prompting struct {
	Store
	silent bool
}

func (p prompting) Quiet() Store {
	p.silent = true
	return p
}

func TestQuiet(t *testing.T) {
	got, ok := Quiet(prompting{Store: None()}).(prompting)
	if !ok || !got.silent {
		t.Errorf("Quiet did not switch a prompting store to its quiet view: %#v", got)
	}
	// A store with no prompt of its own comes back unchanged.
	if _, ok := Quiet(None()).(unavailable); !ok {
		t.Error("Quiet changed a store that cannot prompt")
	}
}
