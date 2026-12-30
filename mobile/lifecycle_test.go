package odmobile

import (
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"runtime/debug"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/audio"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/control"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/playguard"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
)

// useServices gives the test an engine nobody is logged in to, with the control API
// turned on.
func useServices(t *testing.T) {
	t.Helper()
	t.Setenv("OPENDEEZER_CONTROL", "127.0.0.1:0")
	config.SetBaseDir(filepath.Join(t.TempDir(), "opendeezer"))
	oldC := curClient()
	setClient(nil)
	t.Cleanup(func() {
		Logout()
		setClient(oldC)
		config.SetBaseDir("")
	})
}

func wantLoggedOut(t *testing.T) {
	t.Helper()
	mu.Lock()
	c, srv, adv := client, ctrlSrv, hostAdv
	mu.Unlock()
	if c != nil || srv != nil || adv != nil {
		t.Fatalf("after Logout: client %v, server %v, advertiser %v, want none", c != nil, srv != nil, adv != nil)
	}
}

func TestLogoutDropsALoginUnderWay(t *testing.T) {
	useServices(t)
	before, c := logouts.Load(), fakeMobileClient(t, "100") // Init is talking to Deezer
	Logout()
	if enter(c, before) {
		t.Fatal("a login from before the Logout was accepted")
	}
	wantLoggedOut(t)

	if !enter(c, logouts.Load()) {
		t.Fatal("a login from after the Logout was refused")
	}
	if curClient() != c || getCtrlSrv() == nil {
		t.Fatal("the next login did not start the services")
	}
}

// TestLogoutDuringServiceStartup: whichever comes first, nothing may be left of a
// login that began before the Logout. Meant for the race detector.
func TestLogoutDuringServiceStartup(t *testing.T) {
	useServices(t)
	c := fakeMobileClient(t, "100")
	for range 30 {
		before := logouts.Load()
		var wg sync.WaitGroup
		for _, fn := range []func(){
			func() { enter(c, before) },
			Logout,
			func() { WebRemoteSetEnabled(1) },
		} {
			wg.Add(1)
			go func() { defer wg.Done(); fn() }()
		}
		wg.Wait()
		wantLoggedOut(t)
	}
}

// TestLogoutDuringAProfileSwitch: the switch ends after the Logout. It must neither
// start a server for the listener who left nor store their choice.
func TestLogoutDuringAProfileSwitch(t *testing.T) {
	useServices(t)
	c := fakeMobileClient(t, "100")
	if !enter(c, logouts.Load()) {
		t.Fatal("not logged in")
	}
	answer := slowProfile(t, "101")
	done := run(func() error { _, err := switchProfile("101"); return err })
	answer.waitAsked(t)
	lifecycleMu.Lock() // holds up the end of the switch
	close(answer.release)
	setClient(nil) // what a Logout that got there first leaves
	lifecycleMu.Unlock()
	if err := wait(t, done); err == nil {
		t.Fatal("the switch succeeded for somebody who is logged out")
	}
	if id := config.LoadProfileID(); id != "" {
		t.Fatalf("the profile %q was stored after the logout", id)
	}
}

// TestLogoutWhileCasting: the session saved when the device was connected survives,
// and a device that is slow to stop doesn't hold up the logout.
func TestLogoutWhileCasting(t *testing.T) {
	c, dev := useListener(t), newFakeDevice(t)
	owner := session.OwnerOf(c)
	if !ConnectDevice(dev.addr) {
		t.Fatal("not connected")
	}
	stop := dev.hold("/stop")
	if err := wait(t, run(func() error { Logout(); return nil })); err != nil {
		t.Fatal(err)
	}
	stop.waitAsked(t)
	close(stop.release)
	if s := session.Load(owner); s == nil || len(s.Tracks) != 2 || s.Current().ID != "2" {
		t.Fatalf("the saved session is lost: %+v", s)
	}
	if curClient() != nil || routedRemote() != nil || currentTrackID() != "" || QueueIndex() != -1 {
		t.Fatal("something of the listener is left")
	}
}

// TestPlayDuringLogoutDoesNotStart: a play that begins at any moment of a Logout
// must not start with the client that is on its way out.
func TestPlayDuringLogoutDoesNotStart(t *testing.T) {
	d, log := useSlowEngine(t)
	config.SetBaseDir(filepath.Join(t.TempDir(), "opendeezer"))
	t.Cleanup(func() { config.SetBaseDir("") })
	h := d.hold("7")
	done := run(func() error { return playNow("7") })
	h.waitAsked(t)
	Logout()
	close(h.release)
	_ = wait(t, done)
	if err := playNow("8"); err == nil {
		t.Fatal("a track played after the logout")
	}
	log.want(t)
}

// TestPairingRequiredDuringARebuild: "require pairing" is turned on while the server
// is being rebuilt with the settings from before. The new one must ask for it too.
func TestPairingRequiredDuringARebuild(t *testing.T) {
	useServices(t)
	lifecycleMu.Lock() // a rebuild is under way
	done := run(func() error { SetRequirePairing(true); return nil })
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
	if QueueIndex() != -1 {
		t.Error("the queue of the listener who left is back")
	}
}

func TestEpisodeIsRefusedWhileCasting(t *testing.T) {
	_, log := useSlowEngine(t)
	dev := newFakeDevice(t)
	setRouted(t, dev)
	if err := playEpisode("9", 1000); !errors.Is(err, errEpisodeOnDevice) {
		t.Fatalf("err = %v, want errEpisodeOnDevice", err)
	}
	if currentTrackID() != "50" || routedRemote() == nil || dev.asked("/stop") {
		t.Fatal("the refused episode disturbed the device")
	}
	log.want(t)
}

// TestNothingStartsHereWhileCasting: a device connects right after a command looked
// for one and before it asked to play. The command goes on as if there were none.
func TestNothingStartsHereWhileCasting(t *testing.T) {
	_, log := useSlowEngine(t)
	setRouted(t, newFakeDevice(t))
	err := engineLoadAndPlay(guard.Begin(), curClient(), curPlayer(), tracks("1", "2"), 0)
	if !errors.Is(err, playguard.ErrSuperseded) {
		t.Errorf("err = %v, want ErrSuperseded", err)
	}
	if currentTrackID() != "50" {
		t.Errorf("current track %q, want the device's", currentTrackID())
	}
	log.want(t)
	detachRemote()
	if err := engineLoadAndPlay(guard.Begin(), curClient(), curPlayer(), tracks("1", "2"), 0); err != nil {
		t.Errorf("after the device was released: %v", err)
	}
	log.want(t, "1")
}

// setRouted connects the engine to dev without going through ConnectDevice.
func setRouted(t *testing.T, dev *fakeDevice) {
	t.Helper()
	mu.Lock()
	remoteCli, remoteAddr = control.NewClient("http://"+dev.addr, "", ""), dev.addr
	mu.Unlock()
	setCurrentTrack(deezer.Track{ID: "50"})
	t.Cleanup(func() { detachRemote() })
}

// The launch login finds no network, and only says so after the listener signed out:
// the songs kept offline must not open again with the login that was just removed.
func TestLogoutDuringALoginWithoutNetwork(t *testing.T) {
	useServices(t)
	oldP, oldNet, oldGC := player, http.DefaultTransport, debug.SetGCPercent(100)
	player = new(audio.Player)
	t.Cleanup(func() {
		player, http.DefaultTransport = oldP, oldNet
		debug.SetGCPercent(oldGC)
	})
	signOut := false
	http.DefaultTransport = mobileRTFunc(func(*http.Request) (*http.Response, error) {
		if signOut {
			signOut = false
			Logout()
		}
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
	})

	signOut = true
	if Init("arl") || signOut || LoginErrorKind() != 2 {
		t.Fatalf("the login did not run into the missing network: kind %d", LoginErrorKind())
	}
	if curClient() != nil || OfflineMode() {
		t.Fatal("signed in again after the sign-out")
	}
	// The same launch without a sign-out does open them.
	if Init("arl") || !OfflineMode() {
		t.Fatal("no offline mode without a network")
	}
}
