// Lets this test binary trust the certificate of the made-up player below.
//go:debug x509usefallbackroots=1

package main

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/control"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/controlhost"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/peers"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/tailnet/system"
)

// A program sets its fallback roots only once. All test servers have the same certificate.
var trustOnce sync.Once

// madeUpPlayer stands in for the player in the tailnet: no daemon, no socket.
type madeUpPlayer struct {
	done chan struct{}
	once sync.Once
	err  error
}

func (p *madeUpPlayer) Done() <-chan struct{} { return p.done }
func (p *madeUpPlayer) Err() error            { return p.err }
func (p *madeUpPlayer) Close()                { p.once.Do(func() { close(p.done) }) }
func (p *madeUpPlayer) closed() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

// useTailnet replaces the provider. Each start waits for a value on the returned
// channel: nil makes it succeed.
func useTailnet(t *testing.T) (starts chan error, players func() []*madeUpPlayer) {
	t.Helper()
	useServices(t)
	t.Setenv("OPENDEEZER_CONTROL", "off")
	for _, key := range []string{"", "_HOST", "_DISCOVERY", "_HOSTNAME", "_PORT", "_PEERS"} {
		t.Setenv("OPENDEEZER_TAILSCALE"+key, "")
		unsetenv(t, "OPENDEEZER_TAILSCALE"+key)
	}
	starts = make(chan error, 8)
	var all []*madeUpPlayer
	var allMu sync.Mutex
	oldOpen, oldSearch := openTailnet, searchTailnet
	openTailnet = func(ctx context.Context, cfg config.Tailnet, _ *controlhost.Manager, player system.Factory) (tailnetPlayer, error) {
		select {
		case <-ctx.Done():
			return tailnetPlayer{}, ctx.Err()
		case err := <-starts:
			if err != nil {
				return tailnetPlayer{}, err
			}
		}
		p := &madeUpPlayer{done: make(chan struct{})}
		allMu.Lock()
		all = append(all, p)
		allMu.Unlock()
		return tailnetPlayer{"https://desk.example.ts.net:8443", player(control.Config{Addr: "127.0.0.1:0"}), p}, nil
	}
	t.Cleanup(func() {
		lifecycleMu.Lock()
		stopTailnet()
		lifecycleMu.Unlock()
		openTailnet, searchTailnet = oldOpen, oldSearch
	})
	return starts, func() []*madeUpPlayer {
		allMu.Lock()
		defer allMu.Unlock()
		return slices.Clone(all)
	}
}

func waitTailnet(t *testing.T, state string) map[string]any {
	t.Helper()
	for range 500 {
		b, err := json.Marshal(tailnetStatus())
		if err != nil {
			t.Fatal(err)
		}
		var st map[string]any
		if err := json.Unmarshal(b, &st); err != nil {
			t.Fatal(err)
		}
		if st["state"] == state {
			return st
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("never %s: %v", state, tailnetStatus())
	return nil
}

func TestTailnetPlayerFollowsSettingsAndLogin(t *testing.T) {
	starts, players := useTailnet(t)
	apply := func(js string) {
		t.Helper()
		if err := applyTailnet(js); err != nil {
			t.Fatal(js, err)
		}
	}
	// Saved, but nobody is logged in: nothing starts.
	apply(`{"provider":"system","host":"both"}`)
	if st := waitTailnet(t, "off"); st["origin"] != "" || pairTailnet() != "" {
		t.Fatal(st)
	}
	starts <- nil
	if !enter(fakeCoreClient(t, "100"), logouts.Load()) {
		t.Fatal("login refused")
	}
	st := waitTailnet(t, "ready")
	if st["origin"] != "https://desk.example.ts.net:8443" || st["pairing"] != false {
		t.Fatal(st)
	}
	code := pairTailnet()
	b, _ := json.Marshal(tailnetStatus())
	if len(code) != 6 || waitTailnet(t, "ready")["pairing"] != true || strings.Contains(string(b), code) {
		t.Fatalf("code %q in %s", code, b)
	}
	// Other settings leave the player and its paired devices alone.
	apply(`{"discovery":"peers","peers":["https://Rack.example.ts.net:8443"]}`)
	if p := players(); len(p) != 1 || p[0].closed() || waitTailnet(t, "ready")["pairing"] != true {
		t.Fatal("the player was restarted for nothing")
	}
	starts <- nil
	apply(`{"port":9443}`)
	waitTailnet(t, "ready")
	if p := players(); len(p) != 2 || !p[0].closed() || p[1].closed() {
		t.Fatal("another port needs another player")
	}
	// Nor does a pairing outlive the permissions it was made with.
	starts <- nil
	pairTailnet()
	apply(`{"allow":["library","queue"]}`)
	st = waitTailnet(t, "ready")
	if p := players(); len(p) != 3 || !p[1].closed() || st["pairing"] != false || fmt.Sprint(st["config"].(map[string]any)["allow"]) != "[queue library]" {
		t.Fatal(len(players()), st)
	}
	starts <- nil
	apply(`{"allow":[]}`)
	st = waitTailnet(t, "ready")
	if p := players(); len(p) != 4 || !p[2].closed() || fmt.Sprint(st["config"].(map[string]any)["allow"]) != "[]" {
		t.Fatal(len(players()), st)
	}
	logout()
	if waitTailnet(t, "off"); !players()[3].closed() {
		t.Fatal("still served after the logout")
	}
	cfg, err := config.SavedTailnet()
	if err != nil || cfg.Host != "both" || cfg.Port != 9443 || !slices.Equal(cfg.Peers, []string{"https://rack.example.ts.net:8443"}) {
		t.Fatal(cfg, err)
	}
}

func TestTailnetPlayerErrors(t *testing.T) {
	starts, players := useTailnet(t)
	if !enter(fakeCoreClient(t, "100"), logouts.Load()) {
		t.Fatal("login refused")
	}
	starts <- system.ErrDaemon
	const js = `{"provider":"system","host":"connect"}`
	if err := applyTailnet(js); err != nil {
		t.Fatal(err)
	}
	if st := waitTailnet(t, "error"); st["error"] != "daemon" || st["errorText"] == "" {
		t.Fatal(st)
	}
	starts <- nil
	if err := applyTailnet(js); err != nil { // the same settings: try again
		t.Fatal(err)
	}
	waitTailnet(t, "ready")
	p := players()[0]
	p.err = system.ErrChanged
	p.Close()
	if st := waitTailnet(t, "error"); st["error"] != "changed" || st["origin"] != "" || pairTailnet() != "" {
		t.Fatal(st)
	}
	// Turning it off while it waits for a certificate does not wait for that.
	if err := applyTailnet(js); err != nil {
		t.Fatal(err)
	}
	waitTailnet(t, "starting")
	if err := applyTailnet(`{"host":"off"}`); err != nil {
		t.Fatal(err)
	}
	if st := waitTailnet(t, "off"); st["error"] != "" {
		t.Fatal(st)
	}
	for _, bad := range []string{`{"host":"everyone"}`, `{"port":0}`, `{"peers":["http://desk"]}`, `{"token":"x"}`, `{} {}`, `[]`, ``} {
		if err := applyTailnet(bad); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	if cfg, err := config.SavedTailnet(); err != nil || cfg.Host != "off" || cfg.Port != 8443 {
		t.Fatal("a refused setting was saved", cfg, err)
	}
}

func TestTailnetDevices(t *testing.T) {
	useTailnet(t)
	const found = "https://rack.example.ts.net:8443"
	searches := 0
	var fail error
	searchTailnet = func(context.Context, config.Tailnet) ([]system.Suggestion, error) {
		searches++
		return []system.Suggestion{{Name: "rack", Origin: found, Owner: "nRack/7", Dial: func(context.Context, string, string) (net.Conn, error) {
			return nil, system.ErrGone
		}}}[:map[bool]int{true: 1}[fail == nil]], fail
	}
	scan := func() []tailnetDevice {
		t.Helper()
		rows, ok := scanDevices(peers.NewScan(), 50*time.Millisecond).([]tailnetDevice)
		if !ok {
			t.Fatal("searched the local network")
		}
		return rows
	}
	// 127.0.0.1:1 refuses at once.
	if err := applyTailnet(`{"provider":"system","peers":["https://127.0.0.1:1"]}`); err != nil {
		t.Fatal(err)
	}
	if rows := scan(); len(rows) != 1 || rows[0].Name != "127.0.0.1:1" || rows[0].Addr != "https://127.0.0.1:1" || rows[0].Reachable || rows[0].Paired || searches != 0 {
		t.Fatal(rows, searches)
	}
	if err := applyTailnet(`{"discovery":"peers"}`); err != nil {
		t.Fatal(err)
	}
	rows := scan()
	if len(rows) != 2 || rows[1].Name != "rack" || rows[1].Addr != found || !rows[1].Reachable || rows[1].Paired || rows[1].Provider != "tailnet" {
		t.Fatal(rows)
	}
	fail = system.ErrDaemon
	if rows := scan(); len(rows) != 1 || tailnetStatus()["searchError"] != "daemon" {
		t.Fatal(rows, tailnetStatus())
	}
	// A picker that was closed gets nothing and asks nobody.
	before := searches
	id := peers.NewScan()
	peers.CancelScan(id)
	if rows := scanDevices(id, time.Second).([]tailnetDevice); len(rows) != 0 || searches != before {
		t.Fatal(rows)
	}
	if !errors.Is(peers.Pair(found, "123456"), system.ErrGone) {
		t.Fatal("the suggested device was not reached through its route")
	}
}

// unsetenv removes key for the test. t.Setenv, called before, puts it back.
func unsetenv(t *testing.T, key string) {
	t.Helper()
	if err := os.Unsetenv(key); err != nil {
		t.Fatal(err)
	}
}

// What the environment sets is shown as fixed and is not written into the file.
func TestTailnetSettingsFromEnvironment(t *testing.T) {
	useTailnet(t)
	t.Setenv("OPENDEEZER_TAILSCALE", "system")
	t.Setenv("OPENDEEZER_TAILSCALE_PEERS", "https://env.example.ts.net:8443")
	if err := applyTailnet(`{"discovery":"peers"}`); err != nil {
		t.Fatal(err)
	}
	st := waitTailnet(t, "off")
	cfg := st["config"].(map[string]any)
	managed, _ := json.Marshal(st["managed"])
	if cfg["provider"] != "system" || cfg["discovery"] != "peers" || string(managed) != `["provider","peers"]` {
		t.Fatal(st)
	}
	if saved, err := config.SavedTailnet(); err != nil || saved.Provider != "off" || len(saved.Peers) != 0 || saved.Discovery != "peers" {
		t.Fatal(saved, err)
	}
	t.Setenv("OPENDEEZER_TAILSCALE_PORT", "none")
	if st := waitTailnet(t, "off"); st["configError"] == "" {
		t.Fatal(st)
	}
}

// A player in the tailnet lets this device control what it plays, and may refuse to
// be told what to play. It is then not treated as a speaker for this device's queue.
func TestDeviceWithItsOwnMusic(t *testing.T) {
	var dev *fakeDevice
	commands := `["playPause","next"]`
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/opendeezer":
			_, _ = io.WriteString(w, `{"kind":"player","protocol":"opendeezer-connect/1","instance":"abababababababababababababababab","auth":["session"]}`)
		case "/whoami":
			_, _ = io.WriteString(w, `{"name":"rack","auth":"session","commands":`+commands+`}`)
		default:
			dev.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	trustOnce.Do(func() { x509.SetFallbackRoots(pool) })
	ending := control.State{State: "playing", PositionMS: 199500, DurationMS: 200000}
	count := func() int {
		mu.Lock()
		defer mu.Unlock()
		return finished
	}

	useListener(t)
	dev = &fakeDevice{slow: map[string]*heldTrack{}, gone: make(chan struct{})}
	if !connectDevice(srv.URL) || !playsOwnMusic() || currentTrack().ID != "50" {
		t.Fatal("not connected", currentTrack())
	}
	if dev.asked("/repeat") {
		t.Fatal("its repeat mode was changed")
	}
	DZDeviceNext()
	DZDevicePrev()
	if !dev.asked("/next") || !dev.asked("/prev") {
		t.Fatal("Next and Previous did not reach it", dev.got)
	}
	if err := playTrack("7", 1000); !errors.Is(err, errOwnMusic) || dev.asked("/play/track") {
		t.Fatal(err, dev.got)
	}
	before := count()
	setRemoteState(routedRemote(), ending)
	setRemoteState(routedRemote(), control.State{State: "stopped"})
	if count() != before {
		t.Fatal("the end of its song moved this queue")
	}
	DZDisconnectDevice()
	if routedRemote() != nil || playsOwnMusic() || currentTrack().ID == "50" || dev.asked("/stop") {
		t.Fatal("let go of it wrongly", currentTrack(), dev.got)
	}

	// One that takes songs is a speaker, as on the local network.
	commands = `["playPause","next","playTrack"]`
	if !connectDevice(srv.URL) || playsOwnMusic() || !dev.asked("/repeat") {
		t.Fatal("not connected as a speaker", dev.got)
	}
	setRemoteState(routedRemote(), ending)
	setRemoteState(routedRemote(), control.State{State: "stopped"})
	if count() != before+1 {
		t.Fatal("the end of the song did not move this queue")
	}
	if _ = playTrack("7", 1000); !dev.asked("/play/track") {
		t.Fatal(dev.got)
	}
	DZDisconnectDevice()
	if !dev.asked("/stop") {
		t.Fatal("it plays on unattended")
	}
}
