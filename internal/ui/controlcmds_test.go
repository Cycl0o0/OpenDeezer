package ui

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/audio"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/control"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/queue"
	tea "github.com/charmbracelet/bubbletea"
)

// ctrlPublishModel builds a UI-only model with a live control server + a
// zero-value player so publishControl can build a snapshot (it only reads the
// player's atomic fields, opening no audio device).
func ctrlPublishModel() *Model {
	m := interactionModel(screenList)
	m.player = &audio.Player{}
	m.ctrl = control.New(control.Config{},
		func() control.State { return control.State{} },
		func() control.Account { return control.Account{} },
		control.Commands{}, nil)
	return m
}

// TestBuildControlCommandsWiresSetVariants pins the host SET half of the control
// contract: the TUI must serve SetRepeat/SetShuffle (absolute) commands, not just
// CycleRepeat/ToggleShuffle, so a GUI/web/SDK controller can drive it either way.
func TestBuildControlCommandsWiresSetVariants(t *testing.T) {
	var got []controlCmdMsg
	send := func(msg tea.Msg) {
		if c, ok := msg.(controlMsg).msg.(controlCmdMsg); ok {
			got = append(got, c)
		}
	}
	cmds := buildControlCommands(send, nil, nil)
	if cmds.SetRepeat == nil || cmds.SetShuffle == nil {
		t.Fatal("SetRepeat/SetShuffle not wired into control.Commands")
	}
	// Both command forms must remain available (the SET half is additive).
	if cmds.CycleRepeat == nil || cmds.ToggleShuffle == nil {
		t.Fatal("CycleRepeat/ToggleShuffle must still be wired")
	}
	cmds.SetRepeat("all")
	cmds.SetShuffle(true)
	if len(got) != 2 {
		t.Fatalf("got %d controlCmdMsg, want 2", len(got))
	}
	if got[0].kind != "repeat-set" || got[0].mode != "all" {
		t.Fatalf("SetRepeat emitted %+v, want {repeat-set all}", got[0])
	}
	if got[1].kind != "shuffle-set" || !got[1].on {
		t.Fatalf("SetShuffle emitted %+v, want {shuffle-set on=true}", got[1])
	}
}

// TestControlSetRepeatMutatesQueueAndPublishes drives the repeat-set kind through
// the update loop and checks it mutates the queue to the absolute mode and
// republishes the control snapshot.
func TestControlSetRepeatMutatesQueueAndPublishes(t *testing.T) {
	m := ctrlPublishModel()
	m.q.Set(testTracks(3), 0)

	for _, tc := range []struct {
		mode string
		want queue.Repeat
		str  string
	}{
		{"one", queue.RepeatOne, "one"},
		{"all", queue.RepeatAll, "all"},
		{"off", queue.RepeatOff, "off"},
	} {
		_, _ = m.Update(controlCmdMsg{kind: "repeat-set", mode: tc.mode})
		if m.q.Repeat() != tc.want {
			t.Fatalf("repeat-set %q: queue repeat = %v, want %v", tc.mode, m.q.Repeat(), tc.want)
		}
		if st := m.ctrlState.Load(); st == nil || st.Repeat != tc.str {
			t.Fatalf("repeat-set %q: published snapshot = %+v, want Repeat=%q", tc.mode, st, tc.str)
		}
	}
}

// TestControlSetShuffleMutatesQueueAndPublishes drives the shuffle-set kind and
// checks it sets the absolute shuffle state and republishes.
func TestControlSetShuffleMutatesQueueAndPublishes(t *testing.T) {
	m := ctrlPublishModel()
	m.q.Set(testTracks(3), 0)

	_, _ = m.Update(controlCmdMsg{kind: "shuffle-set", on: true})
	if !m.q.Shuffle() {
		t.Fatal("shuffle-set on did not enable shuffle")
	}
	if st := m.ctrlState.Load(); st == nil || !st.Shuffle {
		t.Fatalf("published snapshot = %+v, want Shuffle=true", st)
	}

	_, _ = m.Update(controlCmdMsg{kind: "shuffle-set", on: false})
	if m.q.Shuffle() {
		t.Fatal("shuffle-set off did not disable shuffle")
	}
	if st := m.ctrlState.Load(); st == nil || st.Shuffle {
		t.Fatalf("published snapshot = %+v, want Shuffle=false", st)
	}
}

// TestControlQueueEditPublishesBeforeReply pins the ordering invariant of
// handleControlQueueEdit: the refreshed control snapshot must be stored BEFORE
// the reply is sent. The control HTTP handler serializes state as soon as its
// queue-edit call returns, so if the reply were sent first it could observe
// the pre-edit queue. The reply channel here is deliberately unbuffered so the
// handler's send synchronizes with our receive: with the correct ordering the
// snapshot check below is deterministic; with the reversed ordering it races
// against a publish that has not happened yet. The "add" kind is used because
// it is the one edit whose branch does not publish on its own (jump/remove/
// move already publish inside their queue helpers).
func TestControlQueueEditPublishesBeforeReply(t *testing.T) {
	m := interactionModel(screenList)
	m.q.Set(testTracks(3), 0)
	// A zero-value player suffices: publishControl and the add path only read
	// its atomic fields (no audio device is opened, no preload is scheduled).
	m.player = &audio.Player{}
	m.ctrl = control.New(control.Config{},
		func() control.State { return control.State{} },
		func() control.Account { return control.Account{} },
		control.Commands{}, nil)

	m.publishControl()
	if st := m.ctrlState.Load(); st == nil || len(st.Queue) != 3 {
		t.Fatalf("seed snapshot = %+v, want 3 queued tracks", st)
	}

	reply := make(chan error) // unbuffered: the send happens-before our receive returns
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = m.Update(controlQueueEditMsg{
			kind: "add", track: deezer.Track{ID: "x", Name: "X"}, reply: reply,
		})
	}()
	if err := <-reply; err != nil {
		t.Fatalf("add: %v", err)
	}
	// The edit must already be published when the reply arrives.
	st := m.ctrlState.Load()
	if st == nil || len(st.Queue) != 4 {
		n := -1
		if st != nil {
			n = len(st.Queue)
		}
		t.Fatalf("snapshot at reply time has %d tracks, want 4 (publish must precede the reply)", n)
	}
	if st.Queue[3].ID != "x" {
		t.Fatalf("snapshot tail = %+v, want the added track", st.Queue[3])
	}
	<-done
}

// TestControlCommandsRunHere: the remote screen shows another player, but a command of
// the control API is for this one. Passed on, repeat and shuffle never ended when
// players showed each other in a circle, and this one kept its own.
func TestControlCommandsRunHere(t *testing.T) {
	var asked atomic.Int32
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		_, _ = w.Write([]byte("{}"))
	}))
	defer peer.Close()

	for _, tc := range []struct {
		name string
		do   func(control.Commands)
		want func(*queue.Queue) bool
	}{
		{"cycle repeat", func(c control.Commands) { c.CycleRepeat() }, func(q *queue.Queue) bool { return q.Repeat() != queue.RepeatOff }},
		{"set repeat", func(c control.Commands) { c.SetRepeat("all") }, func(q *queue.Queue) bool { return q.Repeat() == queue.RepeatAll }},
		{"toggle shuffle", func(c control.Commands) { c.ToggleShuffle() }, (*queue.Queue).Shuffle},
		{"set shuffle", func(c control.Commands) { c.SetShuffle(true) }, (*queue.Queue).Shuffle},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := ctrlPublishModel()
			m.q.Set(testTracks(3), 0)
			m.remote = control.NewClient(peer.URL, "", "")
			m.screen = screenRemoteCtl
			tc.do(buildControlCommands(func(msg tea.Msg) {
				if _, cmd := m.Update(msg); cmd != nil {
					cmd()
				}
			}, nil, nil))
			if !tc.want(m.q) {
				t.Errorf("it did not run here: repeat = %v, shuffle = %v", m.q.Repeat(), m.q.Shuffle())
			}
			if n := asked.Swap(0); n != 0 {
				t.Errorf("the other player got %d requests", n)
			}
			if m.remote == nil || m.screen != screenRemoteCtl {
				t.Error("the remote screen was closed")
			}
		})
	}
}

// A phone asks for something, and the profile changes before the player has it: before the
// command begins, while Deezer looks something up, or while the loop is busy. The next
// listener's queue stays as it is.
func TestControlBeginsAfterASwitch(t *testing.T) { testControlAcrossASwitch(t, "begin") }

func TestControlLookupAcrossASwitch(t *testing.T) { testControlAcrossASwitch(t, "lookup") }

func TestControlDeliveryAcrossASwitch(t *testing.T) { testControlAcrossASwitch(t, "delivery") }

func testControlAcrossASwitch(t *testing.T, during string) {
	inLookup := during == "lookup"
	config.SetBaseDir(t.TempDir())
	t.Cleanup(func() { config.SetBaseDir("") })
	type request struct {
		name    string
		looksUp bool // asks Deezer first
		waits   bool // for the answer of the loop
		do      func(control.Commands) error
	}
	simple := func(fn func(control.Commands)) func(control.Commands) error {
		return func(c control.Commands) error { fn(c); return nil }
	}
	for _, r := range []request{
		{"add a song", true, true, func(c control.Commands) error { return c.QueueAdd("7", true) }},
		{"play an album", true, false, func(c control.Commands) error { return c.PlayAlbum("3") }},
		{"play a song", false, false, simple(func(c control.Commands) { c.PlayTrack("7") })},
		{"jump", false, true, func(c control.Commands) error { return c.QueueJump(0) }},
		{"remove", false, true, func(c control.Commands) error { return c.QueueRemove(0) }},
		{"move", false, true, func(c control.Commands) error { return c.QueueMove(0, 2) }},
		{"next", false, false, simple(func(c control.Commands) { c.Next() })},
		{"repeat", false, false, simple(func(c control.Commands) { c.SetRepeat("all") })},
	} {
		if inLookup && !r.looksUp {
			continue
		}
		t.Run(r.name, func(t *testing.T) {
			var client *deezer.Client
			m := ctrlPublishModel()
			leave := func() {}
			client = fakeFamilyClient(t, "100", func(_, method, _ string) string {
				switch method {
				case "song.getData":
					if inLookup {
						leave()
					}
					return `{"error":[],"results":{"SNG_ID":"7","SNG_TITLE":"Late"}}`
				case "": // the album, over REST
					if inLookup {
						leave()
					}
					return `{"data":[{"id":7,"title":"Late"}],"total":1}`
				}
				return ""
			})
			m.client = client
			m.q.Set(testTracks(3), 1)
			m.publishControl()
			before := *m.ctrlState.Load()
			run := func(msg tea.Msg) { // what a command asks for in turn counts too
				for msg != nil {
					_, cmd := m.Update(msg)
					msg = nil
					if cmd != nil {
						msg = cmd()
					}
				}
			}
			cmds := buildControlCommands(func(msg tea.Msg) {
				if during == "delivery" {
					leave()
				}
				run(msg)
			}, client, nil)

			if err := r.do(cmds); err != nil {
				t.Fatalf("nobody left: %v", err)
			}
			m.publishControl()
			if reflect.DeepEqual(before, *m.ctrlState.Load()) {
				t.Fatal("nobody left, and nothing changed")
			}

			next := testTracks(4)[1:]
			leave = func() {
				if err := client.SwitchProfile("1001"); err != nil {
					t.Error(err)
				}
				_, _ = m.Update(profileSwitchedMsg{profile: deezer.Profile{UserID: "1001", Name: "Junior"}})
				if m.q.Len() != 0 {
					t.Error("the queue is not empty after the switch")
				}
				m.q.Set(next, 1)
				m.q.SetRepeat(queue.RepeatOff)
				m.publishControl()
				before = *m.ctrlState.Load()
			}
			if during == "begin" {
				cmds = cmds.ForListener()
				leave()
			}
			err := r.do(cmds)
			m.publishControl()
			if after := *m.ctrlState.Load(); !reflect.DeepEqual(before, after) {
				t.Errorf("the next listener's player changed:\n%+v\n%+v", before, after)
			}
			if (inLookup || r.waits) && err == nil {
				t.Error("the phone hears that it was done")
			}
		})
	}
}
