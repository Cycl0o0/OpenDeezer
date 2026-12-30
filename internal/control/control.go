// Package control exposes playback control + status over a small HTTP/JSON API.
// It is the shared foundation for remote control (one OpenDeezer client driving
// another) and the MCP server (an AI agent driving playback). A frontend wires
// it like the MPRIS bridge: provide a status snapshot func + a set of command
// callbacks, plus the Deezer client for read-only browse (search/playlists).
//
// A Config.HTTPS listener requires TLS, verified peer admission and an
// application session. Browser controllers use a host-only HttpOnly cookie.
// Native controllers use a session header. The legacy LAN API follows.
//
// Legacy authentication is picked by Config. Credentials are accepted via request
// HEADERS only (never the query string, which leaks into logs/history), except
// that GET /events alone accepts ?session= for the browser EventSource API,
// which cannot set X-OpenDeezer-Session:
//   - Token: a bearer token in "X-OpenDeezer-Token". Strongest.
//   - Same-account: no token, but a controller must prove it is logged into the
//     SAME Deezer account by sending its OWN Deezer user id in
//     "X-OpenDeezer-Account". This is accepted directly from loopback clients
//     (backward compat) and from LAN peers (for token-less same-account Connect
//     and the LAN-trust tradeoff); the plaintext id is accepted on non-loopback
//     binds. Pairing via short-TTL single-use 6-digit code may still be used to
//     obtain a per-device session token (X-OpenDeezer-Session) instead. This is
//     home-network grade: anyone who learns the id controls playback. With
//     Config.RequirePairing the bare id only works from this machine.
//   - Session (web remote): a phone pairs with a 6-digit code minted at enable
//     time; on success it receives a short-lived session token sent as
//     X-OpenDeezer-Session. The code is now single-use + time-limited; failed
//     verifies have lockout. Per-device ids allow individual revocation.
//   - None: open (only safe bound to localhost).
//
// Mutating endpoints require POST and reject requests carrying a browser Origin
// header, so a web page the user happens to visit can't drive playback (CSRF).
// The exception is requests that also carry a valid X-OpenDeezer-Session token:
// those come from our own SPA (same origin in the browser), so they are allowed.
// Legacy GET /whoami is public so a controller can discover the account NAME
// (not id), auth mode and supported command families before connecting.
package control

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/bridge"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/fetch"
	odlog "github.com/Cycl0o0/OpenDeezer/v4/internal/log"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/webauth"
)

// Track is a now-playing / queue entry in the API.
type Track struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Artist     string `json:"artist"`
	ArtistID   string `json:"artistId,omitempty"`
	Album      string `json:"album"`
	Explicit   bool   `json:"explicit"`
	DurationMS int64  `json:"durationMs"`
	ArtworkURL string `json:"artworkUrl,omitempty"`
}

// UnmarshalJSON drops an artwork URL a controller must not load. The URL comes
// from another device, and frontends hand it straight to an image loader.
func (t *Track) UnmarshalJSON(b []byte) error {
	type plain Track
	if err := json.Unmarshal(b, (*plain)(t)); err != nil {
		return err
	}
	t.ArtworkURL = fetch.PublicImageURL(t.ArtworkURL)
	return nil
}

// State is the playback snapshot returned by GET /status.
type State struct {
	State      string  `json:"state"` // playing | paused | stopped | loading | error
	Track      *Track  `json:"track,omitempty"`
	PositionMS int64   `json:"positionMs"`
	DurationMS int64   `json:"durationMs"`
	Volume     float64 `json:"volume"` // 0..1
	Repeat     string  `json:"repeat"` // off | all | one
	Shuffle    bool    `json:"shuffle"`
	Format     string  `json:"format,omitempty"`
	// Speed is how fast PositionMS moves while playing. It is there only for a podcast
	// episode that plays faster or slower; without it the speed is 1.
	Speed float64 `json:"speed,omitempty"`
	Queue []Track `json:"queue,omitempty"`

	// Sleep timer (0/false when not armed).
	SleepActive      bool  `json:"sleepActive,omitempty"`
	SleepEndOfTrack  bool  `json:"sleepEndOfTrack,omitempty"`
	SleepRemainingMS int64 `json:"sleepRemainingMs,omitempty"`
}

// FinishedEvent is the payload of an SSE "finished" event. Hosts emit it for
// natural end-of-track only; decode/stream failures and explicit stops are not
// finishes.
type FinishedEvent struct {
	TrackID string `json:"trackId"`
}

// Commands are the control callbacks a controller exposes (each may be nil).
type Commands struct {
	PlayPause     func()
	Next          func()
	Prev          func()
	Stop          func()
	Restart       func() // seek to 0
	CycleRepeat   func()
	ToggleShuffle func()
	SetRepeat     func(mode string) // mode: "off"|"all"|"one" (SET variant)
	SetShuffle    func(on bool)     // on: true/false (SET variant)
	Seek          func(ms int64)
	SetVolume     func(v float64)
	PlayTrack     func(id string) // can't report a failure; see StartTrack
	PlayPlaylist  func(id string) // can't report a failure; see StartPlaylist

	// StartTrack and StartPlaylist are used instead of PlayTrack and PlayPlaylist
	// when set. They return an error when nothing could be played, which the
	// controller gets as 409 Conflict. A play that something newer replaced is not
	// a failure. nil means that the play was started, or accepted by a host that
	// starts it later.
	StartTrack    func(id string) error
	StartPlaylist func(id string) error

	// Optional extended-control callbacks return an error for a well-formed
	// request that cannot be applied to the current queue/player state. The HTTP
	// handlers expose those failures as 409 Conflict; nil means unsupported.
	QueueAdd      func(id string, next bool) error
	SetQueue      func(tracksJSON string, index int) error
	QueueJump     func(index int) error
	QueueRemove   func(index int) error
	QueueMove     func(from, to int) error
	PlayAlbum     func(id string) error
	PlayMixTrack  func(id string) error
	PlayMixArtist func(id string) error
	HistoryRecent func(n int) (json.RawMessage, error)

	SetSleepTimer    func(minutes int, endOfTrack bool) // arm the sleep timer
	CancelSleepTimer func()                             // disarm it

	// Sender, when set, is called before each command another program sends, with
	// the IP address it comes from. The web remote's commands are left out. A host
	// that passes its commands on to another device needs it: see [AtHost].
	Sender func(ip string)

	// ForListener, when set, returns these commands for whoever listens now: once
	// somebody else does, they change nothing. The server takes them before it checks a
	// request, so a command let in for one listener never runs for the next.
	ForListener func() Commands
}

// AtHost reports whether a control address (host:port) is on the machine with this
// IP address. A host playing on another device must stop doing so when that device
// sends it a command. It would hand the command back, the device would do the same,
// and so on until the requests time out.
func AtHost(addr, ip string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	a, b := net.ParseIP(host), net.ParseIP(ip)
	if host == "localhost" {
		return b != nil && b.IsLoopback()
	}
	return a != nil && a.Equal(b) // allowedHost refuses other names, so there are none
}

// EQState is the equalizer snapshot returned by GET /eq (same wire shape as
// corelib's DZEQJSON / odmobile's EQJSON, so every controller renders one UI).
type EQState struct {
	Enabled  bool      `json:"enabled"`
	Mono     bool      `json:"mono"`
	PreampDB float64   `json:"preampDb"`
	GainsDB  []float64 `json:"gainsDb"`
	Preset   string    `json:"preset"`
	Bands    []float64 `json:"bands"`
	Presets  []string  `json:"presets"`
}

// EQ is the optional equalizer bridge; when nil the /eq endpoints 404. Hosts
// wire the funcs to the audio player (each may be nil individually).
type EQ struct {
	State      func() EQState
	SetEnabled func(on bool)
	SetMono    func(on bool)
	SetPreamp  func(db float64)
	SetPreset  func(name string) error
	SetBand    func(band int, db float64) error
}

// EQController is the player subset the /eq endpoint drives; *audio.Player
// satisfies it (declared here so this package needn't import the engine).
type EQController interface {
	EQEnabled() bool
	MonoDownmix() bool
	EQPreampDB() float64
	EQGains() []float64
	EQPreset() string
	EQBands() []float64
	SetEQEnabled(on bool)
	SetMonoDownmix(on bool)
	SetEQPreamp(db float64)
	SetEQPreset(name string) error
	SetEQGain(band int, db float64) error
}

// PlayerEQ builds the /eq bridge from a live player getter (get may return nil
// while the engine is starting) and the core's preset-name list.
func PlayerEQ(get func() EQController, presets []string) *EQ {
	return &EQ{
		State: func() EQState {
			p := get()
			if p == nil {
				return EQState{Preset: "flat", Presets: presets}
			}
			return EQState{
				Enabled: p.EQEnabled(), Mono: p.MonoDownmix(), PreampDB: p.EQPreampDB(),
				GainsDB: p.EQGains(), Preset: p.EQPreset(), Bands: p.EQBands(),
				Presets: presets,
			}
		},
		SetEnabled: func(on bool) {
			if p := get(); p != nil {
				p.SetEQEnabled(on)
			}
		},
		SetMono: func(on bool) {
			if p := get(); p != nil {
				p.SetMonoDownmix(on)
			}
		},
		SetPreamp: func(db float64) {
			if p := get(); p != nil {
				p.SetEQPreamp(db)
			}
		},
		SetPreset: func(name string) error {
			if p := get(); p != nil {
				return p.SetEQPreset(name)
			}
			return errors.New("player not ready")
		},
		SetBand: func(band int, db float64) error {
			if p := get(); p != nil {
				return p.SetEQGain(band, db)
			}
			return errors.New("player not ready")
		},
	}
}

// Config configures the control server.
type Config struct {
	HTTPS           *HTTPSPolicy // direct player listener with a verified peer gate and scoped grants
	Addr            string       // host:port ("127.0.0.1:7654" localhost, ":7654" LAN)
	Token           string       // bearer token; "" disables token auth
	SameAccountOnly bool         // when Token=="", require a matching Deezer account id
	WebRemote       bool         // allow LAN bind with session (pairing) as the sole auth
	RequirePairing  bool         // off this machine, refuse the bare account id: token or paired session only
}

// Account is the controlled client's Deezer identity, supplied by a snapshot
// provider so the HTTP goroutine never reads the deezer.Client's login fields
// directly (those are written by Login on another goroutine).
type Account struct {
	UserID string
	Name   string
	Offer  string
}

// Whoami is the unauthenticated identity and command-capability discovery
// response returned by GET /whoami. It carries the account display NAME (for the
// controller to recognise its own device) but never the user id: in same-account
// mode that id IS the credential, so echoing it here would let any bystander read
// and replay it.
type Whoami struct {
	Name     string   `json:"name"`
	Offer    string   `json:"offer,omitempty"`
	Auth     string   `json:"auth"`              // token | account | session | none
	Version  string   `json:"version,omitempty"` // OpenDeezer version
	Client   string   `json:"client,omitempty"`  // client/platform id (tui, macos, gnome…)
	Device   string   `json:"device,omitempty"`  // human device label ("OpenDeezer TUI")
	Commands []string `json:"commands"`          // supported command and event capabilities
}

type pairAttemptState struct {
	attempts     int
	lockoutUntil time.Time
}

const (
	maxSleepMinutes      = 24 * 60
	defaultHistoryRecent = 50
	maxHistoryRecent     = 500

	eventFallbackInterval    = time.Second
	eventKeepaliveInterval   = 25 * time.Second
	eventWriteTimeout        = 5 * time.Second
	pairedWriteTimeout       = 500 * time.Millisecond // leave room for the owner poll within one second
	eventSubscriberBuffer    = 1
	finishedSubscriberBuffer = 16
	maxQueueSetRequestBytes  = 8 << 20
	maxEventSubscribers      = 32 // concurrent /events streams, each a goroutine
	maxRunningCommands       = 32 // commands being carried out at once; see post

	pairSourceAttemptLimit = 5
	pairSourceLockout      = 15 * time.Minute
	pairGlobalAttemptLimit = 100
	pairGlobalWindow       = time.Minute
	pairGlobalLockout      = time.Minute
)

type eventSubscriber struct {
	// State notifications are level-triggered prompts and may be coalesced.
	state chan struct{}
	// Finished notifications are edge-triggered and therefore have a separate
	// bounded queue. On pathological overflow it retains the newest edges; a
	// slow peer may fall back to state diffing, but can never block the host's
	// audio callback or another subscriber.
	finished chan FinishedEvent
}

type queueSetRequest struct {
	Tracks json.RawMessage
	Index  *int
}

// UnmarshalJSON rejects duplicate and unknown envelope fields. Track entries
// themselves remain forward-compatible: json.Unmarshal below validates the
// known bridge.Track fields while ignoring fields added by a newer peer.
func (request *queueSetRequest) UnmarshalJSON(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	if delimiter, ok := token.(json.Delim); !ok || delimiter != '{' {
		return errors.New("queue set body must be an object")
	}
	*request = queueSetRequest{}
	seen := make(map[string]bool, 2)
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		name, ok := token.(string)
		if !ok {
			return errors.New("queue set field name must be a string")
		}
		if seen[name] {
			return fmt.Errorf("duplicate queue set field %q", name)
		}
		seen[name] = true
		switch name {
		case "tracks":
			if err := decoder.Decode(&request.Tracks); err != nil {
				return err
			}
		case "index":
			var raw json.RawMessage
			if err := decoder.Decode(&raw); err != nil {
				return err
			}
			if !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
				var index int
				if err := json.Unmarshal(raw, &index); err != nil {
					return err
				}
				request.Index = &index
			}
		default:
			return fmt.Errorf("unknown queue set field %q", name)
		}
	}
	_, err = decoder.Token()
	return err
}

// Server serves the control API.
type Server struct {
	secure      *HTTPSPolicy
	status      func() State
	account     func() Account // identity snapshot (auth + /whoami)
	cmds        Commands
	eq          *EQ // optional equalizer bridge (nil → /eq is 404)
	client      *deezer.Client
	token       string
	sameAccount bool
	addr        string
	version     string
	clientID    string // client/platform id (tui, macos, …)
	device      string // human device label
	lifecycleMu sync.Mutex
	srv         *http.Server
	ln          net.Listener
	running     atomic.Int32 // commands being carried out; see post

	// State-event subscribers are independent of pairing state. The single
	// background loop serializes non-blocking change prompts; each handler takes
	// and diffs its own fresh snapshots so subscribers cannot observe stale data.
	eventsMu         sync.Mutex
	eventSubscribers map[*eventSubscriber]struct{}
	eventNotify      chan struct{}
	eventStop        chan struct{}
	eventDone        chan struct{}
	eventLoopStarted bool

	// Pairing, web-remote and session state (all guarded by pairMu).
	pairMu                   sync.Mutex
	webRemote                bool // serve the embedded web remote SPA
	sessionOnly              bool // require a paired session when no stronger auth is configured
	pairEnabled              bool
	pairCode                 string
	pairCodeExpiry           time.Time
	pairCodeGenerationFailed bool
	sessions                 webauth.PlayerSessions
	pairingOwner             string
	pairAttemptsByIP         map[string]pairAttemptState
	pairGlobalAttempts       int
	pairGlobalReset          time.Time
	pairGlobalLockoutUntil   time.Time
	requirePairing           atomic.Bool

	// Test seam for the otherwise non-deterministic crypto/rand failure path.
	// Production code leaves this set to mintCode after construction.
	mintPairCode func() (string, error)
}

//go:embed webui/remote.html
var remoteHTML []byte

// remoteCSP lets the page run its own script and nothing else. It loads covers
// over https and talks only to the server it came from.
var remoteCSP = "default-src 'none'; script-src '" + inlineScriptHash(remoteHTML) + "'; " +
	"style-src 'unsafe-inline'; img-src https:; connect-src 'self'; " +
	"base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

// inlineScriptHash is the CSP source of the page's single inline script.
func inlineScriptHash(page []byte) string {
	_, rest, _ := bytes.Cut(page, []byte("<script>"))
	script, _, _ := bytes.Cut(rest, []byte("</script>"))
	sum := sha256.Sum256(script)
	return "sha256-" + base64.StdEncoding.EncodeToString(sum[:])
}

// New builds a control server from cfg. status + account are snapshot providers
// (called from the HTTP goroutine, so they must be race-free reads); client
// supplies the browse endpoints (search/playlists).
func New(cfg Config, status func() State, account func() Account, cmds Commands, client *deezer.Client) *Server {
	s := &Server{
		status: status, account: account, cmds: cmds, client: client,
		token: cfg.Token, sameAccount: cfg.SameAccountOnly,
		addr:             cfg.Addr,
		webRemote:        cfg.WebRemote,
		sessionOnly:      cfg.WebRemote,
		pairAttemptsByIP: make(map[string]pairAttemptState),
		mintPairCode:     mintCode,
		eventSubscribers: make(map[*eventSubscriber]struct{}),
		eventNotify:      make(chan struct{}, 1),
	}
	if cfg.HTTPS != nil {
		policy := *cfg.HTTPS
		s.secure = &policy
		s.token, s.sameAccount, s.sessionOnly = "", false, true
	}
	s.requirePairing.Store(cfg.RequirePairing)
	return s
}

// SetRequirePairing turns strict mode (see Config.RequirePairing) on or off on a
// running server. Turning it on also ends the event streams it no longer admits.
func (s *Server) SetRequirePairing(on bool) {
	s.requirePairing.Store(on)
	s.NotifyStateChanged() // each stream checks itself before it sends anything
}

// needsPairing reports whether r may not authenticate with the account id alone.
// The account id is only semi-secret, so strict mode limits it to this machine.
func (s *Server) needsPairing(r *http.Request) bool {
	return s.token == "" && s.sameAccount && s.requirePairing.Load() && !isLoopbackAddr(r.RemoteAddr)
}

// SetVersion records the app version reported by /whoami.
func (s *Server) SetVersion(v string) { s.version = v }

// SetClientInfo records the client/platform id + device label for /whoami.
func (s *Server) SetClientInfo(client, device string) { s.clientID, s.device = client, device }

// SetEQ wires the equalizer bridge (call before Start).
func (s *Server) SetEQ(eq *EQ) { s.eq = eq }

// Addr returns the actual listen address (valid after Start).
func (s *Server) Addr() string {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if s.ln != nil {
		return s.ln.Addr().String()
	}
	return s.addr
}

// EnablePairing mints a fresh 6-digit code, activates pairing, and returns the
// code. Safe to call multiple times; each call resets the code. The code is
// single-use and short-TTL (5 minutes).
func (s *Server) EnablePairing() string {
	return s.enablePairing(true)
}

// EnableConnectPairing offers a native pairing code on the advertised
// listener without enabling the browser or changing its base auth mode.
func (s *Server) EnableConnectPairing() string {
	return s.enablePairing(false)
}

func (s *Server) enablePairing(web bool) string {
	code, err := s.mintPairCode()
	s.pairMu.Lock()
	defer s.pairMu.Unlock()
	s.resetPairRateLimitsLocked()
	if err != nil || code == "" {
		// An empty generated code would compare equal to a missing request code.
		// Invalidate any previous code and remember the entropy failure so /pair
		// can report 500 instead of turning it into an authentication bypass.
		s.pairEnabled = false
		s.pairCode = ""
		s.pairCodeExpiry = time.Time{}
		s.pairCodeGenerationFailed = true
		return ""
	}
	s.pairingOwner = s.grantOwner()
	s.sessions.CheckOwner(s.pairingOwner)
	if web {
		s.webRemote = true
		s.sessionOnly = true
	}
	s.pairEnabled = true
	s.pairCode = code
	s.pairCodeExpiry = time.Now().Add(5 * time.Minute)
	s.pairCodeGenerationFailed = false
	return code
}

// RevokeGrants invalidates outstanding codes and paired controllers without
// changing the listener's bind or authentication mode. Call on profile changes
// even when the new listener reports the same account id.
func (s *Server) RevokeGrants() {
	s.pairMu.Lock()
	defer s.pairMu.Unlock()
	s.clearGrantsLocked()
}

func (s *Server) clearGrantsLocked() {
	s.pairEnabled = false
	s.pairCode = ""
	s.pairCodeExpiry = time.Time{}
	s.pairCodeGenerationFailed = false
	s.sessions.Clear()
}

// DisablePairing clears the pairing code so no new phones can pair and revokes
// all existing session tokens, ending the event streams opened with them
// (individual sessions can be revoked via their per-device id). It also disables
// the web remote SPA.
func (s *Server) DisablePairing() {
	s.pairMu.Lock()
	s.webRemote = false
	// A server already listening without token/account auth must never become
	// unauthenticated merely because its LAN web remote was disabled. Preserve
	// the historical open-loopback behaviour, but fail closed off-loopback.
	s.sessionOnly = s.secure != nil || (s.token == "" && !s.sameAccount && !isLoopbackAddr(s.addr))
	s.clearGrantsLocked()
	s.resetPairRateLimitsLocked()
	s.pairMu.Unlock()
}

func (s *Server) webRemoteEnabled() bool {
	s.pairMu.Lock()
	defer s.pairMu.Unlock()
	return s.webRemote
}

func (s *Server) sessionAuthRequired() bool {
	s.pairMu.Lock()
	defer s.pairMu.Unlock()
	return s.sessionOnly
}

// RequiresConnectCode reports whether native LAN controllers need a code.
func (s *Server) RequiresConnectCode() bool {
	return s.sameAccount && s.token == "" && s.requirePairing.Load()
}

// CancelConnectWindow invalidates the displayed code while keeping already
// paired native controllers connected.
func (s *Server) CancelConnectWindow() {
	s.pairMu.Lock()
	defer s.pairMu.Unlock()
	s.pairEnabled = false
	s.pairCode = ""
	s.pairCodeExpiry = time.Time{}
}

// PairingActive reports whether pairing is currently enabled.
func (s *Server) PairingActive() bool {
	s.pairMu.Lock()
	defer s.pairMu.Unlock()
	return s.pairEnabled
}

// PairingCode returns the current 6-digit code (empty when not active).
func (s *Server) PairingCode() string {
	s.pairMu.Lock()
	defer s.pairMu.Unlock()
	if !s.pairEnabled || time.Now().After(s.pairCodeExpiry) {
		return ""
	}
	return s.pairCode
}

// RevokeSession revokes the session by its public identifier (returned as "id"
// from successful /pair) or by its token, and ends the event streams opened with
// it. Used for per-device revocation.
func (s *Server) RevokeSession(idOrToken string) {
	if idOrToken == "" {
		return
	}
	s.pairMu.Lock()
	defer s.pairMu.Unlock()
	s.sessions.Revoke(idOrToken)
}

// RetainPeers reconciles active player grants with the verified network map.
// Legacy grants have no overlay principal and are unaffected.
func (s *Server) RetainPeers(current []string) {
	s.pairMu.Lock()
	defer s.pairMu.Unlock()
	s.sessions.RetainPeers(current)
}

// Start binds the port and serves in a background goroutine.
func (s *Server) Start() error {
	ln, err := net.Listen("tcp", s.addr)
	if err != nil {
		return err
	}
	return s.StartOn(ln)
}

// StartOn takes ownership of a bound socket, including on failure. Check
// the actual socket so a loopback configuration cannot authorize a wildcard.
func (s *Server) StartOn(ln net.Listener) error {
	if s.secure != nil {
		_ = ln.Close()
		return errors.New("control: HTTPS requires StartTLSOn")
	}
	return s.serveOn(ln)
}

func (s *Server) serveOn(ln net.Listener) error {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if s.srv != nil {
		if ln != s.ln {
			_ = ln.Close()
		}
		return errors.New("control: server already started")
	}
	if isLoopbackAddr(s.addr) && !isLoopbackAddr(ln.Addr().String()) {
		_ = ln.Close()
		return errors.New("control: loopback configuration requires a loopback socket")
	}
	if s.secure == nil && s.token == "" && !s.sameAccount && !s.sessionAuthRequired() && !isLoopbackAddr(s.addr) {
		_ = ln.Close()
		return errors.New("control: refusing to serve unauthenticated on a non-loopback address; set OPENDEEZER_CONTROL_TOKEN or keep same-account auth enabled")
	}
	handler, err := s.handler()
	if err != nil {
		_ = ln.Close()
		return err
	}
	s.ln = ln
	// Conservative timeouts + a small header cap: this can be LAN-exposed, so
	// bound every phase of a request to resist slowloris / resource exhaustion.
	s.srv = &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10, // 16 KiB
	}
	s.startEventLoop()
	go func() { _ = s.srv.Serve(ln) }()
	return nil
}

// Close stops the server.
func (s *Server) Close() {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if s.srv != nil {
		// Serve may not yet have registered the listener with net/http.
		_ = s.ln.Close()
		_ = s.srv.Close()
	}
	s.stopEventLoop()
	s.DisablePairing()
}

func (s *Server) routes(mux *http.ServeMux) {
	if s.secure != nil {
		mux.HandleFunc(playerProbe, s.get(s.handleService, false))
	}
	// Web remote: serve the SPA (no auth; gated by webRemote) and the pair endpoint.
	mux.HandleFunc("/remote", s.handleRemote)
	mux.HandleFunc("/pair", s.requireMethod(http.MethodPost, s.handlePair))
	// GET, unauthenticated: identity/discovery (name, auth mode + commands).
	mux.HandleFunc("/whoami", s.get(s.handleWhoami, false))
	// GET, authenticated: reads.
	mux.HandleFunc("/status", s.get(s.handleStatus, true))
	// EventSource cannot set X-OpenDeezer-Session. This route alone accepts the
	// same session credential as ?session= and then uses the normal auth path.
	mux.HandleFunc("/events", s.requireMethod(http.MethodGet, s.eventSourceSession(s.auth(s.handleEvents))))
	mux.HandleFunc("/playlists", s.get(s.handleLibrary, true))
	for _, path := range libraryPaths {
		mux.HandleFunc(path, s.get(s.handleLibrary, true))
	}
	mux.HandleFunc("/search", s.get(s.handleSearch, true))
	mux.HandleFunc("/history/recent", s.get(s.handleHistoryRecent, true))
	// POST, authenticated, CSRF-guarded: mutations.
	mux.HandleFunc("/playpause", s.post(s.act(func(c Commands) func() { return c.PlayPause })))
	mux.HandleFunc("/next", s.post(s.act(func(c Commands) func() { return c.Next })))
	mux.HandleFunc("/prev", s.post(s.act(func(c Commands) func() { return c.Prev })))
	mux.HandleFunc("/stop", s.post(s.act(func(c Commands) func() { return c.Stop })))
	mux.HandleFunc("/restart", s.post(s.act(func(c Commands) func() { return c.Restart })))
	mux.HandleFunc("/repeat", s.post(s.handleRepeat))
	mux.HandleFunc("/shuffle", s.post(s.handleShuffle))
	mux.HandleFunc("/seek", s.post(s.handleSeek))
	mux.HandleFunc("/volume", s.post(s.handleVolume))
	mux.HandleFunc("/queue/add", s.post(s.handleQueueAdd))
	mux.HandleFunc("/queue/set", s.post(s.handleQueueSet))
	mux.HandleFunc("/queue/jump", s.post(s.handleQueueJump))
	mux.HandleFunc("/queue/remove", s.post(s.handleQueueRemove))
	mux.HandleFunc("/queue/move", s.post(s.handleQueueMove))
	mux.HandleFunc("/play/track", s.post(s.handlePlayTrack))
	mux.HandleFunc("/play/playlist", s.post(s.handlePlayPlaylist))
	mux.HandleFunc("/play/album", s.post(s.handlePlayAlbum))
	mux.HandleFunc("/play/mix/track", s.post(s.handlePlayMixTrack))
	mux.HandleFunc("/play/mix/artist", s.post(s.handlePlayMixArtist))
	mux.HandleFunc("/play/link", s.post(s.handlePlayLink))
	mux.HandleFunc("/sleep", s.post(s.handleSleep))
	if s.eq != nil {
		mux.HandleFunc("/eq", func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				s.get(s.handleEQGet, true)(w, r)
				return
			}
			s.post(s.handleEQSet)(w, r)
		})
	}
}

func call(fn func()) {
	if fn != nil {
		fn()
	}
}

// eventSourceSession adapts the browser EventSource API to the existing session
// authentication path. EventSource cannot set request headers, so /events alone
// accepts one non-empty ?session= value and presents it to auth as the normal
// X-OpenDeezer-Session header. Token and account credentials remain header-only.
func (s *Server) eventSourceSession(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.secure == nil && r.Header.Get("X-OpenDeezer-Session") == "" {
			token, present, valid := singleQueryValue(r.URL.Query(), "session")
			if present && valid {
				r = r.Clone(r.Context())
				r.Header = r.Header.Clone()
				r.Header.Set("X-OpenDeezer-Session", token)
			}
		}
		h(w, r)
	}
}

// get wraps a read handler: GET only, optionally authenticated.
func (s *Server) get(h http.HandlerFunc, authed bool) http.HandlerFunc {
	if authed {
		h = s.answer(h)
	}
	return s.requireMethod(http.MethodGet, h)
}

// post wraps a mutating handler: POST only, CSRF-guarded, authenticated.
//
// Only so many commands run at once. Hosts that play on one another in a circle hand
// a command round and round, and each waits for the next one's answer. The timeout of
// the first request does not end that: every hop is a new request. The limit does.
func (s *Server) post(h http.HandlerFunc) http.HandlerFunc {
	run := s.answer(func(w http.ResponseWriter, r *http.Request) {
		defer s.running.Add(-1)
		if s.running.Add(1) > maxRunningCommands {
			writeJSONError(w, http.StatusServiceUnavailable, "too many commands at once")
			return
		}
		if cmds := s.commands(r); cmds.Sender != nil && r.Header.Get("Origin") == "" {
			cmds.Sender(pairSourceIP(r.RemoteAddr))
			if why := s.refusal(r); why != "" { // it can take long enough for a switch
				writeJSONError(w, http.StatusUnauthorized, why)
				return
			}
		}
		h(w, r)
	})
	return s.requireMethod(http.MethodPost, s.noBrowser(func(w http.ResponseWriter, r *http.Request) {
		if s.cmds.ForListener != nil {
			r = r.WithContext(context.WithValue(r.Context(), commandsKey{}, s.cmds.ForListener()))
		}
		run(w, r)
	}))
}

type commandsKey struct{}

// commands returns the commands for the listener r was let in by.
func (s *Server) commands(r *http.Request) Commands {
	if cmds, ok := r.Context().Value(commandsKey{}).(Commands); ok {
		return cmds
	}
	return s.cmds
}

// NotifyStateChanged asks the event loop to publish a fresh snapshot. Calls are
// deliberately coalesced: the payload is state, not an edge-triggered event, so
// one pending notification is enough to deliver the newest snapshot.
func (s *Server) NotifyStateChanged() {
	select {
	case s.eventNotify <- struct{}{}:
	default:
	}
}

// NotifyFinished publishes a natural end-of-track edge to current /events
// subscribers. It is non-blocking so it is safe to call directly from a
// player's onFinish callback. Hosts that do not wire this method retain the
// previous behaviour: controllers can infer finishes from State transitions.
func (s *Server) NotifyFinished(trackID string) {
	finished := FinishedEvent{TrackID: trackID}
	s.eventsMu.Lock()
	defer s.eventsMu.Unlock()
	for subscriber := range s.eventSubscribers {
		select {
		case subscriber.finished <- finished:
			continue
		default:
		}
		// Retain the newest edge when this peer is pathologically slow. Finished
		// events are not coalesced during normal operation; this only bounds a
		// stalled subscriber without blocking the host callback.
		select {
		case <-subscriber.finished:
		default:
		}
		select {
		case subscriber.finished <- finished:
		default:
		}
	}
}

func (s *Server) startEventLoop() {
	s.eventsMu.Lock()
	if s.eventLoopStarted {
		s.eventsMu.Unlock()
		return
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	s.eventStop = stop
	s.eventDone = done
	s.eventLoopStarted = true
	s.eventsMu.Unlock()

	go s.runEventLoop(stop, done)
}

func (s *Server) stopEventLoop() {
	s.eventsMu.Lock()
	if !s.eventLoopStarted {
		s.eventsMu.Unlock()
		return
	}
	stop := s.eventStop
	done := s.eventDone
	s.eventLoopStarted = false
	close(stop)
	s.eventsMu.Unlock()
	<-done
}

func (s *Server) runEventLoop(stop <-chan struct{}, done chan<- struct{}) {
	defer close(done)
	ticker := time.NewTicker(eventFallbackInterval)
	defer ticker.Stop()

	for {
		select {
		case <-s.eventNotify:
			s.signalEventSubscribers()
		case <-ticker.C:
			// Every handler captures and diffs its own current snapshot. Sending a
			// prompt on every tick avoids suppressing A→B→A transitions for a
			// subscriber that connected while the shared state happened to be B.
			s.signalEventSubscribers()
		case <-stop:
			return
		}
	}
}

func (s *Server) stateEventPayload() (string, error) {
	b, err := json.Marshal(s.visibleState())
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func (s *Server) signalEventSubscribers() {
	s.eventsMu.Lock()
	defer s.eventsMu.Unlock()
	for subscriber := range s.eventSubscribers {
		select {
		case subscriber.state <- struct{}{}:
		default:
		}
	}
}

// subscribeEvents returns nil when the server already streams to its maximum
// number of subscribers.
func (s *Server) subscribeEvents() *eventSubscriber {
	subscriber := &eventSubscriber{
		state:    make(chan struct{}, eventSubscriberBuffer),
		finished: make(chan FinishedEvent, finishedSubscriberBuffer),
	}
	s.eventsMu.Lock()
	defer s.eventsMu.Unlock()
	if len(s.eventSubscribers) >= maxEventSubscribers {
		return nil
	}
	s.eventSubscribers[subscriber] = struct{}{}
	return subscriber
}

func (s *Server) unsubscribeEvents(subscriber *eventSubscriber) {
	s.eventsMu.Lock()
	delete(s.eventSubscribers, subscriber)
	s.eventsMu.Unlock()
}

func (s *Server) requireMethod(method string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method {
			http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
			return
		}
		h(w, r)
	}
}

// noBrowser rejects requests carrying a browser Origin header. A native
// controller / MCP client never sends one, but a web page does — this blocks
// drive-by CSRF that would otherwise reach the no-auth localhost mode via a
// simple cross-origin POST.
//
// Exception: a request that also carries a valid X-OpenDeezer-Session token is
// allowed through. The session token lives in the phone's localStorage; cross-
// site JS cannot read another origin's localStorage nor set custom headers
// cross-origin (CORS blocks that), so a valid session header is proof the
// request originates from our own SPA on the same device.
func (s *Server) noBrowser(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") != "" {
			sessTok := requestSession(r)
			if !s.hasValidSession(sessTok) {
				http.Error(w, `{"error":"cross-origin requests are not allowed"}`, http.StatusForbidden)
				return
			}
		}
		h(w, r)
	}
}

// auth enforces the configured auth mode. Credentials come from headers only.
func (s *Server) auth(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if why := s.refusal(r); why != "" {
			writeJSONError(w, http.StatusUnauthorized, why)
			return
		}
		h(w, r)
	}
}

// answer is auth for everything but event streams. It holds the reply back until h is
// done and drops it when r is not allowed in any more: a phone paired with the last
// listener was let in before a profile switch, and h read what the next one plays.
func (s *Server) answer(h http.HandlerFunc) http.HandlerFunc {
	return s.auth(func(w http.ResponseWriter, r *http.Request) {
		reply := &heldReply{header: http.Header{}, status: http.StatusOK}
		h(reply, r)
		if why := s.refusal(r); why != "" {
			writeJSONError(w, http.StatusUnauthorized, why)
			return
		}
		maps.Copy(w.Header(), reply.header)
		w.WriteHeader(reply.status)
		_, _ = w.Write(reply.body.Bytes())
	})
}

type heldReply struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (h *heldReply) Header() http.Header         { return h.header }
func (h *heldReply) WriteHeader(status int)      { h.status = status }
func (h *heldReply) Write(b []byte) (int, error) { return h.body.Write(b) }

// refusal returns why r is not allowed in, or "" when it is. An open event stream
// asks again as long as it lasts, since the answer can change.
//
// A valid X-OpenDeezer-Session token (web remote) is checked first and always
// grants access regardless of the server's base auth mode.
func (s *Server) refusal(r *http.Request) string {
	// Session token (web remote): checked before other auth modes so a paired
	// phone can reach the API even when the server uses token or account auth.
	if sessTok := requestSession(r); sessTok != "" {
		if s.hasValidSession(sessTok) {
			return ""
		}
		// Session header present but invalid/expired → reject; do not fall
		// through to other auth modes (the phone should re-pair).
		return "unauthorized"
	}
	switch {
	case s.token != "":
		tok := r.Header.Get("X-OpenDeezer-Token")
		// Constant-time compare: the token is a real secret.
		if subtle.ConstantTimeCompare([]byte(tok), []byte(s.token)) != 1 {
			return "unauthorized"
		}
	case s.needsPairing(r):
		return pairingRequiredMessage
	case s.sameAccount:
		// Accept the X-OpenDeezer-Account header for same-account auth from
		// both loopback and LAN clients. We preserve account auth for
		// non-loopback LAN peers (the documented LAN-trust tradeoff): the
		// built-in control client only ever sends the account id (no
		// session-token path), and /whoami advertises "account".
		want := s.accountID()
		got := r.Header.Get("X-OpenDeezer-Account")
		// Constant-time compare (defense-in-depth; the id is only semi-secret).
		if want == "" || subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
			return "account mismatch"
		}
	case s.sessionAuthRequired():
		// Web-remote mode: a valid session token is mandatory. A valid session
		// already returned above; reaching here means no/invalid session, so
		// reject — never fall through to open "none" mode. Without this a
		// non-browser LAN client (no Origin header, so noBrowser lets it pass)
		// could drive playback and read private playlists without ever pairing.
		return pairingRequiredMessage
	}
	return ""
}

// watchSession returns a shared revocation signal for the current listener.
func (s *Server) watchSession(tok string) <-chan struct{} {
	if tok == "" {
		return nil
	}
	s.pairMu.Lock()
	defer s.pairMu.Unlock()
	s.sessions.CheckOwner(s.grantOwner())
	return s.sessions.Watch(tok)
}

func (s *Server) hasValidSession(tok string) bool {
	return s.watchSession(tok) != nil
}

// injectSession plants a session with the given expiry. Used in tests.
func (s *Server) injectSession(tok string, exp time.Time) {
	s.pairMu.Lock()
	s.sessions.CheckOwner(s.grantOwner())
	s.sessions.Add(tok, "test-"+tok, exp)
	s.pairMu.Unlock()
}

// handleRemote serves the embedded web remote SPA. Only active when web remote
// is enabled (persistent flag); returns 404 otherwise. The pairing code itself
// remains single-use. No auth — the SPA itself enforces pairing.
func (s *Server) handleRemote(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}
	if !s.webRemoteEnabled() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Security-Policy", remoteCSP)
	h.Set("X-Frame-Options", "DENY")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	page := remoteHTML
	if s.secure != nil {
		tag := fmt.Sprintf(`<html lang="en" data-cookie="true" data-eq="%t" data-queue-write="%t" data-library="%t">`, s.secure.Scopes&Equalizer != 0, s.secure.Scopes&QueueWrite != 0, s.secure.Scopes&Library != 0)
		page = bytes.Replace(page, []byte(`<html lang="en">`), []byte(tag), 1)
	}
	_, _ = w.Write(page)
}

// handlePair handles POST /pair: validates the 6-digit code and, on success,
// issues a per-device session token (and id). The code is single-use and
// time-limited (5min TTL). Failed attempts are rate-limited with lockout.
func (s *Server) handlePair(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		writeJSONError(w, http.StatusForbidden, "cross-origin requests are not allowed")
		return
	}
	controller, verified := r.Context().Value(callerKey{}).(caller)
	var admission uint64
	if verified {
		s.pairMu.Lock()
		epoch, ok := s.sessions.PeerEpoch(controller.peer)
		s.pairMu.Unlock()
		if !ok {
			writeJSONError(w, http.StatusForbidden, "forbidden")
			return
		}
		admission = epoch
	}
	// Read the code from the JSON body only. The pairing code is a credential that
	// mints a 12h session token, so it must never travel in the query string (which
	// leaks into proxy/access logs, browser history and Referer) — matching this
	// package's header/body-only credential policy. The bundled SPA already POSTs it
	// in the body. Read outside the lock to avoid holding it across I/O.
	var body struct {
		Code string `json:"code"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&body)
	code := body.Code

	sourceIP := pairSourceIP(r.RemoteAddr)
	if verified {
		// WhoIs can report a transfer before the status map catches up. Recheck
		// the socket after body I/O, outside pairMu: admission reconciles grants
		// and may need that same lock. The epoch below also catches readmission.
		current, err := s.secure.Admit(r.Context(), r.RemoteAddr)
		if err != nil || current != controller.peer || r.Context().Err() != nil {
			writeJSONError(w, http.StatusForbidden, "forbidden")
			return
		}
		sourceIP = controller.peer // rotating source IPs cannot reset a verified node's budget
	}
	s.pairMu.Lock()
	defer s.pairMu.Unlock()

	// The request body may have stalled while the daemon changed ownership.
	// Check and mint under the same lock as grant reconciliation.
	if verified {
		if epoch, ok := s.sessions.PeerEpoch(controller.peer); !ok || epoch != admission {
			writeJSONError(w, http.StatusForbidden, "forbidden")
			return
		}
	}

	if s.pairCodeGenerationFailed {
		writeJSONError(w, http.StatusInternalServerError, "internal error")
		return
	}
	owner := s.grantOwner()
	s.sessions.CheckOwner(owner)
	if owner != s.pairingOwner {
		s.pairEnabled = false
		s.pairCode = ""
	}
	if !s.pairEnabled {
		writeJSONError(w, http.StatusNotFound, "pairing not active")
		return
	}

	now := time.Now()
	if !s.pairCodeExpiry.IsZero() && now.After(s.pairCodeExpiry) {
		s.pairEnabled = false
		s.pairCode = ""
		s.pairCodeExpiry = time.Time{}
		writeJSONError(w, http.StatusUnauthorized, "pairing code expired")
		return
	}

	// A source that exhausts its own attempts cannot lock out another LAN peer.
	// A much higher global backstop still bounds distributed brute-force traffic.
	if s.pairSourceRateLimitedLocked(sourceIP, now) || s.pairGlobalRateLimitedLocked(now) {
		writeJSONError(w, http.StatusTooManyRequests, "too many attempts, try again later")
		return
	}

	// Constant-time compare to prevent timing oracle on the 6-digit code.
	if subtle.ConstantTimeCompare([]byte(code), []byte(s.pairCode)) != 1 {
		s.recordPairFailureLocked(sourceIP, now)
		writeJSONError(w, http.StatusUnauthorized, "invalid code")
		return
	}

	// Success: single-use (invalidate code now), mint per-device session (token + id),
	// reap, set paired account, reset counters.
	tok, err := mintToken()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal error")
		return
	}
	sid, err := mintSessionID()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal error")
		return
	}
	expiry := now.Add(12 * time.Hour)
	s.sessions.AddBound(grantKey(r, tok), tok, sid, controller.peer, expiry)
	s.resetPairRateLimitsLocked()
	s.pairEnabled = false
	s.pairCode = ""
	s.pairCodeExpiry = time.Time{}

	w.Header().Set("Cache-Control", "no-store")
	if verified && controller.browser {
		webauth.SetPlayerCookie(w, tok, expiry)
		writeJSON(w, map[string]string{"id": sid})
		return
	}
	writeJSON(w, map[string]string{"token": tok, "id": sid})
}

// sameOrigin accepts native controllers, which send no Origin, and the page this
// server itself serves. Any other web page or non-HTTP scheme must not get to
// guess codes.
func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil &&
		(u.Scheme == "http" || u.Scheme == "https") &&
		u.User == nil && u.Path == "" && u.RawQuery == "" && u.Fragment == "" &&
		u.Host != "" && strings.EqualFold(u.Host, r.Host)
}

func pairSourceIP(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	host = strings.TrimSpace(strings.TrimPrefix(strings.TrimSuffix(host, "]"), "["))
	if ip := net.ParseIP(host); ip != nil {
		return ip.String()
	}
	if host == "" {
		return "unknown"
	}
	return host
}

// pairSourceRateLimitedLocked reports whether sourceIP is currently locked.
// pairMu must be held.
func (s *Server) pairSourceRateLimitedLocked(sourceIP string, now time.Time) bool {
	state := s.pairAttemptsByIP[sourceIP]
	if !state.lockoutUntil.IsZero() {
		if now.Before(state.lockoutUntil) {
			return true
		}
		delete(s.pairAttemptsByIP, sourceIP)
	}
	return false
}

// pairGlobalRateLimitedLocked reports whether the distributed-guess backstop
// is active. pairMu must be held.
func (s *Server) pairGlobalRateLimitedLocked(now time.Time) bool {
	if !s.pairGlobalLockoutUntil.IsZero() {
		if now.Before(s.pairGlobalLockoutUntil) {
			return true
		}
		s.pairGlobalLockoutUntil = time.Time{}
		s.pairGlobalAttempts = 0
		s.pairGlobalReset = time.Time{}
	}
	if !s.pairGlobalReset.IsZero() && !now.Before(s.pairGlobalReset) {
		s.pairGlobalAttempts = 0
		s.pairGlobalReset = time.Time{}
	}
	return false
}

// recordPairFailureLocked consumes one eligible attempt for sourceIP and the
// global backstop. Requests from an already-locked source never reach here, so
// one noisy host cannot trip the global limit by itself. pairMu must be held.
func (s *Server) recordPairFailureLocked(sourceIP string, now time.Time) {
	state := s.pairAttemptsByIP[sourceIP]
	state.attempts++
	if state.attempts >= pairSourceAttemptLimit {
		state.attempts = 0
		state.lockoutUntil = now.Add(pairSourceLockout)
	}
	s.pairAttemptsByIP[sourceIP] = state

	if s.pairGlobalReset.IsZero() {
		s.pairGlobalReset = now.Add(pairGlobalWindow)
	}
	s.pairGlobalAttempts++
	if s.pairGlobalAttempts >= pairGlobalAttemptLimit {
		s.pairGlobalLockoutUntil = now.Add(pairGlobalLockout)
	}
}

// resetPairRateLimitsLocked clears the rate state when an explicit new code is
// generated, pairing is disabled, or a pair succeeds. pairMu must be held.
func (s *Server) resetPairRateLimitsLocked() {
	s.pairAttemptsByIP = make(map[string]pairAttemptState)
	s.pairGlobalAttempts = 0
	s.pairGlobalReset = time.Time{}
	s.pairGlobalLockoutUntil = time.Time{}
}

// checkHost wraps the mux with a DNS-rebinding guard. A browser tricked into
// re-resolving attacker.com to a loopback/LAN address still sends
// Host: attacker.com, which we reject — closing the read-exfiltration path in
// the open "none" mode. It fronts every route so the web-remote SPA and /pair
// flow are covered too (they are reached by localhost or LAN IP, which pass).
func (s *Server) checkHost(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.allowedHost(r.Host) {
			http.Error(w, `{"error":"invalid host"}`, http.StatusForbidden)
			return
		}
		h.ServeHTTP(w, r)
	})
}

// allowedHost reports whether the request Host header is safe to serve. Accepted:
// an empty Host (non-browser HTTP/1.0 clients omit it), localhost, any literal IP
// (LAN clients connect by IP, and an IP literal cannot be DNS-rebound), and the
// configured bind host. Any other DNS name is rejected as a rebinding attempt.
func (s *Server) allowedHost(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	} else {
		// Bare "[::1]" (no port) leaves brackets that SplitHostPort won't strip.
		host = strings.TrimPrefix(strings.TrimSuffix(host, "]"), "[")
	}
	if host == "" || host == "localhost" {
		return true
	}
	if net.ParseIP(host) != nil {
		return true
	}
	if bindHost, _, err := net.SplitHostPort(s.addr); err == nil && bindHost != "" && host == bindHost {
		return true
	}
	return false
}

// isLoopbackAddr reports whether a host:port binds only the loopback interface.
func isLoopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	switch host {
	case "", "0.0.0.0", "::":
		return false // wildcard = all interfaces
	case "localhost":
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

// accountID is our logged-in Deezer user id ("" if unknown / not logged in).
// grantOwner also tracks the explicitly selected Family profile. Some
// deployments report the same Deezer user id for two listener profiles.
func (s *Server) grantOwner() string {
	id := s.accountID()
	if s.client != nil {
		if profile := s.client.ProfileID(); profile != "" {
			return id + "\x00" + profile
		}
	}
	return id
}

func (s *Server) accountID() string {
	if s.account == nil {
		return ""
	}
	return s.account().UserID
}

// authMode reports the active auth mode for /whoami.
func (s *Server) authMode() string {
	switch {
	case s.token != "":
		return "token"
	case s.sameAccount:
		return "account"
	case s.sessionAuthRequired():
		return "session"
	default:
		return "none"
	}
}

// commandCapabilities returns the stable command and event capabilities exposed
// by this server. Related callback variants are grouped so a controller need
// not know how the host implements repeat, shuffle, mixes or sleep.
func (s *Server) commandCapabilities() []string {
	commands := make([]string, 0, 22)
	if s.cmds.PlayPause != nil {
		commands = append(commands, "playPause")
	}
	if s.cmds.Next != nil {
		commands = append(commands, "next")
	}
	if s.cmds.Prev != nil {
		commands = append(commands, "prev")
	}
	if s.cmds.Stop != nil {
		commands = append(commands, "stop")
	}
	if s.cmds.Restart != nil {
		commands = append(commands, "restart")
	}
	if s.cmds.CycleRepeat != nil || s.cmds.SetRepeat != nil {
		commands = append(commands, "repeat")
	}
	if s.cmds.ToggleShuffle != nil || s.cmds.SetShuffle != nil {
		commands = append(commands, "shuffle")
	}
	if s.cmds.Seek != nil {
		commands = append(commands, "seek")
	}
	if s.cmds.SetVolume != nil {
		commands = append(commands, "volume")
	}
	if s.cmds.PlayTrack != nil || s.cmds.StartTrack != nil {
		commands = append(commands, "playTrack")
	}
	if s.cmds.PlayPlaylist != nil || s.cmds.StartPlaylist != nil {
		commands = append(commands, "playPlaylist")
	}
	if s.cmds.QueueAdd != nil {
		commands = append(commands, "queueAdd")
	}
	if s.cmds.SetQueue != nil {
		commands = append(commands, "queueSet")
	}
	if s.cmds.QueueJump != nil {
		commands = append(commands, "queueJump")
	}
	if s.cmds.QueueRemove != nil {
		commands = append(commands, "queueRemove")
	}
	if s.cmds.QueueMove != nil {
		commands = append(commands, "queueMove")
	}
	if s.cmds.PlayAlbum != nil {
		commands = append(commands, "playAlbum")
	}
	if s.cmds.PlayMixTrack != nil || s.cmds.PlayMixArtist != nil {
		commands = append(commands, "playMix")
	}
	if s.cmds.HistoryRecent != nil {
		commands = append(commands, "history")
	}
	if s.cmds.SetSleepTimer != nil || s.cmds.CancelSleepTimer != nil {
		commands = append(commands, "sleep")
	}
	if s.eq != nil {
		commands = append(commands, "eq")
	}
	// Unlike command callbacks, finished-event emission is intrinsic to Server.
	// A host may choose not to call NotifyFinished; controllers must then retain
	// their state-transition fallback, exactly as with an older peer.
	commands = append(commands, "finished")
	return commands
}

func (s *Server) handleWhoami(w http.ResponseWriter, r *http.Request) {
	mode := s.authMode()
	if s.needsPairing(r) {
		mode = "session"
	}
	who := Whoami{
		Auth: mode, Version: s.version, Client: s.clientID, Device: s.device,
		Commands: s.commandCapabilities(),
	}
	if s.account != nil {
		a := s.account()
		who.Name, who.Offer = a.Name, a.Offer // never the user id (it's the credential)
	}
	if s.secure != nil {
		who.Commands = s.secure.commands(who.Commands)
	}
	writeJSON(w, who)
}

// errStreamEnded stops an event stream that is no longer admitted.
var errStreamEnded = errors.New("event stream no longer admitted")

// act returns a handler that runs fn then replies with the status snapshot.
//
// NOTE: commands are dispatched asynchronously onto the frontend's update loop,
// so the snapshot returned here reflects state as of the request — it may not yet
// show the just-issued change (it lands within one tick). Clients that need the
// post-command state should poll GET /status.
func (s *Server) act(command func(Commands) func()) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		call(command(s.commands(r)))
		writeJSON(w, s.visibleState())
	}
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) { writeJSON(w, s.visibleState()) }

// handleEvents streams State snapshots and natural-finish edges as named SSE
// events. Every connection receives an initial state snapshot, then only
// wire-visible state changes plus every buffered finished edge. State prompts
// are coalesced; finished edges use a separate queue so state churn cannot
// suppress them.
//
// A stream lasts no longer than what admitted it. A paired session ends its own
// streams at once. Everything else is checked before each event and at least every
// eventFallbackInterval: another listener, strict mode turned on.
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	token := requestSession(r)
	var revoked <-chan struct{}
	ctx := r.Context()
	listener := s.grantOwner()
	admitted := func() bool {
		current := s.grantOwner()
		if listener == "" {
			listener = current
		}
		return ctx.Err() == nil && listener == current && s.refusal(r) == ""
	}
	if token != "" {
		// Recheck at registration so revocation between middleware and handler
		// cannot leave an untracked stream. Idle players may change accounts.
		revoked = s.watchSession(token)
		if revoked == nil {
			writeJSONError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
	}
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	subscriber := s.subscribeEvents()
	if subscriber == nil {
		w.Header().Set("Retry-After", "5")
		writeJSONError(w, http.StatusServiceUnavailable, "too many event streams")
		return
	}
	defer s.unsubscribeEvents(subscriber)

	initial, err := s.stateEventPayload()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if !admitted() {
		writeJSONError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	controller := http.NewResponseController(w)
	// The server's normal 15-second WriteTimeout is intentionally shorter than
	// the 25-second keepalive interval. Clear it for this streaming response;
	// writeSSEChunk installs a bounded deadline around each actual write.
	_ = controller.SetWriteDeadline(time.Time{})
	// Check the owner before sending a newly captured state, even if a
	// notification beats the periodic logout check.
	write := func(chunk string) error {
		if !admitted() {
			return context.Canceled
		}
		timeout := eventWriteTimeout
		if revoked != nil {
			timeout = pairedWriteTimeout
		}
		return writeSSEChunk(controller, w, chunk, timeout)
	}
	if err := write("event: state\ndata: " + initial + "\n\n"); err != nil {
		return
	}
	lastSent := initial
	writeFinished := func(finished FinishedEvent) error {
		if !admitted() {
			return errStreamEnded
		}
		payload, err := json.Marshal(finished)
		if err != nil {
			return err
		}
		return write("event: finished\ndata: " + string(payload) + "\n\n")
	}

	keepalive := time.NewTicker(eventKeepaliveInterval)
	defer keepalive.Stop()
	for {
		select {
		case <-revoked:
			return
		default:
		}
		// A host normally calls NotifyFinished before its state notification.
		// Prefer an already-queued edge so controllers advance the just-finished
		// track before applying the following stopped/new-track snapshot.
		select {
		case finished := <-subscriber.finished:
			if err := writeFinished(finished); err != nil {
				return
			}
			continue
		default:
		}
		select {
		case <-ctx.Done():
			return
		case <-revoked:
			return
		case <-ticker.C:
			if !admitted() {
				return
			}
		case finished := <-subscriber.finished:
			if err := writeFinished(finished); err != nil {
				return
			}
		case <-subscriber.state:
			// select may choose state when both channels become ready together.
			// Give a queued edge one final priority check and restore the coalesced
			// state prompt for the next iteration.
			select {
			case finished := <-subscriber.finished:
				select {
				case subscriber.state <- struct{}{}:
				default:
				}
				if err := writeFinished(finished); err != nil {
					return
				}
				continue
			default:
			}
			payload, err := s.stateEventPayload()
			if !admitted() {
				return
			}
			if err != nil {
				continue
			}
			if payload == lastSent {
				continue
			}
			if err := write("event: state\ndata: " + payload + "\n\n"); err != nil {
				return
			}
			lastSent = payload
		case <-keepalive.C:
			if err := write(": keepalive\n\n"); err != nil {
				return
			}
		}
	}
}

func writeSSEChunk(controller *http.ResponseController, w http.ResponseWriter, chunk string, timeout time.Duration) error {
	_ = controller.SetWriteDeadline(time.Now().Add(timeout))
	_, writeErr := io.WriteString(w, chunk)
	if writeErr == nil {
		writeErr = controller.Flush()
	}
	// Clear the short deadline after a successful flush. Leaving it armed would
	// make the next 25-second keepalive fail against an already-expired deadline.
	_ = controller.SetWriteDeadline(time.Time{})
	return writeErr
}

// handleEQGet handles GET /eq.
func (s *Server) handleEQGet(w http.ResponseWriter, r *http.Request) {
	if s.eq.State == nil {
		http.Error(w, `{"error":"not available"}`, http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, s.eq.State())
}

// finite rejects the NaN and Inf spellings strconv.ParseFloat accepts.
func finite(f float64) bool { return !math.IsNaN(f) && !math.IsInf(f, 0) }

// handleEQSet handles POST /eq. Query params (each optional, applied in this
// order): preset=name, band=N&db=X, on=0|1, mono=0|1, preamp=dB.
func (s *Server) handleEQSet(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	touched := false
	if v := q.Get("preset"); v != "" {
		touched = true
		if s.eq.SetPreset == nil {
			http.Error(w, `{"error":"not available"}`, http.StatusServiceUnavailable)
			return
		}
		if err := s.eq.SetPreset(v); err != nil {
			writeErr(w, err)
			return
		}
	}
	if v := q.Get("band"); v != "" {
		touched = true
		band, err1 := strconv.Atoi(v)
		db, err2 := strconv.ParseFloat(q.Get("db"), 64)
		if err1 != nil || err2 != nil || !finite(db) {
			http.Error(w, `{"error":"band (int) and db (number) required"}`, http.StatusBadRequest)
			return
		}
		if s.eq.SetBand == nil {
			http.Error(w, `{"error":"not available"}`, http.StatusServiceUnavailable)
			return
		}
		if err := s.eq.SetBand(band, db); err != nil {
			writeErr(w, err)
			return
		}
	}
	if v := q.Get("on"); v != "" {
		touched = true
		if s.eq.SetEnabled != nil {
			s.eq.SetEnabled(v == "1" || strings.EqualFold(v, "true"))
		}
	}
	if v := q.Get("mono"); v != "" {
		touched = true
		if s.eq.SetMono != nil {
			s.eq.SetMono(v == "1" || strings.EqualFold(v, "true"))
		}
	}
	if v := q.Get("preamp"); v != "" {
		touched = true
		db, err := strconv.ParseFloat(v, 64)
		if err != nil || !finite(db) {
			http.Error(w, `{"error":"preamp must be a number"}`, http.StatusBadRequest)
			return
		}
		if s.eq.SetPreamp != nil {
			s.eq.SetPreamp(db)
		}
	}
	if !touched {
		http.Error(w, `{"error":"no eq parameter given"}`, http.StatusBadRequest)
		return
	}
	if s.eq.State != nil {
		writeJSON(w, s.eq.State())
		return
	}
	writeJSON(w, s.visibleState())
}

func (s *Server) handleSeek(w http.ResponseWriter, r *http.Request) {
	cmds := s.commands(r)
	raw, present, valid := singleQueryValue(r.URL.Query(), "ms")
	ms, err := strconv.ParseInt(raw, 10, 64)
	if !present || !valid || err != nil || ms < 0 {
		writeJSONError(w, http.StatusBadRequest, "ms must be a non-negative integer")
		return
	}
	if cmds.Seek != nil {
		cmds.Seek(ms)
	}
	writeJSON(w, s.visibleState())
}

func (s *Server) handleVolume(w http.ResponseWriter, r *http.Request) {
	cmds := s.commands(r)
	raw, present, valid := singleQueryValue(r.URL.Query(), "v")
	v, err := strconv.ParseFloat(raw, 64)
	if !present || !valid || err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 1 {
		writeJSONError(w, http.StatusBadRequest, "v must be a finite number between 0 and 1")
		return
	}
	if cmds.SetVolume != nil {
		cmds.SetVolume(v)
	}
	writeJSON(w, s.visibleState())
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	if s.client == nil {
		http.Error(w, `{"error":"not available"}`, http.StatusServiceUnavailable)
		return
	}
	q := r.URL.Query().Get("q")
	if q == "" {
		http.Error(w, `{"error":"q required"}`, http.StatusBadRequest)
		return
	}
	res, err := s.client.Search(q)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, res)
}

func (s *Server) handleHistoryRecent(w http.ResponseWriter, r *http.Request) {
	n := defaultHistoryRecent
	if _, present := r.URL.Query()["n"]; present {
		var valid bool
		n, valid = strictNonNegativeInt(r.URL.Query(), "n")
		if !valid || n == 0 || n > maxHistoryRecent {
			writeJSONError(w, http.StatusBadRequest, "n must be an integer between 1 and 500")
			return
		}
	}
	if s.cmds.HistoryRecent == nil {
		writeJSONError(w, http.StatusNotFound, "not available")
		return
	}
	history, err := s.cmds.HistoryRecent(n)
	if err != nil {
		writeJSONError(w, http.StatusConflict, err.Error())
		return
	}
	if len(history) == 0 {
		history = json.RawMessage(`[]`)
	} else if !json.Valid(history) {
		writeJSONError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, history)
}

func (s *Server) handleQueueAdd(w http.ResponseWriter, r *http.Request) {
	cmds := s.commands(r)
	id, valid := strictPositiveID(r.URL.Query(), "id")
	if !valid {
		writeJSONError(w, http.StatusBadRequest, "id must be a non-zero decimal integer")
		return
	}
	rawNext, present, valid := singleQueryValue(r.URL.Query(), "next")
	if !present || !valid || (rawNext != "0" && rawNext != "1") {
		writeJSONError(w, http.StatusBadRequest, "next must be 0 or 1")
		return
	}
	if cmds.QueueAdd == nil {
		writeJSONError(w, http.StatusNotImplemented, "not available")
		return
	}
	if err := cmds.QueueAdd(id, rawNext == "1"); err != nil {
		writeJSONError(w, http.StatusConflict, err.Error())
		return
	}
	s.NotifyStateChanged()
	writeJSON(w, s.visibleState())
}

// handleQueueSet handles an atomic host-owned queue replacement. The request
// body is {"tracks":[bridge.Track...],"index":N}; an empty queue uses index
// -1. Only a non-empty track id is required, matching the native queue bridge.
func (s *Server) handleQueueSet(w http.ResponseWriter, r *http.Request) {
	cmds := s.commands(r)
	r.Body = http.MaxBytesReader(w, r.Body, maxQueueSetRequestBytes)
	var request queueSetRequest
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(&request); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeJSONError(w, http.StatusRequestEntityTooLarge, "request body too large")
			return
		}
		writeJSONError(w, http.StatusBadRequest, "body must contain tracks and index")
		return
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeJSONError(w, http.StatusRequestEntityTooLarge, "request body too large")
			return
		}
		writeJSONError(w, http.StatusBadRequest, "body must contain exactly one JSON object")
		return
	}

	rawTracks := bytes.TrimSpace(request.Tracks)
	if len(rawTracks) == 0 || bytes.Equal(rawTracks, []byte("null")) || rawTracks[0] != '[' {
		writeJSONError(w, http.StatusBadRequest, "tracks must be a JSON array")
		return
	}
	var tracks []bridge.Track
	if err := json.Unmarshal(rawTracks, &tracks); err != nil {
		writeJSONError(w, http.StatusBadRequest, "tracks must be a valid bridge.Track array")
		return
	}
	for _, track := range tracks {
		if strings.TrimSpace(track.ID) == "" {
			writeJSONError(w, http.StatusBadRequest, "every track must have a non-empty id")
			return
		}
		if track.DurationMS < 0 {
			writeJSONError(w, http.StatusBadRequest, "track durationMs must be non-negative")
			return
		}
	}
	if request.Index == nil {
		writeJSONError(w, http.StatusBadRequest, "index is required")
		return
	}
	index := *request.Index
	if (len(tracks) == 0 && index != -1) || (len(tracks) > 0 && (index < 0 || index >= len(tracks))) {
		writeJSONError(w, http.StatusBadRequest, "index must identify a track, or be -1 for an empty queue")
		return
	}
	if cmds.SetQueue == nil {
		writeJSONError(w, http.StatusNotImplemented, "not available")
		return
	}
	// The listener may have changed while the body was on its way.
	if why := s.refusal(r); why != "" {
		writeJSONError(w, http.StatusUnauthorized, why)
		return
	}
	if err := cmds.SetQueue(string(rawTracks), index); err != nil {
		writeJSONError(w, http.StatusConflict, err.Error())
		return
	}
	s.NotifyStateChanged()
	writeJSON(w, s.visibleState())
}

func (s *Server) handleQueueJump(w http.ResponseWriter, r *http.Request) {
	cmds := s.commands(r)
	index, valid := strictNonNegativeInt(r.URL.Query(), "i")
	if !valid {
		writeJSONError(w, http.StatusBadRequest, "i must be a non-negative integer")
		return
	}
	if cmds.QueueJump == nil {
		writeJSONError(w, http.StatusNotImplemented, "not available")
		return
	}
	if err := cmds.QueueJump(index); err != nil {
		writeJSONError(w, http.StatusConflict, err.Error())
		return
	}
	s.NotifyStateChanged()
	writeJSON(w, s.visibleState())
}

func (s *Server) handleQueueRemove(w http.ResponseWriter, r *http.Request) {
	cmds := s.commands(r)
	index, valid := strictNonNegativeInt(r.URL.Query(), "i")
	if !valid {
		writeJSONError(w, http.StatusBadRequest, "i must be a non-negative integer")
		return
	}
	if cmds.QueueRemove == nil {
		writeJSONError(w, http.StatusNotImplemented, "not available")
		return
	}
	if err := cmds.QueueRemove(index); err != nil {
		writeJSONError(w, http.StatusConflict, err.Error())
		return
	}
	s.NotifyStateChanged()
	writeJSON(w, s.visibleState())
}

func (s *Server) handleQueueMove(w http.ResponseWriter, r *http.Request) {
	cmds := s.commands(r)
	from, fromValid := strictNonNegativeInt(r.URL.Query(), "from")
	to, toValid := strictNonNegativeInt(r.URL.Query(), "to")
	if !fromValid || !toValid {
		writeJSONError(w, http.StatusBadRequest, "from and to must be non-negative integers")
		return
	}
	if cmds.QueueMove == nil {
		writeJSONError(w, http.StatusNotImplemented, "not available")
		return
	}
	if err := cmds.QueueMove(from, to); err != nil {
		writeJSONError(w, http.StatusConflict, err.Error())
		return
	}
	s.NotifyStateChanged()
	writeJSON(w, s.visibleState())
}

func (s *Server) handlePlayTrack(w http.ResponseWriter, r *http.Request) {
	cmds := s.commands(r)
	s.handlePlay(w, r, cmds.StartTrack, cmds.PlayTrack)
}

func (s *Server) handlePlayPlaylist(w http.ResponseWriter, r *http.Request) {
	cmds := s.commands(r)
	s.handlePlay(w, r, cmds.StartPlaylist, cmds.PlayPlaylist)
}

// handlePlay runs start, or play for a host that only has that.
func (s *Server) handlePlay(w http.ResponseWriter, r *http.Request, start func(string) error, play func(string)) {
	id := r.URL.Query().Get("id")
	if id == "" {
		http.Error(w, `{"error":"id required"}`, http.StatusBadRequest)
		return
	}
	switch {
	case start != nil:
		if err := start(id); err != nil {
			writeJSONError(w, http.StatusConflict, err.Error())
			return
		}
	case play != nil:
		play(id)
	default:
		writeJSONError(w, http.StatusNotImplemented, "not available")
		return
	}
	s.NotifyStateChanged()
	writeJSON(w, s.visibleState())
}

func (s *Server) handlePlayAlbum(w http.ResponseWriter, r *http.Request) {
	cmds := s.commands(r)
	s.handleOptionalIDCommand(w, r, cmds.PlayAlbum)
}

func (s *Server) handlePlayMixTrack(w http.ResponseWriter, r *http.Request) {
	cmds := s.commands(r)
	s.handleOptionalIDCommand(w, r, cmds.PlayMixTrack)
}

func (s *Server) handlePlayMixArtist(w http.ResponseWriter, r *http.Request) {
	cmds := s.commands(r)
	s.handleOptionalIDCommand(w, r, cmds.PlayMixArtist)
}

// handlePlayLink plays a track, album, or playlist named by a Deezer link.
// An artist, show, or episode resolves and does not start playback: those
// open in the app that has the link. The error body is a stable code.
func (s *Server) handlePlayLink(w http.ResponseWriter, r *http.Request) {
	cmds := s.commands(r)
	raw := strings.TrimSpace(r.URL.Query().Get("url"))
	if raw == "" {
		writeJSONError(w, http.StatusBadRequest, "url required")
		return
	}
	link, err := deezer.ResolveLink(r.Context(), raw)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, deezer.LinkCode(err))
		return
	}
	// The listener may have changed during the lookup.
	if why := s.refusal(r); why != "" {
		writeJSONError(w, http.StatusUnauthorized, why)
		return
	}
	switch link.Kind {
	case "track":
		if cmds.PlayTrack == nil {
			writeJSONError(w, http.StatusNotImplemented, "not available")
			return
		}
		cmds.PlayTrack(link.ID)
	case "album":
		if cmds.PlayAlbum == nil {
			writeJSONError(w, http.StatusNotImplemented, "not available")
			return
		}
		if err := cmds.PlayAlbum(link.ID); err != nil {
			writeJSONError(w, http.StatusConflict, err.Error())
			return
		}
	case "playlist":
		if cmds.PlayPlaylist == nil {
			writeJSONError(w, http.StatusNotImplemented, "not available")
			return
		}
		cmds.PlayPlaylist(link.ID)
	}
	s.NotifyStateChanged()
	writeJSON(w, s.status())
}

func (s *Server) handleOptionalIDCommand(w http.ResponseWriter, r *http.Request, command func(string) error) {
	id, valid := strictPositiveID(r.URL.Query(), "id")
	if !valid {
		writeJSONError(w, http.StatusBadRequest, "id must be a non-zero decimal integer")
		return
	}
	if command == nil {
		writeJSONError(w, http.StatusNotImplemented, "not available")
		return
	}
	if err := command(id); err != nil {
		writeJSONError(w, http.StatusConflict, err.Error())
		return
	}
	s.NotifyStateChanged()
	writeJSON(w, s.visibleState())
}

// handleSleep handles POST /sleep. ?minutes=N arms a duration timer; ?eot=1 arms
// an end-of-track timer; ?minutes=0 (or ?cancel=1) disarms it.
func (s *Server) handleSleep(w http.ResponseWriter, r *http.Request) {
	cmds := s.commands(r)
	q := r.URL.Query()
	cancel, cancelPresent, err := optionalStrictBool(q, "cancel")
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "cancel must be one of true, false, 1, 0")
		return
	}
	eot, _, err := optionalStrictBool(q, "eot")
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "eot must be one of true, false, 1, 0")
		return
	}

	rawMinutes, minutesPresent, minutesValid := singleQueryValue(q, "minutes")
	minutes := 0
	if minutesPresent {
		if !minutesValid {
			writeJSONError(w, http.StatusBadRequest, "minutes must be an integer between 0 and 1440")
			return
		}
		minutes, err = strconv.Atoi(rawMinutes)
		if err != nil || minutes < 0 || minutes > maxSleepMinutes {
			writeJSONError(w, http.StatusBadRequest, "minutes must be an integer between 0 and 1440")
			return
		}
	}

	if cancelPresent && cancel {
		if cmds.CancelSleepTimer != nil {
			cmds.CancelSleepTimer()
		}
		writeJSON(w, s.visibleState())
		return
	}
	// Preserve the documented legacy cancellation forms: no parameters and
	// minutes=0. Any non-zero duration has already been validated as 1..1440.
	if !eot && (!minutesPresent || minutes == 0) {
		if cmds.CancelSleepTimer != nil {
			cmds.CancelSleepTimer()
		}
		writeJSON(w, s.visibleState())
		return
	}
	if cmds.SetSleepTimer != nil {
		cmds.SetSleepTimer(minutes, eot)
	}
	writeJSON(w, s.visibleState())
}

// handleRepeat handles POST /repeat. With ?mode=off|all|one it prefers the SET
// callback; with no param it prefers the legacy cycle callback. Hosts that only
// implement the other variant still receive a derived command.
func (s *Server) handleRepeat(w http.ResponseWriter, r *http.Request) {
	cmds := s.commands(r)
	mode, present, valid := singleQueryValue(r.URL.Query(), "mode")
	if present {
		if !valid || (mode != "off" && mode != "all" && mode != "one") {
			writeJSONError(w, http.StatusBadRequest, "mode must be one of off, all, one")
			return
		}
		if cmds.SetRepeat != nil {
			cmds.SetRepeat(mode)
		} else if cmds.CycleRepeat != nil {
			cycles := repeatCyclesTo(s.status().Repeat, mode)
			for range cycles {
				cmds.CycleRepeat()
			}
		} else {
			writeJSONError(w, http.StatusNotImplemented, "repeat not supported")
			return
		}
	} else if cmds.CycleRepeat != nil {
		cmds.CycleRepeat()
	} else if cmds.SetRepeat != nil {
		cmds.SetRepeat(nextRepeatMode(s.status().Repeat))
	} else {
		writeJSONError(w, http.StatusNotImplemented, "repeat not supported")
		return
	}
	writeJSON(w, s.visibleState())
}

func nextRepeatMode(current string) string {
	switch current {
	case "all":
		return "one"
	case "one":
		return "off"
	default: // "off" and invalid zero-value snapshots both advance to "all".
		return "all"
	}
}

func repeatCyclesTo(current, target string) int {
	var from int
	switch current {
	case "off":
		from = 0
	case "all":
		from = 1
	case "one":
		from = 2
	default:
		// State promises a valid repeat value. If a host violates that contract,
		// make one best-effort legacy cycle instead of silently dropping the set.
		return 1
	}
	var to int
	switch target {
	case "off":
		to = 0
	case "all":
		to = 1
	case "one":
		to = 2
	default:
		return 0
	}
	return (to - from + 3) % 3
}

// handleShuffle handles POST /shuffle. With ?on=true|false it prefers the SET
// callback; with no param it prefers the legacy toggle callback. Hosts that only
// implement the other variant still receive a derived command.
func (s *Server) handleShuffle(w http.ResponseWriter, r *http.Request) {
	cmds := s.commands(r)
	raw, present, valid := singleQueryValue(r.URL.Query(), "on")
	if present {
		if !valid {
			writeJSONError(w, http.StatusBadRequest, "on must be one of true, false, 1, 0")
			return
		}
		on, ok := strictBool(raw)
		if !ok {
			writeJSONError(w, http.StatusBadRequest, "on must be one of true, false, 1, 0")
			return
		}
		if cmds.SetShuffle != nil {
			cmds.SetShuffle(on)
		} else if cmds.ToggleShuffle != nil {
			if s.status().Shuffle != on {
				cmds.ToggleShuffle()
			}
		} else {
			writeJSONError(w, http.StatusNotImplemented, "shuffle not supported")
			return
		}
	} else if cmds.ToggleShuffle != nil {
		cmds.ToggleShuffle()
	} else if cmds.SetShuffle != nil {
		cmds.SetShuffle(!s.status().Shuffle)
	} else {
		writeJSONError(w, http.StatusNotImplemented, "shuffle not supported")
		return
	}
	writeJSON(w, s.visibleState())
}

// singleQueryValue distinguishes an absent parameter from an explicitly empty
// or duplicated one. Strict mutation inputs accept exactly one non-empty value.
func singleQueryValue(q url.Values, name string) (value string, present, valid bool) {
	values, present := q[name]
	if !present {
		return "", false, false
	}
	if len(values) != 1 || values[0] == "" {
		return "", true, false
	}
	return values[0], true, true
}

func strictNonNegativeInt(q url.Values, name string) (int, bool) {
	raw, present, valid := singleQueryValue(q, name)
	if !present || !valid {
		return 0, false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			return 0, false
		}
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, false
	}
	return value, true
}

// strictPositiveID accepts Deezer's positive catalog IDs and negative IDs used
// for user-uploaded tracks, while preserving the caller's exact decimal string.
func strictPositiveID(q url.Values, name string) (string, bool) {
	raw, present, valid := singleQueryValue(q, name)
	if !present || !valid {
		return "", false
	}
	digits := raw
	if raw[0] == '-' {
		digits = raw[1:]
		if digits == "" {
			return "", false
		}
	}
	nonZero := false
	for i := 0; i < len(digits); i++ {
		if digits[i] < '0' || digits[i] > '9' {
			return "", false
		}
		if digits[i] != '0' {
			nonZero = true
		}
	}
	if !nonZero {
		return "", false
	}
	if _, err := strconv.ParseUint(digits, 10, 64); err != nil {
		return "", false
	}
	return raw, true
}

func strictBool(raw string) (bool, bool) {
	switch raw {
	case "true", "1":
		return true, true
	case "false", "0":
		return false, true
	default:
		return false, false
	}
}

func optionalStrictBool(q url.Values, name string) (value, present bool, err error) {
	raw, present, valid := singleQueryValue(q, name)
	if !present {
		return false, false, nil
	}
	if !valid {
		return false, true, errors.New("invalid boolean")
	}
	value, ok := strictBool(raw)
	if !ok {
		return false, true, errors.New("invalid boolean")
	}
	return value, true, nil
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// writeJSONError answers with message, without the credentials it may contain: the
// text of a failed request to Deezer quotes its URL, api_token included.
func writeJSONError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": odlog.Redact(message)})
}

func writeErr(w http.ResponseWriter, err error) {
	writeJSONError(w, http.StatusBadGateway, err.Error())
}

// mintCode returns a cryptographically random 6-digit numeric code (zero-padded).
func mintCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

// mintToken returns a cryptographically random 32-byte session token as hex.
func mintToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// mintSessionID returns a random non-secret identifier for a session (used as
// the per-device id for revocation). It is returned to the pairing client.
func mintSessionID() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
