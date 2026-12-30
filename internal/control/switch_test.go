package control

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// switchServer plays for the listener 42 until change is called, which is what an app
// does on a profile switch: the pairings end, then 43 listens. Every snapshot names who
// listens.
type switchServer struct {
	*listenerServer
	handler http.Handler
	during  func() // runs once inside the next read or command
	acted   []string
}

func newSwitchServer(t *testing.T, cfg Config) *switchServer {
	t.Helper()
	ls := &listenerServer{}
	ls.uid.Store("42")
	sw := &switchServer{listenerServer: ls}
	snapshot := func() State {
		if sw.during != nil {
			sw.during()
			sw.during = nil
		}
		return State{Track: &Track{ID: "of-" + ls.uid.Load().(string)}}
	}
	act := func(what string) { sw.acted = append(sw.acted, what+" for "+ls.uid.Load().(string)) }
	ls.Server = New(cfg, snapshot, func() Account { return Account{UserID: ls.uid.Load().(string)} }, Commands{
		Next:         func() { act("next") },
		PlayTrack:    func(id string) { act("track " + id) },
		SetQueue:     func(string, int) error { act("queue"); return nil },
		QueueJump:    func(int) error { return errors.New("out of range") },
		PlayPlaylist: func(id string) { act("playlist " + id) },
		HistoryRecent: func(int) (json.RawMessage, error) {
			return json.RawMessage(`["` + snapshot().Track.ID + `"]`), nil
		},
	}, nil)
	ls.SetEQ(&EQ{State: func() EQState { return EQState{Preset: snapshot().Track.ID} }})
	var err error
	if sw.handler, err = ls.handler(); err != nil {
		t.Fatal(err)
	}
	ls.EnablePairing() // notes the listener the sessions are for
	ls.injectSession("tok", time.Now().Add(time.Hour))
	return sw
}

func (sw *switchServer) change() {
	sw.RevokeGrants()
	sw.uid.Store("43")
}

func (sw *switchServer) ask(method, path string, body io.Reader, header, value string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, body)
	r.Host = "127.0.0.1"
	r.Header.Set(header, value)
	w := httptest.NewRecorder()
	sw.handler.ServeHTTP(w, r)
	return w
}

var switchRequests = []struct{ method, path string }{
	{"GET", "/status"}, {"GET", "/history/recent"}, {"GET", "/eq"},
	{"POST", "/next"}, {"POST", "/volume?v=1"}, {"POST", "/seek?ms=1"}, {"POST", "/sleep?minutes=1"},
	{"POST", "/play/track?id=7"}, {"POST", "/play/link?url=https://www.deezer.com/track/7"},
}

// The listener changes while a request that was let in is being answered. What it read
// is the next listener's, and does not leave.
func TestAnswerAcrossASwitch(t *testing.T) {
	for _, as := range []struct {
		name, header, value string
		cfg                 Config
	}{
		{"paired", "X-OpenDeezer-Session", "tok", Config{WebRemote: true}},
		{"same account", "X-OpenDeezer-Account", "42", Config{SameAccountOnly: true}},
	} {
		for _, req := range switchRequests {
			sw := newSwitchServer(t, as.cfg)
			if w := sw.ask(req.method, req.path, nil, as.header, as.value); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "of-42") ||
				w.Header().Get("Content-Type") != "application/json" {
				t.Fatalf("%s, %s before the switch: %d %v %s", as.name, req.path, w.Code, w.Header(), w.Body)
			}
			sw.during = sw.change
			if w := sw.ask(req.method, req.path, nil, as.header, as.value); w.Code != http.StatusUnauthorized || strings.Contains(w.Body.String(), "of-4") {
				t.Errorf("%s, %s across the switch: %d %s", as.name, req.path, w.Code, w.Body)
			}
			if sw.during != nil {
				t.Errorf("%s, %s: the listener did not change", as.name, req.path)
			}
		}
	}
	// A token belongs to this device and not to a listener.
	sw := newSwitchServer(t, Config{Token: "T"})
	sw.during = sw.change
	if w := sw.ask("GET", "/status", nil, "X-OpenDeezer-Token", "T"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "of-43") {
		t.Errorf("with a token: %d %s", w.Code, w.Body)
	}
	// An error keeps its status and its text.
	if w := sw.ask("POST", "/queue/jump?i=9", nil, "X-OpenDeezer-Token", "T"); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "out of range") {
		t.Errorf("a refused command: %d %s", w.Code, w.Body)
	}
}

// slowBody hands over its text only after wait has run.
type slowBody struct {
	io.Reader
	once sync.Once
	wait func()
}

func (b *slowBody) Read(p []byte) (int, error) {
	b.once.Do(b.wait)
	return b.Reader.Read(p)
}

// A command takes a while to arrive, or to be looked up, and is for nobody by then.
func TestCommandArrivesAfterASwitch(t *testing.T) {
	const queue = `{"tracks":[{"id":"7"}],"index":0}`
	sw := newSwitchServer(t, Config{WebRemote: true})
	if w := sw.ask("POST", "/queue/set", strings.NewReader(queue), "X-OpenDeezer-Session", "tok"); w.Code != http.StatusOK || len(sw.acted) != 1 {
		t.Fatalf("before the switch: %d %s, %v", w.Code, w.Body, sw.acted)
	}
	w := sw.ask("POST", "/queue/set", &slowBody{Reader: strings.NewReader(queue), wait: sw.change}, "X-OpenDeezer-Session", "tok")
	if w.Code != http.StatusUnauthorized || len(sw.acted) != 1 {
		t.Errorf("a queue: %d %s, %v", w.Code, w.Body, sw.acted)
	}

	sw = newSwitchServer(t, Config{WebRemote: true})
	sw.cmds.Sender = func(string) { sw.change() }
	w = sw.ask("POST", "/play/link?url=https://www.deezer.com/playlist/7", nil, "X-OpenDeezer-Session", "tok")
	if w.Code != http.StatusUnauthorized || len(sw.acted) != 0 {
		t.Errorf("a link: %d %s, %v", w.Code, w.Body, sw.acted)
	}
}
