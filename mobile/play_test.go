package odmobile

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/audio"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/playguard"
)

// slowDeezer is a logged-in account whose tracks all resolve, except that the
// lookup of a held track waits until it is released.
type slowDeezer struct {
	mu   sync.Mutex
	held map[string]*heldTrack
}

type heldTrack struct{ asked, release chan struct{} }

// hold makes the next lookup of id wait. asked is closed once that lookup is under
// way; closing release lets it finish.
func (d *slowDeezer) hold(id string) *heldTrack {
	h := &heldTrack{asked: make(chan struct{}), release: make(chan struct{})}
	d.mu.Lock()
	d.held[id] = h
	d.mu.Unlock()
	return h
}

func (h *heldTrack) waitAsked(t *testing.T) {
	t.Helper()
	select {
	case <-h.asked:
	case <-time.After(5 * time.Second):
		t.Fatal("the track was never looked up")
	}
}

func (d *slowDeezer) RoundTrip(r *http.Request) (*http.Response, error) {
	var body []byte
	if r.Body != nil {
		body, _ = io.ReadAll(r.Body)
	}
	reply := `{"error":{},"results":{}}`
	switch q := r.URL.RawQuery; {
	case strings.Contains(q, "method=deezer.getUserData"):
		reply = `{"error":{},"results":{"checkForm":"tok","USER":{"USER_ID":"1","BLOG_NAME":"U","OPTIONS":{"license_token":"lic","web_hq":true,"mobile_hq":true}}}}`
	case strings.Contains(q, "method=song.getData"):
		var in struct {
			SngID json.Number `json:"sng_id"`
		}
		_ = json.Unmarshal(body, &in)
		id := in.SngID.String()
		d.mu.Lock()
		h := d.held[id]
		delete(d.held, id)
		d.mu.Unlock()
		if h != nil {
			close(h.asked)
			<-h.release
		}
		reply = `{"error":{},"results":{"SNG_ID":"` + id + `","TRACK_TOKEN":"tok-` + id + `","GAIN":"0"}}`
	case r.URL.Host == "media.deezer.com":
		reply = `{"data":[{"media":[{"format":"MP3_320","sources":[{"url":"http://127.0.0.1:1/audio"}]}]}]}`
	}
	h := make(http.Header)
	h.Set("Content-Type", "application/json")
	return &http.Response{StatusCode: 200, Status: "200 OK", Header: h, Body: io.NopCloser(strings.NewReader(reply))}, nil
}

// startLog is what a test's player was asked to start.
type startLog struct {
	mu  sync.Mutex
	ids []string
}

func (l *startLog) want(t *testing.T, ids ...string) {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.ids) == 0 && len(ids) == 0 {
		return
	}
	if !reflect.DeepEqual(l.ids, ids) {
		t.Fatalf("started %v, want %v", l.ids, ids)
	}
}

// useSlowEngine gives the engine an account with slow lookups and a player without
// an audio device, which only notes what it was asked to start.
func useSlowEngine(t *testing.T) (*slowDeezer, *startLog) {
	t.Helper()
	resetEngineQueue()
	d := &slowDeezer{held: map[string]*heldTrack{}}
	c := deezer.New("arl-slow")
	c.SetTransport(d)
	if err := c.Login(); err != nil {
		t.Fatal(err)
	}
	log := &startLog{}
	mu.Lock()
	oldC, oldP := client, player
	client, player = c, new(audio.Player)
	mu.Unlock()
	oldGuard, oldPlay := guard, playStream
	guard = playguard.New()
	playStream = func(_ *audio.Player, plan *deezer.StreamPlan, _ int64) error {
		log.mu.Lock()
		log.ids = append(log.ids, plan.TrackID)
		log.mu.Unlock()
		return nil
	}
	t.Cleanup(func() {
		mu.Lock()
		client, player = oldC, oldP
		mu.Unlock()
		guard, playStream = oldGuard, oldPlay
		clearPreloadedTrack()
		setCurrentTrack(deezer.Track{})
		resetEngineQueue()
	})
	return d, log
}

func run(fn func() error) <-chan error {
	done := make(chan error, 1)
	go func() { done <- fn() }()
	return done
}

func wait(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("timed out")
		return nil
	}
}

// playNow is Play, reporting why it failed.
func playNow(id string) error {
	req := beginPlay()
	defer req.End()
	return playTrack(req, id, 1000)
}

// mirrorQueue is what the apps do after every change to their own queue.
func mirrorQueue(t *testing.T, index int, ids ...string) {
	t.Helper()
	if err := SetQueueJSON(queueWire(ids...)); err != nil {
		t.Fatal(err)
	}
	SetQueueIndex(index)
}

func queueWire(ids ...string) string {
	ts := make([]map[string]any, len(ids))
	for i, id := range ids {
		ts[i] = map[string]any{"id": id}
	}
	js, _ := json.Marshal(ts)
	return string(js)
}

// setQueue is what a remote controller does.
func setQueue(t *testing.T, index int, ids ...string) {
	t.Helper()
	if err := engineCommands().SetQueue(queueWire(ids...), index); err != nil {
		t.Fatal(err)
	}
}

func tracks(ids ...string) []deezer.Track {
	ts := make([]deezer.Track, len(ids))
	for i, id := range ids {
		ts[i] = deezer.Track{ID: id, DurationMS: 200000}
	}
	return ts
}

// TestLatePlayIsDropped: track 1 is asked for and resolves only after something
// else happened. It must not start, and the caller must not see a failure.
func TestLatePlayIsDropped(t *testing.T) {
	for _, tc := range []struct {
		name  string
		event func(t *testing.T)
		want  []string // what was started in the end
	}{
		{"a newer play", func(t *testing.T) {
			if err := playNow("2"); err != nil {
				t.Fatal(err)
			}
		}, []string{"2"}},
		{"Stop", func(*testing.T) { stopPlayback() }, nil},
		{"Stop from a controller", func(*testing.T) { engineCommands().Stop() }, nil},
		{"a change of listener", func(*testing.T) { replaceListener(func() {}) }, nil},
		{"a controller's queue without it", func(t *testing.T) { setQueue(t, 0, "8", "9") }, nil},
		{"a controller's queue with it", func(t *testing.T) { setQueue(t, 0, "1", "9") }, []string{"1"}},
		// The apps mirror their queue while the play resolves, on another thread.
		{"the app mirroring its queue", func(t *testing.T) { mirrorQueue(t, 1, "8", "9") }, []string{"1"}},
		{"a controller queueing a track", func(*testing.T) { engineQueueInsert(deezer.Track{ID: "9"}, true) }, []string{"1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, log := useSlowEngine(t)
			h := d.hold("1")
			done := run(func() error { return playNow("1") })
			h.waitAsked(t)
			tc.event(t)
			close(h.release)
			if err := wait(t, done); !started(err) {
				t.Errorf("the dropped play reports a failure: %v", err)
			}
			log.want(t, tc.want...)
			cur := ""
			if len(tc.want) > 0 {
				cur = tc.want[len(tc.want)-1]
			}
			if got := currentTrack().ID; got != cur {
				t.Errorf("current track = %q, want %q", got, cur)
			}
		})
	}
}

// TestPlayTrackResults: a superseded play is told apart from a failed one, and
// Play, which only says yes or no, doesn't call it a failure.
func TestPlayTrackResults(t *testing.T) {
	d, _ := useSlowEngine(t)
	if got := PlayTrack("1", 1000); got != PlayStarted {
		t.Fatalf("PlayTrack = %d, want PlayStarted", got)
	}
	h := d.hold("2")
	got := make(chan int, 1)
	go func() { got <- PlayTrack("2", 1000) }()
	h.waitAsked(t)
	Stop()
	close(h.release)
	if r := <-got; r != PlaySuperseded {
		t.Fatalf("PlayTrack replaced by Stop = %d, want PlaySuperseded", r)
	}
	h = d.hold("3")
	played := make(chan bool, 1)
	go func() { played <- Play("3", 1000) }()
	h.waitAsked(t)
	Stop()
	close(h.release)
	if !<-played {
		t.Fatal("Play replaced by Stop reports a failure")
	}
	setClient(nil)
	if r := PlayTrack("1", 1000); r != PlayFailed || Play("1", 1000) {
		t.Fatalf("PlayTrack without a login = %d, want PlayFailed", r)
	}
}

// TestLateListIsDropped: an album whose track list loads slowly must neither play
// nor replace the queue once the user has moved on.
func TestLateListIsDropped(t *testing.T) {
	_, log := useSlowEngine(t)
	setQueue(t, 0, "5", "6")
	fetching, release := make(chan struct{}), make(chan struct{})
	done := run(func() error {
		return enginePlayFetched(listenerStays(), "album", func() ([]deezer.Track, error) {
			close(fetching)
			<-release
			return tracks("1", "2"), nil
		})
	})
	<-fetching
	stopPlayback()
	close(release)
	if err := wait(t, done); err != nil {
		t.Errorf("the dropped album reports a failure: %v", err)
	}
	log.want(t)
	queueMu.Lock()
	cur, _ := engineQ.Current()
	queueMu.Unlock()
	if cur.ID != "5" {
		t.Errorf("the dropped album replaced the queue: at %q", cur.ID)
	}
}

// TestFinishDuringAPickIsIgnored: the old track ends while the user's pick is
// still resolving. The app must not see a finish and advance its queue: that newer
// play would cancel the pick.
func TestFinishDuringAPickIsIgnored(t *testing.T) {
	d, log := useSlowEngine(t)
	if err := engineLoadAndPlay(guard.Begin(), curClient(), curPlayer(), tracks("1", "2"), 0); err != nil {
		t.Fatal(err)
	}
	before := FinishedCount()
	h := d.hold("7")
	done := run(func() error { return playNow("7") })
	h.waitAsked(t)
	onFinish(audio.Finish{PlayedMS: 1000})
	close(h.release)
	if err := wait(t, done); err != nil {
		t.Fatalf("the pick was cancelled: %v", err)
	}
	log.want(t, "1", "7")
	if after := FinishedCount(); after != before || QueueIndex() != 0 {
		t.Errorf("the finish moved a queue on: counter %d -> %d, cursor %d", before, after, QueueIndex())
	}
	// Once the pick plays, its own end counts again.
	onFinish(audio.Finish{PlayedMS: 1000})
	if after := FinishedCount(); after != before+1 {
		t.Errorf("the end of the pick: counter %d -> %d, want +1", before, after)
	}
}

// TestLatePreload: B is being preloaded as the track after A when the queue
// changes. It is armed only if B still comes next.
func TestLatePreload(t *testing.T) {
	for _, tc := range []struct {
		name  string
		edit  func(t *testing.T)
		armed bool
	}{
		{"nothing changed", func(*testing.T) {}, true},
		{"another track queued next", func(*testing.T) { QueueInsertNext(`{"id":"3"}`) }, false},
		{"a track queued at the end", func(*testing.T) { engineQueueInsert(deezer.Track{ID: "3"}, false) }, true},
		{"it was removed", func(*testing.T) { QueueRemove(1) }, false},
		{"shuffle on", func(*testing.T) { engineSetShuffle(true) }, false},
		{"repeat one", func(*testing.T) { engineSetRepeat("one") }, false},
		// The apps send a mode change and the preload it calls for side by side.
		{"repeat all", func(*testing.T) { engineSetRepeat("all") }, true},
		{"the app mirrored the same queue", func(t *testing.T) { mirrorQueue(t, 0, "1", "2") }, true},
		{"the app mirrored another queue", func(t *testing.T) { mirrorQueue(t, 0, "1", "3", "2") }, false},
		{"Stop", func(*testing.T) { stopPlayback() }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, _ := useSlowEngine(t)
			if err := engineLoadAndPlay(guard.Begin(), curClient(), curPlayer(), tracks("1", "2"), 0); err != nil {
				t.Fatal(err)
			}
			h := d.hold("2")
			done := run(func() error { return preload(guard.BeginNext(), curClient(), curPlayer(), "2") })
			h.waitAsked(t)
			tc.edit(t)
			close(h.release)
			err := wait(t, done)
			got, armed := takePreloadedTrack()
			if armed != tc.armed || (err == nil) != tc.armed || (armed && got.ID != "2") {
				t.Fatalf("armed = %v (%q), err = %v, want armed = %v", armed, got.ID, err, tc.armed)
			}
		})
	}
}

// TestMirroredQueueJudgesArmedPreload: SetQueueJSON + SetQueueIndex used to leave
// an armed preload alone whatever the new queue said.
func TestMirroredQueueJudgesArmedPreload(t *testing.T) {
	for _, tc := range []struct {
		name  string
		queue []string
		index int
		armed bool
	}{
		{"still next", []string{"0", "1", "2"}, 1, true},
		{"moved away", []string{"1", "3", "2"}, 0, false},
		{"queue cleared", nil, 0, false},
		{"unrelated queue", []string{"8", "9"}, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useSlowEngine(t)
			if err := engineLoadAndPlay(guard.Begin(), curClient(), curPlayer(), tracks("1", "2"), 0); err != nil {
				t.Fatal(err)
			}
			if err := preload(guard.BeginNext(), curClient(), curPlayer(), "2"); err != nil {
				t.Fatal(err)
			}
			mirrorQueue(t, tc.index, tc.queue...)
			if _, armed := takePreloadedTrack(); armed != tc.armed {
				t.Fatalf("armed = %v, want %v", armed, tc.armed)
			}
		})
	}
}

// TestPromoteFollowsTheAudio: the queue was reordered at the very moment the
// player swapped B in. The cursor goes to B, not to the row after the old one.
func TestPromoteFollowsTheAudio(t *testing.T) {
	useSlowEngine(t)
	if err := engineLoadAndPlay(guard.Begin(), curClient(), curPlayer(), tracks("1", "3", "2"), 0); err != nil {
		t.Fatal(err)
	}
	setPreloadedTrack(deezer.Track{ID: "2"})
	advanceNowPlayingOnGaplessPromote()
	if got, i := currentTrack().ID, QueueIndex(); got != "2" || i != 2 {
		t.Fatalf("now playing %q at row %d, want 2 at row 2", got, i)
	}
}

// TestQuickNextNext: two Next commands in a row move two rows, and the track that
// starts is the one under the cursor.
func TestQuickNextNext(t *testing.T) {
	d, log := useSlowEngine(t)
	if err := engineLoadAndPlay(guard.Begin(), curClient(), curPlayer(), tracks("1", "2", "3"), 0); err != nil {
		t.Fatal(err)
	}
	h := d.hold("2")
	done := run(func() error { engineNext(); return nil })
	h.waitAsked(t)
	engineNext()
	close(h.release)
	_ = wait(t, done)
	log.want(t, "1", "3")
	if i := QueueIndex(); i != 2 || currentTrack().ID != "3" {
		t.Fatalf("cursor at row %d, now playing %q, want row 2 and track 3", i, currentTrack().ID)
	}
	// Nothing after 3: a further Next must leave it alone.
	engineNext()
	log.want(t, "1", "3")
}

// TestControllerHearsAboutFailedPlays: what a controller asks for either plays, was
// replaced by something newer, or is reported as failed.
func TestControllerHearsAboutFailedPlays(t *testing.T) {
	d, log := useSlowEngine(t)
	cmds := engineCommands()
	if err := cmds.StartTrack("1"); err != nil {
		t.Fatalf("a track that plays: %v", err)
	}
	if err := cmds.StartPlaylist("5"); err == nil {
		t.Error("an empty playlist was reported as playing")
	}
	h := d.hold("2")
	done := run(func() error { return cmds.StartTrack("2") })
	h.waitAsked(t)
	cmds.Stop()
	close(h.release)
	if err := wait(t, done); err != nil {
		t.Errorf("a track replaced by a Stop is reported as failed: %v", err)
	}
	playStream = func(*audio.Player, *deezer.StreamPlan, int64) error { return errors.New("no audio device") }
	if err := cmds.StartTrack("3"); err == nil {
		t.Error("a track that did not start was reported as playing")
	}
	setClient(nil)
	for name, start := range map[string]func(string) error{"track": cmds.StartTrack, "playlist": cmds.StartPlaylist} {
		if start("1") == nil {
			t.Errorf("%s: playing while logged out was reported as a success", name)
		}
	}
	log.want(t, "1")
}

// TestControllersPlayGoesToTheRoutedDevice: this device is itself a controller. The
// music must not start here, over that of the device it controls.
func TestControllersPlayGoesToTheRoutedDevice(t *testing.T) {
	_, log := useSlowEngine(t)
	dev := newFakeDevice(t)
	ConnectDevice(dev.addr)
	t.Cleanup(func() { detachRemote() })
	cmds := engineCommands()
	if err := errors.Join(cmds.StartTrack("1"), cmds.StartPlaylist("5")); err != nil {
		t.Fatal(err)
	}
	if !dev.asked("/play/track") || !dev.asked("/play/playlist") {
		t.Fatal("the device was not asked to play")
	}
	log.want(t)
}
