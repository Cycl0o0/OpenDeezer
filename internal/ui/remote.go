package ui

import (
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/control"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/discovery"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/i18n"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/peers"
	tea "github.com/charmbracelet/bubbletea"
)

// normalizePeer turns user input into a base URL + host:port (default port 7654).
func normalizePeer(addr string) (base, hostport string) {
	return config.NormalizePeer(addr)
}

// remoteConnectCmd connects to a peer's control API: verify with /whoami, grab
// initial status. Auth always uses our own Deezer user id (same-account); the
// local token is sent ONLY for a trusted (manually-typed) address — never to a
// discovered device, whose advertisement is unauthenticated and spoofable, so we
// must not leak the shared token to it.
func (m *Model) remoteConnectCmd(addr string, trusted bool) tea.Cmd {
	base, hostport := normalizePeer(addr)
	if base == "" {
		return func() tea.Msg {
			return remoteConnMsg{err: fmt.Errorf("%s", i18n.T("enter a host or host:port"))}
		}
	}
	token := ""
	if trusted {
		token = LoadControl().Token
	}
	account := m.client.UserID()
	return func() tea.Msg {
		rc := peers.Client(hostport, token, account)
		who, err := rc.Whoami()
		if err != nil {
			return remoteConnMsg{err: err}
		}
		// /whoami is open to everyone. Only an authenticated request proves the peer
		// will obey, so don't claim a connection without one.
		st, err := rc.Status()
		if err != nil {
			return remoteConnMsg{
				err: err, addr: hostport, name: who.Name,
				needsPairing: rc.NeedsPairing(err), trusted: trusted,
			}
		}
		return remoteConnMsg{
			client: rc, addr: hostport, name: who.Name,
			clientType: who.Client, version: who.Version, state: st,
		}
	}
}

// pairCmd sends the typed code to the peer and, once paired, connects to it.
func (m *Model) pairCmd(addr, code string, trusted bool) tea.Cmd {
	connect := m.remoteConnectCmd(addr, trusted)
	return func() tea.Msg {
		if err := peers.Pair(addr, code); err != nil {
			return pairFailedMsg{err: err}
		}
		return connect()
	}
}

// pairFailedMsg leaves the code prompt open for another try.
type pairFailedMsg struct{ err error }

// openPairPrompt asks for the code the peer at msg.addr shows.
func (m *Model) openPairPrompt(msg remoteConnMsg) {
	m.remoteAddr, m.remoteName, m.pairTrusted = msg.addr, msg.name, msg.trusted
	m.search.SetValue("")
	m.search.Focus()
	m.screen = screenRemotePair
	m.status = ""
}

func (m *Model) handlePairKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.search.Blur()
		m.screen = screenMenu
		m.list.Title = "OpenDeezer"
		m.list.SetItems(m.menuRows())
		m.list.ResetSelected()
		m.status = ""
		return m, nil
	case "enter":
		code := strings.TrimSpace(m.search.Value())
		if code == "" || m.loading {
			return m, nil
		}
		m.loading = true
		m.status = i18n.T("Connecting…")
		return m, m.pairCmd(m.remoteAddr, code, m.pairTrusted)
	}
	var cmd tea.Cmd
	m.search, cmd = m.search.Update(msg)
	return m, cmd
}

// remotePairView renders the pairing-code prompt.
func (m *Model) remotePairView(rows int) string {
	name := m.remoteName
	if name == "" {
		name = m.remoteAddr
	}
	lines := []string{
		"📡 " + i18n.T("Remote control") + " — " + name,
		"",
		i18n.T("This device requires pairing. Turn on the phone remote there and type its 6-digit code:"),
		"  " + m.search.View(),
		"",
		i18n.T("enter connect · esc cancel"),
	}
	if m.status != "" {
		lines = append(lines, "", m.status)
	}
	return padTo(lines, rows)
}

// discoverDevicesCmd scans the LAN for OpenDeezer Connect devices and enriches
// each with what it's currently playing (best-effort, needs same-account auth).
func (m *Model) discoverDevicesCmd() tea.Cmd {
	account := m.client.UserID()
	selfPort := 0
	if m.ctrl != nil {
		if _, port, err := net.SplitHostPort(m.ctrl.Addr()); err == nil {
			selfPort, _ = strconv.Atoi(port)
		}
	}
	return func() tea.Msg {
		devs, _ := discovery.Discover(700*time.Millisecond, selfPort, config.PeerHostPorts()...)
		devs = mergeConfiguredPeers(devs, account)
		found := make([]peerDevice, 0, len(devs))
		for _, d := range devs {
			np := ""
			// account-only: never send the token to an unverified discovered peer.
			rc := peers.Client(d.Addr, "", account)
			if st, err := rc.Status(); err == nil && st.Track != nil {
				np = st.Track.Title
				if st.Track.Artist != "" {
					np += " — " + st.Track.Artist
				}
			}
			found = append(found, peerDevice{dev: d, nowPlaying: np})
		}
		return devicesDiscoveredMsg{peers: found}
	}
}

// mergeConfiguredPeers adds manually-listed peers (config) not found by discovery
// — querying each /whoami for name/type/version. Lets Connect reach peers over
// unicast-only networks (Tailscale/VPN) with no multicast/broadcast.
func mergeConfiguredPeers(devs []discovery.Device, account string) []discovery.Device {
	configured := config.LoadPeers()
	if len(configured) == 0 {
		return devs
	}
	seen := map[string]bool{}
	for _, d := range devs {
		seen[d.Addr] = true
	}
	for _, p := range configured {
		base, hp := config.NormalizePeer(p)
		if base == "" || seen[hp] {
			continue
		}
		seen[hp] = true
		name, client, version := hp, "", ""
		if who, err := control.NewClient(base, "", account).Whoami(); err == nil {
			if who.Name != "" {
				name = who.Name
			}
			client, version = who.Client, who.Version
		}
		devs = append(devs, discovery.Device{Name: name, Addr: hp, Client: client, Version: version})
	}
	return devs
}

// remotePollCmd fetches the peer's current status.
func remotePollCmd(rc *control.Client) tea.Cmd {
	return func() tea.Msg {
		st, err := rc.Status()
		return remoteStateMsg{state: st, err: err}
	}
}

// remoteCmd runs a peer command and reports the resulting status.
func remoteCmd(call func() (control.State, error)) tea.Cmd {
	return func() tea.Msg {
		st, err := call()
		return remoteStateMsg{state: st, err: err}
	}
}

// handleRemoteKey drives the connected peer from the remote-control screen.
func (m *Model) handleRemoteKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	rc := m.remote
	if rc == nil {
		m.screen = screenMenu
		return m, nil
	}
	switch msg.String() {
	case "esc", "backspace":
		// Non-destructive detach: leaving the remote screen stops *driving* the
		// peer, but must NOT stop its music (disconnect != stop). Crucially, no
		// synchronous HTTP call here — an unreachable peer would otherwise freeze
		// the update loop for the client's full timeout (B18). Use 'S' to stop the
		// peer explicitly when leaving.
		m.remote = nil
		m.remoteState = control.State{}
		m.screen = screenMenu
		m.status = i18n.T("Disconnected from remote")
		return m, nil
	case "S":
		// Stop the peer's playback AND detach. The Stop runs as a tea.Cmd (off the
		// update loop) so an unreachable peer can't block; its result is discarded
		// since we've already left the screen.
		m.remote = nil
		m.remoteState = control.State{}
		m.screen = screenMenu
		m.status = i18n.T("Stopped remote and disconnected")
		return m, remoteStopDetachCmd(rc)
	case "ctrl+c", "Q":
		m.shutdown() // same cleanup + resume-save as the other quit paths
		return m, tea.Quit
	case " ":
		return m, remoteCmd(rc.PlayPause)
	case "l":
		// Show the connected peer's now-playing lyrics (the peer drives position).
		if m.remoteState.Track == nil {
			return m, nil
		}
		t := remoteTrack(m.remoteState.Track)
		m.toggleScreen(screenLyrics)
		if m.screen == screenLyrics && (m.lyrics == nil || m.lyricsTrack != t.ID) {
			m.lyricsTrack = t.ID
			m.loading = true
			m.status = i18n.T("Loading…")
			return m, m.lyricsCmd(t)
		}
		return m, nil
	case "n":
		return m, remoteCmd(rc.Next)
	case "p":
		return m, remoteCmd(rc.Prev)
	case "s":
		return m, remoteCmd(rc.Stop)
	case "r":
		return m, remoteCmd(rc.CycleRepeat)
	case "z":
		return m, remoteCmd(rc.ToggleShuffle)
	case "+", "=":
		return m, remoteVolumeCmd(rc, m.remoteState.Volume+0.1)
	case "-", "_":
		return m, remoteVolumeCmd(rc, m.remoteState.Volume-0.1)
	case "left":
		return m, remoteSeekCmd(rc, m.remoteState.PositionMS-10000)
	case "right":
		return m, remoteSeekCmd(rc, m.remoteState.PositionMS+10000)
	}
	return m, nil
}

// remoteVolumeCmd sets the peer's volume (clamped to [0,1]).
func remoteVolumeCmd(rc *control.Client, v float64) tea.Cmd {
	v = clamp01(v)
	return remoteCmd(func() (control.State, error) { return rc.SetVolume(v) })
}

// remoteSeekCmd seeks the peer to ms (negative clamps to the start).
func remoteSeekCmd(rc *control.Client, ms int64) tea.Cmd {
	if ms < 0 {
		ms = 0
	}
	return remoteCmd(func() (control.State, error) { return rc.Seek(ms) })
}

// remoteSetRepeatCmd forwards an absolute repeat mode (off|all|one) to the peer.
func remoteSetRepeatCmd(rc *control.Client, mode string) tea.Cmd {
	return remoteCmd(func() (control.State, error) { return rc.SetRepeat(mode) })
}

// remoteSetShuffleCmd forwards an absolute shuffle state to the peer.
func remoteSetShuffleCmd(rc *control.Client, on bool) tea.Cmd {
	return remoteCmd(func() (control.State, error) { return rc.SetShuffle(on) })
}

// remoteStopDetachCmd stops the peer's playback in the background after the user
// has already left the remote screen (the 'S' key). Runs off the update loop so
// an unreachable peer can't block it, and discards the result — we no longer
// drive the peer.
func remoteStopDetachCmd(rc *control.Client) tea.Cmd {
	if rc == nil {
		return nil
	}
	return func() tea.Msg {
		_, _ = rc.Stop()
		return nil
	}
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// remoteEntryView is the connect screen (address input).
func (m *Model) remoteEntryView(rows int) string {
	lines := []string{
		"📡 " + i18n.T("Remote control") + " — " + i18n.T("drive another OpenDeezer client"),
		"",
		i18n.T("Peer address (host or host:port, default port 7654):"),
		"  " + m.search.View(),
		"",
		i18n.T("The peer must have its control API enabled (OPENDEEZER_CONTROL=:7654),"),
		i18n.T("and be on the same Deezer account (or share a token)."),
		"",
		i18n.T("enter connect · esc cancel"),
	}
	if m.status != "" {
		lines = append(lines, "", m.status)
	}
	return padTo(lines, rows)
}

// remoteCtlView shows the connected peer's playback + remote key hints.
func (m *Model) remoteCtlView(rows int) string {
	st := m.remoteState
	name := m.remoteName
	if name == "" {
		name = m.remoteAddr
	}
	track := "—"
	if st.Track != nil {
		track = st.Track.Title
		if st.Track.Artist != "" {
			track += " — " + st.Track.Artist
		}
	}
	state := st.State
	if state == "" {
		state = "unknown"
	}
	repeat := st.Repeat
	if repeat == "" {
		repeat = "off"
	}
	device := deviceTypeLabel(m.remoteClient)
	if m.remoteVersion != "" {
		device += " · OpenDeezer v" + m.remoteVersion
	}
	lines := []string{
		"📡 " + i18n.Tf("Connected to %s", name) + "  (" + m.remoteAddr + ")",
		i18n.T("Device") + ": " + device,
		"",
		i18n.T("State") + ":  " + i18n.T(state),
		i18n.T("Track") + ":  " + track,
		i18n.T("Time") + ":   " + fmtMS(st.PositionMS) + " / " + fmtMS(st.DurationMS),
		i18n.T("Volume") + ": " + strconv.Itoa(int(st.Volume*100+0.5)) + "%" +
			"   " + i18n.T("Repeat") + ": " + i18n.T(repeat) + "   " + i18n.T("Shuffle") + ": " + boolLabel(st.Shuffle),
		"",
		i18n.T("space play/pause · n next · p prev · s stop · ←/→ seek ±10s · +/- volume"),
		i18n.T("r repeat · z shuffle · esc disconnect (peer keeps playing) · S stop & disconnect"),
	}
	if m.status != "" {
		lines = append(lines, "", m.status)
	}
	return padTo(lines, rows)
}

func boolLabel(b bool) string {
	if b {
		return i18n.T("on")
	}
	return i18n.T("off")
}
