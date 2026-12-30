// Package ui is the Bubble Tea TUI for OpenDeezer: a menu/list browser with an
// always-visible now-playing footer. Network calls run as tea.Cmds.
package ui

import (
	"context"
	"errors"
	"fmt"
	"image"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/audio"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/control"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/controlhost"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/discord"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/discovery"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/history"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/i18n"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/impex"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/lastfm"
	odlog "github.com/Cycl0o0/OpenDeezer/v4/internal/log"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/mediacache"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/mpris"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/offline"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/podcasts"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/queue"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/scrobble"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/update"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/list"
	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

// screen is the current top-level view.
type screen int

const (
	screenLoading screen = iota
	screenMenu
	screenList
	screenSearch
	screenNowPlaying
	screenCredits
	screenQueue
	screenLyrics
	screenHelp
	screenDevices
	screenRemote         // remote-control: device picker (discovered peers)
	screenRemoteInput    // remote-control: type a peer address by hand
	screenRemotePair     // remote-control: type the pairing code the peer shows
	screenRemoteCtl      // remote-control: driving a connected peer
	screenWebRemote      // phone web remote: QR + pairing code
	screenNoInternet     // transport-level connectivity loss — offer retry, don't log out
	screenPlaylistPick   // add-to-playlist picker (borrows m.list like the device picker)
	screenPlaylistPrompt // playlist settings (create / edit)
	screenProfiles       // Deezer Family profile picker (borrows m.list)
	screenLogin          // type an ARL: there is none, or Deezer refuses it
	screenDownloadDir    // type the download folder, on the settings page
	screenLibraryPath    // path for an export, a backup, an import, or a restore
	screenLibraryPreview // import or restore preview; nothing is written yet
	screenDownloads
	screenSaved // locally saved collections and the active transfer
)

// Model is the root Bubble Tea model.
type Model struct {
	saved  *savedMusic
	client *deezer.Client
	player *audio.Player

	screen     screen
	prevScreen screen // to restore after now-playing / credits
	list       list.Model
	search     textinput.Model
	arl        textinput.Model // screenLogin; apart from search, which cuts long text
	loggedOut  bool            // there is no ARL that Deezer accepts
	spinner    spinner.Model
	status     string // transient status / error line
	helpOffset int    // first keybinding shown on the scrollable help screen
	loading    bool   // a network request is in flight
	ready      bool
	width      int
	height     int

	// artwork for the current track
	curImg      image.Image
	curImgTrack string
	curCover    string // rendered half-block cover

	// playback queue (shared model, see internal/queue)
	q       *queue.Queue
	playing bool // a track is loaded/playing
	played  bool // something of the queue has played, so it is worth resuming

	recommendations *recommendationPanel
	contentFilter   *contentFilterPanel
	filterJobs      filterRequests

	// browse holds the tracks of the list currently being browsed (album, liked
	// songs, search results, episodes). It is committed to the play queue only on
	// an explicit play (see activate), so browsing never clobbers the live queue.
	browse     []deezer.Track
	flowPanel  *flowPanel
	browseFlow *deezer.FlowSession // browsing a new mix does not replace the playing one
	flow       *flowQueue
	mixAsked   uint64 // counts the mixes asked for and what is played instead: only the last one plays

	// The pages of the shared list (see pages.go).
	pageKey        string     // see page.key
	pageScreen     screen     // which page the list holds: screenList, screenRemote, else the home menu
	trail          []page     // the pages below it, nearest last; empty when only the home menu is
	homeAction     menuAction // the home row that was opened last
	playlistsStale bool       // a playlist was created, renamed or deleted since the list was loaded

	// device-picker snapshot: the list the picker temporarily replaced, restored
	// when the picker closes (the picker reuses m.list).
	devSavedItems []list.Item
	devSavedTitle string
	devSavedIndex int

	// lyrics for the current track (lazily fetched on the lyrics screen)
	lyrics      *deezer.Lyrics
	lyricsTrack string
	lyricsGen   uint64      // bumps on every request and every track change
	lyricsPhase lyricsPhase // loading, ready, empty, or failed — nil lyrics is not "still loading"

	acct          deezer.Account // logged-in plan + entitlements
	playSeq       uint64         // identifies the current stream request, even for repeated track IDs
	searchPodcast bool           // search screen is in podcast mode
	recents       []string       // search screen: what the listener searched for before
	recentSel     int            // the one the cursor is on, -1 = the text field, len = "Clear"
	searchReturn  screen         // screen restored when search is cancelled
	episodeMode   bool           // current queue is podcast episodes (plain streams)
	openLink      string         // a Deezer link to open once login succeeds
	sleepStep     int            // sleep-timer cycle position (see cycleSleepTimer)
	exports       *exportPanel
	skippedInRow  int // unavailable tracks stepped over since the last one that played

	// library write-ops state (like toggle, add-to-playlist, playlist CRUD)
	shelfBusy      bool            // serialize save and follow commands
	likedIDs       map[string]bool // liked-track ids: seeded at login, refreshed by Liked Songs, toggled optimistically
	listenerGen    int             // bumped when the listener changes; see forListener
	unsavedProfile *deezer.Profile // active Family profile whose choice could not be stored; Home offers a retry
	profileMu      sync.Mutex      // held while the listener changes and their choice is stored, as one step
	ownPlaylists   bool            // current screenList shows the user's own playlists (enables N/R/X)
	orderPage      *playlistPage   // identity of this opening of an editable playlist
	orderAsked     *playlistPage   // the opening that is still loading: an answer for another one is late
	move           *songMove
	openPlaylist   deezer.Playlist // non-empty when screenList shows tracks of an owned playlist (enables track removal)
	pickIDs        []string        // ordered snapshot selected before opening the picker
	pickEditor     deezer.PlaylistEditor
	addition       *playlistAddition
	form           *playlistForm
	plTarget       deezer.Playlist // deletion target
	plConfirm      bool            // playlist deletion or track removal pending (y/n)
	autoplayAsk    bool            // end-of-queue question pending (y/n)
	autoplaySeed   deezer.Track    // track that ended when the question was asked
	plRemove       *deezer.Track   // track to remove, nil when deleting the playlist

	// Library file prompt on the home screen. The typed path is the confirm
	// for an export or a backup. An import or a restore keeps libGen until
	// the listener confirms, closes it, or a new file parses.
	libKind   libKind
	libJob    *impex.Job
	libGen    int64
	libSeq    uint64
	libStatus impex.Status

	// Stream cache + offline start (see offline.go).
	cache        *mediacache.Cache // nil = the stream cache is off
	pending      *pendingMetas     // resolved plans to record once their body is cached
	offline      bool              // started without a network: nobody is logged in
	cacheConfirm bool              // 'C' clear-cache confirmation pending (y/n)

	queueSel     int // queue-view cursor (row navigation on the 'u' screen)
	lyricsOffset int // manual wheel-scroll offset for plain (unsynced) lyrics

	// pageArtist is the artist whose profile page is currently shown on
	// screenList ("" ID when the list is any other browse context) — the seed
	// for the 'm' start-radio key when no track/artist row is selected.
	pageArtist deezer.ArtistInfo

	// Local listening history (stats screen + control /history/recent). See
	// internal/ui/history.go for the session fields' lifecycle.
	hist        *history.Store // nil = recording disabled (e.g. no config dir)
	statsPeriod int            // index in statsPeriods
	histTrack   deezer.Track   // active session's track ("" ID = none)
	histPosMS   int64          // last observed playback position of histTrack
	histStart   time.Time      // when the session started
	histEpisode bool           // session is a podcast episode (not recorded)

	// Control-API queue snapshot cache: the []control.Track is rebuilt only when
	// the queue's version changes, not on every 1s tick (see publishControl).
	ctrlQueue    []control.Track
	ctrlQueueVer uint64

	// GitHub release check (see updatecheck.go / internal/update). The
	// startup check is silent unless a newer version is found; a manual
	// re-check (About screen) surfaces feedback via m.status.
	updateInfo      update.Info
	updateChecking  bool // manual re-check in flight
	updateChecked   bool // at least one check (startup or manual) has completed
	updateDismissed bool // user closed the footer notice for this session

	media   mpris.Controller // OS media controls (MPRIS on Linux, no-op elsewhere)
	discord discord.Presence // Discord Rich Presence (no-op if no app id)

	privateListening bool
	listenBrainz     *scrobble.Player
	scrobbler        *lastfm.Scrobbler // Last.fm scrobbling; nil unless the user set it up (lastfm.go)

	tail      tailnetState
	hosts     controlhost.Manager
	ctrl      *control.Server                 // control API (remote + MCP); nil if disabled
	ctrlState atomic.Pointer[control.State]   // playback snapshot read by the control HTTP goroutine
	acctSnap  atomic.Pointer[control.Account] // identity snapshot read by the control HTTP goroutine
	ctrlSend  func(tea.Msg)                   // saved from StartControl; used to wire a web-remote server

	// phone web remote: LAN-bound server + current pairing state.
	webRemoteSrv    *control.Server // independent phone listener
	webRemoteActive bool
	webRemoteCode   string // 6-digit pairing code
	webRemoteURL    string
	webRemoteQR     string // terminal QR block
	ctrlEditToken   bool   // Web Remote screen: editing the control-API token

	// remote control: drive another OpenDeezer client over its control API.
	remote        *control.Client
	remoteState   control.State
	remoteName    string // peer's account name (from /whoami)
	pairTrusted   bool   // screenRemotePair: remoteAddr was typed by hand
	remoteAddr    string // peer host:port currently connected/connecting
	remoteClient  string // peer device type/client (from /whoami)
	remoteVersion string // peer OpenDeezer version (from /whoami)
	scanCancel    context.CancelFunc
	scanID        uint64
	advertiser    *discovery.Responder // LAN advertisement (when our control API is LAN-bound)

	finished chan trackFinishedMsg // natural edge captured on the audio callback

	podcastOwner    podcasts.Store
	episodeSession  *podcasts.Playback
	episodeFinished bool
	episodeSavedMS  int64
}

// devicesDiscoveredMsg carries the result of a device scan. err says why the
// tailnet was not searched; the saved devices are listed all the same.
type devicesDiscoveredMsg struct {
	id    uint64
	peers []discovery.Device
	err   error
}

// remoteConnMsg is the result of connecting to a peer (whoami + initial status).
type remoteConnMsg struct {
	client     *control.Client
	addr       string
	name       string
	clientType string
	version    string
	state      control.State
	err        error

	// needsPairing: err is the peer asking for its pairing code first.
	needsPairing bool
	trusted      bool // the address was typed by hand (see remoteConnectCmd)
}

// remoteStateMsg carries a polled/post-command status from the connected peer.
type remoteStateMsg struct {
	state control.State
	err   error
}

// controlCmdMsg is a command from the control API, delivered onto the update
// loop so it runs single-threaded with the rest of the model.
type controlCmdMsg struct {
	kind string // playpause|next|prev|stop|restart|repeat|shuffle|repeat-set|shuffle-set|seek|volume|playtrack|playplaylist|sleep|sleepcancel
	id   string // track/playlist id (playtrack/playplaylist)
	ms   int64  // absolute position for seek; minutes for sleep
	vol  float64
	mode string // target repeat mode for repeat-set (off|all|one)
	on   bool   // target shuffle state for shuffle-set
	eot  bool   // end-of-track mode for sleep
}

// parseRepeatMode maps a control-API repeat mode string ("off"|"all"|"one") to a
// queue.Repeat. The control server validates the mode before dispatching, so an
// unknown value defaults to RepeatOff.
func parseRepeatMode(mode string) queue.Repeat {
	switch mode {
	case "all":
		return queue.RepeatAll
	case "one":
		return queue.RepeatOne
	default:
		return queue.RepeatOff
	}
}

// playNowMsg replaces the queue with tracks and starts playing the first one.
// Used by control "play track/playlist <id>".
type playNowMsg struct {
	tracks   []deezer.Track
	episodes bool
	mix      uint64 // of a mix: the mixAsked it answers
}

// mediaCmdMsg is a media-key/overlay command received from the desktop.
type mediaCmdMsg struct {
	kind string // "playpause" | "next" | "prev" | "stop" | "seek" | "setpos"
	arg  int64  // microseconds for seek/setpos
}

// StartMedia wires OS media controls (MPRIS) to the running program. Commands
// from the desktop are delivered as mediaCmdMsg via the program's Send so they
// run on the Bubble Tea update loop. Call after tea.NewProgram, before Run.
func (m *Model) StartMedia(send func(tea.Msg)) {
	m.media = mpris.New(mpris.Commands{
		PlayPause:   func() { send(mediaCmdMsg{kind: "playpause"}) },
		Next:        func() { send(mediaCmdMsg{kind: "next"}) },
		Prev:        func() { send(mediaCmdMsg{kind: "prev"}) },
		Stop:        func() { send(mediaCmdMsg{kind: "stop"}) },
		Seek:        func(us int64) { send(mediaCmdMsg{kind: "seek", arg: us}) },
		SetPosition: func(_ string, us int64) { send(mediaCmdMsg{kind: "setpos", arg: us}) },
	})
}

// publishMedia pushes the current now-playing state to the desktop.
func (m *Model) publishMedia() {
	m.publishDiscord()
	if m.media == nil {
		return
	}
	var s mpris.State
	switch m.player.State() {
	case audio.Playing:
		s.Status = "Playing"
	case audio.Paused:
		s.Status = "Paused"
	default:
		s.Status = "Stopped"
	}
	if t, ok := m.q.Current(); ok {
		s.TrackID = t.ID
		s.Title = t.Name
		s.Artist = t.ArtistLine()
		s.Album = t.AlbumName
		s.ArtURL = t.ArtworkURL
		s.LengthUS = t.DurationMS * 1000
	}
	s.PositionUS, s.Rate = m.player.PositionMS()*1000, m.player.Speed()
	m.media.Update(s)
}

// publishDiscord pushes the now-playing track to Discord Rich Presence. No-op
// when no app id is configured.
func (m *Model) publishDiscord() {
	if m.discord == nil {
		return
	}
	var ds discord.State
	switch m.player.State() {
	case audio.Playing:
		ds.Status = "playing"
	case audio.Paused:
		ds.Status = "paused"
	default:
		ds.Status = "stopped"
	}
	if t, ok := m.q.Current(); ok {
		ds.Title = t.Name
		ds.Artist = t.ArtistLine()
		ds.Album = t.AlbumName
		ds.DurationMS = t.DurationMS
	}
	ds.PositionMS, ds.Speed = m.player.PositionMS(), m.player.Speed()
	m.discord.Update(ds)
}

// StartControl starts the control API (remote control + MCP) if enabled in the
// config. Commands arrive as controlCmdMsg via send so they run on the update
// loop; status is served from an atomic snapshot refreshed by publishControl.
// Returns nil (no error) when the API is disabled. Call after tea.NewProgram.
func (m *Model) StartControl(send func(tea.Msg)) error {
	m.ctrlSend = send // saved for web remote server creation
	cfg := LoadControl()
	if !cfg.Enabled {
		return nil
	}
	if cfg.SameAccount && cfg.Token == "" {
		odlog.Warn("control api: LAN-exposed with same-account auth only; the Deezer user id " +
			"is not a strong secret. Set OPENDEEZER_CONTROL_TOKEN for a real credential.")
	}
	// Shared with the web-remote server: simple commands are marshaled onto the
	// update loop via send; queue edits round-trip an error the same way (see
	// buildControlCommands for the full thread-safety contract).
	cmds := buildControlCommands(send, m.client, m.hist)
	status := func() control.State {
		if p := m.ctrlState.Load(); p != nil {
			return *p
		}
		return control.State{State: "stopped"}
	}
	account := func() control.Account {
		if p := m.acctSnap.Load(); p != nil {
			return *p
		}
		return control.Account{}
	}
	m.ctrl = control.New(
		control.Config{Addr: cfg.Addr, Token: cfg.Token, SameAccountOnly: cfg.SameAccount, RequirePairing: cfg.RequirePairing},
		status, account, cmds, m.client,
	)
	m.ctrl.SetVersion(Version)
	m.ctrl.SetClientInfo("tui", "OpenDeezer TUI")
	// EQ setters are atomic-swap on the player, safe to call straight from the
	// HTTP goroutine (no round-trip through the update loop needed).
	pl := m.player
	m.ctrl.SetEQ(control.PlayerEQ(func() control.EQController {
		if pl != nil {
			return pl
		}
		return nil
	}, audio.EQPresetNames))
	feature := controlhost.Loopback
	if !config.IsLoopbackAddr(cfg.Addr) {
		feature = controlhost.LAN
	}
	if err := m.hosts.Start(feature, m.ctrl); err != nil {
		m.ctrl = nil
		return err
	}
	// Advertise on the LAN (OpenDeezer Connect) when reachable (non-loopback).
	if !config.IsLoopbackAddr(cfg.Addr) {
		if _, port, err := net.SplitHostPort(m.ctrl.Addr()); err == nil {
			if p, e := strconv.Atoi(port); e == nil {
				info := func() discovery.Info {
					name := ""
					if a := m.acctSnap.Load(); a != nil {
						name = a.Name
					}
					return discovery.Info{Name: name, Client: "tui", Version: Version}
				}
				if resp, e := discovery.Advertise(info, p); e == nil {
					m.advertiser = resp
				}
			}
		}
	}
	return nil
}

// publishControl refreshes the atomic snapshot the control HTTP goroutine reads.
// Called on every tick + track change (mirrors publishMedia), so the snapshot is
// always built on the update loop — the HTTP side only ever reads it. When the
// snapshot meaningfully changed (track/state/seek/queue edit — not a plain +1s
// position tick), the SSE event loop is nudged so subscribers see the change
// immediately instead of on the next fallback tick.
func (m *Model) publishControl() {
	if m.ctrl == nil && m.webRemoteSrv == nil && m.tail.host == nil {
		return
	}
	prev := m.ctrlState.Load()
	prevQueueVer := m.ctrlQueueVer
	var st control.State
	switch m.player.State() {
	case audio.Playing:
		st.State = "playing"
	case audio.Paused:
		st.State = "paused"
	case audio.Loading:
		st.State = "loading"
	case audio.Errored:
		st.State = "error"
	default:
		st.State = "stopped"
	}
	if t, ok := m.q.Current(); ok {
		st.Track = ctrlTrack(t)
	}
	st.PositionMS = m.player.PositionMS()
	st.DurationMS = m.player.DurationMS()
	st.Volume = m.player.Volume()
	switch m.q.Repeat() {
	case queue.RepeatAll:
		st.Repeat = "all"
	case queue.RepeatOne:
		st.Repeat = "one"
	default:
		st.Repeat = "off"
	}
	st.Shuffle = m.q.Shuffle()
	st.Format = m.player.Format()
	if v := m.player.Speed(); v != 1 {
		st.Speed = v
	}
	st.SleepActive = m.player.SleepActive()
	st.SleepEndOfTrack = m.player.SleepEndOfTrack()
	st.SleepRemainingMS = m.player.SleepRemainingMS()
	st.Queue = m.ctrlQueueSnapshot()
	m.ctrlState.Store(&st)
	if m.ctrlQueueVer != prevQueueVer || controlStateChanged(prev, &st) {
		m.hosts.NotifyStateChanged()
	}
}

// controlStateChanged reports whether the new snapshot differs from the last
// one in a way SSE subscribers should hear about now: playback state, active
// track, mode/volume flips, or a position discontinuity (a seek), but NOT the
// ordinary ~1s forward creep of the position between ticks — that would turn
// every tick into an event and defeat the server's coalescing.
func controlStateChanged(prev, cur *control.State) bool {
	if prev == nil {
		return true
	}
	if prev.State != cur.State || prev.Repeat != cur.Repeat ||
		prev.Shuffle != cur.Shuffle || prev.Volume != cur.Volume ||
		prev.SleepActive != cur.SleepActive || prev.Speed != cur.Speed {
		return true
	}
	var pid, cid string
	if prev.Track != nil {
		pid = prev.Track.ID
	}
	if cur.Track != nil {
		cid = cur.Track.ID
	}
	if pid != cid {
		return true
	}
	// Ticks advance the position by ~1s (2s for an episode at double speed); anything
	// backwards or well past that is a seek/restart worth publishing immediately.
	d := cur.PositionMS - prev.PositionMS
	return d < 0 || float64(d) > 3000*max(1, cur.Speed)
}

// ctrlQueueSnapshot returns the control-API view of the play queue, rebuilding
// the []control.Track only when the queue's version changed since the last
// call. publishControl runs on every 1s tick, and re-allocating a big queue's
// snapshot each second was pure waste; position/state fields still refresh
// every tick. Version 0 means never mutated, i.e. an empty queue, so the zero
// cache is already correct at startup. The returned slice is shared across
// snapshots and must be treated as read-only (the HTTP side only marshals it).
func (m *Model) ctrlQueueSnapshot() []control.Track {
	v := m.q.Version()
	if v == m.ctrlQueueVer {
		return m.ctrlQueue
	}
	tracks := m.q.Tracks()
	if len(tracks) == 0 {
		m.ctrlQueue = nil
	} else {
		cq := make([]control.Track, 0, len(tracks))
		for _, t := range tracks {
			cq = append(cq, *ctrlTrack(t))
		}
		m.ctrlQueue = cq
	}
	m.ctrlQueueVer = v
	return m.ctrlQueue
}

// sleepMinutes maps the sleep-timer cycle step to a duration (0 = off, -1 slot
// used for end-of-track). Steps: off → 15 → 30 → 45 → 60 → end-of-track → off.
var sleepMinutes = []int{0, 15, 30, 45, 60, -1}

// cycleSleepTimer advances the sleep-timer selection and applies it to the player.
func (m *Model) cycleSleepTimer() {
	m.sleepStep = (m.sleepStep + 1) % len(sleepMinutes)
	switch mins := sleepMinutes[m.sleepStep]; {
	case mins == 0:
		m.player.CancelSleepTimer()
	case mins < 0:
		m.player.SetSleepTimer(0, true) // end-of-track
	default:
		m.player.SetSleepTimer(time.Duration(mins)*time.Minute, false)
	}
}

// sleepStatus renders a human-readable sleep-timer status line.
func sleepStatus(p *audio.Player) string {
	if !p.SleepActive() {
		return i18n.T("Sleep timer off")
	}
	if p.SleepEndOfTrack() {
		return i18n.T("Sleep: at end of track")
	}
	rem := p.SleepRemainingMS() / 1000
	if rem >= 60 {
		return i18n.Tf("Sleep: pausing in %d min", int((rem+59)/60))
	}
	return i18n.Tf("Sleep: pausing in %ds", int(rem))
}

// publishAccount stores the identity snapshot the control HTTP goroutine reads
// for auth + /whoami. Called on the update loop after login (m.acct is set there),
// so the HTTP side never reads the deezer.Client's login fields directly.
func (m *Model) publishAccount() {
	m.acctSnap.Store(&control.Account{
		UserID: m.acct.UserID, Name: m.acct.Name, Offer: m.acct.Offer,
	})
}

// ctrlTrack maps a deezer.Track to the control-API Track.
func ctrlTrack(t deezer.Track) *control.Track {
	ct := &control.Track{
		ID: t.ID, Title: t.Name, Artist: t.ArtistLine(), Album: t.AlbumName,
		Explicit: t.Explicit, DurationMS: t.DurationMS, ArtworkURL: t.ArtworkURL,
	}
	if len(t.Artists) > 0 {
		ct.ArtistID = t.Artists[0].ID
	}
	return ct
}

// remoteTrack converts a control API track pointer to a deezer.Track for local
// use (e.g. lyrics fetch, artist browse). ArtistID is preserved so the artist
// view can open directly by id.
func remoteTrack(t *control.Track) deezer.Track {
	if t == nil {
		return deezer.Track{}
	}
	var artists []deezer.Artist
	if t.Artist != "" {
		artists = []deezer.Artist{{ID: t.ArtistID, Name: t.Artist}}
	}
	return deezer.Track{
		ID: t.ID, Name: t.Title, DurationMS: t.DurationMS,
		Artists: artists, AlbumName: t.Album, Explicit: t.Explicit,
	}
}

// newBrowseList builds the shared browse list. Filtering is enabled but moved
// off the default "/" (which is Deezer search everywhere in the app) onto
// ctrl+f; handleKey forwards ctrl+f to the list only on list screens.
func newBrowseList() list.Model {
	l := list.New(nil, list.NewDefaultDelegate(), 0, 0)
	l.SetShowStatusBar(false)
	l.SetFilteringEnabled(true)
	l.KeyMap.Filter = key.NewBinding(key.WithKeys("ctrl+f"), key.WithHelp("ctrl+f", "filter"))
	return l
}

// New builds the root model.
func New(client *deezer.Client, player *audio.Player) *Model {
	return NewWithPrivacy(client, player, false)
}

// NewWithPrivacy applies session privacy before any presence client starts.
func NewWithPrivacy(client *deezer.Client, player *audio.Player, private bool) *Model {
	ti := textinput.New()
	ti.Placeholder = i18n.T("Search Deezer…")
	ti.CharLimit = 120

	l := newBrowseList()

	sp := spinner.New()
	sp.Spinner = spinner.Dot

	m := &Model{
		client:   client,
		player:   player,
		screen:   screenLoading,
		list:     l,
		search:   ti,
		spinner:  sp,
		status:   i18n.T("Logging in…"),
		loading:  true,
		q:        queue.New(),
		finished: make(chan trackFinishedMsg, 1),
	}
	// Local listening history (stats screen + control /history/recent).
	// Best-effort: without a config dir, recording is simply disabled.
	// Nobody is logged in yet, and the control API can start before login, so
	// the store shows and records nothing until loginDoneMsg names the listener.
	m.hist, _ = history.Default()
	if m.hist != nil {
		m.hist.SetOwner("")
	}
	player.SetOnFinish(func(f audio.Finish) {
		edge := m.finishSnapshot(f.Swapped)
		edge.Finish = f
		select {
		case m.finished <- edge:
		default:
		}
	})
	m.privateListening = private || scrobble.PrivateListening()
	m.applyThemeByName(LoadTheme())
	player.SetReplayGain(LoadReplayGain())
	player.SetGapless(LoadGapless())
	player.SetCrossfadeMS(LoadCrossfadeMS())
	if d := LoadAudioDevice(); d != "" {
		_ = player.SetDevice(d)
	}
	return m
}

// ---- messages ----

type loginDoneMsg struct {
	err  error
	note string // about keeping an ARL that was typed
}
type openLinkMsg struct {
	link deezer.Link
	err  error
}
type episodeOpenMsg struct{ track deezer.Track }

// listenerMsg is a reply that belongs to the listener it was asked for.
type listenerMsg struct {
	gen int
	msg tea.Msg
}

// forListener makes Update drop cmd's reply if the Family profile changes before
// it arrives. Without it a slow reply puts the previous listener's list, likes or
// radio in front of the next one, or theirs on the pages that are still open.
func (m *Model) forListener(cmd tea.Cmd) tea.Cmd {
	gen := m.listenerGen
	return func() tea.Msg { return listenerMsg{gen: gen, msg: cmd()} }
}

type tracksMsg struct {
	orderPage *playlistPage
	flow      *deezer.FlowSession
	title     string
	key       string // see page.key
	tracks    []deezer.Track
	favorites bool            // this is the Liked Songs list — refresh the liked-ids cache
	playlist  deezer.Playlist // non-empty when opened from the user's own playlists
}
type playlistsMsg struct {
	status        string // post-save confirmation kept through a background refresh
	refreshFailed bool
	reload        bool // the same list again after an edit, not one the user opened
	title         string
	playlists     []deezer.Playlist
}

// artistPageMsg carries a full artist profile (top tracks + albums + related).
type artistPageMsg struct {
	page     *deezer.ArtistPage
	releases []deezer.Release // every release with its type; page.Albums when empty
}

// likedIDsMsg seeds/refreshes the liked-track id cache behind the 'f' toggle.
type likedIDsMsg struct{ ids map[string]bool }

// favToggleMsg reports a like/unlike round-trip so an optimistic cache update
// can be rolled back on failure.
type favToggleMsg struct {
	id    string
	name  string
	liked bool // the state we tried to set
	err   error
}

// playlistPickMsg opens the add-to-playlist picker with the user's playlists.
type playlistPickMsg struct {
	editor    deezer.PlaylistEditor
	playlists []deezer.Playlist
	ids       []string
}

// playlistOpMsg reports a playlist write op (add/delete).
type playlistOpMsg struct {
	status  string
	refresh bool // reload the playlists list when it is on screen
	err     error
}

// removeTrackMsg reports removing one track from an owned playlist.
type removeTrackMsg struct {
	playlist  deezer.Playlist
	trackID   string
	trackName string
	err       error
}

// profilesMsg carries the Deezer Family profiles for the picker.
type profilesMsg struct {
	profiles []deezer.Profile
	err      error
}

// profileSwitchedMsg reports switching the live session to another Family profile.
type profileSwitchedMsg struct {
	profile deezer.Profile
	err     error
	saveErr error // non-nil when the live switch succeeded but SaveProfileID failed
}

// profileSaveRetryMsg reports retrying SaveProfileID for the active Family profile.
type profileSaveRetryMsg struct {
	profile deezer.Profile
	err     error
}
type searchMsg struct {
	title   string
	results *deezer.SearchResults
}
type podcastsMsg struct {
	owner    podcasts.Store
	library  bool
	title    string
	key      string
	podcasts []deezer.Podcast
}
type episodesMsg struct {
	owner    podcasts.Store
	missing  int
	title    string
	key      string // see page.key
	episodes []deezer.Episode
}
type lyricsPhase int

const (
	lyricsNone lyricsPhase = iota
	lyricsLoading
	lyricsReady
	lyricsEmpty
	lyricsFailed
)

type lyricsMsg struct {
	trackID string
	gen     uint64
	lyrics  *deezer.Lyrics
	err     error
}
type streamReadyMsg struct {
	episodeOwner podcasts.Store
	plan         *deezer.StreamPlan
	track        deezer.Track
	seq          uint64
	seekMS       int64
}
type errMsg struct{ err error }

// streamFailedMsg reports that a queue track's stream couldn't be resolved.
type streamFailedMsg struct {
	seq   uint64
	track deezer.Track
	err   error
}
type statusMsg struct{ text string }
type preloadMsg struct {
	plan    *deezer.StreamPlan
	dur     int64
	trackID string // the queue's PeekNext at request time; drop if it changed
}
type devicesMsg struct{ devices []audio.Device }
type tickMsg time.Time

// trackFinishedMsg reports a track finishing. swapped is captured at the finish
// signal: true when the player gaplessly swapped in the preloaded next track,
// false when it stopped.
type trackFinishedMsg struct {
	audio.Finish
	trackID string
}

// finishSnapshot reads the published track, never the UI-owned queue on
// the audio callback. A selection can change before Update receives the edge.
func (m *Model) finishSnapshot(swapped bool) trackFinishedMsg {
	msg := trackFinishedMsg{Finish: audio.Finish{Swapped: swapped}}
	if st := m.ctrlState.Load(); st != nil && st.Track != nil {
		msg.trackID = st.Track.ID
	}
	return msg
}

type artMsg struct {
	trackID string
	img     image.Image
}

// Init kicks off login + the UI tick. The update check runs alongside them in
// the background (see updatecheck.go) and never delays startup.
func (m *Model) Init() tea.Cmd {
	cmds := []tea.Cmd{tickCmd(), m.waitFinish(), m.spinner.Tick, m.updateCheckCmd()}
	if !m.loggedOut {
		cmds = append(cmds, m.loginCmd(""))
	}
	return tea.Batch(cmds...)
}

func tickCmd() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg { return tickMsg(t) })
}

// waitFinish blocks on the player's finish channel.
func (m *Model) waitFinish() tea.Cmd {
	return func() tea.Msg {
		return <-m.finished
	}
}

// ---- commands ----

// loginCmd logs in with a new ARL and keeps it, or with the one in use if arl is "".
func (m *Model) loginCmd(arl string) tea.Cmd {
	m.resetFilter(true)
	m.closeExports()
	m.closeSaved()
	return func() tea.Msg {
		m.profileMu.Lock()
		defer m.profileMu.Unlock()
		err := m.client.LoginWith(arl)
		if errors.Is(err, deezer.ErrProfileUnavailable) {
			_ = config.SaveProfileID("")
			err = nil
		}
		var note string
		if err == nil {
			if saveErr := offline.Remember(m.client); saveErr != nil {
				_ = offline.Remember(nil)
			}
			if arl != "" {
				note = keepLogin(arl)
			}
		}
		return loginDoneMsg{err: err, note: note}
	}
}

func (m *Model) favoritesCmd() tea.Cmd {
	return m.readShelf(func(reader deezer.LibraryReader) tea.Msg {
		ts, err := reader.Tracks()
		if err != nil {
			return errMsg{err}
		}
		return tracksMsg{title: i18n.T("Liked Songs"), tracks: ts, favorites: true}
	})
}

// likedIDsCmd seeds the like toggle after login. Ignore incomplete reads.
func (m *Model) likedIDsCmd() tea.Cmd {
	return m.readShelf(func(reader deezer.LibraryReader) tea.Msg {
		ts, err := reader.Tracks()
		if err != nil {
			return nil
		}
		return likedIDsMsg{ids: likedSet(ts)}
	})
}

// isLiked reports whether track id is in the cached liked set.
func (m *Model) isLiked(id string) bool { return id != "" && m.likedIDs[id] }

// likedSuffix is likedMark for a liked track, else "".
func (m *Model) likedSuffix(id string) string {
	if m.isLiked(id) {
		return likedMark
	}
	return ""
}

// likedSet builds the liked-ids cache from a favorites track list.
func likedSet(ts []deezer.Track) map[string]bool {
	ids := make(map[string]bool, len(ts))
	for _, t := range ts {
		ids[t.ID] = true
	}
	return ids
}

func (m *Model) playlistsCmd() tea.Cmd {
	return m.refreshPlaylists("")
}

func (m *Model) refreshPlaylists(status string) tea.Cmd {
	return m.readShelf(func(reader deezer.LibraryReader) tea.Msg {
		ps, err := reader.Playlists()
		if err != nil {
			if status != "" {
				return playlistsMsg{refreshFailed: true, status: status}
			}
			return errMsg{err}
		}
		return playlistsMsg{status: status, reload: status != "", title: i18n.T("My Playlists"), playlists: ps}
	})
}

func (m *Model) playlistTracksCmd(p deezer.Playlist, own bool) tea.Cmd {
	client := m.client
	var page *playlistPage
	if own && p.EditableBy(m.acct.UserID) {
		page = &playlistPage{editor: client.PlaylistEditor(), id: p.ID}
	}
	m.orderAsked = page
	return m.forListener(func() tea.Msg {
		tracks, err := client.PlaylistTracks(p.ID)
		if err != nil {
			return errMsg{err}
		}
		var editable deezer.Playlist
		if page != nil {
			editable = p
		}
		return tracksMsg{title: p.Name, key: "playlist " + p.ID, tracks: tracks, playlist: editable, orderPage: page}
	})
}

func (m *Model) removeFromPlaylistCmd(w deezer.LibraryWriter, p deezer.Playlist, t deezer.Track) tea.Cmd {
	return m.forListener(func() tea.Msg {
		err := w.RemoveFromPlaylist(p.ID, t.ID)
		return removeTrackMsg{playlist: p, trackID: t.ID, trackName: t.Name, err: err}
	})
}

func (m *Model) profilesCmd() tea.Cmd {
	return m.forListener(func() tea.Msg {
		ps, err := m.client.Profiles()
		return profilesMsg{profiles: ps, err: err}
	})
}

func (m *Model) switchProfileCmd(p deezer.Profile) tea.Cmd {
	m.forgetOrder()
	m.closeExports()
	m.resetFilter(true)
	m.closeSaved()
	hosts := &m.hosts
	return func() tea.Msg {
		m.profileMu.Lock()
		defer m.profileMu.Unlock()
		err := m.client.SwitchProfileIn(p.UserID, func(_, _ string, enter func()) error {
			hosts.RevokeGrants() // a paired remote reads nothing of the next listener's
			enter()
			return nil
		})
		if err != nil {
			return profileSwitchedMsg{profile: p, err: err}
		}
		saveErr := config.SaveProfileID(p.UserID)
		if err := offline.Remember(m.client); err != nil {
			_ = offline.Remember(nil)
		}
		return profileSwitchedMsg{profile: p, saveErr: saveErr}
	}
}

// retrySaveProfileCmd stores the profile on screen for the next launch once more.
// When it runs only after the listener has changed, it leaves their choice alone.
func (m *Model) retrySaveProfileCmd(p deezer.Profile) tea.Cmd {
	owner := m.owner()
	if m.filterJobs.switching || !m.onScreen(p.UserID) || owner == (session.Owner{}) {
		return nil
	}
	m.loading = true
	return m.forListener(func() tea.Msg {
		m.profileMu.Lock()
		defer m.profileMu.Unlock()
		if session.OwnerOf(m.client) != owner {
			return nil
		}
		return profileSaveRetryMsg{profile: p, err: config.SaveProfileID(p.UserID)}
	})
}

func (m *Model) albumTracksCmd(a deezer.Album) tea.Cmd {
	return m.forListener(func() tea.Msg {
		ts, err := m.client.AlbumTracks(a.ID)
		if err != nil {
			return errMsg{err}
		}
		return tracksMsg{title: a.Name, key: albumKey + a.ID, tracks: ts}
	})
}

// SetOpenLink asks the terminal client to open a Deezer link after login.
func (m *Model) SetOpenLink(raw string) {
	if m != nil {
		m.openLink = strings.TrimSpace(raw)
	}
}

func (m *Model) openLinkCmd(raw string) tea.Cmd {
	return m.forListener(func() tea.Msg {
		link, err := deezer.ResolveLink(context.Background(), raw)
		return openLinkMsg{link: link, err: err}
	})
}

func (m *Model) openEpisodeCmd(id string) tea.Cmd {
	return m.forListener(func() tea.Msg {
		ep, err := m.client.EpisodeMeta(id)
		if err != nil {
			return errMsg{err}
		}
		return episodeOpenMsg{track: ep.AsTrack()}
	})
}

func (m *Model) searchCmd(q string) tea.Cmd {
	m.rememberSearch(q)
	return m.forListener(func() tea.Msg {
		p, err := m.client.SearchAll(q)
		if err != nil {
			return errMsg{err}
		}
		return searchPageMsg{query: q, page: p}
	})
}

func (m *Model) chartsCmd() tea.Cmd {
	return m.forListener(func() tea.Msg {
		ch, err := m.client.Charts("0")
		if err != nil {
			return errMsg{err}
		}
		return searchMsg{title: i18n.T("Charts"), results: &deezer.SearchResults{
			Tracks: ch.Tracks, Albums: ch.Albums, Artists: ch.Artists, Playlists: ch.Playlists,
		}}
	})
}

// artistPageCmd fetches the full artist profile (top tracks + albums + related
// artists) rendered as a sectioned list. Sub-list failures are tolerated by
// the client, so a partial page still opens.
func (m *Model) artistPageCmd(a deezer.ArtistInfo) tea.Cmd {
	return m.forListener(func() tea.Msg {
		releases := make(chan []deezer.Release, 1)
		go func() {
			rs, _ := m.client.Discography(a.ID)
			releases <- rs
		}()
		p, err := m.client.ArtistProfile(a.ID)
		if err != nil {
			return errMsg{err}
		}
		return artistPageMsg{page: p, releases: <-releases}
	})
}

func (m *Model) lyricsCmd(t deezer.Track) tea.Cmd {
	gen := m.lyricsGen
	id := t.ID
	client := m.client
	return func() tea.Msg {
		if client == nil {
			return lyricsMsg{trackID: id, gen: gen, err: fmt.Errorf("not ready")}
		}
		l, err := client.Lyrics(id)
		return lyricsMsg{trackID: id, gen: gen, lyrics: l, err: err}
	}
}

// beginLyrics drops whatever is on screen and fetches id. A reply from an
// older gen is ignored, so a skip cannot paint the previous track's lyrics
// or leave the loading line up after a failure.
func (m *Model) beginLyrics(t deezer.Track) tea.Cmd {
	m.lyricsGen++
	m.lyrics = nil
	m.lyricsOffset = 0
	m.lyricsTrack = t.ID
	if t.ID == "" {
		m.lyricsPhase = lyricsNone
		return nil
	}
	m.lyricsPhase = lyricsLoading
	return m.lyricsCmd(t)
}

// noteLyricsTrack clears lyrics when the audible track changes. A fetch starts
// only while the lyrics screen is open; otherwise the next open loads them.
func (m *Model) noteLyricsTrack(id string) tea.Cmd {
	if id == m.lyricsTrack && m.lyricsPhase != lyricsNone {
		return nil
	}
	if m.screen == screenLyrics && id != "" {
		return m.beginLyrics(deezer.Track{ID: id})
	}
	m.lyricsGen++
	m.lyrics = nil
	m.lyricsOffset = 0
	m.lyricsTrack = id
	m.lyricsPhase = lyricsNone
	return nil
}

// openLyrics toggles the lyrics screen and loads the track when the screen has
// nothing usable for it. A failed load is retried; a load already in flight is not.
func (m *Model) openLyrics(t deezer.Track) tea.Cmd {
	m.toggleScreen(screenLyrics)
	if m.screen != screenLyrics || t.ID == "" {
		return nil
	}
	if m.lyricsTrack == t.ID && (m.lyricsPhase == lyricsReady || m.lyricsPhase == lyricsEmpty || m.lyricsPhase == lyricsLoading) {
		return nil
	}
	return m.beginLyrics(t)
}

func (m *Model) lyricsStatusLine() string {
	switch m.lyricsPhase {
	case lyricsFailed:
		return i18n.T("(couldn't load lyrics)")
	case lyricsEmpty:
		return i18n.T("(no lyrics available)")
	default:
		return i18n.T("(loading lyrics…)")
	}
}

func (m *Model) flowCmd() tea.Cmd {
	return m.forListener(flowTracksCmd(m.client.NewFlowSession(), "Flow"))
}

func flowTracksCmd(mix *deezer.FlowSession, title string) tea.Cmd {
	return func() tea.Msg {
		ts, err := mix.Next()
		if err != nil {
			return errMsg{err}
		}
		return tracksMsg{title: title, tracks: ts, flow: mix}
	}
}

// trackMixCmd starts a "song radio" seeded from a track: the mix replaces the
// queue and starts playing, exactly like Flow feeding playNowMsg.
func (m *Model) trackMixCmd(id string) tea.Cmd {
	return m.mixCmd(func() ([]deezer.Track, error) { return m.client.TrackMix(id) })
}

// artistMixCmd starts an "artist radio" (smart radio) seeded from an artist.
func (m *Model) artistMixCmd(id string) tea.Cmd {
	return m.mixCmd(func() ([]deezer.Track, error) { return m.client.ArtistMix(id) })
}

// mixCmd plays a mix, unless something else was played or asked for before its
// songs were here.
func (m *Model) mixCmd(fetch func() ([]deezer.Track, error)) tea.Cmd {
	m.mixAsked++
	asked := m.mixAsked
	return m.forListener(func() tea.Msg {
		ts, err := fetch()
		if err != nil {
			return errMsg{err}
		}
		if len(ts) == 0 {
			return statusMsg{text: i18n.T("No mix available")}
		}
		return playNowMsg{tracks: ts, mix: asked}
	})
}

func (m *Model) podcastSearchCmd(q string) tea.Cmd {
	owner := podcasts.For(m.client)
	return m.forListener(func() tea.Msg {
		ps, err := m.client.SearchPodcasts(q)
		if err != nil {
			return errMsg{err}
		}
		return podcastsMsg{owner: owner, title: i18n.T("Podcasts"), podcasts: ps}
	})
}

func (m *Model) episodesCmd(p deezer.Podcast) tea.Cmd {
	owner := podcasts.For(m.client)
	return m.forListener(func() tea.Msg {
		es, err := m.client.PodcastEpisodes(p.ID)
		if err != nil {
			return errMsg{err}
		}
		for i := range es {
			es[i].PodcastName = p.Name
			if es[i].ArtworkURL == "" {
				es[i].ArtworkURL = p.ArtworkURL
			}
		}
		return episodesMsg{owner: owner, title: p.Name, key: "podcast " + p.ID, episodes: es}
	})
}

// episodeStreamCmd resolves + plays a podcast episode (plain stream).
func (m *Model) episodeStreamCmd(t deezer.Track) tea.Cmd {
	owner := podcasts.For(m.client)
	seq := m.playSeq
	return m.forListener(func() tea.Msg {
		plan, err := m.client.PodcastEpisodeStream(t.ID)
		if err != nil {
			return errMsg{fmt.Errorf("resolve episode %q: %w", t.Name, err)}
		}
		library, _ := owner.Read()
		return streamReadyMsg{plan: plan, track: t, seq: seq, episodeOwner: owner, seekMS: library.Episodes[t.ID].Resume(t.DurationMS)}
	})
}

// favToggleCmd likes or unlikes a track. The caller already flipped the cached
// liked set optimistically; favToggleMsg carries enough to roll that back.
func (m *Model) favToggleCmd(w deezer.LibraryWriter, t deezer.Track, like bool) tea.Cmd {
	return m.forListener(func() tea.Msg {
		var err error
		if like {
			err = w.AddFavoriteTrack(t.ID)
		} else {
			err = w.RemoveFavoriteTrack(t.ID)
		}
		return favToggleMsg{id: t.ID, name: t.Name, liked: like, err: err}
	})
}

// Read the entire album before opening the picker. Browse pages tolerate a
// partial response, which would silently shorten an album offered for writing.
func (m *Model) playlistPickCmd(item row) tea.Cmd {
	editor := m.client.PlaylistEditor()
	return m.readShelf(func(reader deezer.LibraryReader) tea.Msg {
		ids := []string{item.track.ID}
		if item.kind == rowAlbum {
			var err error
			ids, err = editor.AlbumTrackIDs(item.album.ID)
			if err != nil {
				return errMsg{err}
			}
		}
		ps, err := reader.Playlists()
		if err != nil {
			return errMsg{err}
		}
		return playlistPickMsg{editor: editor, playlists: ps, ids: ids}
	})
}

// deletePlaylistCmd deletes a playlist the user owns (after the y/n confirm).
func (m *Model) deletePlaylistCmd(w deezer.LibraryWriter, p deezer.Playlist) tea.Cmd {
	return m.forListener(func() tea.Msg {
		if err := w.DeletePlaylist(p.ID); err != nil {
			return playlistOpMsg{err: err}
		}
		return playlistOpMsg{status: i18n.T("Playlist deleted"), refresh: true}
	})
}

// preloadNextCmd resolves the deterministic next track and hands it to the
// player for a gapless/crossfaded transition. No-op when not applicable.
func (m *Model) preloadNextCmd() tea.Cmd {
	if m.episodeMode || (!m.player.Gapless() && m.player.CrossfadeMS() == 0) {
		return nil
	}
	t, ok := m.q.PeekNext()
	if !ok {
		return nil
	}
	cache := m.cache
	return m.forListener(func() tea.Msg {
		plan, err := m.client.PrepareStreamCached(t.ID, cache)
		if err != nil {
			return nil
		}
		return preloadMsg{plan: plan, dur: t.DurationMS, trackID: t.ID}
	})
}

func (m *Model) devicesCmd() tea.Cmd {
	return func() tea.Msg {
		ds, err := m.player.Devices()
		if err != nil {
			return errMsg{err}
		}
		return devicesMsg{devices: ds}
	}
}

// streamCmd resolves a track: from the stream cache alone when it is complete
// there (no network, no login), through Deezer otherwise. seekMS is where to
// start once it plays (0 = the beginning).
func (m *Model) streamCmd(t deezer.Track, seekMS int64) tea.Cmd {
	seq, cache := m.playSeq, m.cache
	return func() tea.Msg {
		plan, err := m.client.PrepareStreamCached(t.ID, cache)
		if err != nil {
			return streamFailedMsg{seq: seq, track: t, err: fmt.Errorf("resolve %q: %w", t.Name, err)}
		}
		return streamReadyMsg{plan: plan, track: t, seq: seq, seekMS: seekMS}
	}
}

// nowPlayingCmd reports a track play to Deezer (gw log.listen) off the update
// loop, so the free tier's ad accounting and artist play-counts work like the
// official client. A no-op when the user has disabled ads/reporting.
func (m *Model) nowPlayingCmd(id string) tea.Cmd {
	if m.client == nil {
		return nil
	}
	w := m.client.LibraryWriter()
	if !m.onScreen(w.Profile()) {
		return nil
	}
	return func() tea.Msg {
		_ = w.NowPlaying(id)
		return nil
	}
}

// coverCmd fetches + decodes a track's artwork (no-op message on failure).
func (m *Model) coverCmd(trackID, url string) tea.Cmd {
	return func() tea.Msg {
		img, err := fetchCover(url)
		if err != nil {
			return artMsg{trackID: trackID, img: nil}
		}
		return artMsg{trackID: trackID, img: img}
	}
}
