package ui

import (
	"context"
	"errors"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/control"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/controlhost"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/tailnet/system"
	"github.com/charmbracelet/lipgloss"
	qrcode "github.com/skip2/go-qrcode"
)

func TestTailnetConflictBeforeDaemon(t *testing.T) {
	m := interactionModel(screenWebRemote)
	defer m.hosts.Close()
	s := control.New(control.Config{Addr: "127.0.0.1:0"}, func() control.State { return control.State{} }, nil, control.Commands{}, nil)
	if err := m.hosts.Start(controlhost.LAN, s); err != nil {
		t.Fatal(err)
	}
	cfg := config.Tailnet{Provider: "system", Host: "both", Port: 8443}
	if !errors.Is(m.ConfigureTailnet(cfg), controlhost.ErrIngressConflict) || m.startTailnet() != nil {
		t.Fatal("conflicting host attempted daemon startup")
	}
}

func TestManualTailnetPicker(t *testing.T) {
	m := interactionModel(screenRemote)
	const origin = "https://desk.example:8443"
	if err := m.ConfigureTailnet(config.Tailnet{Provider: "system", Host: "off", Peers: []string{origin}}); err != nil {
		t.Fatal(err)
	}
	if m.startTailnet() != nil {
		t.Fatal("controller opened a host")
	}
	list := m.discoverDevicesCmd()().(devicesDiscoveredMsg)
	if len(list.peers) != 1 || list.peers[0].Addr != origin {
		t.Fatal(list)
	}
	for _, addr := range []string{"desk:8443", "http://desk:8443"} {
		if msg := m.remoteConnectCmd(addr, true)().(remoteConnMsg); msg.err == nil || msg.needsPairing {
			t.Fatal("insecure manual connection")
		}
	}
}

// The players that answered come after the saved ones. When the daemon cannot be
// asked, the saved ones are still there, with the reason.
func TestTailnetSuggestionsInPicker(t *testing.T) {
	const saved, found = "https://desk.example:8443", "https://rack.example.ts.net:8443"
	m := interactionModel(screenMenu)
	m.client = deezer.New("")
	if err := m.ConfigureTailnet(config.Tailnet{Provider: "system", Host: "off", Port: 8443, Peers: []string{saved}}); err != nil || m.tail.search != nil {
		t.Fatal("asked without being told to", err)
	}
	if err := m.ConfigureTailnet(config.Tailnet{Provider: "system", Host: "off", Port: 8443, Discovery: "peers", Peers: []string{saved}}); err != nil || m.tail.search == nil {
		t.Fatal(err)
	}
	dialled := 0
	var fail error
	m.tail.search = func(ctx context.Context, cfg config.Tailnet) ([]system.Suggestion, error) {
		if fail != nil {
			return nil, fail
		}
		return []system.Suggestion{{Name: "rack", Origin: found, Owner: "nRack/7", Dial: func(context.Context, string, string) (net.Conn, error) {
			dialled++
			return nil, system.ErrGone
		}}}, nil
	}
	pick := func() []string {
		m.Update(m.discoverDevicesCmd()())
		var addrs []string
		for _, it := range m.list.Items() {
			if r, ok := it.(row); ok && r.kind == rowPeer {
				addrs = append(addrs, r.peerAddr)
			}
		}
		return addrs
	}
	if got := pick(); !slices.Equal(got, []string{saved, found}) || m.status != "" || dialled != 0 {
		t.Fatal(got, m.status, dialled)
	}
	if msg := m.remoteConnectCmd(found, false)().(remoteConnMsg); !errors.Is(msg.err, system.ErrGone) || msg.needsPairing || dialled != 1 {
		t.Fatal(msg.err, dialled)
	}
	fail = system.ErrDaemon
	if got := pick(); !slices.Equal(got, []string{saved}) || !strings.Contains(m.status, fail.Error()) {
		t.Fatal(got, m.status)
	}
}

func TestTailnetPairingKeepsEntireQRorManualURL(t *testing.T) {
	const url = "https://desk.example.ts.net:8443/remote"
	const code = "123456"
	q, err := qrcode.New(url, qrcode.Medium)
	if err != nil {
		t.Fatal(err)
	}
	qr := strings.TrimRight(q.ToSmallString(false), "\n")
	width, height := lipgloss.Width(qr), lipgloss.Height(qr)+3
	if width < len(url) {
		width = len(url)
	}
	for _, size := range [][2]int{{80, 18}, {22, 11}, {width, height - 1}, {width, height}, {120, 42}} {
		w, h := size[0], size[1]
		view := padTo(tailnetPairingLines(url, code, qr, w, h), h)
		if !strings.Contains(view, "Code: "+code) || !strings.Contains(strings.ReplaceAll(view, "\n", ""), url) {
			t.Fatalf("missing manual pairing at %dx%d", w, h)
		}
		if w >= width && h >= height {
			if !strings.Contains(view, qr) {
				t.Fatalf("complete QR missing at %dx%d", w, h)
			}
		} else if strings.ContainsAny(view, "▀▄█") || !strings.Contains(view, "QR needs") {
			t.Fatalf("partial QR at %dx%d", w, h)
		}
	}
}

func TestTailnetOnlyPublishesStateAndOutgoingID(t *testing.T) {
	m := ctrlPublishModel()
	m.ctrl = nil
	m.tail.host = &system.Runtime{}
	m.finished = make(chan trackFinishedMsg, 1)
	tracks := testTracks(2)
	m.q.Set(tracks, 0)
	m.publishControl()
	if snap := m.ctrlState.Load(); snap == nil || snap.Track.ID != tracks[0].ID {
		t.Fatal("no snapshot without loopback")
	}
	// Use a paired test listener to exercise event delivery without overlay
	// DNS or device privileges. The provider test covers the same path over TLS.
	srv := control.New(control.Config{Addr: "127.0.0.1:0", WebRemote: true}, func() control.State { return *m.ctrlState.Load() }, nil, control.Commands{}, nil)
	if err := m.hosts.Start(controlhost.WebRemote, srv); err != nil {
		t.Fatal(err)
	}
	defer m.hosts.Close()
	rc := control.NewClient("http://"+srv.Addr(), "", "")
	token, err := rc.Pair(srv.EnablePairing())
	if err != nil {
		t.Fatal(err)
	}
	rc.SetSession(token, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	events, err := rc.EventsTyped(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if first, ok := <-events; !ok || first.State == nil || first.State.Track.ID != tracks[0].ID {
		t.Fatal("missing initial state")
	}
	m.finished <- m.finishSnapshot(false)
	// A user selected a different item while the finish message was waiting.
	m.q.Set(tracks[1:], 0)
	m.publishControl()
	m.Update(m.waitFinish()())
	for event := range events {
		if event.Finished != nil {
			if event.Finished.TrackID != tracks[0].ID {
				t.Fatal("reported replacement track as finished")
			}
			return
		}
	}
	t.Fatal("no finished event with local API disabled")
}
