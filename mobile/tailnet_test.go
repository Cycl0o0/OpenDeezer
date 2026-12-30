// Lets this test binary trust the certificate of the made-up player below.
//go:debug x509usefallbackroots=1

package odmobile

import (
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/control"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/peers"
)

// A program sets its fallback roots only once. All test servers have the same certificate.
var trustOnce sync.Once

// scanRows runs a picker's scan and returns its rows for players of the tailnet.
func scanRows(t *testing.T, id int32) []map[string]any {
	t.Helper()
	var all, rows []map[string]any
	if err := json.Unmarshal([]byte(RunDeviceScan(id, 50)), &all); err != nil {
		t.Fatal(err)
	}
	for _, r := range all {
		if r["provider"] == "tailnet" {
			rows = append(rows, r)
		}
	}
	return rows
}

func TestTailnetPlayersAreListed(t *testing.T) {
	config.SetBaseDir(filepath.Join(t.TempDir(), "opendeezer"))
	t.Cleanup(func() { config.SetBaseDir("") })
	const desk = "https://desk.example.ts.net:8443"
	for _, typed := range []string{desk, " desk.example.ts.net:8443 ", desk + "/", desk + "/remote", desk + "/remote/", "HTTPS://Desk.example.ts.net:8443"} {
		if got := AddTailnetPlayer(typed); got != desk {
			t.Errorf("%q was saved as %q", typed, got)
		}
	}
	for _, typed := range []string{"", "http://desk.example.ts.net:8443", desk + "/other", "https://me:secret@desk.example.ts.net", "two words", "desk", "https://desk:8443"} {
		if got := AddTailnetPlayer(typed); got != "" {
			t.Errorf("%q was saved as %q", typed, got)
		}
	}
	if cfg, err := config.SavedTailnet(); err != nil || len(cfg.Peers) != 1 || cfg.Hosting() {
		t.Fatal(cfg, err)
	}
	if !RemoveTailnetPlayer(desk) || len(scanRows(t, NewDeviceScan())) != 0 {
		t.Fatal("still there")
	}

	// 127.0.0.1:1 refuses at once.
	if AddTailnetPlayer("127.0.0.1:1") == "" {
		t.Fatal("not saved")
	}
	rows := scanRows(t, NewDeviceScan())
	if len(rows) != 1 || rows[0]["name"] != "127.0.0.1:1" || rows[0]["addr"] != "https://127.0.0.1:1" || rows[0]["reachable"] != false || rows[0]["paired"] != false {
		t.Fatal(rows)
	}
	id := NewDeviceScan() // of a picker that was closed
	CancelDeviceScan(id)
	if rows := scanRows(t, id); len(rows) != 0 {
		t.Fatal(rows)
	}
}

// A player in the tailnet lets this device control what it plays, and may refuse to
// be told what to play. It is then not treated as a speaker for this device's queue.
func TestDeviceWithItsOwnMusic(t *testing.T) {
	dev := &fakeDevice{slow: map[string]*heldTrack{}, gone: make(chan struct{})}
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

	useListener(t)
	if AddTailnetPlayer(srv.URL) != srv.URL {
		t.Fatal("not saved")
	}
	if rows := scanRows(t, NewDeviceScan()); len(rows) != 1 || rows[0]["reachable"] != true {
		t.Fatal(rows)
	}
	if ConnectedOwnMusic() || !ConnectDevice(srv.URL) || !ConnectedOwnMusic() || ConnectedDevice() != srv.URL || currentTrackID() != "50" {
		t.Fatal("not connected", currentTrackID())
	}
	if dev.asked("/repeat") {
		t.Fatal("its repeat mode was changed")
	}
	DeviceNext()
	DevicePrev()
	if !dev.asked("/next") || !dev.asked("/prev") {
		t.Fatal("Next and Previous did not reach it", dev.got)
	}
	req := beginPlay()
	err := playTrack(req, "7", 1000)
	req.End()
	if !errors.Is(err, errOwnMusic) || PlayTrack("7", 1000) != PlayFailed || dev.asked("/play/track") {
		t.Fatal(err, dev.got)
	}
	before := FinishedCount()
	setRemoteState(routedRemote(), ending)
	setRemoteState(routedRemote(), control.State{State: "stopped"})
	if FinishedCount() != before {
		t.Fatal("the end of its song moved this queue")
	}
	DisconnectDevice()
	if ConnectedDevice() != "" || ConnectedOwnMusic() || currentTrackID() == "50" {
		t.Fatal("let go of it wrongly", currentTrackID())
	}
	if !ConnectDevice(srv.URL) {
		t.Fatal("not connected")
	}
	replaceListener(func() {}) // the listener changes
	time.Sleep(50 * time.Millisecond)
	if ConnectedDevice() != "" || dev.asked("/stop") {
		t.Fatal("it was stopped")
	}

	// One that takes songs is a speaker, as on the local network.
	commands = `["playPause","next","playTrack"]`
	if !ConnectDevice(srv.URL) || ConnectedOwnMusic() || !dev.asked("/repeat") {
		t.Fatal("not connected as a speaker", dev.got)
	}
	setRemoteState(routedRemote(), ending)
	setRemoteState(routedRemote(), control.State{State: "stopped"})
	if FinishedCount() != before+1 {
		t.Fatal("the end of the song did not move this queue")
	}
	if PlayTrack("7", 1000) != PlayStarted || !dev.asked("/play/track") {
		t.Fatal(dev.got)
	}
	DisconnectDevice()
	if !dev.asked("/stop") {
		t.Fatal("it plays on unattended")
	}
	if strings.Contains(RunDeviceScan(NewDeviceScan(), 50), `"error"`) || peers.Paired(srv.URL) {
		t.Fatal("wrong rows")
	}
}
