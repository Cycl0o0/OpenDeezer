package odmobile

import (
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/control"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/controlhost"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/playguard"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/recent"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
)

// slowProfile holds back Deezer's answer that a session belongs to the profile id.
func slowProfile(t *testing.T, id string) *heldTrack {
	t.Helper()
	h := &heldTrack{asked: make(chan struct{}), release: make(chan struct{})}
	var once sync.Once
	hook := func(userID string) {
		if userID == id {
			once.Do(func() { close(h.asked); <-h.release })
		}
	}
	onUserData.Store(&hook)
	t.Cleanup(func() { onUserData.Store(nil) })
	return h
}

// whileSwitching switches to a Family profile and calls fn twice in the meantime: while
// Deezer has not answered, and when it has but the engine can't end the switch yet.
// Until then c must go on as the listener who is leaving.
func whileSwitching(t *testing.T, c *deezer.Client, id string, fn func()) {
	t.Helper()
	before := c.UserID()
	answer := slowProfile(t, id)
	done := run(func() error { _, err := switchProfile(id); return err })
	answer.waitAsked(t)
	fn()
	lifecycleMu.Lock() // holds up the end of the switch
	close(answer.release)
	func() {
		defer lifecycleMu.Unlock()
		for range 20 {
			if c.UserID() != before {
				t.Error("the client answers for the next listener while the queue is the last one's")
				break
			}
			time.Sleep(time.Millisecond)
		}
		fn()
	}()
	if err := wait(t, done); err != nil {
		t.Fatal(err)
	}
	if c.UserID() != id {
		t.Fatalf("the listener is %s, want %s", c.UserID(), id)
	}
}

// Two listeners, each with a saved queue of their own.
var (
	parentTracks = []deezer.Track{{ID: "1"}, {ID: "2"}}
	kidTracks    = []deezer.Track{{ID: "7"}, {ID: "8"}, {ID: "9"}}
)

func playing(ts []deezer.Track, index int) {
	queueMu.Lock()
	engineQ.Set(slices.Clone(ts), index)
	queueMu.Unlock()
	setCurrentTrack(ts[index])
}

// twoListeners logs the parent in, with a queue playing and another one saved for the
// kid, whom the parent can switch to.
func twoListeners(t *testing.T) (c *deezer.Client, parent, kid session.Owner) {
	t.Helper()
	config.SetBaseDir(filepath.Join(t.TempDir(), "opendeezer"))
	c = fakeMobileClient(t, "100")
	oldC := curClient()
	setClient(c)
	t.Cleanup(func() {
		setClient(oldC)
		resetEngineQueue()
		setCurrentTrack(deezer.Track{})
		config.SetBaseDir("")
	})
	bindHistoryOwner(c) // as a login does
	parent, kid = session.OwnerOf(c), session.FromIdentity("100", "101")
	if err := session.Save(kid, session.New(kidTracks, 2, 5000)); err != nil {
		t.Fatal(err)
	}
	playing(parentTracks, 1)
	return c, parent, kid
}

func wantSaved(t *testing.T, when string, owner session.Owner, ts []deezer.Track) {
	t.Helper()
	s := session.Load(owner)
	if s == nil {
		if ts != nil {
			t.Errorf("%s: the saved queue of %s is gone", when, owner.Key())
		}
		return
	}
	same := len(s.Tracks) == len(ts)
	for i := range ts {
		same = same && s.Tracks[i].ID == ts[i].ID
	}
	if !same {
		t.Errorf("%s: the saved queue of %s is now %+v", when, owner.Key(), s.Tracks)
	}
}

// Work with the saved queue that was asked for before a switch and runs after it changes
// nothing for the next listener. Until the switch ends, nobody else has a say.
func TestQueuedSessionWorkAcrossAProfileSwitch(t *testing.T) {
	c, parent, kid := twoListeners(t)
	refused := func(when string) {
		t.Helper()
		if clearSessionFor(parent.Key()) == nil {
			t.Errorf("%s: a session was cleared", when)
		}
		if err := resumeSessionFor(parent.Key()); err != errOtherListener {
			t.Errorf("%s: resume: %v", when, err)
		}
		wantSaved(t, when, parent, parentTracks)
		wantSaved(t, when, kid, kidTracks)
	}
	whileSwitching(t, c, "101", func() {
		if clearSessionFor(kid.Key()) == nil {
			t.Error("cleared for a listener who is not there yet")
		}
		if err := resumeSessionFor(kid.Key()); err != errOtherListener {
			t.Errorf("resumed for a listener who is not there yet: %v", err)
		}
		wantSaved(t, "during the switch", kid, kidTracks)
	})
	refused("after the switch")
	if clearSessionFor("") == nil {
		t.Error("cleared for nobody")
	}
	wantSaved(t, "for nobody", kid, kidTracks)

	if _, err := switchProfile(refusedProfile); err == nil {
		t.Fatal("the switch was not refused")
	}
	refused("after a refused switch")
	if err := clearSessionFor(kid.Key()); err != nil {
		t.Errorf("after a refused switch, the listener who stayed: %v", err)
	}
	wantSaved(t, "cleared", kid, nil)
	wantSaved(t, "cleared", parent, parentTracks)
}

// The app goes to the background, or quits, in the middle of a switch: the queue is
// saved for who listened to it. The next listener's own stays.
func TestSessionSavedDuringAProfileSwitch(t *testing.T) {
	c, parent, kid := twoListeners(t)
	whileSwitching(t, c, "101", func() {
		playing(parentTracks[:1], 0) // moved on since the switch began
		if err := saveSession(c); err != nil {
			t.Error(err)
		}
		wantSaved(t, "during the switch", parent, parentTracks[:1])
		wantSaved(t, "during the switch", kid, kidTracks)
	})
	if err := saveSession(c); err != nil { // nothing plays yet: nothing to save
		t.Fatal(err)
	}
	wantSaved(t, "after the switch", kid, kidTracks)
	playing(kidTracks[:2], 0)
	if err := saveSession(c); err != nil {
		t.Fatal(err)
	}
	wantSaved(t, "the kid listens", kid, kidTracks[:2])
	wantSaved(t, "the kid listens", parent, parentTracks[:1])

	if _, err := switchProfile(refusedProfile); err == nil {
		t.Fatal("the switch was not refused")
	}
	playing(kidTracks, 1)
	if err := saveSession(c); err != nil {
		t.Fatal(err)
	}
	wantSaved(t, "after a refused switch", kid, kidTracks)
	wantSaved(t, "after a refused switch", parent, parentTracks[:1])
}

// wantQueue checks what is in the engine queue.
func wantQueue(t *testing.T, when string, ts []deezer.Track) {
	t.Helper()
	queueMu.Lock()
	got := engineQ.Tracks()
	queueMu.Unlock()
	same := len(got) == len(ts)
	for i := range ts {
		same = same && got[i].ID == ts[i].ID
	}
	if !same {
		t.Errorf("%s: the queue is %+v", when, got)
	}
}

// A save for a listener who has left comes after the next one has started a queue.
func TestLateSaveAfterAnotherLogin(t *testing.T) {
	old, parent, kid := twoListeners(t)
	next := fakeMobileClient(t, "200")
	adoptClient(next)
	playing(kidTracks, 1)
	late := func(when string) {
		t.Helper()
		if err := saveSession(old); err != nil {
			t.Errorf("%s: %v", when, err)
		}
		wantSaved(t, when, parent, parentTracks)
		wantSaved(t, when, kid, kidTracks)
	}
	late("another account")
	wantSaved(t, "another account", session.OwnerOf(next), nil)
	if err := old.SwitchProfile("101"); err != nil {
		t.Fatal(err)
	}
	playing(parentTracks, 0)
	late("the old client has another profile")
	replaceListener(func() { setClient(nil) })
	playing(kidTracks[:1], 0)
	late("nobody is logged in")
}

// A device was picked, and answers only when somebody else is logged in and listens.
// The connect must not save their queue as the previous listener's.
func TestConnectAnsweredAfterAnotherLogin(t *testing.T) {
	_, parent, kid := twoListeners(t)
	pick := func() (*heldTrack, <-chan bool) {
		dev, connected := newFakeDevice(t), make(chan bool, 1)
		status := dev.hold("/status")
		go func() { connected <- ConnectDevice(dev.addr) }()
		status.waitAsked(t)
		return status, connected
	}

	status, connected := pick()
	if _, err := switchProfile("101"); err != nil {
		t.Fatal(err)
	}
	playing(kidTracks[:2], 0)
	close(status.release)
	if <-connected {
		t.Fatal("connected for another profile")
	}
	wantSaved(t, "another profile", parent, parentTracks)
	wantSaved(t, "another profile", kid, kidTracks[:2])

	status, connected = pick()
	adoptClient(fakeMobileClient(t, "200"))
	playing(parentTracks, 1)
	close(status.release)
	if <-connected {
		t.Fatal("connected for another account")
	}
	wantSaved(t, "another account", kid, kidTracks[:2])
	wantQueue(t, "another account", parentTracks)
}

// A second switch is asked for before the first has ended. Each must hand over from the
// listener the one before it left.
func TestTwoSwitchesAtOnce(t *testing.T) {
	for _, last := range []string{"102"} {
		t.Run(last, func(t *testing.T) {
			c, parent, kid := twoListeners(t)
			there := slowProfile(t, "101")
			first := run(func() error { _, err := switchProfile("101"); return err })
			there.waitAsked(t)
			second := run(func() error { _, err := switchProfile(last); return err })
			time.Sleep(10 * time.Millisecond) // it waits for the first one
			then := slowProfile(t, last)
			close(there.release)
			if err := wait(t, first); err != nil {
				t.Fatal(err)
			}
			then.waitAsked(t)
			if c.UserID() != "101" {
				t.Fatalf("the listener is %s after the first switch", c.UserID())
			}
			wantQueue(t, "after the first switch", nil)
			playing(kidTracks[:2], 1)
			if err := saveSession(nil); err != nil {
				t.Fatal(err)
			}
			wantSaved(t, "between the switches", parent, parentTracks)
			wantSaved(t, "between the switches", kid, kidTracks[:2])
			playing(kidTracks, 0)
			close(then.release)
			if err := wait(t, second); err != nil {
				t.Fatal(err)
			}
			if c.UserID() != last {
				t.Fatalf("the listener is %s after the second switch", c.UserID())
			}
			wantQueue(t, "after the second switch", nil)
			if err := saveSession(nil); err != nil {
				t.Fatal(err)
			}
			wantSaved(t, "after the second switch", parent, parentTracks)
			wantSaved(t, "after the second switch", kid, kidTracks)
			if id := config.LoadProfileID(); id != last {
				t.Errorf("the next launch opens %q", id)
			}
		})
	}
}

// The switch of an earlier login ends while the next login is itself switching.
func TestLateSwitchOfAnEarlierLogin(t *testing.T) {
	old, parent, kid := twoListeners(t)
	first := slowProfile(t, "101")
	late := run(func() error { _, err := switchProfile("101"); return err })
	first.waitAsked(t)

	next := fakeMobileClient(t, "200")
	adoptClient(next)
	owner, child := session.OwnerOf(next), session.FromIdentity("200", "201")
	playing(kidTracks, 1)
	second := slowProfile(t, "201")
	done := run(func() error { _, err := switchProfile("201"); return err })
	second.waitAsked(t)

	close(first.release)
	if err := wait(t, late); err == nil {
		t.Error("the switch of a client that was replaced succeeded")
	}
	if old.UserID() != "100" || next.UserID() != "200" {
		t.Errorf("the clients answer for %s and %s", old.UserID(), next.UserID())
	}
	wantQueue(t, "after the late switch", kidTracks)
	if err := saveSession(nil); err != nil {
		t.Fatal(err)
	}
	wantSaved(t, "after the late switch", owner, kidTracks)

	close(second.release)
	if err := wait(t, done); err != nil {
		t.Fatal(err)
	}
	wantQueue(t, "after both", nil)
	for _, w := range []struct {
		owner session.Owner
		ts    []deezer.Track
	}{{parent, parentTracks}, {kid, kidTracks}, {owner, kidTracks}, {child, nil}} {
		wantSaved(t, "after both", w.owner, w.ts)
	}
}

// A save that has to wait for a change of listener takes the queue and the listener as
// they are afterwards, not one of each.
func TestSaveWaitsForAChangeOfListener(t *testing.T) {
	_, parent, kid := twoListeners(t)
	next := fakeMobileClient(t, "200")
	held.Lock() // a change is under way
	saved := run(func() error { return saveSession(nil) })
	time.Sleep(20 * time.Millisecond)
	setClient(next)
	playing(kidTracks[:2], 0)
	held.Unlock()
	if err := wait(t, saved); err != nil {
		t.Fatal(err)
	}
	wantSaved(t, "the one who left", parent, nil)
	wantSaved(t, "the one who came", session.OwnerOf(next), kidTracks[:2])
	wantSaved(t, "somebody else", kid, kidTracks)
}

// Saves run all the time while two listeners take turns. Neither ever finds the other
// one's queue. Meant for the race detector too.
func TestSavesWhileListenersTakeTurns(t *testing.T) {
	c, parent, kid := twoListeners(t)
	stop, saved, looked := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(looked)
		for {
			select {
			case <-stop:
				return
			default:
			}
			held.Lock()
			owner := session.OwnerOf(curClient())
			queueMu.Lock()
			cur, ok := engineQ.Current()
			queueMu.Unlock()
			held.Unlock()
			if ok && (owner == kid) != (cur.ID >= "7") {
				t.Errorf("%s has track %s in the queue", owner.Key(), cur.ID)
				return
			}
		}
	}()
	go func() {
		defer close(saved)
		for {
			select {
			case <-stop:
				return
			default:
			}
			// Windows refuses to replace or read a file at the instant somebody else
			// replaces it. This test is about whose queue is saved, so it lets that pass.
			for _, of := range []*deezer.Client{c, nil} {
				if err := saveSession(of); err != nil && runtime.GOOS != "windows" {
					t.Error(err)
				}
			}
			for _, w := range []struct {
				owner session.Owner
				ids   string
			}{{parent, "12"}, {kid, "789"}} {
				s := session.Load(w.owner)
				if s == nil {
					if runtime.GOOS != "windows" {
						t.Errorf("%s has no saved queue", w.owner.Key())
						return
					}
					continue
				}
				for _, tr := range s.Tracks {
					if !strings.Contains(w.ids, tr.ID) {
						t.Errorf("%s was saved with track %s", w.owner.Key(), tr.ID)
						return
					}
				}
			}
		}
	}()
	for range 25 {
		for _, l := range []struct {
			id string
			ts []deezer.Track
		}{{"101", kidTracks}, {"100", parentTracks}} {
			if _, err := switchProfile(l.id); err != nil {
				t.Fatal(err)
			}
			playing(l.ts, 0)
			time.Sleep(time.Millisecond)
		}
	}
	close(stop)
	<-saved
	<-looked
}

// A remote paired with a listener is let go of before the client answers for the next one.
// A switch that is refused lets go of nobody.
func TestRemotesOfTheLastListenerGoFirst(t *testing.T) {
	c, _, _ := twoListeners(t)
	t.Cleanup(func() { hosts.Stop(controlhost.WebRemote) })
	paired := func() *control.Client {
		t.Helper()
		srv := control.New(control.Config{Addr: "127.0.0.1:0", WebRemote: true},
			func() control.State { return control.State{} }, nil, control.Commands{}, nil)
		if err := hosts.Start(controlhost.WebRemote, srv); err != nil {
			t.Fatal(err)
		}
		remote := control.NewClient("http://"+srv.Addr(), "", "")
		token, err := remote.Pair(srv.EnablePairing())
		if err != nil {
			t.Fatal(err)
		}
		remote.SetSession(token, nil)
		if _, err := remote.Status(); err != nil {
			t.Fatal(err)
		}
		return remote
	}

	remote := paired()
	if _, err := switchProfile(refusedProfile); err == nil {
		t.Fatal("the switch was not refused")
	}
	if _, err := remote.Status(); err != nil {
		t.Errorf("after a refused switch: %v", err)
	}
	for _, id := range []string{"101", "101"} { // the second time nobody else comes
		remote := paired()
		entered := false
		if err := c.SwitchProfileIn(id, func(root, profile string, enter func()) error {
			lifecycleMu.Lock()
			defer lifecycleMu.Unlock()
			enterProfile(c, session.FromIdentity(root, profile), func() {
				if _, err := remote.Status(); !errors.Is(err, control.ErrUnauthorized) {
					t.Errorf("the remote when the next listener enters: %v", err)
				}
				entered = true
				enter()
			})
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if !entered || c.UserID() != id {
			t.Fatalf("the listener is %s, want %s", c.UserID(), id)
		}
	}
}

func TestResumeStartsForItsListener(t *testing.T) {
	_, log := useSlowEngine(t)
	config.SetBaseDir(filepath.Join(t.TempDir(), "opendeezer"))
	t.Cleanup(func() { config.SetBaseDir("") })
	owner := session.OwnerOf(curClient())
	if err := session.Save(owner, session.New(tracks("1", "2"), 1, 0)); err != nil {
		t.Fatal(err)
	}
	if err := resumeSessionFor(session.FromIdentity("100", "101").Key()); err != errOtherListener {
		t.Fatalf("somebody else's resume: %v", err)
	}
	log.want(t)
	if err := resumeSessionFor(owner.Key()); err != nil {
		t.Fatal(err)
	}
	log.want(t, "2")
}

// Searches, the history file, the library files and "save this profile" are for the
// listener who asked, or for nobody, however late the work runs.
func TestQueuedWorkStaysWithItsListener(t *testing.T) {
	c, parent, kid := twoListeners(t)
	const none = `{"searches":[]}`
	if !AddRecentSearchFor(parent.Key(), "taxes") || RecentSearchesFor(parent.Key()) != `{"searches":["taxes"]}` {
		t.Fatalf("own searches: %s", RecentSearchesFor(parent.Key()))
	}
	if !SaveProfileFor(parent.Key()) || config.LoadProfileID() != "100" {
		t.Fatalf("own profile: %q", config.LoadProfileID())
	}
	if err := recent.Add(kid.Key(), "cartoons"); err != nil {
		t.Fatal(err)
	}
	if SaveProfileFor(kid.Key()) || config.LoadProfileID() != "100" {
		t.Errorf("before the switch, the next launch opens %q", config.LoadProfileID())
	}
	files := t.TempDir()
	late := func(when string) {
		t.Helper()
		if AddRecentSearchFor(parent.Key(), "salary") || ClearRecentSearchesFor(parent.Key()) {
			t.Errorf("%s: the searches changed", when)
		}
		if got := RecentSearchesFor(parent.Key()); got != none {
			t.Errorf("%s: shows %s", when, got)
		}
		if got := HistoryExportFor(parent.Key(), "json", 0); got != "" {
			t.Errorf("%s: history %s", when, got)
		}
		for _, got := range []string{
			ExportLikesFor(parent.Key(), filepath.Join(files, "likes.csv"), "csv", ""),
			ExportBackupFor(parent.Key(), filepath.Join(files, "library.json")),
		} {
			if got != `{"error":"profile"}` {
				t.Errorf("%s: export %s", when, got)
			}
		}
	}
	whileSwitching(t, c, "101", func() {
		if AddRecentSearchFor(kid.Key(), "salary") || ClearRecentSearchesFor(kid.Key()) {
			t.Error("something changed for a listener who is not there yet")
		}
		if RecentSearchesFor(kid.Key()) != none || HistoryExportFor(kid.Key(), "json", 0) != "" {
			t.Error("something is shown for a listener who is not there yet")
		}
	})
	late("after the switch")
	if SaveProfileFor(parent.Key()) || SaveProfileFor("") || config.LoadProfileID() != "101" {
		t.Errorf("the next launch opens %q", config.LoadProfileID())
	}
	if c.UserID() != "101" {
		t.Errorf("the listener is now %s", c.UserID())
	}
	if left, _ := filepath.Glob(filepath.Join(files, "*")); len(left) != 0 {
		t.Errorf("written: %v", left)
	}
	for _, o := range []struct {
		key, search string
	}{{parent.Key(), "taxes"}, {kid.Key(), "cartoons"}} {
		if got := recent.Searches(o.key); len(got) != 1 || got[0] != o.search {
			t.Errorf("%s has searched for %v", o.key, got)
		}
	}
	if !SaveProfileFor(kid.Key()) || !ClearRecentSearchesFor(kid.Key()) || RecentSearchesFor(kid.Key()) != none {
		t.Error("the kid's own does not work")
	}
	setClient(nil)
	if SaveProfileFor("") || AddRecentSearchFor("", "x") || ClearRecentSearchesFor("") || RecentSearchesFor("") != none {
		t.Error("something is kept for nobody")
	}
}

// A song asked for by a phone is looked up while the listener changes. It is not put
// into the next one's queue.
func TestQueueAddAcrossASwitch(t *testing.T) {
	twoListeners(t)
	add := func() (*heldTrack, <-chan error) {
		h := &heldTrack{asked: make(chan struct{}), release: make(chan struct{})}
		var once sync.Once
		hook := func() { once.Do(func() { close(h.asked); <-h.release }) }
		onTrack.Store(&hook)
		done := run(func() error { return engineQueueAdd(listenerStays(), "55", true) })
		h.waitAsked(t)
		return h, done
	}
	t.Cleanup(func() { onTrack.Store(nil) })

	h, done := add()
	close(h.release)
	if err := wait(t, done); err != nil {
		t.Fatal(err)
	}
	wantQueue(t, "nobody left", []deezer.Track{{ID: "1"}, {ID: "2"}, {ID: "55"}})

	h, done = add()
	if _, err := switchProfile("101"); err != nil {
		t.Fatal(err)
	}
	playing(kidTracks, 0)
	close(h.release)
	if err := wait(t, done); err != errOtherListener {
		t.Errorf("another profile: %v", err)
	}
	wantQueue(t, "another profile", kidTracks)

	h, done = add()
	adoptClient(fakeMobileClient(t, "200"))
	playing(parentTracks, 1)
	close(h.release)
	if err := wait(t, done); err != errOtherListener {
		t.Errorf("another account: %v", err)
	}
	wantQueue(t, "another account", parentTracks)
}

// A command of a phone waits for the guard while a switch empties the queue. It is not
// carried out for the next listener.
func TestCommandWaitsForASwitch(t *testing.T) {
	found := func() {}
	onTrack.Store(&found)
	t.Cleanup(func() { onTrack.Store(nil) })
	for name, ask := range map[string]func(control.Commands) error{
		"a queue":      func(c control.Commands) error { return c.SetQueue(`[{"id":"55"}]`, 0) },
		"a song":       func(c control.Commands) error { return c.StartTrack("55") },
		"an album":     func(c control.Commands) error { return c.PlayAlbum("3") },
		"another song": func(c control.Commands) error { return c.QueueAdd("55", true) },
	} {
		t.Run(name, func(t *testing.T) {
			c, _, _ := twoListeners(t)
			cmds := engineCommands().ForListener()
			entering, release := make(chan struct{}), make(chan struct{})
			switched := run(func() error {
				return c.SwitchProfileIn("101", func(_, _ string, enter func()) error {
					replaceListener(func() { close(entering); <-release; enter() })
					return nil
				})
			})
			select {
			case <-entering:
			case err := <-switched:
				t.Fatalf("no switch: %v", err)
			}
			done := run(func() error { return ask(cmds) })
			waitForGuard(t)
			close(release)
			if err := wait(t, switched); err != nil {
				t.Fatal(err)
			}
			if err := wait(t, done); err != errOtherListener {
				t.Errorf("the phone hears %v", err)
			}
			wantQueue(t, "after the switch", nil)
		})
	}
}

// The profile changes at the last moment: the server has let the phone in, and the command
// has not begun. Nothing of the next listener's changes.
func TestCommandBeginsAfterASwitch(t *testing.T) {
	useSlowEngine(t) // for its player
	found := func() {}
	onTrack.Store(&found)
	t.Cleanup(func() { onTrack.Store(nil); hosts.Stop(controlhost.WebRemote) })
	var next *playguard.Play // what the next listener has asked for
	state := func() string {
		queueMu.Lock()
		defer queueMu.Unlock()
		ids := ""
		for _, t := range engineQ.Tracks() {
			ids += t.ID + " "
		}
		return fmt.Sprint(ids, "at ", engineQ.Index(), ", repeat ", engineQ.Repeat(), ", shuffle ", engineQ.Shuffle(),
			", now ", currentTrack().ID, ", superseded ", next.Superseded(), ", sleep ", player.SleepActive())
	}
	for _, path := range []string{
		"/queue/add?id=55&next=1", "/queue/set", "/queue/jump?i=0", "/queue/remove?i=0", "/queue/move?from=0&to=2",
		"/play/track?id=55", "/play/playlist?id=3", "/play/album?id=3", "/play/mix/track?id=55", "/play/mix/artist?id=3",
		"/next", "/prev", "/repeat?mode=all", "/repeat", "/shuffle?on=1", "/shuffle", "/stop", "/sleep?minutes=5",
	} {
		c, _, _ := twoListeners(t)
		before, ran := "", make(chan error, 1)
		cmds := engineCommands()
		bind := cmds.ForListener
		cmds.ForListener = func() control.Commands {
			return around(bind(), func(run func()) {
				if _, err := switchProfile("101"); err != nil {
					t.Error(err)
				}
				playing(kidTracks, 1)
				next = guard.Begin()
				before = state()
				run()
				ran <- nil
			})
		}
		srv := control.New(control.Config{Addr: "127.0.0.1:0", WebRemote: true}, engineState, engineAccount, cmds, c)
		if err := hosts.Start(controlhost.WebRemote, srv); err != nil {
			t.Fatal(err)
		}
		token, err := control.NewClient("http://"+srv.Addr(), "", "").Pair(srv.EnablePairing())
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequest("POST", "http://"+srv.Addr()+path, strings.NewReader(`{"tracks":[{"id":"55"}],"index":0}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-OpenDeezer-Session", token)
		if resp, err := http.DefaultClient.Do(req); err == nil { // the switch may also end the connection
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusUnauthorized {
				t.Errorf("%s: the phone hears %s", path, resp.Status)
			}
		}
		if err := wait(t, ran); err != nil {
			t.Error(err)
		}
		next.End()
		if after := state(); after != before {
			t.Errorf("%s: %q became %q", path, before, after)
		}
	}
}

// around returns cmds, all but Sender, each run by do.
func around(cmds control.Commands, do func(run func())) control.Commands {
	v := reflect.ValueOf(&cmds).Elem()
	for i := range v.NumField() {
		f := v.Field(i)
		if f.IsNil() || v.Type().Field(i).Name == "Sender" {
			continue
		}
		command := reflect.ValueOf(f.Interface())
		f.Set(reflect.MakeFunc(f.Type(), func(args []reflect.Value) (results []reflect.Value) {
			do(func() { results = command.Call(args) })
			return results
		}))
	}
	return cmds
}

// waitForGuard waits until a command has got as far as the lock of guard.
func waitForGuard(t *testing.T) {
	t.Helper()
	buf := make([]byte, 1<<20)
	for range 3000 {
		stacks := string(buf[:runtime.Stack(buf, true)])
		if strings.Contains(stacks, "(*Guard).ChangeNextIf(") || strings.Contains(stacks, "(*Guard).BeginWith(") {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("no command waits for the guard")
}
