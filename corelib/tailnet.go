package main

// Tailscale for the native GUIs: which devices the picker lists, and this device as
// a player in the user's tailnet. The settings are those of the terminal client
// (tailnet.json), so both agree on one computer.

/*
#include <stdlib.h>
#include <string.h>
*/
import "C"

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unsafe"

	qrcode "github.com/skip2/go-qrcode"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/control"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/controlhost"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/discovery"
	odlog "github.com/Cycl0o0/OpenDeezer/v4/internal/log"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/peers"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/tailnet/system"
)

// Replaced by the tests, which must not touch an installed daemon.
var (
	searchTailnet = system.NewSuggestions().Search
	openTailnet   = func(ctx context.Context, cfg config.Tailnet, hosts *controlhost.Manager, player system.Factory) (tailnetPlayer, error) {
		h, err := system.Open(ctx, cfg, hosts, player)
		if err != nil {
			return tailnetPlayer{}, err
		}
		return tailnetPlayer{h.Origin, h.Player, h}, nil
	}
	hostsTailnet = runtime.GOOS == "linux"
)

type tailnetPlayer struct {
	origin string
	server *control.Server
	run    interface {
		Done() <-chan struct{}
		Err() error
		Close()
	}
}

// tailnet is this device as a player. Starting and stopping happen with lifecycleMu
// held, mu guards the fields for readers.
var tailnet struct {
	mu        sync.Mutex
	cfg       config.Tailnet // what the player was started with
	owner     string         // Deezer account it serves
	state     string         // "off", "starting", "ready" or "error"
	err       error
	player    tailnetPlayer
	cancel    context.CancelFunc
	started   chan struct{} // closed when the attempt to start is over
	searchErr error         // of the last picker
}

// tailnetDevice is a picker row. The fields after Device are missing for devices of
// the local network.
type tailnetDevice struct {
	discovery.Device
	Provider  string `json:"provider"`
	Reachable bool   `json:"reachable"`
	Paired    bool   `json:"paired"`
}

// scanDevices serves a picker. Whoever chose Tailscale chose it instead of the search
// on the local network, as in the terminal client.
func scanDevices(id int32, timeout time.Duration) any {
	cfg, err := config.LoadTailnet(nil)
	if err != nil {
		odlog.Warn("tailscale: %v", err)
	}
	if err != nil || cfg.Provider != "system" {
		return peers.RunScan(id, timeout, selfControlPort())
	}
	rows := []tailnetDevice{}
	peers.WithScan(id, func(ctx context.Context) {
		var found []system.Suggestion
		var err error
		var wg sync.WaitGroup
		if cfg.Suggests() {
			wg.Go(func() { found, err = searchTailnet(ctx, cfg) })
		}
		// Names from the tailnet take longer to look up than local addresses.
		up := peers.Reachable(ctx, max(timeout, 2*time.Second), cfg.Peers)
		wg.Wait()
		if ctx.Err() != nil {
			return
		}
		tailnet.mu.Lock()
		tailnet.searchErr = err
		tailnet.mu.Unlock()
		add := func(name, origin string, reachable bool) {
			rows = append(rows, tailnetDevice{discovery.Device{Name: name, Addr: origin}, "tailnet", reachable, peers.Paired(origin)})
		}
		for i, origin := range cfg.Peers {
			add(strings.TrimPrefix(origin, "https://"), origin, up[i])
		}
		for _, s := range found {
			peers.Route(s.Origin, s.Owner, s.Dial)
			add(s.Name, s.Origin, true)
		}
	})
	return rows
}

// startTailnet makes this device a player in the tailnet if the settings say so. A
// player that already runs with them goes on, so its paired devices stay paired. Call
// it with lifecycleMu held.
func startTailnet(c *deezer.Client) {
	cfg, err := config.LoadTailnet(nil)
	if err != nil {
		odlog.Warn("tailscale: %v", err)
	}
	if c == nil || err != nil || !cfg.Hosting() {
		stopTailnet()
		return
	}
	t := &tailnet
	owner := c.Account().UserID
	t.mu.Lock()
	same := (t.state == "ready" || t.state == "starting") && t.owner == owner &&
		t.cfg.Host == cfg.Host && t.cfg.Port == cfg.Port && slices.Equal(t.cfg.Controllers, cfg.Controllers) &&
		slices.Equal(t.cfg.Allow, cfg.Allow) // a pairing never outlives the permissions it was made with
	t.mu.Unlock()
	if same {
		return
	}
	stopTailnet()
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{})
	t.mu.Lock()
	t.cfg, t.owner, t.state, t.err, t.cancel, t.started = cfg, owner, "starting", nil, cancel, started
	t.mu.Unlock()
	id, dev := clientInfo()
	// The first certificate can take a minute.
	go func() {
		p, err := openTailnet(ctx, cfg, &hosts, func(cc control.Config) *control.Server {
			s := control.New(cc, engineState, engineAccount, engineCommands(), c)
			s.SetVersion(coreVersion)
			s.SetClientInfo(id, dev)
			return s
		})
		t.mu.Lock()
		if err != nil {
			t.state, t.err = "error", err
			odlog.Warn("tailscale: %v", err)
		} else {
			t.state, t.player = "ready", p
			odlog.Info("tailscale player on %s", p.origin)
		}
		close(started)
		t.mu.Unlock()
		if err != nil {
			return
		}
		<-p.run.Done()
		t.mu.Lock()
		if t.player.run == p.run { // ended by itself, not by stopTailnet
			t.state, t.err, t.player = "error", p.run.Err(), tailnetPlayer{}
			odlog.Warn("tailscale player stopped: %v", t.err)
		}
		t.mu.Unlock()
	}()
}

// stopTailnet closes the player's sockets and ends its pairings before it returns.
// Call it with lifecycleMu held.
func stopTailnet() {
	t := &tailnet
	t.mu.Lock()
	p, cancel, started := t.player, t.cancel, t.started
	t.player = tailnetPlayer{} // its end is wanted from here on
	t.mu.Unlock()
	if cancel != nil {
		cancel()
		<-started
	}
	t.mu.Lock()
	if p.run == nil {
		p = t.player // it got ready in the meantime
	}
	t.state, t.err, t.player, t.cancel, t.started, t.owner = "off", nil, tailnetPlayer{}, nil, nil, ""
	t.mu.Unlock()
	if p.run != nil {
		p.run.Close()
	}
}

// tailnetErrors names what went wrong, for a GUI to say it in its language.
var tailnetErrors = []struct {
	err  error
	name string
}{
	{system.ErrUnsupported, "unsupported"},
	{system.ErrDaemon, "daemon"},
	{system.ErrOffline, "offline"},
	{system.ErrCertificate, "certificate"},
	{system.ErrInterface, "interface"},
	{system.ErrIdentity, "identity"},
	{system.ErrChanged, "changed"},
	{controlhost.ErrIngressConflict, "lan"},
}

func tailnetErrorName(err error) string {
	if err == nil {
		return ""
	}
	for _, e := range tailnetErrors {
		if errors.Is(err, e.err) {
			return e.name
		}
	}
	return "other"
}

func tailnetStatus() map[string]any {
	cfg, err := config.LoadTailnet(nil)
	if err != nil {
		cfg, _ = config.SavedTailnet()
	}
	if cfg.Peers == nil {
		cfg.Peers = []string{}
	}
	if cfg.Allow == nil {
		cfg.Allow = []string{}
	}
	text := func(err error) string {
		if err == nil {
			return ""
		}
		return err.Error()
	}
	t := &tailnet
	t.mu.Lock()
	defer t.mu.Unlock()
	state := t.state
	if state == "" {
		state = "off"
	}
	return map[string]any{
		"version": 1,
		"config": map[string]any{
			"provider": cfg.Provider, "host": cfg.Host, "port": cfg.Port, "discovery": cfg.Discovery, "peers": cfg.Peers,
			"allow": cfg.Allow,
		},
		"configError": text(err),
		"managed":     config.TailnetEnv(),
		// Both need the daemon's local interface, which is only checked on Linux.
		"canHost": hostsTailnet, "canSuggest": hostsTailnet,
		"state": state, "origin": t.player.origin,
		"pairing": t.player.server != nil && t.player.server.PairingCode() != "",
		"error":   tailnetErrorName(t.err), "errorText": text(t.err),
		"searchError": tailnetErrorName(t.searchErr), "searchErrorText": text(t.searchErr),
	}
}

// DZTailnetStatusJSON returns a malloc'd JSON string (free with DZFree) with the
// Tailscale settings and what this device's player is doing:
//
//	{"version":1,"config":{"provider","host","port","discovery","peers","allow"},
//	 "configError":"","managed":["port"],"canHost":bool,"canSuggest":bool,
//	 "state":"off|starting|ready|error","origin":"https://…","pairing":bool,
//	 "error":"","errorText":"","searchError":"","searchErrorText":""}
//
// "managed" are settings of the environment, which the user cannot change here. An
// error is one of unsupported, daemon, offline, certificate, interface, identity,
// changed, lan or other, with an English text. The pairing code is not included.
// "allow" is what paired devices may do besides playback: any of queue, library and
// history. Changing it restarts the player, and every device has to pair again.
//
//export DZTailnetStatusJSON
func DZTailnetStatusJSON() *C.char { return jsonStr(tailnetStatus(), nil) }

// DZApplyTailnetConfig saves the settings in js, an object with any of the "config"
// fields above, and starts or stops the player accordingly. It returns "" or an
// English error text, to be freed with DZFree. Starting goes on in the background:
// see DZTailnetStatusJSON. Applying the same settings again retries after an error.
// Blocking: call it off the UI thread.
//
//export DZApplyTailnetConfig
func DZApplyTailnetConfig(js *C.char) *C.char {
	if err := applyTailnet(C.GoString(js)); err != nil {
		return C.CString(err.Error())
	}
	return C.CString("")
}

func applyTailnet(js string) error {
	lifecycleMu.Lock()
	defer lifecycleMu.Unlock()
	cfg, err := config.SavedTailnet()
	if err != nil {
		return err
	}
	d := json.NewDecoder(bytes.NewReader([]byte(js)))
	d.DisallowUnknownFields()
	if d.Decode(&cfg) != nil || d.Decode(new(any)) != io.EOF {
		return errors.New("invalid Tailscale settings")
	}
	if err := config.SaveTailnet(cfg); err != nil {
		return err
	}
	startTailnet(curClient())
	return nil
}

// DZTailnetPair opens the player's pairing window for five minutes and returns the
// single-use code, or "" when no player runs. Free it with DZFree.
//
//export DZTailnetPair
func DZTailnetPair() *C.char { return C.CString(pairTailnet()) }

func pairTailnet() string {
	t := &tailnet
	t.mu.Lock()
	defer t.mu.Unlock()
	switch {
	case t.player.server == nil:
		return ""
	case t.cfg.Browser():
		return t.player.server.EnablePairing()
	default:
		return t.player.server.EnableConnectPairing()
	}
}

// DZTailnetRevoke ends the pairing of every device in the tailnet. The player stays.
//
//export DZTailnetRevoke
func DZTailnetRevoke() {
	tailnet.mu.Lock()
	defer tailnet.mu.Unlock()
	if s := tailnet.player.server; s != nil {
		s.RevokeGrants()
	}
}

// DZTailnetQRPNG returns the address of the player's web remote as a QR code: a
// malloc'd PNG (free with DZFreeBytes) and its size in *outLen. nil/0 when there is
// none. It does not contain the pairing code.
//
//export DZTailnetQRPNG
func DZTailnetQRPNG(outLen *C.int) *C.uchar {
	*outLen = 0
	tailnet.mu.Lock()
	origin, browser := tailnet.player.origin, tailnet.cfg.Browser()
	tailnet.mu.Unlock()
	if origin == "" || !browser {
		return nil
	}
	b, err := qrcode.Encode(origin+"/remote", qrcode.Medium, 512)
	if err != nil || len(b) == 0 {
		return nil
	}
	p := C.malloc(C.size_t(len(b)))
	if p == nil {
		return nil
	}
	C.memcpy(p, unsafe.Pointer(&b[0]), C.size_t(len(b)))
	*outLen = C.int(len(b))
	return (*C.uchar)(p)
}
