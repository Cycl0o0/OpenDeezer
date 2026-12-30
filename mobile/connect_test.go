package odmobile

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/audio"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/control"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
)

// fakeDevice is a Connect device playing track 50. It notes the commands it gets,
// and can be made to answer one path only once told to.
type fakeDevice struct {
	addr string
	mu   sync.Mutex
	got  []string
	slow map[string]*heldTrack
	gone chan struct{} // closed when the test ends, so that a failed one doesn't hang
}

func newFakeDevice(t *testing.T) *fakeDevice {
	t.Helper()
	d := &fakeDevice{slow: map[string]*heldTrack{}, gone: make(chan struct{})}
	srv := httptest.NewServer(d)
	t.Cleanup(func() { close(d.gone); srv.Close() })
	d.addr = strings.TrimPrefix(srv.URL, "http://")
	return d
}

func (d *fakeDevice) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	if r.Method == http.MethodPost {
		d.got = append(d.got, r.URL.Path)
	}
	h := d.slow[r.URL.Path]
	delete(d.slow, r.URL.Path)
	d.mu.Unlock()
	if h != nil {
		close(h.asked)
		select {
		case <-h.release:
		case <-d.gone:
		}
	}
	_ = json.NewEncoder(w).Encode(control.State{
		State: "playing", PositionMS: 1000, DurationMS: 200000, Track: &control.Track{ID: "50"},
	})
}

// hold makes the next request for path wait; see slowDeezer.hold.
func (d *fakeDevice) hold(path string) *heldTrack {
	h := &heldTrack{asked: make(chan struct{}), release: make(chan struct{})}
	d.mu.Lock()
	d.slow[path] = h
	d.mu.Unlock()
	return h
}

func (d *fakeDevice) asked(path string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Contains(d.got, path)
}

// count returns how many commands the device got.
func (d *fakeDevice) count() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.got)
}

// useListener logs the engine in as the account 100, with two tracks in the queue.
func useListener(t *testing.T) *deezer.Client {
	t.Helper()
	config.SetBaseDir(filepath.Join(t.TempDir(), "opendeezer"))
	c := fakeMobileClient(t, "100")
	mu.Lock()
	oldC := client
	client = c
	mu.Unlock()
	t.Cleanup(func() {
		detachRemote()
		setClient(oldC)
		resetEngineQueue()
		setCurrentTrack(deezer.Track{})
		config.SetBaseDir("")
	})
	queueMu.Lock()
	engineQ.Set(tracks("1", "2"), 1)
	queueMu.Unlock()
	setCurrentTrack(deezer.Track{ID: "2"})
	return c
}

// TestListenerChangeReleasesTheDevice: the next listener must neither see nor drive
// the Connect device of the previous one, and that device must stop.
func TestListenerChangeReleasesTheDevice(t *testing.T) {
	for name, change := range map[string]func() error{
		"another profile": func() error { _, err := switchProfile("101"); return err },
		"another account": func() error { adoptClient(fakeMobileClient(t, "200")); return nil },
	} {
		t.Run(name, func(t *testing.T) {
			c, dev := useListener(t), newFakeDevice(t)
			before := session.OwnerOf(c)
			if !ConnectDevice(dev.addr) || currentTrackID() != "50" {
				t.Fatalf("not connected: current = %q", currentTrackID())
			}
			old := routedRemote()

			stop := dev.hold("/stop") // the device is slow to answer
			if err := wait(t, run(change)); err != nil {
				t.Fatal(err)
			}
			stop.waitAsked(t)
			close(stop.release)

			// A reply to a request the previous listener made.
			applyRemoteState(old, control.State{State: "playing", Track: &control.Track{ID: "51"}}, true)

			if routedRemote() != nil || remoteSnapshot().State != "" || currentTrackID() != "" {
				t.Fatalf("still on the device: state = %q, current = %q", remoteSnapshot().State, currentTrackID())
			}
			_ = PlayTrack("3", 1000) // resolves to nothing here; what matters is where it goes
			if dev.asked("/play/track") {
				t.Fatal("the next listener's play went to the previous one's device")
			}
			if s := session.Load(before); s == nil || len(s.Tracks) != 2 || s.Current().ID != "2" {
				t.Fatalf("the previous listener's session is lost: %+v", s)
			}
			if s := session.Load(session.OwnerOf(curClient())); s != nil {
				t.Fatalf("the next listener has a session: %+v", s)
			}
		})
	}
}

func TestRefusedProfileKeepsTheDevice(t *testing.T) {
	useListener(t)
	dev := newFakeDevice(t)
	if !ConnectDevice(dev.addr) {
		t.Fatal("not connected")
	}
	rc := routedRemote()
	if _, err := switchProfile(refusedProfile); err == nil {
		t.Fatal("the switch should have failed")
	}
	if routedRemote() != rc || currentTrackID() != "50" || dev.asked("/stop") {
		t.Fatal("a refused switch must leave the device playing")
	}
}

// TestConnectIsDroppedWhenTheListenerChanged: the device answers only after the
// profile was switched. It was picked by the previous listener.
func TestConnectIsDroppedWhenTheListenerChanged(t *testing.T) {
	useListener(t)
	dev := newFakeDevice(t)
	h := dev.hold("/status")
	connected := make(chan bool, 1)
	go func() { connected <- ConnectDevice(dev.addr) }()
	h.waitAsked(t)
	if _, err := switchProfile("101"); err != nil {
		t.Fatal(err)
	}
	close(h.release)
	if <-connected || routedRemote() != nil || currentTrackID() != "" {
		t.Fatalf("connected for the next listener: current = %q", currentTrackID())
	}
}

// TestDroppedConnectLeavesTheNextListenerAlone: the same, but the next listener has
// already started a queue. The connect that is dropped must neither cancel what they
// are asking for nor keep their queue from moving on.
func TestDroppedConnectLeavesTheNextListenerAlone(t *testing.T) {
	d, log := useSlowEngine(t)
	dev := newFakeDevice(t)
	status := dev.hold("/status")
	connected := make(chan bool, 1)
	go func() { connected <- ConnectDevice(dev.addr) }()
	status.waitAsked(t)

	next := deezer.New("arl-next")
	next.SetTransport(d)
	if err := next.Login(); err != nil {
		t.Fatal(err)
	}
	replaceListener(func() { setClient(next) })
	if err := engineLoadAndPlay(guard.Begin(), next, curPlayer(), tracks("1", "2"), 0); err != nil {
		t.Fatal(err)
	}
	pick := d.hold("7")
	done := run(func() error { return playNow("7") })
	pick.waitAsked(t)
	close(status.release)
	if <-connected {
		t.Fatal("connected for the next listener")
	}
	close(pick.release)
	if err := wait(t, done); err != nil {
		t.Fatalf("the dropped connect cancelled a play: %v", err)
	}
	log.want(t, "1", "7")

	before := FinishedCount()
	onFinish(audio.Finish{PlayedMS: 1000})
	if FinishedCount() != before+1 {
		t.Fatal("the end of the track no longer counts: the queue would not move on")
	}
}

func TestMovingToAnotherDeviceStopsTheFirst(t *testing.T) {
	useListener(t)
	a, b := newFakeDevice(t), newFakeDevice(t)
	stop := a.hold("/stop")
	if !ConnectDevice(a.addr) || !ConnectDevice(b.addr) {
		t.Fatal("not connected")
	}
	stop.waitAsked(t)
	close(stop.release)
	if !ConnectDevice(b.addr) { // picking the same device again
		t.Fatal("not connected")
	}
	time.Sleep(50 * time.Millisecond)
	if b.asked("/stop") {
		t.Fatal("picking the connected device again stopped it")
	}
}

// TestLateReplyOfAnotherDevice: a reply from A arrives when B is connected. It would
// show A's state, and count as the end of B's track.
func TestLateReplyOfAnotherDevice(t *testing.T) {
	useListener(t)
	a, b := newFakeDevice(t), newFakeDevice(t)
	if !ConnectDevice(a.addr) {
		t.Fatal("not connected")
	}
	rcA := routedRemote()
	if !ConnectDevice(b.addr) {
		t.Fatal("not connected")
	}
	setRemoteState(routedRemote(), control.State{State: "playing", PositionMS: 199000, DurationMS: 200000})
	mu.Lock()
	before := finished
	mu.Unlock()
	setRemoteState(rcA, control.State{State: "stopped"})
	mu.Lock()
	after := finished
	mu.Unlock()
	if after != before || remoteSnapshot().State != "playing" {
		t.Fatalf("A's reply was taken for B's: finished %d -> %d, state = %q", before, after, remoteSnapshot().State)
	}
}

// The control server outlives a profile switch here (the desktop rebuilds it), so
// the event streams of the previous listener's controllers must be ended.
func TestProfileSwitchEndsEventStreams(t *testing.T) {
	useListener(t)
	t.Setenv("HOME", t.TempDir()) // a token in ~/.config/opendeezer would be used too
	t.Cleanup(resetControlGlobals)
	srv := mobileStartServer("127.0.0.1:0")
	if srv == nil {
		t.Fatal("no control server")
	}
	req, err := http.NewRequest(http.MethodGet, "http://"+srv.Addr()+"/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-OpenDeezer-Account", "100")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("GET /events = %d %s", resp.StatusCode, b)
	}
	if _, err := switchProfile("101"); err != nil {
		t.Fatal(err)
	}
	if err := wait(t, run(func() error { _, err := io.Copy(io.Discard, resp.Body); return err })); err != nil {
		t.Fatal(err)
	}
}

// TestTheDeviceThatDrivesUsIsReleased: music goes from this device to another, and
// someone there picks this one to bring it back. Handing its commands back to it
// would go on until the requests time out.
func TestTheDeviceThatDrivesUsIsReleased(t *testing.T) {
	useListener(t)
	dev := newFakeDevice(t) // on 127.0.0.1, like the commands below
	srv := control.New(control.Config{Addr: "127.0.0.1:0"}, engineState, engineAccount, engineCommands(), nil)
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	theirs := control.NewClient("http://"+srv.Addr(), "", "")

	for name, command := range map[string]func() (control.State, error){
		"when it picks us": func() (control.State, error) { return theirs.SetRepeat("off") },
		"when it plays":    func() (control.State, error) { return theirs.PlayTrack("3") },
		"when it skips":    theirs.Next,
	} {
		t.Run(name, func(t *testing.T) {
			if !ConnectDevice(dev.addr) {
				t.Fatal("not connected")
			}
			before := dev.count()
			if releaseSender("192.0.2.9"); routedRemote() == nil {
				t.Fatal("a command from another machine released the device")
			}
			if _, err := theirs.Status(); err != nil || routedRemote() == nil {
				t.Fatalf("asking for our state released the device (err = %v)", err)
			}
			_, _ = command() // nothing can play here; what matters is where it goes
			if routedRemote() != nil {
				t.Fatal("still playing on the device that drives us")
			}
			if n := dev.count(); n != before {
				t.Fatalf("handed %d commands back to the device", n-before)
			}
		})
	}
}
