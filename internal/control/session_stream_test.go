package control

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestSessionStreamLifetime(t *testing.T) {
	var owner atomic.Int32
	owner.Store(1)
	s := New(Config{Addr: "127.0.0.1:0", WebRemote: true}, func() State { return State{} }, func() Account {
		if owner.Load() == 1 {
			return Account{UserID: "42"}
		}
		return Account{}
	}, Commands{}, nil)
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	open := func(token string) <-chan State {
		t.Helper()
		c := NewClient("http://"+s.Addr(), "", "")
		c.SetSession(token, nil)
		events, err := c.Events(ctx)
		if err != nil {
			t.Fatal(err)
		}
		select {
		case _, ok := <-events:
			if !ok {
				t.Fatal("missing initial state")
			}
		case <-time.After(time.Second):
			t.Fatal("no initial state")
		}
		return events
	}
	closed := func(events <-chan State) {
		t.Helper()
		select {
		case _, ok := <-events:
			if ok {
				t.Fatal("received state after revocation")
			}
		case <-time.After(time.Second):
			t.Fatal("idle stream still open")
		}
	}
	s.injectSession("one", time.Now().Add(time.Hour))
	s.injectSession("two", time.Now().Add(time.Hour))
	a, b := open("one"), open("two")
	s.RevokeSession("test-one")
	closed(a)
	select {
	case <-b:
		t.Fatal("unrelated device disconnected")
	case <-time.After(25 * time.Millisecond):
	}
	s.DisablePairing()
	closed(b)
	s.injectSession("short", time.Now().Add(300*time.Millisecond))
	closed(open("short"))
	s.injectSession("logout", time.Now().Add(time.Hour))
	c := open("logout")
	owner.Store(0)
	closed(c)
}
