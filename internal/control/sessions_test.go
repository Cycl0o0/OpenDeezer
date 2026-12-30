package control

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// listenerServer is a server whose listener can change. Nothing plays, so a stream
// gets one snapshot, naming the listener, and is idle from then on.
type listenerServer struct {
	*Server
	uid atomic.Value
}

func newListenerServer(t *testing.T, cfg Config) *listenerServer {
	t.Helper()
	ls := &listenerServer{}
	ls.uid.Store("42")
	cfg.Addr = "127.0.0.1:0"
	ls.Server = New(cfg,
		func() State { return State{State: "stopped", Track: &Track{ID: "of-" + ls.uid.Load().(string)}} },
		func() Account { return Account{UserID: ls.uid.Load().(string)} }, Commands{}, nil)
	if err := ls.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ls.Close)
	return ls
}

// testStream is an open event stream. What it received is known once it ended.
type testStream struct {
	got   string
	ended chan struct{}
}

func (ls *listenerServer) stream(t *testing.T, header, value string) *testStream {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, "http://"+ls.Addr()+"/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	if header != "" {
		req.Header.Set(header, value)
	}
	before := eventSubscriberCount(ls.Server)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /events = %d", resp.StatusCode)
	}
	waitForEventSubscriberCount(t, ls.Server, before+1)
	st := &testStream{ended: make(chan struct{})}
	go func() {
		b, _ := io.ReadAll(resp.Body)
		st.got = string(b)
		close(st.ended)
	}()
	return st
}

func (st *testStream) wantEnd(t *testing.T) {
	t.Helper()
	select {
	case <-st.ended:
	case <-time.After(3 * eventFallbackInterval):
		t.Fatal("the stream is still open")
	}
}

func (st *testStream) wantOpen(t *testing.T) {
	t.Helper()
	select {
	case <-st.ended:
		t.Fatalf("the stream ended after %q", st.got)
	case <-time.After(eventFallbackInterval + eventFallbackInterval/2): // past a check
	}
}

// Whatever ends a session ends its streams, although they are idle. The event loop,
// which makes each stream check itself, is stopped: the session does it alone.
func TestSessionEndsItsStreams(t *testing.T) {
	t.Parallel()
	const header = "X-OpenDeezer-Session"
	paired := func(t *testing.T, life time.Duration) *listenerServer {
		t.Parallel()
		ls := newListenerServer(t, Config{WebRemote: true})
		ls.EnablePairing() // notes the listener the sessions are for
		ls.stopEventLoop()
		ls.injectSession("tok", time.Now().Add(life))
		return ls
	}
	for name, end := range map[string]func(ls *listenerServer){
		"revoked by id":    func(ls *listenerServer) { ls.RevokeSession("test-tok") },
		"revoked by token": func(ls *listenerServer) { ls.RevokeSession("tok") },
		"pairing disabled": func(ls *listenerServer) { ls.DisablePairing() },
		"paired again for another listener": func(ls *listenerServer) {
			ls.uid.Store("43")
			ls.EnablePairing()
		},
	} {
		t.Run(name, func(t *testing.T) {
			ls := paired(t, time.Hour)
			st := ls.stream(t, header, "tok")
			end(ls)
			st.wantEnd(t)
		})
	}
	t.Run("expired", func(t *testing.T) {
		start := time.Now()
		ls := paired(t, 300*time.Millisecond)
		ls.stream(t, header, "tok").wantEnd(t)
		if took := time.Since(start); took < 300*time.Millisecond {
			t.Fatalf("ended after %v, before the session expired", took)
		}
	})
	t.Run("only its own", func(t *testing.T) {
		ls := paired(t, time.Hour)
		ls.injectSession("other", time.Now().Add(time.Hour))
		a, b, other := ls.stream(t, header, "tok"), ls.stream(t, header, "tok"), ls.stream(t, header, "other")
		ls.RevokeSession("tok")
		a.wantEnd(t)
		b.wantEnd(t)
		select {
		case <-other.ended:
			t.Fatal("the stream of another device ended")
		case <-time.After(100 * time.Millisecond):
		}
	})
}

// Every stream is for one listener, whatever admitted it. Without a notification the
// event loop gets there by itself.
func TestListenerChangeEndsEveryStream(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		cfg           Config
		header, value string
	}{
		"account id":   {Config{SameAccountOnly: true}, "X-OpenDeezer-Account", "42"},
		"token":        {Config{Token: "s3cret"}, "X-OpenDeezer-Token", "s3cret"},
		"session":      {Config{WebRemote: true}, "X-OpenDeezer-Session", "tok"},
		"this machine": {Config{}, "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ls := newListenerServer(t, tc.cfg)
			ls.injectSession("tok", time.Now().Add(time.Hour))
			st := ls.stream(t, tc.header, tc.value)
			st.wantOpen(t)
			ls.uid.Store("43")
			ls.NotifyFinished("of-43")
			st.wantEnd(t)
			if strings.Contains(st.got, "of-43") {
				t.Fatalf("the stream carried the next listener's events: %s", st.got)
			}
		})
	}
}

// A controller may connect before anyone is logged in.
func TestFirstLoginKeepsTheStream(t *testing.T) {
	t.Parallel()
	ls := newListenerServer(t, Config{Token: "s3cret"})
	ls.uid.Store("")
	st := ls.stream(t, "X-OpenDeezer-Token", "s3cret")
	ls.uid.Store("42")
	st.wantOpen(t)
	ls.uid.Store("43")
	st.wantEnd(t)
}

// Strict mode refuses the bare account id from other machines, streams included.
func TestRequirePairingEndsAccountStreams(t *testing.T) {
	t.Parallel()
	s := sameAccountServer(false)
	s.startEventLoop()
	t.Cleanup(s.stopEventLoop)
	s.injectSession("tok", time.Now().Add(time.Hour))
	ctx, cancel := context.WithCancel(context.Background())
	open := func(from, header, value string) chan struct{} {
		done, before := make(chan struct{}), eventSubscriberCount(s)
		go func() {
			defer close(done)
			askCtx(ctx, s, "GET", "/events", from, map[string]string{header: value}, "")
		}()
		waitForEventSubscriberCount(t, s, before+1)
		return done
	}
	lan := open(lanPeer, "X-OpenDeezer-Account", "42")
	local := open("127.0.0.1:40000", "X-OpenDeezer-Account", "42")
	paired := open(lanPeer, "X-OpenDeezer-Session", "tok")
	t.Cleanup(func() { cancel(); <-lan; <-local; <-paired })

	s.SetRequirePairing(true)
	select {
	case <-lan:
	case <-time.After(3 * eventFallbackInterval):
		t.Fatal("the account id still streams to another machine")
	}
	select {
	case <-local:
		t.Fatal("the stream of this machine ended")
	case <-paired:
		t.Fatal("the stream of a paired device ended")
	case <-time.After(eventFallbackInterval + eventFallbackInterval/2):
	}
}

// Pairing for one listener must not take over the sessions of the previous one.
func TestPairingForgetsThePreviousListener(t *testing.T) {
	ls := newListenerServer(t, Config{WebRemote: true})
	ls.EnablePairing()
	ls.injectSession("old", time.Now().Add(time.Hour))
	code := ls.PairingCode()
	ls.uid.Store("43")
	if w := ask(ls.Server, "POST", "/pair", lanPeer, nil, `{"code":"`+code+`"}`); w.Code == http.StatusOK {
		t.Fatal("the previous owner's code crossed listeners")
	}
	code = ls.EnablePairing()
	var paired struct{ Token string }
	if w := ask(ls.Server, "POST", "/pair", lanPeer, nil, `{"code":"`+code+`"}`); w.Code != http.StatusOK {
		t.Fatalf("pair = %d", w.Code)
	} else if err := json.Unmarshal(w.Body.Bytes(), &paired); err != nil {
		t.Fatal(err)
	}
	if w := ask(ls.Server, "GET", "/status", lanPeer, map[string]string{"X-OpenDeezer-Session": paired.Token}, ""); w.Code != http.StatusOK {
		t.Fatalf("the session just paired: %d, want 200", w.Code)
	}
	if w := ask(ls.Server, "GET", "/status", lanPeer, map[string]string{"X-OpenDeezer-Session": "old"}, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("a session of the previous listener: %d, want 401", w.Code)
	}
}

// Registration and revocation share the pairing lock. A lookup either sees
// the revoked token or receives a channel closed before RevokeSession returns.
func TestRevocationWhileOpeningStreams(t *testing.T) {
	ls := newListenerServer(t, Config{WebRemote: true})
	for range 64 {
		ls.injectSession("pending", time.Now().Add(time.Hour))
		first := ls.watchSession("pending")
		if first == nil {
			t.Fatal("grant missing")
		}
		done := make(chan (<-chan struct{}), 4)
		for range cap(done) {
			go func() { done <- ls.watchSession("pending") }()
		}
		ls.RevokeSession("pending")
		for range cap(done) {
			ch := <-done
			if ch == nil {
				continue
			}
			if ch != first {
				t.Fatal("second stream registry for the same player grant")
			}
			select {
			case <-ch:
			default:
				t.Fatal("an attaching stream survived revocation")
			}
		}
		if ls.watchSession("pending") != nil {
			t.Fatal("revoked session still admitted")
		}
	}
}
