package ui

import (
	"context"
	"strings"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/control"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/discovery"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/i18n"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/peers"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/tailnet/system"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	qrcode "github.com/skip2/go-qrcode"
)

// Desired settings live on the update loop. The runtime owns the active sockets
// and is never copied into a status or log record.
type tailnetState struct {
	cfg        config.Tailnet
	host       *system.Runtime
	cancel     context.CancelFunc
	generation uint64
	starting   bool
	err        error
	qr         string
	search     func(context.Context, config.Tailnet) ([]system.Suggestion, error) // set when the user asked for suggestions
}

type tailnetMsg struct {
	generation uint64
	host       *system.Runtime
	err        error
}

func (m *Model) ConfigureTailnet(cfg config.Tailnet) error {
	m.tail.cfg = cfg
	if cfg.Suggests() {
		m.tail.search = system.NewSuggestions().Search
	}
	if cfg.Hosting() {
		m.tail.err = m.hosts.CheckDirect()
		return m.tail.err
	}
	return nil
}

// Start only after login and never open a pairing window automatically.
func (m *Model) startTailnet() tea.Cmd {
	t := &m.tail
	if !t.cfg.Hosting() || t.starting || t.host != nil {
		return nil
	}
	if err := m.hosts.CheckDirect(); err != nil {
		t.err = err
		m.status = err.Error()
		return nil
	}
	t.generation++
	ctx, cancel := context.WithCancel(context.Background())
	t.cancel = cancel
	t.starting = true
	t.err = nil
	gen, cfg := t.generation, t.cfg
	m.status = i18n.T("Tailscale HTTPS certificate issuance publishes this player’s DNS name in public certificate logs")
	send, client, hist := m.ctrlSend, m.client, m.hist
	status, account := m.ctrlState.Load, m.acctSnap.Load
	hosts := &m.hosts
	return func() tea.Msg {
		h, err := system.Open(ctx, cfg, hosts, func(cc control.Config) *control.Server {
			s := control.New(cc, func() control.State {
				if p := status(); p != nil {
					return *p
				}
				return control.State{State: "stopped"}
			}, func() control.Account {
				if a := account(); a != nil {
					return *a
				}
				return control.Account{}
			}, buildControlCommands(send, client, hist), client)
			s.SetVersion(Version)
			s.SetClientInfo("tui", "OpenDeezer TUI")
			return s
		})
		return tailnetMsg{gen, h, err}
	}
}

func (m *Model) tailnetResult(msg tailnetMsg) tea.Cmd {
	t := &m.tail
	if msg.generation != t.generation {
		if msg.host != nil {
			msg.host.Close()
		}
		return nil
	}
	t.starting = false
	if msg.err != nil {
		t.err = msg.err
		m.status = "Tailscale: " + msg.err.Error()
		if t.cancel != nil {
			t.cancel()
			t.cancel = nil
		}
		if t.host != nil {
			t.host.Close()
			t.host = nil
		}
		t.qr = ""
		return nil
	}
	h := msg.host
	t.host = h
	m.publishControl()
	m.status = "Tailscale HTTPS · " + h.Origin + " · " + i18n.T("Web Remote: y to pair")
	return func() tea.Msg {
		<-h.Done()
		return tailnetMsg{generation: msg.generation, err: h.Err()}
	}
}

func (m *Model) stopTailnet() {
	t := &m.tail
	t.generation++
	if t.cancel != nil {
		t.cancel()
		t.cancel = nil
	}
	if t.host != nil {
		t.host.Close()
		t.host = nil
	}
	t.starting = false
	t.err = nil
	t.qr = ""
}

func (m *Model) tailnetKey(key string) tea.Cmd {
	t := &m.tail
	if key == "x" {
		m.stopTailnet()
		m.status = i18n.T("Tailscale player stopped")
		return nil
	}
	if key == "g" {
		return m.startTailnet()
	}
	if t.host == nil || t.host.Err() != nil {
		return nil
	}
	s := t.host.Player
	switch key {
	case "v":
		s.RevokeGrants()
		t.qr = ""
		m.status = i18n.T("Tailscale pairing and sessions revoked")
	case "y":
		t.qr = ""
		if t.cfg.Browser() {
			if s.EnablePairing() == "" {
				m.status = i18n.T("failed to generate pairing code")
				return nil
			}
			if q, err := qrcode.New(t.host.Origin+"/remote", qrcode.Medium); err == nil {
				t.qr = q.ToSmallString(false)
			}
		} else if s.EnableConnectPairing() == "" {
			m.status = i18n.T("failed to generate pairing code")
			return nil
		}
		m.status = i18n.T("Tailscale pairing window open for five minutes")
	}
	return nil
}

func (m *Model) tailnetLines() []string {
	t := &m.tail
	if t.cfg.Provider != "system" {
		return nil
	}
	mode := i18n.T("manual HTTPS")
	if t.cfg.Suggests() {
		mode = i18n.T("asks your devices")
	}
	lines := []string{"Tailscale · " + t.cfg.Host + " · " + mode}
	switch {
	case t.starting:
		lines = append(lines, i18n.T("Checking daemon and HTTPS certificate… · x cancel"))
	case t.err != nil:
		lines = append(lines, t.err.Error(), i18n.T("g retry · x stop"))
	case t.host != nil && t.host.Err() == nil:
		u := t.host.Origin
		if t.cfg.Browser() {
			u += "/remote"
		}
		lines = append(lines, u, i18n.T("y pair · v revoke all · x stop"))
	case t.cfg.Hosting():
		lines = append(lines, i18n.T("Stopped · g start"))
	default:
		lines = append(lines, i18n.T("Controller only"))
	}
	return append(lines, "")
}

// A clipped QR still looks scannable. Keep every quiet-zone cell or
// give the user the complete origin and a separate single-use code.
func tailnetPairingLines(url, code, qr string, width, rows int) []string {
	width = max(width, 1)
	lines := []string{i18n.T("Code") + ": " + code}
	// The URL contains only the validated ASCII origin and optional /remote.
	for len(url) > width {
		lines = append(lines, url[:width])
		url = url[width:]
	}
	lines = append(lines, url)
	if qr != "" {
		block := strings.Split(strings.TrimRight(qr, "\n"), "\n")
		w, h := lipgloss.Width(qr), len(lines)+len(block)+1
		if width >= w && rows >= h {
			lines = append(lines, block...)
		} else {
			lines = append(lines, i18n.Tf("QR needs %d×%d", w, h))
		}
	}
	return append(lines, i18n.T("y new code · v revoke · x stop"))
}

func (m *Model) tailnetPairingView(rows int) string {
	t := &m.tail
	if t.host == nil || t.host.Err() != nil || m.ctrlEditToken {
		return ""
	}
	code := t.host.Player.PairingCode()
	if code == "" {
		return ""
	}
	u := t.host.Origin
	if t.cfg.Browser() {
		u += "/remote"
	}
	return padTo(tailnetPairingLines(u, code, t.qr, m.width, rows), rows)
}

// tailnetPeers lists the saved origins, then the players that answered. A failed
// search still leaves the saved ones.
func (t tailnetState) tailnetPeers(ctx context.Context) ([]discovery.Device, error) {
	devices := manualTailnetPeers(ctx, t.cfg.Peers)
	if t.search == nil {
		return devices, nil
	}
	found, err := t.search(ctx, t.cfg)
	for _, s := range found {
		peers.Route(s.Origin, s.Owner, s.Dial)
		devices = append(devices, discovery.Device{Name: s.Name, Addr: s.Origin})
	}
	return devices, err
}

func manualTailnetPeers(ctx context.Context, origins []string) []discovery.Device {
	var devices []discovery.Device
	for _, origin := range origins {
		if ctx.Err() != nil {
			return nil
		}
		devices = append(devices, discovery.Device{Name: origin, Addr: origin})
	}
	return devices
}
