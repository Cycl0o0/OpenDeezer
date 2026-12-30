package main

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/audio"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
)

// useServices gives the test an engine nobody is logged in to, with the control API
// turned on: the next login starts it.
func useServices(t *testing.T) {
	t.Helper()
	servicesOnce.Do(func() {}) // no Discord in a test
	t.Setenv("OPENDEEZER_CONTROL", "127.0.0.1:0")
	config.SetBaseDir(filepath.Join(t.TempDir(), "opendeezer"))
	oldC := curClient()
	setClient(nil)
	setStopped := func(v bool) {
		mu.Lock()
		ctrlStopped = v
		mu.Unlock()
	}
	setStopped(true)
	t.Cleanup(func() {
		logout()
		stopControlServer()
		setStopped(false)
		setClient(oldC)
		config.SetBaseDir("")
	})
}

func wantLoggedOut(t *testing.T) {
	t.Helper()
	mu.Lock()
	c, srv, adv := client, ctrlSrv, advertiser
	mu.Unlock()
	if c != nil || srv != nil || adv != nil {
		t.Fatalf("after logout: client %v, server %v, advertiser %v, want none", c != nil, srv != nil, adv != nil)
	}
}

func TestLogoutDropsALoginUnderWay(t *testing.T) {
	useServices(t)
	before, c := logouts.Load(), fakeCoreClient(t, "100") // DZInit is talking to Deezer
	logout()
	if enter(c, before) {
		t.Fatal("a login from before the logout was accepted")
	}
	wantLoggedOut(t)

	if !enter(c, logouts.Load()) {
		t.Fatal("a login from after the logout was refused")
	}
	if curClient() != c || getCtrlSrv() == nil {
		t.Fatal("the next login did not start the control API")
	}
}

// TestLogoutDuringServiceStartup: whichever comes first, nothing may be left of a
// login that began before the logout. Meant for the race detector.
func TestLogoutDuringServiceStartup(t *testing.T) {
	useServices(t)
	c := fakeCoreClient(t, "100")
	for range 30 {
		before := logouts.Load()
		var wg sync.WaitGroup
		for _, fn := range []func(){
			func() { enter(c, before) },
			logout,
			func() { setPhoneEnabled(true) },
		} {
			wg.Add(1)
			go func() { defer wg.Done(); fn() }()
		}
		wg.Wait()
		wantLoggedOut(t)
	}
}

// TestLogoutDuringAProfileSwitch: the switch ends after the logout. It must neither
// start a server for the listener who left nor store their choice.
func TestLogoutDuringAProfileSwitch(t *testing.T) {
	useServices(t)
	c := fakeCoreClient(t, "100")
	if !enter(c, logouts.Load()) {
		t.Fatal("not logged in")
	}
	answer := slowProfile(t, "101")
	done := run(func() error { _, err := switchProfile("101"); return err })
	answer.waitAsked(t)
	lifecycleMu.Lock() // holds up the end of the switch
	close(answer.release)
	setClient(nil) // what a logout that got there first leaves
	stopControlServer()
	lifecycleMu.Unlock()
	if err := wait(t, done); err == nil {
		t.Fatal("the switch succeeded for somebody who is logged out")
	}
	wantLoggedOut(t)
	if id := config.LoadProfileID(); id != "" {
		t.Fatalf("the profile %q was stored after the logout", id)
	}
}

// TestPairingRequiredDuringARebuild: "require pairing" is turned on while the server
// is being rebuilt with the settings from before. The new one must ask for it too.
func TestPairingRequiredDuringARebuild(t *testing.T) {
	useServices(t)
	lifecycleMu.Lock() // a rebuild is under way
	done := run(func() error { return setRequirePairing(true) })
	select {
	case err := <-done:
		t.Error("the setting did not wait for the server that is being built:", err)
	case <-time.After(50 * time.Millisecond):
	}
	lifecycleMu.Unlock()
	_ = wait(t, done)
}

// TestResumeDuringALogoutDoesNotStart: Resume read the saved session, and the
// listener leaves before it asks to play.
func TestResumeDuringALogoutDoesNotStart(t *testing.T) {
	_, log := useSlowEngine(t)
	config.SetBaseDir(filepath.Join(t.TempDir(), "opendeezer"))
	t.Cleanup(func() { config.SetBaseDir("") })
	if err := session.Save(session.OwnerOf(curClient()), session.New(tracks("1", "2"), 0, 0)); err != nil {
		t.Fatal(err)
	}
	leaving, left := make(chan struct{}), make(chan struct{})
	out := run(func() error {
		replaceListener(func() { close(leaving); <-left; setClient(nil) })
		return nil
	})
	<-leaving
	done := run(resumeSession)
	time.Sleep(50 * time.Millisecond) // it now waits for the guard
	close(left)
	_ = wait(t, out)
	if err := wait(t, done); err == nil {
		t.Error("the session resumed for somebody who is logged out")
	}
	log.want(t)
	if ts, _, _ := engineQueueSnapshot(); len(ts) != 0 {
		t.Errorf("the queue of the listener who left is back: %v", ts)
	}
}

// The launch login finds no network, and only says so after the listener signed out:
// the songs kept offline must not open again with the login that was just removed.
func TestLogoutDuringALoginWithoutNetwork(t *testing.T) {
	useServices(t)
	dir := filepath.Join(t.TempDir(), "opendeezer")
	config.SetBaseDir(dir)
	// DZInit leaves its log open, and Windows does not delete an open file: a folder
	// of that name keeps it from being created.
	if err := os.MkdirAll(filepath.Join(dir, "opendeezer.log"), 0o700); err != nil {
		t.Fatal(err)
	}
	oldP, oldNet, oldGC := player, http.DefaultTransport, debug.SetGCPercent(100)
	player = new(audio.Player)
	t.Cleanup(func() {
		player, http.DefaultTransport = oldP, oldNet
		debug.SetGCPercent(oldGC)
	})
	signOut := false
	http.DefaultTransport = coreRTFunc(func(*http.Request) (*http.Response, error) {
		if signOut {
			signOut = false
			logout()
		}
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
	})

	signOut = true
	if DZInit(nil) != 0 || signOut || DZLoginErrorKind() != 2 {
		t.Fatalf("the login did not run into the missing network: kind %d", DZLoginErrorKind())
	}
	if curClient() != nil || offlineMode() {
		t.Fatal("signed in again after the sign-out")
	}
	// The same launch without a sign-out does open them.
	if DZInit(nil) != 0 || !offlineMode() {
		t.Fatal("no offline mode without a network")
	}
}
