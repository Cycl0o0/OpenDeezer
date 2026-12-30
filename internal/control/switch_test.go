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
	cmds := allCommands(func(what string) { sw.acted = append(sw.acted, what+" for "+ls.uid.Load().(string)) })
	cmds.HistoryRecent = func(int) (json.RawMessage, error) {
		return json.RawMessage(`["` + snapshot().Track.ID + `"]`), nil
	}
	ls.Server = New(cfg, snapshot, func() Account { return Account{UserID: ls.uid.Load().(string)} }, cmds, nil)
	ls.SetEQ(&EQ{State: func() EQState { return EQState{Preset: snapshot().Track.ID} }})
	var err error
	if sw.handler, err = ls.handler(); err != nil {
		t.Fatal(err)
	}
	ls.EnablePairing() // notes the listener the sessions are for
	ls.injectSession("tok", time.Now().Add(time.Hour))
	return sw
}

// allCommands has everything a phone can ask for, and act hears of it. Row 9 does not exist.
func allCommands(act func(what string)) Commands {
	text := func(what string) func(string) { return func(id string) { act(what + " " + id) } }
	try := func(what string) func(string) error {
		return func(id string) error { act(what + " " + id); return nil }
	}
	return Commands{
		PlayPause:   func() { act("playpause") },
		Next:        func() { act("next") },
		Prev:        func() { act("prev") },
		Stop:        func() { act("stop") },
		Restart:     func() { act("restart") },
		CycleRepeat: func() { act("cycle repeat") }, SetRepeat: text("repeat"),
		ToggleShuffle: func() { act("toggle shuffle") }, SetShuffle: func(bool) { act("shuffle") },
		Seek:      func(int64) { act("seek") },
		SetVolume: func(float64) { act("volume") },
		PlayTrack: text("track"), PlayPlaylist: text("playlist"), PlayAlbum: try("album"),
		PlayMixTrack: try("mix of track"), PlayMixArtist: try("mix of artist"),
		SetQueue: func(string, int) error { act("queue"); return nil },
		QueueAdd: func(id string, _ bool) error { act("add " + id); return nil },
		QueueJump: func(i int) error {
			if i == 9 {
				return errors.New("out of range")
			}
			act("jump")
			return nil
		},
		QueueRemove:      func(int) error { act("remove"); return nil },
		QueueMove:        func(int, int) error { act("move"); return nil },
		SetSleepTimer:    func(int, bool) { act("sleep") },
		CancelSleepTimer: func() { act("no sleep") },
	}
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
	sw := newSwitchServer(t, Config{WebRemote: true})
	if w := sw.ask("POST", "/queue/set", strings.NewReader(queueOfOne), "X-OpenDeezer-Session", "tok"); w.Code != http.StatusOK || len(sw.acted) != 1 {
		t.Fatalf("before the switch: %d %s, %v", w.Code, w.Body, sw.acted)
	}
	w := sw.ask("POST", "/queue/set", &slowBody{Reader: strings.NewReader(queueOfOne), wait: sw.change}, "X-OpenDeezer-Session", "tok")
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

const queueOfOne = `{"tracks":[{"id":"7"}],"index":0}`

// phoneCommands are the requests that run a command, and what they run.
var phoneCommands = []struct{ path, act string }{
	{"/playpause", "playpause"}, {"/next", "next"}, {"/prev", "prev"}, {"/stop", "stop"}, {"/restart", "restart"},
	{"/repeat", "cycle repeat"}, {"/repeat?mode=all", "repeat all"}, {"/shuffle", "toggle shuffle"}, {"/shuffle?on=1", "shuffle"},
	{"/seek?ms=1", "seek"}, {"/volume?v=1", "volume"}, {"/sleep?minutes=1", "sleep"}, {"/sleep?cancel=1", "no sleep"},
	{"/play/track?id=7", "track 7"}, {"/play/playlist?id=7", "playlist 7"}, {"/play/album?id=7", "album 7"},
	{"/play/mix/track?id=7", "mix of track 7"}, {"/play/mix/artist?id=7", "mix of artist 7"},
	{"/play/link?url=https://www.deezer.com/track/7", "track 7"},
	{"/play/link?url=https://www.deezer.com/album/7", "album 7"},
	{"/play/link?url=https://www.deezer.com/playlist/7", "playlist 7"},
	{"/queue/set", "queue"}, {"/queue/add?id=7&next=1", "add 7"}, {"/queue/jump?i=0", "jump"},
	{"/queue/remove?i=0", "remove"}, {"/queue/move?from=0&to=1", "move"},
}

func (sw *switchServer) command(path string) *httptest.ResponseRecorder {
	return sw.ask("POST", path, strings.NewReader(queueOfOne), "X-OpenDeezer-Session", "tok")
}

// The listener changes while the server learns which device a command comes from. The
// command was let in before that, and does not run for the next listener.
func TestSenderAcrossASwitch(t *testing.T) {
	for _, c := range phoneCommands {
		sw := newSwitchServer(t, Config{WebRemote: true})
		senders := 0
		sw.cmds.Sender = func(string) { senders++ }
		if w := sw.command(c.path); w.Code != http.StatusOK || senders != 1 || len(sw.acted) != 1 || sw.acted[0] != c.act+" for 42" {
			t.Errorf("%s before the switch: %d %s, %v", c.path, w.Code, w.Body, sw.acted)
		}
		sw.acted = nil
		sw.cmds.Sender = func(string) { sw.change() }
		if w := sw.command(c.path); w.Code != http.StatusUnauthorized || len(sw.acted) != 0 {
			t.Errorf("%s across the switch: %d %s, %v", c.path, w.Code, w.Body, sw.acted)
		}
	}
}

// A host gives the server the commands of one listener. Every request runs those of the
// listener who let it in, and they are taken before the server looks at who that is.
func TestCommandsAreForOneListener(t *testing.T) {
	for _, c := range phoneCommands {
		sw := newSwitchServer(t, Config{WebRemote: true})
		switching := func() {}
		sw.cmds.ForListener = func() Commands {
			listener := sw.uid.Load().(string)
			cmds := allCommands(func(what string) { sw.acted = append(sw.acted, what+" of "+listener) })
			cmds.Sender = func(string) { sw.acted = append(sw.acted, "sender of "+listener) }
			switching()
			return cmds
		}
		want := "sender of 42, " + c.act + " of 42"
		if w := sw.command(c.path); w.Code != http.StatusOK || strings.Join(sw.acted, ", ") != want {
			t.Errorf("%s: %d %s, ran %v, want %s", c.path, w.Code, w.Body, sw.acted, want)
		}
		sw.acted = nil
		switching = sw.change
		if w := sw.command(c.path); w.Code != http.StatusUnauthorized || len(sw.acted) != 0 {
			t.Errorf("%s across the switch: %d %s, %v", c.path, w.Code, w.Body, sw.acted)
		}
	}
}
