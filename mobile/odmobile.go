// Package odmobile is the OpenDeezer engine exposed for gomobile (gobind), so a
// native Android (or iOS) app can drive the same login/decrypt/decode/playback
// pipeline the desktop GUIs use. Build it with:
//
//	gomobile bind -target=android -androidapi 24 -o gui/android/app/libs/odmobile.aar ./mobile
//
// Every browse/list call returns a JSON string (the wire shape the GUIs already
// use); mutations return bool/string. The caller polls FinishedCount to drive
// auto-advance, mirroring the C-archive frontends.
package odmobile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	qrcode "github.com/skip2/go-qrcode"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/audio"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/bridge"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/control"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/controlhost"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/discord"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/discovery"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/fetch"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/history"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/lastfm"
	odlog "github.com/Cycl0o0/OpenDeezer/v4/internal/log"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/mediacache"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/nativelibrary"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/offline"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/peers"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/playguard"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/queue"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/scrobble"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/update"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/version"
)

// Version is the engine/app version (single source: internal/version).
const Version = version.Number

var (
	mu       sync.Mutex
	client   *deezer.Client
	player   *audio.Player
	finished int
	// playBase is finished as it stood when the last Play or PlayEpisode handed
	// its track to the player. See PlayFinishedBase.
	playBase int

	// lastLoginKind records why the most recent Init login failed so the Kotlin/
	// Swift UIs can tell "no internet" apart from "expired ARL" (Init returns a
	// bare bool). Read via LoginErrorKind. See loginKind for the value mapping.
	lastLoginKind int32

	curMu    sync.Mutex
	curTrack deezer.Track
	curGen   uint64 // bumped by setCurrentTrack; lets async meta fetches detect a newer track
	// curKind is the media kind of curTrack for history recording: "" = song
	// (setCurrentTrack) and history.KindEpisode = podcast (setCurrentEpisode).
	// Metadata enrichment via setCurrentTrackAt preserves it. Guarded by curMu.
	curKind string

	// preloadedTrack remembers the identity (id + duration) of the stream last
	// armed on the player via Preload. The player's pending next source is set
	// ONLY by Preload, so on a gapless/crossfade promote this is exactly the
	// just-promoted track — it lets syncQueueOnGaplessPromote move now-playing
	// forward even when the app never synced its queue via SetQueueJSON.
	// Cleared whenever the player's preload is dropped (ClearPreload, queue
	// edits, repeat/shuffle toggles, and a fresh Play — audio.Player.Play
	// discards any pending preload). Guarded by preloadMu.
	preloadMu      sync.Mutex
	preloadedTrack deezer.Track

	// engineQ mirrors the app's playback queue once it calls SetQueueJSON /
	// SetQueueIndex, so remote /status shows the real queue and /next + /prev
	// walk it. Apps that never sync keep an empty queue and today's behavior
	// (app-owned queue driven by FinishedCount). Guarded by queueMu.
	queueMu sync.Mutex
	engineQ = queue.New()

	// mediaCache is the optional on-disk raw ciphertext cache (populated on
	// first full stream of cacheable tracks, and by DownloadForOffline). When
	// non-nil, Play/Preload prefer PrepareStreamCached for zero-net playback
	// of previously downloaded tracks. Guarded by mu.
	mediaCache *mediacache.Cache
)

// Stable JSON DTOs and Deezer-to-wire conversions live in internal/bridge.

func jstr(v any, err error) string {
	if err != nil {
		b, _ := json.Marshal(map[string]string{"error": err.Error()})
		return string(b)
	}
	b, e := json.Marshal(v)
	if e != nil {
		eb, _ := json.Marshal(map[string]string{"error": e.Error()})
		return string(eb)
	}
	return string(b)
}

func curClient() *deezer.Client { mu.Lock(); defer mu.Unlock(); return client }
func curPlayer() *audio.Player  { mu.Lock(); defer mu.Unlock(); return player }
func curMediaCache() *mediacache.Cache {
	mu.Lock()
	defer mu.Unlock()
	return mediaCache
}
func setCurrentTrack(t deezer.Track) uint64 {
	gen := storeCurrentTrack(t, "") // a song; episodes go through setCurrentEpisode
	// Every track change (play, gapless promote, metadata enrichment, remote
	// sync) is a state change controllers care about.
	notifyControlState()
	return gen
}

// setCurrentEpisode is setCurrentTrack for a podcast episode: same now-playing
// bookkeeping (and gen bump) but it tags the media kind so the history recorder
// stamps Kind="episode". Native history screens then replay the entry via
// PlayEpisodeMS instead of the music-track resolver (PlayTrackMS). The returned
// gen guards a following async metadata enrichment exactly like setCurrentTrack.
func setCurrentEpisode(t deezer.Track) uint64 {
	gen := storeCurrentTrack(t, history.KindEpisode)
	notifyControlState()
	return gen
}

// storeCurrentTrack records what is playing without telling the controllers. curMu
// may be taken with mu held (see applyRemoteState), never the other way round.
func storeCurrentTrack(t deezer.Track, kind string) (gen uint64) {
	curMu.Lock()
	defer curMu.Unlock()
	curGen++
	curTrack, curKind = t, kind
	return curGen
}

// setCurrentTrackAt applies an async metadata enrichment only if no newer
// setCurrentTrack landed since gen (a bare ID re-check would race a concurrent
// Play and pin the previous track's metadata for the whole next track). It
// leaves curKind untouched, so enriching an episode keeps its "episode" kind and
// enriching a song keeps "" — the kind set by the initiating play survives.
func setCurrentTrackAt(gen uint64, t deezer.Track) {
	curMu.Lock()
	applied := curGen == gen
	if applied {
		curTrack = t
	}
	curMu.Unlock()
	if applied {
		notifyControlState()
	}
}

func getCtrlSrv() *control.Server {
	mu.Lock()
	defer mu.Unlock()
	return ctrlSrv
}

// notifyControlState nudges the control server's SSE event loop to publish a
// fresh /events snapshot right away. The loop has its own 1s fallback ticker,
// so this is purely a latency optimization — safe to skip (nil server) and
// cheap to repeat (notifications are coalesced, the send never blocks).
func notifyControlState() {
	hosts.NotifyStateChanged()
}

// withPlayerNotify runs a state-mutating player action, then pokes the SSE
// loop. Read-only accessors keep the plain curPlayer() pattern.
func withPlayerNotify(fn func(*audio.Player)) {
	if p := curPlayer(); p != nil {
		fn(p)
	}
	notifyControlState()
}
func currentTrack() deezer.Track {
	curMu.Lock()
	defer curMu.Unlock()
	return curTrack
}

// currentTrackSnapshot returns the now-playing track together with its media
// kind ("" = song, history.KindEpisode = podcast), read under a single lock so
// the history recorder never pairs a track with a stale kind.
func currentTrackSnapshot() (deezer.Track, string) {
	curMu.Lock()
	defer curMu.Unlock()
	return curTrack, curKind
}

// currentTrackID returns just the id of the current track (convenience, nil-safe).
func currentTrackID() string {
	curMu.Lock()
	defer curMu.Unlock()
	return curTrack.ID
}

// setPreloadedTrack stashes the identity of the stream just armed on the
// player via Preload (see the preloadedTrack doc).
func setPreloadedTrack(t deezer.Track) {
	preloadMu.Lock()
	preloadedTrack = t
	preloadMu.Unlock()
}

// takePreloadedTrack returns and clears the armed-preload identity. The player
// consumes its preload on every promote, so the stash is single-use.
func takePreloadedTrack() (t deezer.Track, armed bool) {
	preloadMu.Lock()
	defer preloadMu.Unlock()
	t, armed = preloadedTrack, preloadedTrack.ID != ""
	preloadedTrack = deezer.Track{}
	return t, armed
}

// clearPreloadedTrack drops the armed-preload identity. Call wherever the
// player's pending next source is discarded so the stash can't outlive it.
func clearPreloadedTrack() { setPreloadedTrack(deezer.Track{}) }

// ---- offline cache meta (populated after first successful stream) ----

var (
	metaMu       sync.Mutex
	pendingMetas = map[string]mediacache.StreamMeta{} // trackID -> meta captured on network resolve; written when the body commits
)

// storePendingMeta remembers the StreamMeta from a network-sourced plan so that
// cacheCommitted (when the body lands) or noteTrackFinished (if it landed later)
// can PutMeta for future PrepareStreamCached hits.
func storePendingMeta(id string, plan *deezer.StreamPlan) {
	// Only full encrypted tracks are cached at rest (previews and plain
	// streams never are), and a replacement track Deezer served in place of id
	// (FALLBACK) is cached under its own id: meta under id would make
	// PrepareStreamCached decrypt it with the wrong key.
	if id == "" || plan == nil || plan.CDNURL == "" || !plan.Encrypted || plan.Preview || plan.TrackID != id {
		return
	}
	m := mediacache.StreamMeta{
		Format:    plan.Format,
		Encrypted: plan.Encrypted,
		GainDB:    plan.GainDB,
		Preview:   plan.Preview,
	}
	metaMu.Lock()
	pendingMetas[id] = m
	metaMu.Unlock()
}

// peekPendingMeta returns a stored meta without removing it. The caller drops it
// only once PutMeta has stored it: a finish that runs before the body commits
// must not throw away the only copy.
func peekPendingMeta(id string) (mediacache.StreamMeta, bool) {
	metaMu.Lock()
	m, ok := pendingMetas[id]
	metaMu.Unlock()
	return m, ok
}

// dropPendingMeta forgets a stash of this format. A newer stash for another
// format, stored while PutMeta ran, is left alone.
func dropPendingMeta(id, format string) {
	metaMu.Lock()
	if m, ok := pendingMetas[id]; ok && m.Format == format {
		delete(pendingMetas, id)
	}
	metaMu.Unlock()
}

// ---- lifecycle ----

// SetDataDir points the engine's config + on-disk caches at dir — an app-private
// directory the host guarantees is writable and persists across reboots (on
// Android: context.getFilesDir(); on iOS: Application Support). os.UserConfigDir
// is not such a path on mobile, so the host MUST call this once at startup,
// before Init — otherwise media.json (the stream-cache setting) and the
// mediacache/ directory are written somewhere that isn't there next launch, so
// the cache neither persists nor reads back correctly in Settings.
//
// It also opens the engine log there (opendeezer.log, as the desktop apps and
// the terminal client keep one): without it nothing the engine reports, such as
// why the stream cache could not be opened, can be read on a device.
func SetDataDir(dir string) {
	if dir == "" {
		return
	}
	base := filepath.Join(dir, "opendeezer")
	config.SetBaseDir(base)
	peers.KeepSecure() // the system ends this process at any time
	openEngineLog(base)
}

// engineLog is the log file SetDataDir opened. Guarded by mu.
var engineLog *os.File

// openEngineLog points the engine log at dir, closing the file of an earlier
// call. Best-effort: on failure logging stays where it was.
func openEngineLog(dir string) {
	f, err := odlog.OpenFile(dir)
	if err != nil {
		return
	}
	mu.Lock()
	old := engineLog
	engineLog = f
	mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	odlog.Info("engine %s: data directory %s", Version, dir)
}

// SetCacheDir points the engine's temporary files (the spill file of a long
// podcast) at dir, a directory the system may empty (on Android:
// context.getCacheDir()). Android has no temporary directory an app can write to
// unless told, so the host should call this once at startup, next to SetDataDir.
func SetCacheDir(dir string) {
	if dir == "" {
		return
	}
	if err := os.Setenv("TMPDIR", dir); err != nil {
		odlog.Warn("temporary directory: %v", err)
	}
}

// Init logs in with the ARL and starts the engine. Returns true on success.
func Init(arl string) bool {
	mu.Lock()
	debug.SetGCPercent(400)
	config.TightenPermissions()
	if player == nil {
		p, err := audio.NewPlayer()
		if err != nil {
			mu.Unlock()
			odlog.Warn("audio init: %v", err)
			return false
		}
		player = p
		// Opt-in (media.json: mediaCacheMB > 0), also changed live by
		// SetMediaCacheMB. EnsureMedia writes a default media.json on first launch so
		// the setting is visible.
		applyMediaCache(player, config.EnsureMedia().MediaCacheMB)
		player.SetOnFinish(onFinish)
	}
	mu.Unlock()

	before := logouts.Load()
	c := deezer.New(arl)
	// Re-enter the Family profile chosen last time (no-op for "" / non-Family).
	if err := c.SetProfileID(config.LoadProfileID()); err != nil {
		odlog.Warn("profile: %v", err)
	}
	err := c.Login()
	if errors.Is(err, deezer.ErrProfileUnavailable) {
		// Logged in as the default profile; forget the stale selection.
		odlog.Warn("login: %v", err)
		_ = config.SaveProfileID("")
		err = nil
	}
	if err != nil {
		atomic.StoreInt32(&lastLoginKind, loginKind(err))
		odlog.Warn("login failed: %v", err)
		if deezer.IsNoNetwork(err) {
			// Still false: nobody is logged in. But the songs kept on this device
			// can play, see OfflineMode.
			// A failed login can also finish after logout. Do not restore
			// offline access from a credential the listener just removed.
			lifecycleMu.Lock()
			if logouts.Load() == before {
				startOffline(c)
			}
			lifecycleMu.Unlock()
		}
		return false
	}
	atomic.StoreInt32(&lastLoginKind, 0)
	c.SetAdsDisabled(config.LoadAdsDisabled()) // free-tier ads opt-out (persisted)
	return enter(c, before)
}

// enter makes c, which has just logged in, the listener of the engine and starts the
// services. It does nothing and returns false when somebody logged out since the login
// began, at which point logouts was before.
func enter(c *deezer.Client, before uint64) bool {
	lifecycleMu.Lock()
	defer lifecycleMu.Unlock()
	if logouts.Load() != before {
		odlog.Info("login dropped: logged out in the meantime")
		return false
	}
	listening.Close()
	adoptClient(c)
	if err := offline.Remember(c); err != nil {
		odlog.Warn("offline owner: %v", err)
	}
	bindHistoryOwner(c)
	listening.Bind(session.OwnerOf(c).Key(), false, listeningSample)
	startServices(c)
	refreshControlServer(c)
	return true
}

// loginKind maps a Login/Init error to the stable code the mobile UIs branch on:
// 0 = ok, 1 = ARL expired/invalid (re-auth), 2 = no internet (No-Internet screen
// + Retry), 3 = other.
func loginKind(err error) int32 {
	switch {
	case err == nil:
		return 0
	case deezer.IsNoNetwork(err):
		return 2
	case deezer.IsARLExpired(err):
		return 1
	default:
		return 3
	}
}

// LoginErrorKind returns why the most recent Init failed so the UI shows a
// No-Internet retry screen instead of forcing re-auth: 0 = ok, 1 = ARL expired
// or invalid, 2 = no internet, 3 = other.
func LoginErrorKind() int { return int(atomic.LoadInt32(&lastLoginKind)) }

// LoggedIn reports whether Init succeeded.
func LoggedIn() bool { c := curClient(); return c != nil && c.LoggedIn() }

// startOffline makes the engine usable after a launch login that found no
// network. c, which could not log in, becomes the engine's client unless one is
// already there: plays then resolve from the media cache alone, and everything
// that needs Deezer fails with its network error. Nothing that needs an identity
// starts: no control API, no history, no saved session.
func startOffline(c *deezer.Client) {
	mu.Lock()
	if client == nil {
		offlineLists.Bind(c, offline.LastOwner(c))
		client = c
	} else if !client.LoggedIn() && offline.LastOwner(c) != offlineLists.Listener() {
		// Keep the existing playback client on retry, but do not expose
		// another profile's saved lists to this failed login.
		offlineLists.Bind(client, "")
	}
	mu.Unlock()
	odlog.Info("no network at start: offline mode, %d cached track(s)", len(deezer.OfflineTracks(curMediaCache())))
}

// OfflineMode reports whether the engine runs without a Deezer session: the
// last Init found no network (it returned false and LoginErrorKind is 2), and no
// earlier one had logged in. In that state Play, Preload and the engine queue
// play the tracks CacheJSON lists and refuse every other one; whatever needs
// Deezer (library, search, lyrics, Flow) fails as it does when the network drops.
// Nothing is recorded in the history and no session is saved, because nobody is
// logged in. Call Init again to go online; what is playing keeps playing.
func OfflineMode() bool { c := curClient(); return c != nil && !c.LoggedIn() }

// CheckUpdate checks GitHub for a newer release; returns JSON
// {current, latest, hasUpdate, url, notes}.
func CheckUpdate() string {
	info, _ := update.Check(Version)
	return jstr(info, nil)
}

// ---- account / settings ----

func Account() string {
	c := curClient()
	if c == nil {
		return jstr(nil, fmt.Errorf("not logged in"))
	}
	return jstr(c.Account(), nil)
}
func UserID() string {
	if c := curClient(); c != nil {
		return c.UserID()
	}
	return ""
}
func SetQuality(level int) {
	if c := curClient(); c != nil {
		c.SetQuality(level)
	}
}
func Quality() int {
	if c := curClient(); c != nil {
		return c.Quality()
	}
	return 0
}
func SetReplayGain(on bool) {
	if p := curPlayer(); p != nil {
		p.SetReplayGain(on)
	}
}
func ReplayGain() bool { p := curPlayer(); return p != nil && p.ReplayGain() }
func SetGapless(on bool) {
	if p := curPlayer(); p != nil {
		p.SetGapless(on)
	}
}
func Gapless() bool { p := curPlayer(); return p == nil || p.Gapless() }

// Autoplay reports the shared switch. A missing setting is off.
func Autoplay() bool {
	on, _ := config.LoadAutoplay()
	return on
}

// SetAutoplay stores the switch and marks the question answered. The app
// starts any mix itself; this does not change the queue.
func SetAutoplay(on bool) { _ = config.SaveAutoplay(on) }

// AutoplayOffered reports whether the one-time question has been answered.
func AutoplayOffered() bool {
	_, offered := config.LoadAutoplay()
	return offered
}

// MarkAutoplayOffered records a decline. The switch stays off.
func MarkAutoplayOffered() { _ = config.MarkAutoplayOffered() }
func SetCrossfadeMS(ms int) {
	if p := curPlayer(); p != nil {
		p.SetCrossfadeMS(ms)
	}
}

// EpisodeSpeed returns how fast podcast episodes are played, from 0.5 to 2 (1 is
// normal). The voice keeps its pitch, and music always plays at 1. Positions and
// durations stay in the episode's own time.
func EpisodeSpeed() float64 {
	if p := curPlayer(); p != nil {
		return p.EpisodeSpeed()
	}
	return 1
}

// SetEpisodeSpeed changes the speed of the current episode and of later ones, and
// saves it. A value outside 0.5 to 2 is moved to the nearest end.
func SetEpisodeSpeed(speed float64) {
	withPlayerNotify(func(p *audio.Player) { p.SetEpisodeSpeed(speed) })
}

// SetSleepTimer arms the sleep timer: pause after `minutes` (with a fade-out), or
// when the current track ends if endOfTrack != 0 (minutes ignored). minutes <= 0
// with endOfTrack == 0 cancels it.
func SetSleepTimer(minutes int, endOfTrack int) {
	withPlayerNotify(func(p *audio.Player) {
		p.SetSleepTimer(time.Duration(minutes)*time.Minute, endOfTrack != 0)
	})
}

// CancelSleepTimer disarms the sleep timer.
func CancelSleepTimer() {
	withPlayerNotify(func(p *audio.Player) { p.CancelSleepTimer() })
}

// SleepActive reports whether a sleep timer is armed (1) or not (0).
func SleepActive() int {
	if p := curPlayer(); p != nil && p.SleepActive() {
		return 1
	}
	return 0
}

// SleepEndOfTrack reports whether the armed timer is end-of-track mode (1/0).
func SleepEndOfTrack() int {
	if p := curPlayer(); p != nil && p.SleepEndOfTrack() {
		return 1
	}
	return 0
}

// SleepRemainingMS returns milliseconds until the timer fires (0 if none).
func SleepRemainingMS() int64 {
	if p := curPlayer(); p != nil {
		return p.SleepRemainingMS()
	}
	return 0
}

func CrossfadeMS() int {
	if p := curPlayer(); p != nil {
		return p.CrossfadeMS()
	}
	return 0
}

// queuedDurationMS looks a track's duration up in the synced engine queue
// (0 when absent), sparing Preload a metadata round-trip.
func queuedDurationMS(id string) int64 {
	queueMu.Lock()
	defer queueMu.Unlock()
	for _, t := range engineQ.Tracks() {
		if t.ID == id {
			return t.DurationMS
		}
	}
	return 0
}

// preparePlan resolves a stream plan, preferring PrepareStreamCached (zero net
// + CDNURL=="") when a media cache is attached and has meta for the track. On
// a miss (network plan returned) the meta is stashed so a natural finish can
// PutMeta after the body has been teed into cache.
func preparePlan(c *deezer.Client, id string) (*deezer.StreamPlan, error) {
	// PrepareStreamCached resolves through Deezer itself on a miss, and says so
	// (deezer.ErrNotOffline) when there is no session to ask with.
	plan, err := c.PrepareStreamCached(id, curMediaCache())
	if err == nil {
		storePendingMeta(id, plan) // ignores a plan that came from the cache
	}
	return plan, err
}

// ---- browse ----

func withClient(fn func(c *deezer.Client) (any, error)) string {
	c := curClient()
	if c == nil {
		return jstr(nil, fmt.Errorf("not logged in"))
	}
	return jstr(fn(c))
}

// LibraryListener identifies the active account and profile without fetching shelves.
func LibraryListener() string { return session.OwnerOf(curClient()).Key() }

// AIContentFilterJSON takes the original LibraryListener and read, enable or disable.
func AIContentFilterJSON(listener, action string) string {
	return jstr(nativelibrary.AIContentFilter(curClient, listener, action), nil)
}

// PodcastLibraryJSON reads local follows and progress for the original listener.
// Send library or feed as action, follow/unfollow with show {id,name,artworkUrl},
// or played/unplayed with episode id. Only feed needs a network worker.
func PodcastLibraryJSON(listener, request string) string {
	return jstr(nativelibrary.PodcastLibrary(curClient, listener, request))
}

// PlaylistFormJSON takes the LibraryListener captured when the form opened.
// Send {"action":"details","id":"42"}, {"action":"create","settings":...}
// or {"action":"update","before":...,"settings":...}. Preserve details as before.
// Settings require title, description and visibility (public/private/collaborative).
// Only status "ok" confirms success. Refresh before retrying an unconfirmed save.
//
// To add tracks send {"action":"append","id":"42","tracks":["7","8"]}.
// For a whole album replace tracks with "album":"99". For a new playlist
// use createWithTracks with settings instead of id. A duplicates result has
// repeats and a single-use token. Send confirm or cancel with only that token
// within five minutes. A created result means creation succeeded but the
// tracks are unconfirmed. Check the returned id before trying again.
//
// Move one track with action "move", id, tracks (complete displayed IDs), from
// and to (zero-based). Reload after every answer. Never replay a lost reply.
// A repeated result blocks the move and limit means more tracks than can be read.
// Differs means that Deezer accepted the move and shows another order.
// The optional order contains the server IDs. Only ok confirms the move.
func PlaylistFormJSON(listener, request string) string {
	return jstr(nativelibrary.PlaylistForm(curClient, listener, request), nil)
}

// LibraryJSON returns the active listener and the three non-track shelves.
func LibraryJSON() string {
	c := curClient()
	library, err := nativelibrary.ReadLibrary(c)
	if curClient() != c {
		return jstr(nil, errors.New("session replaced"))
	}
	return jstr(library, err)
}

// SetLibraryFavorite requires the listener returned by LibraryJSON.
func SetLibraryFavorite(listener, kind, id string, on bool) bool {
	c := curClient()
	return nativelibrary.SetLibraryFavorite(c, listener, kind, id, on) == nil && curClient() == c
}

// EditLibraryPlaylist binds a delayed playlist action to the listener who
// opened the picker or track list. A Family switch invalidates that selection.
func EditLibraryPlaylist(listener, action, id, value string) bool {
	c := curClient()
	if c == nil || listener == "" {
		return false
	}
	root, profile := c.Identity()
	if session.FromIdentity(root, profile).Key() != listener {
		return false
	}
	return c.EditPlaylistFor(root, profile, action, id, value) == nil && curClient() == c
}

func Favorites() string {
	return withClient(func(c *deezer.Client) (any, error) {
		ts, err := c.Favorites()
		return map[string]any{"tracks": bridge.FromTracks(ts)}, err
	})
}

// FavoriteIDsJSON returns the account's liked (favorite) track ids as a JSON
// array of strings, e.g. ["123","456"]. It reuses the same c.Favorites() the
// library view fetches, so the app can render truthful "liked" hearts across
// lists without a per-track lookup. Returns "[]" when not logged in or on a
// fetch error.
func FavoriteIDsJSON() string {
	c := curClient()
	if c == nil {
		return "[]"
	}
	ts, err := c.Favorites()
	if err != nil {
		return "[]"
	}
	ids := make([]string, 0, len(ts))
	for _, t := range ts {
		if t.ID != "" {
			ids = append(ids, t.ID)
		}
	}
	return jstr(ids, nil)
}
func Playlists() string {
	return withClient(func(c *deezer.Client) (any, error) {
		ps, err := c.Playlists()
		return map[string]any{"playlists": bridge.FromPlaylistsFor(ps, c.UserID())}, err
	})
}
func PlaylistTracks(id string) string {
	return withClient(func(c *deezer.Client) (any, error) {
		ts, err := c.PlaylistTracks(id)
		return map[string]any{"tracks": bridge.FromTracks(ts)}, err
	})
}
func AlbumTracks(id string) string {
	return withClient(func(c *deezer.Client) (any, error) {
		ts, err := c.AlbumTracks(id)
		return map[string]any{"tracks": bridge.FromTracks(ts)}, err
	})
}

// OfflineListenerKey returns the active listener for saved collections,
// including a verified offline launch. It confers no online permissions.
func OfflineListenerKey() string { return offlineLists.Listener() }

// SetCollectionNetwork updates saved lists, individual saves and audio exports.
// Call before saving and on route or preference changes, even during a transfer.
// Pass allowed=false when Wi-Fi is required but absent. Metered estimates
// carry a warning flag for the approval screen. Playback is independent.
func SetCollectionNetwork(allowed, metered bool) {
	offlineLists.SetCollectionNetwork(allowed, metered)
}

// UpdateDownloadNetwork returns the revision to capture before prompting.
// Signal routeChanged when switching networks even at the same cost.
func UpdateDownloadNetwork(allowed, metered, routeChanged bool) int64 {
	return offlineLists.UpdateDownloadNetwork(allowed, metered, routeChanged)
}

// DownloadApproved admits a pin, track, album or playlist with the original
// LibraryListener and network revision. The transfer runs outside both locks.
func DownloadApproved(kind, id, dir, listener string, revision int64) string {
	mu.Lock()
	c, ctx := offlineLists.ApprovedDownload(listener, revision)
	mc := mediaCache
	mu.Unlock()
	if c == nil {
		reason := errDownloadNetwork
		if ctx != nil {
			reason = context.Cause(ctx)
		}
		if kind == "album" || kind == "playlist" {
			return jstr(batchSummary(nil, 0, dir, reason), nil)
		}
		return jstr(offlineFailure(reason), nil)
	}
	switch kind {
	case "pin":
		return downloadForOffline(c, mc, ctx, id)
	case "track":
		return downloadTrack(c, ctx, id, dir)
	case "album", "playlist":
		return downloadCollection(c, ctx, kind, id, dir)
	default:
		return jstr(nil, fmt.Errorf("invalid download kind"))
	}
}

// FileExportsJSON manages local file downloads for the captured LibraryListener.
// Enqueue and retry require a current network revision. See internal/offline/exports.md.
func FileExportsJSON(listener, request string) string {
	return jstr(offlineLists.FileExports(listener, request, true), nil)
}

// OfflineCollectionsJSON handles a local collection command. See
// internal/offline/README.md for the approval and polling protocol.
func OfflineCollectionsJSON(listener, request string) string {
	return jstr(offlineLists.Call(listener, request), nil)
}

// RecommendationsJSON takes the captured LibraryListener and a recommendation command.
// See internal/nativeflow/README.md. Call off the UI thread. The review handle is independent of playback.
func RecommendationsJSON(listener, request string) string {
	return jstr(flowSessions.Recommendations(accessFlow, listener, request), nil)
}

// FlowSessionJSON takes the captured LibraryListener and a Flow command.
// See internal/nativeflow/README.md. Call off the UI thread. Activate installs a
// queue and next appends to it. Neither operation starts audio.
func FlowSessionJSON(listener, request string) string {
	return jstr(flowRequest(listener, request), nil)
}

func Flow() string {
	return withClient(func(c *deezer.Client) (any, error) {
		ts, err := c.Flow()
		return map[string]any{"tracks": bridge.FromTracks(ts)}, err
	})
}

// TrackMixJSON returns a "song radio" mix seeded from a track (the seed kept as
// the first entry): {tracks:[...]} in the shared wire shape, mirroring Flow.
func TrackMixJSON(id string) string {
	return withClient(func(c *deezer.Client) (any, error) {
		ts, err := c.TrackMix(id)
		return map[string]any{"tracks": bridge.FromTracks(ts)}, err
	})
}

// ArtistMixJSON returns an "artist radio" mix seeded from an artist:
// {tracks:[...]} in the shared wire shape, mirroring Flow.
func ArtistMixJSON(id string) string {
	return withClient(func(c *deezer.Client) (any, error) {
		ts, err := c.ArtistMix(id)
		return map[string]any{"tracks": bridge.FromTracks(ts)}, err
	})
}
func ArtistTop(id string) string {
	return withClient(func(c *deezer.Client) (any, error) {
		ts, err := c.ArtistTop(id)
		return map[string]any{"tracks": bridge.FromTracks(ts)}, err
	})
}
func ArtistProfile(id string) string {
	return withClient(func(c *deezer.Client) (any, error) { return c.ArtistProfile(id) })
}
func Lyrics(id string) string {
	return withClient(func(c *deezer.Client) (any, error) { return c.Lyrics(id) })
}

// ResolveLink returns {"kind","id"} for a Deezer link, or {"error":"bad_host"},
// {"error":"not_found"}, or {"error":"unsupported"}. A short link is followed
// only while every hop stays on a Deezer host.
func ResolveLink(raw string) string {
	link, err := deezer.ResolveLink(context.Background(), raw)
	if err != nil {
		return jstr(nil, errors.New(deezer.LinkCode(err)))
	}
	return jstr(link, nil)
}

// LooksLikeLink reports whether raw is one Deezer link rather than a search.
func LooksLikeLink(raw string) bool { return deezer.LooksLikeLink(raw) }

// ShareURL is the public page for kind and id, or "" when it cannot be shared.
func ShareURL(kind, id string) string { return deezer.ShareURL(kind, id) }

// Search returns the first results of every type: {tracks,albums,artists,
// playlists,podcasts,next}. "next" says where SearchMore goes on, for each type
// with more: {"album":20}.
func Search(q string) string {
	return withClient(func(c *deezer.Client) (any, error) {
		r, err := c.SearchAll(q)
		if err != nil {
			return nil, err
		}
		return bridge.FromSearch(*r, c.UserID()), nil
	})
}
func Charts() string {
	c := curClient()
	if c == nil {
		return jstr(nil, fmt.Errorf("not logged in"))
	}
	ch, err := c.Charts("0")
	if err != nil {
		return jstr(nil, err)
	}
	return searchJSON(c.UserID(), ch.Tracks, ch.Albums, ch.Artists, ch.Playlists)
}

// Home aggregates the Home-screen sections (charts top tracks/albums + the
// user's playlists) in one call, mirroring corelib DZHomeJSON. Best-effort.
func Home() string {
	return withClient(func(c *deezer.Client) (any, error) {
		var tracks []deezer.Track
		var albums []deezer.Album
		if ch, err := c.Charts("0"); err == nil && ch != nil {
			tracks, albums = ch.Tracks, ch.Albums
		}
		ps, _ := c.Playlists()
		return map[string]any{
			"topTracks": bridge.FromTracks(tracks),
			"topAlbums": bridge.FromAlbums(albums),
			"playlists": bridge.FromPlaylistsFor(ps, c.UserID()),
		}, nil
	})
}

func searchJSON(userID string, tracks []deezer.Track, albums []deezer.Album, artists []deezer.ArtistInfo, playlists []deezer.Playlist) string {
	return jstr(map[string]any{
		"tracks": bridge.FromTracks(tracks), "albums": bridge.FromAlbums(albums),
		"artists": bridge.FromArtistInfos(artists), "playlists": bridge.FromPlaylistsFor(playlists, userID),
	}, nil)
}

// ---- podcasts ----

func SearchPodcasts(q string) string {
	return withClient(func(c *deezer.Client) (any, error) {
		ps, err := c.SearchPodcasts(q)
		return map[string]any{"podcasts": bridge.FromPodcasts(ps)}, err
	})
}
func PodcastEpisodes(id string) string {
	return withClient(func(c *deezer.Client) (any, error) {
		es, err := c.PodcastEpisodes(id)
		return map[string]any{"episodes": bridge.FromEpisodes(es)}, err
	})
}

// PlayEpisode resolves + plays a podcast episode (plain stream) with an unknown
// duration. Prefer PlayEpisodeMS when the caller knows the duration.
func PlayEpisode(id string) bool { return PlayEpisodeMS(id, 0) }

// PlayEpisodeMS resolves + plays a podcast episode (plain stream). Sets the
// episode as the current track immediately (id + duration, mirroring corelib
// DZPlayEpisode — the player never derives duration from the stream), then
// asynchronously enriches title / podcast name / artwork via REST /episode.
//
// It returns true when the episode started, or when something newer (another play,
// a Stop, a profile switch) took its place while it was resolving. It returns false,
// and leaves everything as it is, while a Connect device is connected.
func PlayEpisodeMS(id string, durationMS int64) bool {
	notePlayBase()
	return started(playEpisode(id, durationMS))
}

func fetchEpisodeMeta(c *deezer.Client, id string, gen uint64) {
	ep, err := c.EpisodeMeta(id)
	if err != nil || ep.ID == "" {
		return
	}
	setCurrentTrackAt(gen, ep.AsTrack())
}

// ---- library writes ----

func ok(err error) bool { return err == nil }

func AddFavorite(id string) bool {
	c := curClient()
	return c != nil && ok(c.AddFavoriteTrack(id))
}
func RemoveFavorite(id string) bool {
	c := curClient()
	return c != nil && ok(c.RemoveFavoriteTrack(id))
}
func AddToPlaylist(playlistID, trackID string) bool {
	c := curClient()
	return c != nil && ok(c.AddToPlaylist(playlistID, trackID))
}
func RemoveFromPlaylist(playlistID, trackID string) bool {
	c := curClient()
	return c != nil && ok(c.RemoveFromPlaylist(playlistID, trackID))
}
func CreatePlaylist(title string) string {
	return withClient(func(c *deezer.Client) (any, error) {
		id, err := c.CreatePlaylist(title, nil)
		return map[string]string{"id": id}, err
	})
}
func RenamePlaylist(id, title string) bool {
	c := curClient()
	return c != nil && ok(c.RenamePlaylist(id, title))
}
func DeletePlaylist(id string) bool {
	c := curClient()
	return c != nil && ok(c.DeletePlaylist(id))
}

// ---- playback ----

// PlayTrack results.
const (
	PlayFailed      = 0 // network, login, audio device or remote failure
	PlayStarted     = 1
	PlayUnavailable = 2 // Deezer can't serve this track at all
	// PlaySuperseded: the track did not start because something newer took its
	// place while it was resolving: another play, a Stop or a profile switch,
	// possibly from a remote controller. Not a failure, and nothing to retry.
	PlaySuperseded = 3
)

// Play resolves + plays a track. When routed to a Connect device, it plays there.
// Like PlayTrack, but true when the track started or was superseded.
func Play(trackID string, durationMS int64) bool {
	r := PlayTrack(trackID, durationMS)
	return r == PlayStarted || r == PlaySuperseded
}

// PlayTrack is Play reporting why a start failed: PlayUnavailable when the
// track itself can't be played for this account (pulled from the catalogue, no
// playable replacement, no preview), or is not kept on this device while nobody
// is logged in to fetch it (OfflineMode). The app skips such a track to the next
// one in its queue, like the web player; on PlayFailed it stops, since the next
// track would fail the same way. Of several calls under way the one made last
// wins, whichever resolves first; the others return PlaySuperseded.
func PlayTrack(trackID string, durationMS int64) int {
	notePlayBase()
	req := beginPlay()
	defer req.End()
	switch err := playTrack(req, trackID, durationMS); {
	case err == nil:
		return PlayStarted
	case errors.Is(err, playguard.ErrSuperseded):
		return PlaySuperseded
	case deezer.IsUnavailable(err):
		return PlayUnavailable
	default:
		return PlayFailed
	}
}

func fetchTrackMeta(c *deezer.Client, id string, gen uint64) {
	var t deezer.Track
	if c.LoggedIn() {
		t, _ = c.Track(id)
	}
	if t.ID == "" {
		// Without Deezer, a track kept offline still has the title and artist
		// recorded with it.
		t, _ = deezer.OfflineTrack(id, curMediaCache())
	}
	if t.ID != "" && t.Name != "" {
		setCurrentTrackAt(gen, t)
	}
}

// ---- downloads (premium-only, full track to disk) ----

// downloadSession returns the client and the context of its downloads as one: a
// sign-out between the two reads must not leave the old client with a new context.
// Both are nil when nobody is logged in.
func downloadSession() (*deezer.Client, context.Context) {
	mu.Lock()
	defer mu.Unlock()
	if client == nil {
		return nil, nil
	}
	return client, offlineLists.DownloadContext()
}

// stopped is err, or the reason ctx has ended: the network policy, or a sign-out or
// another listener ("context canceled", which an app does not report).
func stopped(ctx context.Context, err error) error {
	if err != nil && ctx.Err() != nil {
		return context.Cause(ctx)
	}
	return err
}

// DownloadTrack downloads trackID to a file in destDir and returns JSON
// {"path":"..."} on success or {"error":"..."} on failure. Pass "" for destDir
// to use the shared default folder (DownloadDir). Blocking — call it off the UI
// thread. Downloads are premium-only; a free account gets an error.
func DownloadTrack(trackID, destDir string) string {
	c, ctx := downloadSession()
	return downloadTrack(c, ctx, trackID, destDir)
}

func downloadTrack(c *deezer.Client, ctx context.Context, trackID, destDir string) string {
	if c == nil {
		return jstr(nil, fmt.Errorf("not logged in"))
	}
	if destDir == "" {
		destDir = config.LoadDownloadDir()
	}
	if ctx.Err() != nil {
		return jstr(offlineFailure(context.Cause(ctx)), nil)
	}
	client, err := c.DownloadClient(ctx)
	path := ""
	if err == nil {
		path, err = client.SaveTrack(ctx, trackID, destDir)
	}
	if err != nil && ctx.Err() != nil {
		return jstr(offlineFailure(context.Cause(ctx)), nil)
	}
	if err != nil {
		return jstr(nil, err)
	}
	return jstr(map[string]string{"path": path}, nil)
}

// batchSummary is the shared JSON summary for the batch downloaders:
// {"saved":N,"failed":N,"dir":"...","error":""}. error is "" on full success
// and carries the batch error message otherwise.
func batchSummary(saved []string, failed int, dir string, err error) map[string]any {
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	if saved == nil {
		saved = []string{} // "paths":[] rather than null
	}
	out := map[string]any{"saved": len(saved), "failed": failed, "dir": dir, "paths": saved, "error": msg}
	if errors.Is(err, errDownloadNetwork) {
		out["code"] = "network_policy"
	}
	return out
}

// DownloadAlbum downloads every track of albumID to the shared download folder
// (DownloadDir) and returns the batch summary
// {"saved":N,"failed":N,"dir":"...","paths":[...],"error":""}. Blocking and
// premium-only, the same gate + folder DownloadTrack uses — call it off the UI
// thread. On a partial download "failed" counts the per-track failures and
// "error" carries the batch message; a free account yields saved:0,failed:0
// with the premium error.
func DownloadAlbum(id string) string { return DownloadAlbumTo(id, "") }

// DownloadAlbumTo is DownloadAlbum into dir ("" = the shared download folder).
// The Android app passes a private staging folder and then publishes each of
// the returned "paths" to shared storage itself (MediaStore or the folder the
// user picked), since scoped storage doesn't let the engine write there.
func DownloadAlbumTo(id, dir string) string {
	c, ctx := downloadSession()
	return downloadCollection(c, ctx, "album", id, dir)
}

// DownloadPlaylist downloads every track of playlistID to the shared download
// folder and returns the same batch summary as DownloadAlbum.
func DownloadPlaylist(id string) string { return DownloadPlaylistTo(id, "") }

// DownloadPlaylistTo is DownloadPlaylist into dir ("" = the shared download
// folder); see DownloadAlbumTo.
func DownloadPlaylistTo(id, dir string) string {
	c, ctx := downloadSession()
	return downloadCollection(c, ctx, "playlist", id, dir)
}

func downloadCollection(c *deezer.Client, ctx context.Context, kind, id, dir string) string {
	return downloadBatch(c, ctx, dir, func(ctx context.Context, client *deezer.Client, dir string, opts deezer.DownloadOptions) ([]string, error) {
		if kind == "album" {
			return client.SaveAlbum(ctx, id, dir, opts)
		}
		return client.SavePlaylist(ctx, id, dir, opts)
	})
}

// downloadBatch runs one album/playlist download into dir ("" = the shared
// folder) and renders its batch summary.
func downloadBatch(c *deezer.Client, ctx context.Context, dir string, save func(context.Context, *deezer.Client, string, deezer.DownloadOptions) ([]string, error)) string {
	if c == nil {
		return jstr(nil, fmt.Errorf("not logged in"))
	}
	if dir == "" {
		dir = config.LoadDownloadDir()
	}
	var failed atomic.Int32 // Progress may run on the batch's worker goroutines
	opts := deezer.DownloadOptions{Progress: func(p deezer.DownloadProgress) {
		if p.Err != nil {
			failed.Add(1)
		}
	}}
	if ctx.Err() != nil {
		return jstr(batchSummary(nil, 0, dir, context.Cause(ctx)), nil)
	}
	client, err := c.DownloadClient(ctx)
	if err != nil {
		return jstr(batchSummary(nil, 0, dir, stopped(ctx, err)), nil)
	}
	saved, err := save(ctx, client, dir, opts)
	err = stopped(ctx, err)
	return jstr(batchSummary(saved, int(failed.Load()), dir, err), nil)
}

// DownloadDir returns the current download folder (env/config/default).
func DownloadDir() string { return config.LoadDownloadDir() }

// SetDownloadDir persists the download folder ("" resets to the default).
func SetDownloadDir(path string) bool { return ok(config.SaveDownloadDir(path)) }

// DownloadForOffline stores id's complete ciphertext and stream metadata in the
// media cache, so it plays later with zero network. Returns JSON status
// {"status":"cached"|"already_cached","key":"...","trackID":"..."} or
// {"error":"..."}; previews and unencrypted streams are refused. Call off the UI
// thread. Requires the cache enabled (MediaCacheMB>0). The track is pinned:
// later streams never evict it.
//
// The failures an app can act on also carry a stable "code" next to "error":
// "cache_off" (no cache attached), "busy" (the track is being stored right now,
// usually because it is playing), "too_large" (it can never fit the cache
// budget), "full" (the tracks already kept offline leave no room for it) and
// "not_cacheable" (preview, unencrypted or replaced track). Any other error
// (network, login) has the message alone.
func DownloadForOffline(id string) string {
	c, ctx := downloadSession()
	return downloadForOffline(c, curMediaCache(), ctx, id)
}

func downloadForOffline(c *deezer.Client, mc *mediacache.Cache, ctx context.Context, id string) string {
	if c == nil {
		return jstr(nil, fmt.Errorf("not logged in"))
	}
	if mc == nil {
		// Not recorded as the last cache error: it would hide the reason the
		// cache is off, when there is one.
		return jstr(offlineFailure(errCacheOff), nil)
	}
	key, fetched, err := c.CacheTrackContext(ctx, id, mc)
	if err != nil && ctx.Err() != nil && offlineCode(err) == "" {
		return jstr(offlineFailure(context.Cause(ctx)), nil)
	}
	if err != nil {
		odlog.Warn("offline download of %s: %v", id, err)
		noteCacheError(err)
		return jstr(offlineFailure(err), nil)
	}
	status := "already_cached"
	if fetched {
		status = "cached"
	}
	return jstr(map[string]any{"status": status, "key": key, "trackID": id}, nil)
}

// MediaCacheMB returns the on-disk raw-stream cache budget in megabytes
// (media.json; 0 = cache disabled, the default).
func MediaCacheMB() int { return config.LoadMedia().MediaCacheMB }

// SetMediaCacheMB saves the raw-stream cache budget in megabytes (0 or a negative
// value switches the cache off) and applies it at once: the next track played or
// preloaded uses it. Shrinking deletes the least recently used streamed tracks,
// never those kept with DownloadForOffline; switching off deletes nothing (see
// ClearMediaCache). Returns false when it could not be saved. A cache that was
// saved but could not be opened shows in CacheJSON as attachedMB 0 with a
// lastError.
func SetMediaCacheMB(mb int) bool { return ok(setMediaCacheMB(mb)) }

// IsPreview reports whether the current track is Deezer's 30-second preview (the
// free-account fallback) rather than the full stream.
func IsPreview() bool {
	if p := curPlayer(); p != nil {
		return p.IsPreview()
	}
	return false
}

// SetAdsDisabled turns Deezer Free's play-reporting/ads off/on and persists it.
// FREE accounts only: reporting plays (log.listen) credits artists and drives the
// ad schedule; disabling it is ad-free but stops reporting — the user's
// at-own-risk choice. Paid accounts are unaffected.
func SetAdsDisabled(disabled bool) bool {
	if c := curClient(); c != nil {
		c.SetAdsDisabled(disabled)
	}
	return ok(config.SaveAdsDisabled(disabled))
}

// AdsDisabled reports whether the free-tier ads/play-reporting opt-out is on.
func AdsDisabled() bool {
	if c := curClient(); c != nil {
		return c.AdsDisabled()
	}
	return config.LoadAdsDisabled()
}

func Pause() {
	if rc := routedRemote(); rc != nil {
		if remoteSnapshot().State == "playing" {
			if st, err := rc.PlayPause(); err == nil {
				setRemoteState(rc, st)
			}
		}
		return
	}
	withPlayerNotify(func(p *audio.Player) { p.Pause() })
}
func Resume() {
	if rc := routedRemote(); rc != nil {
		if remoteSnapshot().State == "paused" {
			if st, err := rc.PlayPause(); err == nil {
				setRemoteState(rc, st)
			}
		}
		return
	}
	withPlayerNotify(func(p *audio.Player) { p.Resume() })
}
func TogglePause() {
	if rc := routedRemote(); rc != nil {
		if st, err := rc.PlayPause(); err == nil {
			setRemoteState(rc, st)
		}
		return
	}
	withPlayerNotify(func(p *audio.Player) { p.TogglePause() })
}
func Stop() {
	if rc := routedRemote(); rc != nil {
		if st, err := rc.Stop(); err == nil {
			setRemoteState(rc, st)
		}
		return
	}
	stopPlayback()
}

// SetOutputSuspended suspends (true) or resumes (false) the local OS audio
// device without touching playback state — for audio-focus/route handling on
// mobile. Local-only: it never routes to a Connect device.
func SetOutputSuspended(on bool) {
	if p := curPlayer(); p != nil {
		_ = p.SetOutputSuspended(on)
	}
}
func Seek(ms int64) {
	if rc := routedRemote(); rc != nil {
		if st, err := rc.SeekMS(ms); err == nil {
			setRemoteState(rc, st)
		}
		return
	}
	withPlayerNotify(func(p *audio.Player) { p.SeekMS(ms) })
}
func SetVolume(v float64) {
	if rc := routedRemote(); rc != nil {
		if st, err := rc.SetVolume(v); err == nil {
			setRemoteState(rc, st)
		}
		return
	}
	withPlayerNotify(func(p *audio.Player) { p.SetVolume(v) })
}
func Volume() float64 {
	if routedRemote() != nil {
		return remoteSnapshot().Volume
	}
	if p := curPlayer(); p != nil {
		return p.Volume()
	}
	return 1
}
func State() int {
	if routedRemote() != nil {
		return remoteStateInt(remoteSnapshot().State)
	}
	if p := curPlayer(); p != nil {
		return int(p.State())
	}
	return 0
}
func PositionMS() int64 {
	if routedRemote() != nil {
		return remoteSnapshot().PositionMS
	}
	if p := curPlayer(); p != nil {
		return p.PositionMS()
	}
	return 0
}
func DurationMS() int64 {
	if routedRemote() != nil {
		return remoteSnapshot().DurationMS
	}
	if p := curPlayer(); p != nil {
		return p.DurationMS()
	}
	return 0
}
func Format() string {
	if routedRemote() != nil {
		return deezer.FormatLabel(remoteSnapshot().Format)
	}
	if p := curPlayer(); p != nil {
		return deezer.FormatLabel(p.Format())
	}
	return ""
}
func FinishedCount() int {
	mu.Lock()
	defer mu.Unlock()
	return finished
}

// PlayFinishedBase is FinishedCount as it stood when the last PlayTrack, Play or
// PlayEpisode handed its track to the player. An app that advances its queue on
// FinishedCount takes this as its baseline once such a call reports a start,
// not FinishedCount read at that moment: a track that ends at once (its cached
// audio is gone and there is no network) is counted before the call returns to
// the app, and a baseline read afterwards would swallow that step and leave the
// queue stopped on it. A finish of the previous track while the new one was
// being resolved is at or below this value, so it still isn't taken for the new
// track's.
func PlayFinishedBase() int {
	mu.Lock()
	defer mu.Unlock()
	return playBase
}

// notePlayBase records the finished counter for PlayFinishedBase. Call it when a
// play is asked for, and again right before the player takes the new track.
func notePlayBase() {
	mu.Lock()
	playBase = finished
	mu.Unlock()
}

// NowPlaying returns the track actually playing (remote when routed, else local).
func NowPlaying() string {
	if routedRemote() != nil {
		if t := remoteSnapshot().Track; t != nil {
			return jstr(bridge.Track{
				ID: t.ID, Name: t.Title, ArtistLine: t.Artist, ArtistID: t.ArtistID,
				AlbumName: t.Album, Explicit: t.Explicit, DurationMS: t.DurationMS,
				ArtworkURL: t.ArtworkURL,
			}, nil)
		}
		return jstr(map[string]any{}, nil)
	}
	if cur := currentTrack(); cur.ID != "" {
		return jstr(bridge.FromTrack(cur), nil)
	}
	return jstr(map[string]any{}, nil)
}

// ---- engine queue sync (app queue -> engine) ----

// SetQueueJSON replaces the engine-side playback queue with the app's queue so
// remote controllers see it on /status and /next + /prev walk it. js is a JSON
// array of tracks in the same wire shape every list call returns
// ({id,name,durationMs,artistLine,artistId,artists,albumName,artworkUrl,
// explicit}); only id is required, but durationMs should be set so controllers'
// end-of-track detection works. The cursor resets to 0 — follow with
// SetQueueIndex to point it at the playing row. Pass "[]" to clear. Apps that
// never call this keep today's behavior exactly (app-owned queue via
// FinishedCount). Returns an error on a parse failure.
func SetQueueJSON(js string) error {
	ts, err := queueTracksFromJSON(js)
	if err != nil {
		return err
	}
	// The armed preload is judged by SetQueueIndex, once the cursor is right again;
	// only an emptied queue, where nothing comes next, drops it here.
	guard.ChangeNext(func() {
		queueMu.Lock()
		flowSessions.EndQueue()
		engineQ.Set(ts, 0)
		queueMu.Unlock()
		if len(ts) == 0 {
			dropPreload()
		}
	})
	notifyControlState()
	return nil
}

// SetQueueIndex aligns the engine queue's cursor to i (clamped; no-op when the
// queue is empty). Call it whenever the app changes the playing row so the
// engine queue tracks what is audible. It uses AlignIndex, not SetIndex, so
// this pure synchronisation records no navigation history (a synthetic entry
// would make a later remote Prev jump to a never-played track). Genuine remote
// jumps go through engineQueueSelect (SetIndex), which does record history.
func SetQueueIndex(i int) {
	guard.ChangeNext(func() {
		queueMu.Lock()
		engineQ.AlignIndex(i)
		queueMu.Unlock()
		dropWrongPreload()
	})
	notifyControlState()
}

// QueueIndex returns the queue cursor (-1 when empty/unsynced), so the app can
// resync after an engine-driven advance. While a Connect device is routed it is
// the first row of that device's queue whose id matches the current track.
func QueueIndex() int {
	_, index, _ := engineQueueSnapshot()
	return index
}

// QueueVersion returns a counter bumped on every queue CONTENT change
// (SetQueueJSON, remote /queue/add|remove|move, /play/album, /play/mix/{track,artist}) —
// cursor moves don't bump it. While routed, the counter is the remote one.
func QueueVersion() int64 {
	_, _, version := engineQueueSnapshot()
	return int64(version)
}

// QueueJSON returns the queue as {"version":N,"index":I,"tracks":[..]}
// (tracks in the shared wire shape). While a Connect device is routed, the
// tracks are that device's queue.
func QueueJSON() string {
	ts, idx, ver := engineQueueSnapshot()
	return jstr(map[string]any{
		"version": ver,
		"index":   idx,
		"tracks":  bridge.FromTracks(ts),
	}, nil)
}

// engineQueueSnapshot returns the queue the app should display. While routed
// that is the connected device's queue; otherwise the local engine queue.
func engineQueueSnapshot() (ts []deezer.Track, index int, version uint64) {
	if ts, index, version, ok := routedQueueSnapshot(); ok {
		return ts, index, version
	}
	queueMu.Lock()
	defer queueMu.Unlock()
	return append([]deezer.Track(nil), engineQ.Tracks()...), engineQ.Index(), engineQ.Version()
}

// ---- Phase 4 queue-edit exports (for native Android/iOS queue screens) ----

// QueueRemove removes the track at index from the engine queue (if valid and
// not the playing row). While a Connect device is routed the edit is forwarded
// to that device. The signature stays void so existing binds keep compiling;
// a refused edit leaves the row, and the next QueueJSON shows it.
func QueueRemove(index int) {
	_ = engineQueueRemove(listenerStays(), index)
}

// QueueMove reorders the engine queue (from -> to). Cursor/history follow.
// While routed the edit is forwarded. from==to is a success; an out-of-range
// index is refused and the snapshot is unchanged.
func QueueMove(from, to int) {
	_ = engineQueueMove(listenerStays(), from, to)
}

// QueueInsertNext inserts the track described by trackJSON (wire shape, same
// as SetQueueJSON payload; accepts either a single object or a 1-element array)
// immediately after the current row (or at start if empty). Bumps version.
func QueueInsertNext(trackJSON string) {
	t, err := queueTrackFromJSON(trackJSON)
	if err != nil || t.ID == "" {
		return
	}
	_ = engineQueueInsertNext([]deezer.Track{t})
}

// engineQueueInsertNext splices ts right after the current track. While a
// Connect device is routed, each id is inserted on that device and the last
// accepted status replaces the snapshot the app reads. An empty payload, or a
// routed insert that lands nothing, returns an error. QueueInsertNext keeps
// its void signature and ignores that error.
func engineQueueInsertNext(ts []deezer.Track) error {
	if len(ts) == 0 {
		return fmt.Errorf("empty insert")
	}
	if rc := routedRemote(); rc != nil {
		var last control.State
		applied := false
		var failed error
		for _, t := range ts {
			if t.ID == "" {
				continue
			}
			st, err := rc.QueueAdd(t.ID, true)
			if err != nil {
				failed = err
				break
			}
			last = st
			applied = true
		}
		if applied {
			setRemoteState(rc, last)
			return nil
		}
		if failed == nil {
			failed = fmt.Errorf("empty insert")
		}
		return failed
	}
	queueMu.Lock()
	engineQ.InsertAfterCurrent(ts...)
	queueMu.Unlock()
	clearEnginePreload()
	notifyControlState()
	return nil
}

// queueTrackFromJSON is QueueInsertNext's parser: accepts the wire JSON for
// either a single track object or an array (takes first); reuses the SetQueue
// conversion so artist fallbacks etc work.
func queueTrackFromJSON(js string) (deezer.Track, error) {
	if ts, err := queueTracksFromJSON(js); err == nil && len(ts) > 0 {
		return ts[0], nil
	}
	var w bridge.Track
	if err := json.Unmarshal([]byte(js), &w); err != nil {
		return deezer.Track{}, err
	}
	if w.ID == "" {
		return deezer.Track{}, fmt.Errorf("track JSON has no id")
	}
	return bridge.ToTrack(w), nil
}

// queueTracksFromJSON decodes an app queue payload: a JSON array of tracks in
// the same wire shape every list/browse call returns (bridge.Track). Only "id"
// is required. Entries without an id are dropped; "" and "null" decode to an
// empty queue (clear).
func queueTracksFromJSON(js string) ([]deezer.Track, error) {
	if js == "" {
		return nil, nil
	}
	var wire []bridge.Track
	if err := json.Unmarshal([]byte(js), &wire); err != nil {
		return nil, err
	}
	ts := make([]deezer.Track, 0, len(wire))
	for _, w := range wire {
		if w.ID == "" {
			continue
		}
		ts = append(ts, bridge.ToTrack(w))
	}
	return ts, nil
}

// advanceNowPlayingOnGaplessPromote is the queue + now-playing bookkeeping for
// a gapless promote, split out so tests can drive it without a live audio
// device. When the synced queue owned the finished track, the cursor walks
// forward with the audio. When the queue is unsynced/empty or misaligned (the
// shipped apps preload without calling SetQueueJSON), the promoted stream can
// only be the armed preload — the player's next source is set solely by
// Preload, which stashes its identity — so now-playing moves onto the stash.
// Otherwise NowPlaying/status would stay on the finished track, whose NEXT
// finish would re-record it in history while the promoted track never gets
// recorded. The outgoing listen itself was already recorded by
// noteTrackFinished (it runs before this in the onFinish callback).
func advanceNowPlayingOnGaplessPromote() {
	cur := currentTrack()
	// The player just consumed its armed preload: take the stashed identity so a
	// later finish can't reuse it.
	promoted, armed := takePreloadedTrack()
	queueMu.Lock()
	qcur, ok := engineQ.Current()
	owned := ok && qcur.ID != "" && qcur.ID == cur.ID
	var next deezer.Track
	if owned {
		// The promoted track is the queue's linear next, unless the queue changed
		// at the very moment of the swap. Follow what is audible either way.
		if armed {
			owned = engineQ.AdvanceTo(promoted.ID)
		} else {
			owned = engineQ.AdvanceLinear()
		}
		next, _ = engineQ.Current()
	}
	queueMu.Unlock()
	if owned {
		if next.ID != "" {
			if next.Kind == "episode" {
				setCurrentEpisode(next)
			} else {
				setCurrentTrack(next)
			}
		}
		return
	}
	if armed {
		gen := setCurrentTrack(promoted)
		if c := curClient(); c != nil {
			go fetchTrackMeta(c, promoted.ID, gen) // enrich id+duration, like Play
		}
	}
}

// engineSetRepeat / engineSetShuffle persist the repeat/shuffle choice on the
// engine queue so /status reports the real values (previously hard-coded to
// off/false) and the engine queue honors them when it advances.
func engineSetRepeat(mode string) {
	r := queue.RepeatOff
	switch mode {
	case "all":
		r = queue.RepeatAll
	case "one":
		r = queue.RepeatOne
	}
	queueMu.Lock()
	engineQ.SetRepeat(r)
	queueMu.Unlock()
	// The upcoming track changed (repeat-one replays the CURRENT track): a
	// preload armed for the old linear next must not gapless-promote.
	clearEnginePreload()
	notifyControlState()
}

func engineSetShuffle(on bool) {
	queueMu.Lock()
	engineQ.SetShuffle(on)
	queueMu.Unlock()
	// The upcoming track changed (re-shuffled order): a preload armed for the
	// old linear next must not gapless-promote.
	clearEnginePreload()
	notifyControlState()
}

// engineCycleRepeat advances repeat off->all->one->off on the engine queue,
// applying the same side effects as engineSetRepeat. Repeat is NOT forwarded to
// a routed remote (B2): the controller keeps repeat local so the host's single-
// track queue (we send it one track at a time) never loops the current track.
func engineCycleRepeat() {
	queueMu.Lock()
	engineQ.CycleRepeat()
	queueMu.Unlock()
	// Repeat-one now replays the CURRENT track and a cleared cycle changes the
	// upcoming one: a preload armed for the old linear next must not promote.
	clearEnginePreload()
	notifyControlState()
}

// engineToggleShuffle flips the engine queue's shuffle flag (applying
// engineSetShuffle's side effects) and forwards the resulting value to a routed
// remote. Unlike repeat, shuffle still forwards (B2): the remote's next-track
// selection honors it.
func engineToggleShuffle() {
	queueMu.Lock()
	on := engineQ.ToggleShuffle()
	queueMu.Unlock()
	clearEnginePreload()
	notifyControlState()
	if rc := routedRemote(); rc != nil {
		if st, err := rc.SetShuffle(on); err == nil {
			setRemoteState(rc, st)
		}
	}
}

// ---- network helper (cover art) ----

// Fetch downloads raw bytes (e.g. cover art) over http(s). It returns nil on any
// error, including a body over 8 MiB.
func Fetch(url string) []byte {
	b, err := fetch.Bytes(context.Background(), url, fetch.MaxImage)
	if err != nil {
		return nil
	}
	return b
}

// ---- engine-hosted services (control API + discovery) ----

// lifecycleMu makes each change of who is logged in, and of the servers that go with
// it, one step: the end of Init, Logout, the end of a profile switch, and turning the
// Connect host or the phone remote on or off. Otherwise a server that is still
// starting is published after the Logout that should have closed it. It comes before
// every other lock, guard included. Never hold it during a login, which can take as
// long as the network does, or send a request with it: switchProfile takes it with the
// client's login lock held.
var lifecycleMu sync.Mutex

// logouts counts the Logout calls, so that a login under way since before one of them
// can tell that it is no longer wanted.
var logouts atomic.Uint64

var (
	servicesUp bool

	hosts         controlhost.Manager
	ctrlSrv       *control.Server
	ctrlCfg       control.Config // config ctrlSrv was created with (for account-switch rebuilds)
	ctrlSrvClient *deezer.Client // client snapshotted into ctrlSrv by control.New
	phoneClient   *deezer.Client
	lanClient     *deezer.Client
	dynamicLAN    bool
	hostAdv       *discovery.Responder // mDNS advertiser while Connect host is enabled
	clientID      = runtime.GOOS       // "android"
	deviceLabel   = "OpenDeezer (Android)"
)

// engineEQ bridges the control API's /eq endpoint to the engine player.
func engineEQ() *control.EQ {
	return control.PlayerEQ(func() control.EQController {
		if p := curPlayer(); p != nil {
			return p
		}
		return nil
	}, audio.EQPresetNames)
}

var listening scrobble.Native

func listeningSample() (lastfm.Play, discord.State) {
	p := curPlayer()
	t, kind := currentTrackSnapshot()
	if p == nil || kind == history.KindEpisode || routedRemote() != nil {
		return lastfm.Play{}, discord.State{}
	}
	return lastfm.PlayOf(t, p.State() == audio.Playing, p.PositionMS(), p.IsPreview()), discord.State{}
}

// ConnectListenBrainz stores an explicitly supplied user token and opts in
// this profile. Existing secrets are never returned to the calling app.
func ConnectListenBrainz(token string) bool { return listening.ConnectListenBrainz(token) }

// ListeningSetting returns 0/1 or -1 when a provider lacks credentials.
// Options are 0 private mode, 1 Last.fm, 2 ListenBrainz.
func ListeningSetting(option int) int              { return listening.Setting(option) }
func SetListeningSetting(option int, on bool) bool { return listening.Set(option, on) }

// Called with lifecycleMu held. Logout allows the next login to restart.
func startServices(c *deezer.Client) {
	if servicesUp {
		return
	}
	servicesUp = true
	cfg := config.LoadControl()
	if !cfg.Enabled {
		return
	}
	ccfg := control.Config{Addr: cfg.Addr, Token: cfg.Token, SameAccountOnly: cfg.SameAccount, RequirePairing: cfg.RequirePairing}
	startControlServer(ccfg, c, !config.IsLoopbackAddr(cfg.Addr))
}

// startControlServer builds a control server for ccfg, starts it, and ONLY on a
// successful Start publishes it (and, when advertise is set, a retained mDNS
// advertiser) to the shared globals under mu. On a bind failure nothing is
// published — ctrlSrv stays whatever it was (nil at first start), so a dead
// listener is never handed out as live (B11). The discovery.Responder is kept in
// hostAdv so it can be closed on logout / rebuild instead of leaking (B10).
// Returns the started server, or nil on failure.
func startControlServer(ccfg control.Config, c *deezer.Client, advertise bool) *control.Server {
	s := control.New(ccfg, engineState, engineAccount, engineCommands(), c)
	s.SetVersion(Version)
	s.SetClientInfo(clientID, deviceLabel)
	s.SetEQ(engineEQ())
	if err := hosts.StartControl(s); err != nil {
		odlog.Warn("control api: %v", err)
		return nil // do NOT publish a server with no listener (B11)
	}
	var adv *discovery.Responder
	if advertise {
		if _, port, e := net.SplitHostPort(s.Addr()); e == nil {
			if p, e2 := strconv.Atoi(port); e2 == nil {
				adv, _ = discovery.Advertise(advertInfo, p)
			}
		}
	}
	mu.Lock()
	ctrlSrv, ctrlCfg, ctrlSrvClient = s, ccfg, c
	if adv != nil {
		if hostAdv != nil {
			hostAdv.Close() // replace a stale advertiser rather than leak it (B10)
		}
		hostAdv = adv
	}
	mu.Unlock()
	return s
}

// refreshControlServer rebuilds the control server around the current client
// after a re-login: control.New snapshots the *deezer.Client for the browse
// endpoints (/playlists, /search), so without this an account switch keeps
// serving the previous account's library on its stale session. Pairing
// sessions are dropped deliberately — a phone paired under the old account
// must re-pair. No-op when there is no server or it already holds c. Call it with
// lifecycleMu held.
func refreshControlServer(c *deezer.Client) {

	if phone := hosts.Server(controlhost.WebRemote); phone != nil && phoneClient != c {
		hosts.StopPhone()
		phoneClient = nil
	}
	if dynamicLAN && lanClient != c {
		stopConnectHost()
		enableConnectHost()
	}
	mu.Lock()
	srv, cfg := ctrlSrv, ctrlCfg
	stale := srv != nil && ctrlSrvClient != c
	mu.Unlock()
	if !stale {
		return
	}
	cfg.Addr = srv.Addr() // keep the actual bound host:port (cfg may have said :0)
	if config.IsLoopbackAddr(cfg.Addr) {
		hosts.Stop(controlhost.Loopback)
	} else {
		hosts.Stop(controlhost.LAN)
	}
	s := control.New(cfg, engineState, engineAccount, engineCommands(), c)
	s.SetVersion(Version)
	s.SetClientInfo(clientID, deviceLabel)
	s.SetEQ(engineEQ())
	if err := hosts.StartControl(s); err != nil {
		odlog.Warn("control api restart: %v", err)
		mu.Lock()
		if ctrlSrv == srv {
			ctrlSrv, ctrlSrvClient, ctrlCfg = nil, nil, control.Config{}
		}
		mu.Unlock()
		if !config.IsLoopbackAddr(cfg.Addr) {
			stopConnectHost()
		}
		return
	}

	mu.Lock()
	ctrlSrv, ctrlSrvClient = s, c
	mu.Unlock()
}

func advertInfo() discovery.Info {
	return discovery.Info{Name: engineAccount().Name, Client: clientID, Version: Version}
}
func engineAccount() control.Account {
	c := curClient()
	if c == nil {
		return control.Account{}
	}
	a := c.Account()
	return control.Account{UserID: a.UserID, Name: a.Name, Offer: a.Offer}
}
func engineState() control.State {
	st := control.State{State: "stopped"}
	// Queue + repeat + shuffle come from the engine queue, so /status reports
	// the real values once the app has synced them (SetQueueJSON / SetRepeat /
	// SetShuffle). An app that never syncs keeps the old wire shape: no queue,
	// repeat "off", shuffle false.
	queueMu.Lock()
	st.Repeat = engineQ.Repeat().String()
	st.Shuffle = engineQ.Shuffle()
	if ts := engineQ.Tracks(); len(ts) > 0 {
		qt := make([]control.Track, len(ts))
		for i, t := range ts {
			qt[i] = toControlTrack(t)
		}
		st.Queue = qt
	}
	queueMu.Unlock()
	p := curPlayer()
	if p == nil {
		return st
	}
	st.PositionMS, st.DurationMS = p.PositionMS(), p.DurationMS()
	st.Volume, st.Format = p.Volume(), p.Format()
	st.SleepActive, st.SleepEndOfTrack = p.SleepActive(), p.SleepEndOfTrack()
	st.SleepRemainingMS = p.SleepRemainingMS()
	if v := p.Speed(); v != 1 {
		st.Speed = v
	}
	switch p.State() {
	case audio.Playing:
		st.State = "playing"
	case audio.Paused:
		st.State = "paused"
	case audio.Loading:
		st.State = "loading"
	default:
		st.State = "stopped"
	}
	if cur := currentTrack(); cur.ID != "" {
		ct := toControlTrack(cur)
		st.Track = &ct
	}
	return st
}

// toControlTrack converts a Deezer track to the control API wire shape.
func toControlTrack(t deezer.Track) control.Track {
	ct := control.Track{
		ID: t.ID, Title: t.Name, Artist: t.ArtistLine(),
		Album: t.AlbumName, Explicit: t.Explicit, DurationMS: t.DurationMS,
		ArtworkURL: t.ArtworkURL,
	}
	if len(t.Artists) > 0 {
		ct.ArtistID = t.Artists[0].ID
	}
	return ct
}

// engineLoadAndPlay replaces the engine queue with ts (cursor at start) and
// plays the current track. The app detects a remotely loaded queue via
// QueueVersion/QueueJSON and resyncs its own list; natural-finish advance
// stays app-driven (FinishedCount), unchanged. The queue stays as it is when
// something newer than req has taken over.
func engineLoadAndPlay(req *playguard.Play, c *deezer.Client, p *audio.Player, ts []deezer.Track, start int) error {
	var t deezer.Track
	var ok bool
	if err := req.Do(func() {
		queueMu.Lock()
		flowSessions.EndQueue()
		engineQ.Set(ts, start)
		t, ok = engineQ.Current()
		queueMu.Unlock()
	}); err != nil {
		return err
	}
	notifyControlState() // queue replaced even if the play below fails
	if !ok {
		return errors.New("nothing to play")
	}
	_, err := engineStart(c, p, t, req)
	return err
}

// engineNext / enginePrev back the control API's /next + /prev. When routed to
// a Connect device they forward to it; otherwise they move the synced engine
// queue (no-op while it is empty) and play the new current track locally. The
// app can resync its own cursor afterwards via QueueIndex.
func engineNext() { engineNextIf(always) }

func engineNextIf(stays func() bool) {
	if rc := routedRemote(); rc != nil {
		if st, err := rc.Next(); err == nil {
			setRemoteState(rc, st)
		}
		return
	}
	var t deezer.Track
	req := beginPlayAt(func() bool {
		if !stays() {
			return false
		}
		queueMu.Lock()
		defer queueMu.Unlock()
		if !engineQ.Next() {
			return false
		}
		var ok bool
		t, ok = engineQ.Current()
		return ok
	})
	if req == nil {
		return
	}
	defer req.End()
	if c, p := curClient(), curPlayer(); c != nil && p != nil {
		_, _ = engineStart(c, p, t, req)
	}
}

func enginePrev() { enginePrevIf(always) }

func enginePrevIf(stays func() bool) {
	if rc := routedRemote(); rc != nil {
		if st, err := rc.Prev(); err == nil {
			setRemoteState(rc, st)
		}
		return
	}
	var t deezer.Track
	req := beginPlayAt(func() bool {
		if !stays() {
			return false
		}
		queueMu.Lock()
		defer queueMu.Unlock()
		if !engineQ.Prev() {
			return false
		}
		var ok bool
		t, ok = engineQ.Current()
		return ok
	})
	if req == nil {
		return
	}
	defer req.End()
	if c, p := curClient(), curPlayer(); c != nil && p != nil {
		_, _ = engineStart(c, p, t, req)
	}
}

func engineCommands() control.Commands {
	cmds := engineCommandsWhile(always)
	cmds.ForListener = func() control.Commands { return engineCommandsWhile(listenerStays()) }
	return cmds
}

// engineCommandsWhile returns the commands of the control API, which change nothing once
// stays reports that somebody else listens. What changes the queue or starts a song runs
// it in one step with the change (see listenerStays).
func engineCommandsWhile(stays func() bool) control.Commands {
	when := func(fn func()) func() {
		return func() {
			if stays() {
				fn()
			}
		}
	}
	player := func(fn func(*audio.Player)) { when(func() { withPlayerNotify(fn) })() }
	return control.Commands{
		Sender:    func(ip string) { when(func() { releaseSender(ip) })() },
		PlayPause: func() { player(func(p *audio.Player) { p.TogglePause() }) },
		Next:      func() { engineNextIf(stays) },
		Prev:      func() { enginePrevIf(stays) },
		// Both the cycle/toggle (legacy, no param) and set (explicit mode/on) verbs
		// are wired so /repeat and /shuffle work either way. Repeat derives from the
		// engine queue and is never forwarded to a routed remote (B2); shuffle
		// forwards.
		CycleRepeat:   when(engineCycleRepeat),
		ToggleShuffle: when(engineToggleShuffle),
		SetRepeat:     func(mode string) { when(func() { engineSetRepeat(mode) })() },
		SetShuffle: func(on bool) {
			if !stays() {
				return
			}
			engineSetShuffle(on)
			if rc := routedRemote(); rc != nil {
				if st, err := rc.SetShuffle(on); err == nil {
					setRemoteState(rc, st)
				}
			}
		},
		Stop:          func() { stopPlaybackIf(stays) },
		Restart:       func() { player(func(p *audio.Player) { p.SeekMS(0) }) },
		Seek:          func(ms int64) { player(func(p *audio.Player) { p.SeekMS(ms) }) },
		SetVolume:     func(v float64) { player(func(p *audio.Player) { p.SetVolume(v) }) },
		StartTrack:    func(id string) error { return enginePlayTrack(stays, id) },
		StartPlaylist: func(id string) error { return enginePlayPlaylist(stays, id) },
		// Phase 4 Connect v2: SetQueue lets a remote controller atomically
		// replace the host queue (and point the cursor). We parse the app's
		// wire JSON and Set on engineQ (mirrors SetQueueJSON but honors the
		// index the host supplied).
		SetQueue: func(tracksJSON string, index int) error {
			changed := false
			ts, err := queueTracksFromJSON(tracksJSON)
			if err != nil {
				return err
			}
			guard.ChangeNextIf(func() bool {
				if !stays() {
					return false
				}
				queueMu.Lock()
				flowSessions.EndQueue()
				engineQ.Set(ts, index)
				queueMu.Unlock()
				queuesReplaced.Add(1)
				dropPreload() // upcoming track may have changed
				changed = true
				return true
			})
			if !changed {
				return errOtherListener
			}
			notifyControlState()
			return nil
		},
		QueueAdd:      func(id string, next bool) error { return engineQueueAdd(stays, id, next) },
		QueueJump:     func(index int) error { return engineQueueJump(stays, index) },
		QueueRemove:   func(index int) error { return engineQueueRemove(stays, index) },
		QueueMove:     func(from, to int) error { return engineQueueMove(stays, from, to) },
		PlayAlbum:     func(id string) error { return enginePlayAlbum(stays, id) },
		PlayMixTrack:  func(id string) error { return enginePlayMixTrack(stays, id) },
		PlayMixArtist: func(id string) error { return enginePlayMixArtist(stays, id) },
		HistoryRecent: engineHistoryRecent,
		SetSleepTimer: func(minutes int, eot bool) {
			player(func(p *audio.Player) {
				p.SetSleepTimer(time.Duration(minutes)*time.Minute, eot)
			})
		},
		CancelSleepTimer: func() { player(func(p *audio.Player) { p.CancelSleepTimer() }) },
	}
}

// ---- extended control commands: queue edits, album/mix play, history ----
//
// These back the control API's /queue/{add,jump,remove,move}, /play/album,
// /play/mix/{track,artist} and /history/recent endpoints. Like Next/Prev they
// forward to the routed Connect
// device when one is selected (this instance is then a controller, so queue
// edits belong to the remote's queue); HistoryRecent stays local — the
// listening history never leaves the machine that did the listening.

// engineQueueInsert is the pure queue mutation behind QueueAdd: insert t right
// after the current track (next=true) or append it to the end. A preloaded
// next stream is discarded — the upcoming track may have changed.
func engineQueueInsert(t deezer.Track, next bool) {
	engineQueueInsertIf(always, t, next)
}

// engineQueueInsertIf is engineQueueInsert in one step with the check of still. It
// reports whether t was inserted.
func engineQueueInsertIf(still func() bool, t deezer.Track, next bool) (inserted bool) {
	guard.ChangeNextIf(func() bool {
		if !still() {
			return false
		}
		queueMu.Lock()
		if next {
			engineQ.InsertAfterCurrent(t)
		} else {
			engineQ.Append(t)
		}
		queueMu.Unlock()
		dropPreload()
		inserted = true
		return true
	})
	if inserted {
		notifyControlState()
	}
	return inserted
}

// engineQueueAdd backs POST /queue/add: resolve full track metadata (so
// /status shows title/artist/duration, and end-of-track detection works), then
// insert or append it.
func engineQueueAdd(stays func() bool, id string, next bool) error {
	if rc := routedRemote(); rc != nil {
		st, err := rc.QueueAdd(id, next)
		if err == nil {
			setRemoteState(rc, st)
		}
		return err
	}
	c := curClient()
	if c == nil {
		return fmt.Errorf("not logged in")
	}
	t, err := c.Track(id)
	if err != nil {
		return err
	}
	if t.ID == "" {
		return fmt.Errorf("track %s not found", id)
	}
	// Whoever asked may have left during the lookup: the queue is the next listener's.
	if !engineQueueInsertIf(stays, t, next) {
		return errOtherListener
	}
	return nil
}

// engineQueueSelect is the pure cursor move behind QueueJump: validate index,
// move the cursor (recording history so Prev retraces) and return the now-
// current track.
func engineQueueSelect(index int) (deezer.Track, error) {
	queueMu.Lock()
	defer queueMu.Unlock()
	if index < 0 || index >= engineQ.Len() {
		return deezer.Track{}, fmt.Errorf("index %d out of range (queue has %d tracks)", index, engineQ.Len())
	}
	engineQ.SetIndex(index)
	t, _ := engineQ.Current()
	return t, nil
}

// engineQueueJump backs POST /queue/jump: move the cursor to index and play
// that row through the normal engine play path. The app resyncs its own cursor
// via QueueIndex, exactly as after a remote /next|/prev.
func engineQueueJump(stays func() bool, index int) error {
	if rc := routedRemote(); rc != nil {
		st, err := rc.QueueJump(index)
		if err == nil {
			setRemoteState(rc, st)
		}
		return err
	}
	c, p := curClient(), curPlayer()
	if c == nil || p == nil {
		return fmt.Errorf("engine not ready")
	}
	var t deezer.Track
	var err error
	req := beginPlayAt(func() bool {
		if err = errOtherListener; stays() {
			t, err = engineQueueSelect(index)
		}
		return err == nil
	})
	if req == nil {
		return err
	}
	defer req.End()
	if _, err := engineStart(c, p, t, req); !started(err) {
		return fmt.Errorf("could not start track %s: %w", t.ID, err)
	}
	return nil
}

// engineQueueRemove backs POST /queue/remove. The playing row can't be removed
// (same guard as the TUI): the audio would keep playing a track that no longer
// exists in the queue, desyncing every controller.
func engineQueueRemove(stays func() bool, index int) error {
	if rc := routedRemote(); rc != nil {
		st, err := rc.QueueRemove(index)
		if err == nil {
			setRemoteState(rc, st)
		}
		return err
	}
	err := errOtherListener
	guard.ChangeNextIf(func() bool {
		if !stays() {
			return false
		}
		queueMu.Lock()
		switch n := engineQ.Len(); {
		case index < 0 || index >= n:
			err = fmt.Errorf("index %d out of range (queue has %d tracks)", index, n)
		case index == engineQ.Index():
			err = fmt.Errorf("cannot remove the playing track")
		default:
			engineQ.Remove(index)
			err = nil
		}
		queueMu.Unlock()
		if err == nil {
			dropPreload()
		}
		return err == nil
	})
	if err == nil {
		notifyControlState()
	}
	return err
}

// engineQueueMove backs POST /queue/move; the cursor, history and shuffle
// cycle all follow the moved tracks (queue.Move), so reordering never changes
// what's audible. from == to is a no-op success.
func engineQueueMove(stays func() bool, from, to int) error {
	if rc := routedRemote(); rc != nil {
		st, err := rc.QueueMove(from, to)
		if err == nil {
			setRemoteState(rc, st)
		}
		return err
	}
	err, moved := errOtherListener, false
	guard.ChangeNextIf(func() bool {
		if !stays() {
			return false
		}
		queueMu.Lock()
		if n := engineQ.Len(); from < 0 || from >= n || to < 0 || to >= n {
			err = fmt.Errorf("from/to out of range (queue has %d tracks)", n)
		} else {
			moved, err = from != to && engineQ.Move(from, to), nil
		}
		queueMu.Unlock()
		if moved {
			dropPreload()
		}
		return moved
	})
	if moved {
		notifyControlState()
	}
	return err
}

// enginePlayFetched loads a fetched track list into the engine queue and plays
// the first track (shared body of PlayAlbum / PlayPlaylist / PlayMixTrack /
// PlayMixArtist). The request counts from before the fetch, so that a Stop or
// another pick made while the list loads wins.
func enginePlayFetched(stays func() bool, what string, fetch func() ([]deezer.Track, error)) error {
	req := beginPlayAt(stays)
	if req == nil {
		return errOtherListener
	}
	defer req.End()
	ts, err := fetch()
	if err != nil {
		return err
	}
	if len(ts) == 0 {
		return fmt.Errorf("%s has no playable tracks", what)
	}
	c, p := curClient(), curPlayer()
	if c == nil || p == nil {
		return fmt.Errorf("engine not ready")
	}
	if err := engineLoadAndPlay(req, c, p, ts, 0); !started(err) {
		return fmt.Errorf("could not start %s playback: %w", what, err)
	}
	return nil
}

// enginePlayTrack backs POST /play/track.
func enginePlayTrack(stays func() bool, id string) error {
	// Fetch the real duration first: playing with 0 leaves /status durationMs at 0,
	// and controllers' end-of-track detectors require DurationMS > 0, so auto-advance
	// would stall after the first track. The request counts from before that lookup.
	req := beginPlayAt(stays)
	if req == nil {
		return errOtherListener
	}
	defer req.End()
	var durationMS int64
	if c := curClient(); c != nil {
		if t, err := c.Track(id); err == nil {
			durationMS = t.DurationMS
		}
	}
	if err := playTrack(req, id, durationMS); !started(err) {
		return fmt.Errorf("could not start track playback: %w", err)
	}
	return nil
}

// enginePlayAlbum backs POST /play/album: replace the engine queue with the
// album's tracks and play the first.
func enginePlayAlbum(stays func() bool, id string) error {
	if rc := routedRemote(); rc != nil {
		st, err := rc.PlayAlbum(id)
		if err == nil {
			setRemoteState(rc, st)
		}
		return err
	}
	c := curClient()
	if c == nil {
		return fmt.Errorf("not logged in")
	}
	return enginePlayFetched(stays, "album", func() ([]deezer.Track, error) { return c.AlbumTracks(id) })
}

// enginePlayPlaylist backs POST /play/playlist: replace the engine queue with the
// playlist's tracks and play the first.
func enginePlayPlaylist(stays func() bool, id string) error {
	if rc := routedRemote(); rc != nil {
		st, err := rc.PlayPlaylist(id)
		if err == nil {
			setRemoteState(rc, st)
		}
		return err
	}
	c := curClient()
	if c == nil {
		return fmt.Errorf("not logged in")
	}
	return enginePlayFetched(stays, "playlist", func() ([]deezer.Track, error) { return c.PlaylistTracks(id) })
}

// enginePlayMixTrack backs POST /play/mix/track ("song radio", seed kept as
// the first entry).
func enginePlayMixTrack(stays func() bool, id string) error {
	if rc := routedRemote(); rc != nil {
		st, err := rc.PlayMixTrack(id)
		if err == nil {
			setRemoteState(rc, st)
		}
		return err
	}
	c := curClient()
	if c == nil {
		return fmt.Errorf("not logged in")
	}
	return enginePlayFetched(stays, "mix", func() ([]deezer.Track, error) { return c.TrackMix(id) })
}

// enginePlayMixArtist backs POST /play/mix/artist ("artist radio").
func enginePlayMixArtist(stays func() bool, id string) error {
	if rc := routedRemote(); rc != nil {
		st, err := rc.PlayMixArtist(id)
		if err == nil {
			setRemoteState(rc, st)
		}
		return err
	}
	c := curClient()
	if c == nil {
		return fmt.Errorf("not logged in")
	}
	return enginePlayFetched(stays, "mix", func() ([]deezer.Track, error) { return c.ArtistMix(id) })
}

// engineHistoryRecent backs GET /history/recent with the machine-local
// listening log (newest first; history.Store.Recent never returns nil, so an
// empty log marshals to []).
func engineHistoryRecent(n int) (json.RawMessage, error) {
	st := historyStore()
	if st == nil {
		return nil, fmt.Errorf("history unavailable")
	}
	entries, err := st.Recent(n)
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(history.PublicEntries(entries))
	if err != nil {
		return nil, err
	}
	return json.RawMessage(b), nil
}

// ---- local listening history recording ----

var (
	histMu     sync.Mutex
	histStore  *history.Store
	histInited bool
)

// historyStore lazily opens the shared local listening history at
// <config-dir>/history.jsonl (nil when no config dir is available). The store
// serializes its own file access; this only guards the lazy init.
func historyStore() *history.Store {
	histMu.Lock()
	defer histMu.Unlock()
	if !histInited {
		histInited = true
		if s, err := history.Default(); err == nil {
			s.SetOwner("") // nobody until login names the listener
			histStore = s
		}
	}
	return histStore
}

// bindHistoryOwner scopes local listening history to the person logged in now.
// A nil client is nobody: stats and /history/recent then show nothing.
func bindHistoryOwner(c *deezer.Client) {
	if st := historyStore(); st != nil {
		st.SetOwner(session.OwnerOf(c).Key())
	}
}

// setHistoryStore overrides the history store (tests only).
func setHistoryStore(s *history.Store) {
	histMu.Lock()
	histStore, histInited = s, true
	histMu.Unlock()
}

// HistoryRecentJSON returns the newest n entries of the machine-local listening
// history as a JSON array (newest first, the same stable shape the control API's
// /history/recent serves); n <= 0 returns all. Empty/unavailable history yields
// "[]".
//
// Each entry is {trackId,title,artist,album?,kind?,startedAt,durationPlayedSec}.
// "kind" is omitted or "track" for a song and "episode" for a podcast episode —
// an app routes replay on it: episode -> PlayEpisodeMS(trackId), else PlayTrackMS.
func HistoryRecentJSON(n int) string {
	st := historyStore()
	if st == nil {
		return "[]"
	}
	entries, err := st.Recent(n)
	if err != nil {
		return "[]"
	}
	return jstr(history.PublicEntries(entries), nil)
}

// HistoryStatsJSON returns local listening stats over the last sinceDays
// (sinceDays <= 0 = all history) as
// {topTracks:[{trackId,title,artist,plays,totalSec}],
//
//	topArtists:[{artist,plays,totalSec}], totalSeconds:N}. Empty/unavailable
//
// history yields the same shape with empty arrays and totalSeconds:0. topTracks
// and topArtists are music-only (podcast episodes excluded); totalSeconds counts
// all listening time.
func HistoryStatsJSON(sinceDays int) string {
	return jstr(historyStats(sinceDays), nil)
}

// jTrackStat / jArtistStat are the stable wire shapes for HistoryStatsJSON
// (history.TrackStat/ArtistStat carry no JSON tags, so we don't marshal them
// directly).
type jTrackStat struct {
	TrackID  string `json:"trackId"`
	Title    string `json:"title"`
	Artist   string `json:"artist"`
	Plays    int    `json:"plays"`
	TotalSec int64  `json:"totalSec"`
}

type jArtistStat struct {
	Artist   string `json:"artist"`
	Plays    int    `json:"plays"`
	TotalSec int64  `json:"totalSec"`
}

// historyStats computes the listening-stats summary backing HistoryStatsJSON:
// {topTracks:[...], topArtists:[...], totalSeconds:N} over the last sinceDays
// (sinceDays <= 0 = all history). Always returns the full shape (empty arrays +
// 0) when the store is unavailable or empty.
func historyStats(sinceDays int) map[string]any {
	topTracks := []jTrackStat{}
	topArtists := []jArtistStat{}
	var total int64
	if st := historyStore(); st != nil {
		var since time.Time // zero = all history
		if sinceDays > 0 {
			since = time.Now().AddDate(0, 0, -sinceDays)
		}
		if tt, err := st.TopTracks(since, 50); err == nil {
			topTracks = make([]jTrackStat, len(tt))
			for i, t := range tt {
				topTracks[i] = jTrackStat{TrackID: t.TrackID, Title: t.Title, Artist: t.Artist, Plays: t.Plays, TotalSec: t.TotalSec}
			}
		}
		if ta, err := st.TopArtists(since, 50); err == nil {
			topArtists = make([]jArtistStat, len(ta))
			for i, a := range ta {
				topArtists[i] = jArtistStat{Artist: a.Artist, Plays: a.Plays, TotalSec: a.TotalSec}
			}
		}
		total, _ = st.TotalListenedSec(since)
	}
	return map[string]any{"topTracks": topTracks, "topArtists": topArtists, "totalSeconds": total}
}

// listenEntry converts an outgoing track + its media kind ("" = song,
// history.KindEpisode = podcast) + listened milliseconds into a history entry.
// ok=false when it isn't worth recording: no track id, or under a second of
// listening (start-skips, double-taps).
func listenEntry(prev deezer.Track, kind string, playedMS int64) (history.Entry, bool) {
	if prev.ID == "" || playedMS < 1000 {
		return history.Entry{}, false
	}
	if prev.DurationMS > 0 && playedMS > prev.DurationMS {
		playedMS = prev.DurationMS
	}
	return history.Entry{
		TrackID:           prev.ID,
		Title:             prev.Name,
		Artist:            prev.ArtistLine(),
		Album:             prev.AlbumName,
		Kind:              kind,
		StartedAt:         time.Now().Unix() - playedMS/1000,
		DurationPlayedSec: playedMS / 1000,
	}, true
}

// recordListen appends the outgoing track to the local listening history,
// tagged with its media kind so replay can route (song -> PlayTrackMS, episode
// -> PlayEpisodeMS). The file write (append + fsync) runs on its own goroutine
// so callers on the player's manage/callback path never block on disk I/O.
func recordListen(prev deezer.Track, kind string, playedMS int64) {
	e, ok := listenEntry(prev, kind, playedMS)
	if !ok {
		return
	}
	st := historyStore()
	if st == nil {
		return
	}
	owner, scoped := st.Current()
	go func() {
		var err error
		if scoped {
			err = st.RecordFor(owner, e)
		} else {
			err = st.Record(e)
		}
		if err != nil {
			odlog.Debug("history: %v", err)
		}
	}()
}

// noteTrackTransition records the outgoing track when a new stream is about to
// replace one the user was actually listening to (manual skip / pick / new
// selection). Call BEFORE p.Play. A Stopped/Errored player means the previous
// track either ended naturally — already recorded by noteTrackFinished — or
// stopped long ago; neither may be re-recorded here, which also keeps
// pause/resume free of duplicates (they never reach this path at all).
func noteTrackTransition(p *audio.Player) {
	if p == nil {
		return
	}
	recordTransition(p.State(), p.PositionMS())
}

// recordTransition is noteTrackTransition's pure core, split out so tests can
// drive the Playing/Paused duplicate guard without a live audio device (a real
// player can't reach Playing in tests). A Stopped/Errored state records
// nothing — that's what makes a second Stop (or a Play after a natural finish)
// duplicate-free.
func recordTransition(state audio.State, positionMS int64) {
	switch state {
	case audio.Playing, audio.Paused:
		t, kind := currentTrackSnapshot()
		recordListen(t, kind, positionMS)
	}
}

// noteTrackFinished records the track that just ended by itself, as far as it was
// played: one that broke off halfway is half a listen, and one that failed at its
// start none at all (listenEntry drops anything under a second). It runs from the
// player's onFinish callback, before the bookkeeping of a promote moves the current
// track on.
func noteTrackFinished(f audio.Finish) {
	prev, kind := currentTrackSnapshot()
	recordListen(prev, kind, f.PlayedMS)
	if f.Err != "" {
		return // a copy that breaks off is not worth keeping for offline
	}

	// The commit hook usually stored this already, when the body landed. A finish
	// retries for the case where the body was not there yet, and leaves the stash
	// when it still is not, so a later commit can record it.
	if mc := curMediaCache(); mc != nil && prev.ID != "" {
		if m, ok := peekPendingMeta(prev.ID); ok {
			m.Title, m.Artist, m.DurationMS = prev.Name, prev.ArtistLine(), prev.DurationMS
			key := prev.ID + "." + m.Format
			// Refused when the audio is not in the cache (the stream was cut and
			// resumed, or the write failed): the track then keeps resolving online.
			if err := mc.PutMeta(key, m); err != nil {
				odlog.Info("media cache: %s played but is not kept for offline: %v", key, err)
			} else {
				dropPendingMeta(prev.ID, m.Format)
			}
		}
	}
}

// skipOfflineMiss handles a finish whose error is audio.ErrOffline: the plan was
// cache-only and the audio was gone by the time the player opened it. Nothing is
// wrong with the network or the account, so the queue must not stall there: the
// finished counter is bumped, which makes the app move on as it does after a
// track that ended, while the listen stays unrecorded. The cache has forgotten
// the track by now, so replaying it resolves online. ended is the play that failed
// (see playguard.Guard.Playing). Reports whether lastErr was that failure.
func skipOfflineMiss(ended uint64, lastErr string) bool {
	if lastErr != audio.ErrOffline.Error() {
		return false
	}
	odlog.Warn("media cache: track %s is no longer cached, skipping it", currentTrackID())
	guard.AfterEnd(ended, countFinished)
	return true
}

// countFinished bumps the counter the app drives its own advance off.
func countFinished() {
	mu.Lock()
	finished++
	mu.Unlock()
}

// onFinish is the player's finish callback (set in Init). It is factored out so
// the Phase-4 NotifyFinished wiring (natural finishes only) is unit-testable. f is
// how the track ended.
func onFinish(f audio.Finish) {
	// A failed track did not end (B4): essentially nothing of it played. Don't
	// record a phantom listen, advance the queue, or bump the finished counter —
	// just refresh state so the UI leaves 'playing'.
	ended := guard.Playing() // before anything else can start
	if f.Failed() {
		skipOfflineMiss(ended, f.Err)
		notifyControlState()
		return
	}
	// Capture the finishing track's ID *before* any promote bookkeeping moves
	// currentTrack, so NotifyFinished reports the track that actually ended.
	tid := currentTrackID()
	// Record the finished track in the local history now (covers both a real finish
	// and a gapless promote; a following Play sees the player Stopped/already-swapped
	// and won't re-record it). Must run before advanceNowPlayingOnGaplessPromote,
	// which moves currentTrack forward.
	noteTrackFinished(f)
	// Keep the synced engine queue + now-playing aligned when the player
	// gaplessly promoted a preloaded next track, then bump the finished counter:
	// the app drives its own advance off it (and must NOT re-Play after a promote:
	// State() is still Playing then). Neither happens for a void finish: after a
	// Stop, or when a newer play is starting or has started. The app would
	// otherwise advance its queue over that play.
	guard.AfterEnd(ended, func() {
		if f.Swapped {
			advanceNowPlayingOnGaplessPromote()
		}
		countFinished()
	})
	// Phase 4: publish natural finish edge to /events subscribers (nil-safe).
	// Only for natural finishes (errored guard already returned above).
	if tid != "" {
		hosts.NotifyFinished(tid)
	}
	notifyControlState() // track ended/advanced: push a fresh SSE snapshot
}

// ---- OpenDeezer Connect (controller side) ----

var (
	remoteCli      *control.Client
	remoteSt       control.State
	remoteAddr     string
	remoteStop     chan struct{}
	remoteQueueVer uint64
	// remoteOwnMusic: the device plays its own queue and takes no songs from here, as
	// a player reached over Tailscale does. Its songs do not end for this queue to go
	// on, and it plays on when this device lets go of it.
	remoteOwnMusic bool
)

func sameControlQueue(a, b []control.Track) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID {
			return false
		}
	}
	return true
}

// assignRemoteState stores st and bumps remoteQueueVer only when the queue's
// track ids changed. Caller holds mu.
func assignRemoteState(st control.State) {
	if !sameControlQueue(remoteSt.Queue, st.Queue) {
		remoteQueueVer++
	}
	remoteSt = st
}

func indexInQueue(q []control.Track, id string) int {
	if id == "" {
		return -1
	}
	for i := range q {
		if q[i].ID == id {
			return i
		}
	}
	return -1
}

// routedQueueSnapshot reports the connected device's queue. ok is false when
// playback is local. Do not call this while holding mu.
func routedQueueSnapshot() (ts []deezer.Track, index int, version uint64, ok bool) {
	mu.Lock()
	defer mu.Unlock()
	if remoteCli == nil {
		return nil, 0, 0, false
	}
	ts = make([]deezer.Track, len(remoteSt.Queue))
	for i, t := range remoteSt.Queue {
		ct := t
		ts[i] = remoteTrack(&ct)
	}
	id := ""
	if remoteSt.Track != nil {
		id = remoteSt.Track.ID
	}
	return ts, indexInQueue(remoteSt.Queue, id), remoteQueueVer, true
}

// remoteTrack converts the track a Connect device reports to the engine's shape.
func remoteTrack(t *control.Track) deezer.Track {
	return deezer.Track{
		ID: t.ID, Name: t.Title, DurationMS: t.DurationMS,
		Artists:   []deezer.Artist{{ID: t.ArtistID, Name: t.Artist}},
		AlbumName: t.Album, Explicit: t.Explicit, ArtworkURL: t.ArtworkURL,
	}
}

func routedRemote() *control.Client { mu.Lock(); defer mu.Unlock(); return remoteCli }
func remoteSnapshot() control.State { mu.Lock(); defer mu.Unlock(); return remoteSt }

// detachRemote releases the routed device and returns it with its address (nil and
// "" when playing locally). Its poller stops, and a reply that arrives late changes
// nothing anymore. It does not stop the device: that takes a network call, which is
// up to the caller when stop is true.
func detachRemote() (rc *control.Client, addr string, stop bool) {
	mu.Lock()
	defer mu.Unlock()
	return detachRemoteLocked()
}

// detachRemoteLocked is detachRemote with mu held.
func detachRemoteLocked() (rc *control.Client, addr string, stop bool) {
	rc, addr, stop = remoteCli, remoteAddr, remoteCli != nil && !remoteOwnMusic
	if remoteStop != nil {
		close(remoteStop)
	}
	remoteCli, remoteSt, remoteAddr, remoteStop, remoteOwnMusic = nil, control.State{}, "", nil, false
	remoteQueueVer = 0
	return rc, addr, stop
}

// releaseSender detaches the Connect device when the command about to run comes from
// that same machine: someone there has picked this one to play on, and the last pick
// wins. Otherwise each would hand every command back to the other. The device is not
// told to stop: it already did when it picked this one.
func releaseSender(ip string) {
	mu.Lock()
	ours := remoteCli != nil && control.AtHost(remoteAddr, ip)
	if ours {
		detachRemoteLocked()
	}
	mu.Unlock()
	if ours {
		forgetRemoteTrack()
		odlog.Info("connect: %s now drives this device, playing here again", ip)
	}
}

// setRemoteState caches a status returned by a command issued to rc (so the app
// updates without waiting for the next poll).
func setRemoteState(rc *control.Client, st control.State) { applyRemoteState(rc, st, false) }

// applyRemoteState records what rc reported and, with syncTrack, makes the track in
// it the current one. It applies ONLY while rc is the routed device: a late reply
// from a device we've since disconnected from, switched away from (A while B is now
// active) or that belonged to the previous listener must not bring back its state
// or its track, nor bump the finished counter for the wrong device.
func applyRemoteState(rc *control.Client, st control.State, syncTrack bool) {
	mu.Lock()
	active := remoteCli != nil && remoteCli == rc
	syncTrack = syncTrack && active && st.Track != nil
	if active {
		// Remote track ended (the remote renders single tracks we send it; it has
		// no queue of its own) -> bump finished so the app's auto-advance fires
		// the next track, honoring repeat/shuffle. A track end shows up as
		// playing -> stopped near the end; the position guard keeps a user stop
		// from auto-advancing. Whichever reply sees it first counts, a command's or
		// the poller's.
		if !remoteOwnMusic && remoteSt.State == "playing" && st.State == "stopped" &&
			remoteSt.DurationMS > 0 && remoteSt.PositionMS >= remoteSt.DurationMS-2000 {
			finished++
		}
		assignRemoteState(st)
	}
	if syncTrack {
		// Before mu is released, or the device could be detached and its track
		// cleared in between, and the track would come back.
		storeCurrentTrack(remoteTrack(st.Track), "")
	}
	mu.Unlock()
	if syncTrack {
		notifyControlState()
	}
}

func remoteStateInt(s string) int {
	switch s {
	case "playing":
		return int(audio.Playing)
	case "paused":
		return int(audio.Paused)
	case "loading":
		return int(audio.Loading)
	default:
		return int(audio.Stopped)
	}
}

// SetClientInfo overrides the advertised client id + device label (before Init).
func SetClientInfo(clientName, device string) {
	mu.Lock()
	if clientName != "" {
		clientID = clientName
	}
	if device != "" {
		deviceLabel = device
	}
	mu.Unlock()
}

// DiscoverDevices returns the Connect devices of the local network and the saved
// players of the tailnet as a JSON array. The latter have "provider":"tailnet" and
// say whether they are "reachable" and "paired".
func DiscoverDevices(timeoutMS int) string {
	return RunDeviceScan(NewDeviceScan(), timeoutMS)
}

// NewDeviceScan reserves a single scan before dispatch to a background thread.
func NewDeviceScan() int32 { return peers.NewScan() }

// CancelDeviceScan cancels this scan even if its worker has not started yet.
func CancelDeviceScan(id int32) { peers.CancelScan(id) }

// RunDeviceScan consumes the handle and returns the same array as DiscoverDevices.
func RunDeviceScan(id int32, timeoutMS int) string {
	if timeoutMS <= 0 {
		timeoutMS = 700
	}
	srv := hosts.Server(controlhost.LAN)
	self := 0
	if srv != nil {
		if _, port, err := net.SplitHostPort(srv.Addr()); err == nil {
			self, _ = strconv.Atoi(port)
		}
	}
	return jstr(scanDevices(id, time.Duration(timeoutMS)*time.Millisecond, self), nil)
}

// connectNeedsPairing is whether the last ConnectDevice failed because the host
// only accepts paired devices.
var connectNeedsPairing atomic.Bool

// ConnectNeedsPairing reports whether the last ConnectDevice call failed because
// that device requires pairing, so the app can say so instead of showing a
// generic failure.
func ConnectNeedsPairing() bool { return connectNeedsPairing.Load() }

// PairDevice trades the 6-digit code shown on the device at addr (host:port) for
// a session, stored for later ConnectDevice calls. Call it off the UI thread.
func PairDevice(addr, code string) bool {
	if err := peers.Pair(addr, code); err != nil {
		odlog.Warn("pair %s: %v", addr, err)
		return false
	}
	return true
}

// RequirePairing reports whether other devices must pair with a code (or send the
// control token) before they can control this one. Off by default.
func RequirePairing() bool { return config.LoadControl().RequirePairing }

// SetRequirePairing persists that setting and applies it to the running server.
// While off, any device on the network that knows the Deezer account id can
// control this one.
func SetRequirePairing(on bool) bool {
	lifecycleMu.Lock()
	defer lifecycleMu.Unlock()

	if err := config.SaveRequirePairing(on); err != nil {
		odlog.Warn("save pairing setting: %v", err)
		return false
	}
	hosts.SetRequirePairing(on)
	mu.Lock()
	defer mu.Unlock()
	ctrlCfg.RequirePairing = on // a rebuild for another account keeps it
	return true
}

// ConnectDevice routes playback to the device at addr (host:port). Stops local
// playback (audio moves to the device). Returns true on success.
func ConnectDevice(addr string) bool {
	base, hp := config.NormalizePeer(addr)
	c := curClient()
	if base == "" || c == nil {
		return false
	}
	owner := session.OwnerOf(c)
	rc := peers.Client(hp, "", c.UserID())
	// /whoami is served unauthenticated by design, so it can't prove the peer is
	// controllable. Require an authed /status to succeed BEFORE stopping local
	// playback: a token-protected or different-account peer would otherwise 401
	// every command, leaving the user with dead audio and a "connected" UI.
	st, err := rc.SelectedState()
	connectNeedsPairing.Store(rc.NeedsPairing(err))
	if err != nil {
		odlog.Warn("connect %s: %v", hp, err)
		return false
	}
	// Nothing is saved while a device plays, so keep the local position now.
	if err := saveSession(c); err != nil {
		odlog.Warn("save session: %v", err)
	}
	ownMusic := !takesSongs(rc, hp)
	// Stop local playback and route to the device in one step, so that a local play
	// still resolving can neither start later nor slip in between.
	var oldRc *control.Client
	var oldAddr string
	var stopOld bool
	var stop chan struct{}
	if !guard.HaltIf(func() bool {
		now := curClient()
		return now == c && session.OwnerOf(now) == owner
	}, func() {
		if p := curPlayer(); p != nil {
			p.Stop()
		}
		clearPreloadedTrack()

		// Sync the engine's current-track with what's playing on the remote,
		// so now-playing / lyrics reflect the remote immediately.
		if st.Track != nil {
			setCurrentTrack(remoteTrack(st.Track))
		}

		oldRc, oldAddr, stopOld = detachRemote()
		stop = make(chan struct{})
		mu.Lock()
		// A later detach must not revive a local refill sent before routing.
		queueMu.Lock()
		flowSessions.Clear()
		queueMu.Unlock()
		remoteCli, remoteAddr, remoteStop, remoteOwnMusic = rc, hp, stop, ownMusic
		assignRemoteState(st)
		mu.Unlock()
	}) {
		// It was the previous listener who picked this device.
		odlog.Info("connect %s: dropped, another listener took over", hp)
		return false
	}
	// Moving from one device to another: the first one must not play on unattended.
	if stopOld && oldAddr != hp {
		go func() { _, _ = oldRc.Stop() }()
	}
	// Normalize the host's repeat to off once (B2): we drive it a single track at
	// a time, so a lingering repeat-all/one on the host would loop that one track
	// forever. Repeat is kept local on this controller from here on (SetRepeat no
	// longer forwards). setRemoteState only applies while remoteCli is set, so run
	// it after publishing the connection above.
	if !ownMusic {
		if strp, err := rc.SetRepeat("off"); err == nil {
			setRemoteState(rc, strp)
		}
	}
	go remotePoller(rc, stop)
	return true
}

// DisconnectDevice returns control to local playback. Stops the remote device
// (so it doesn't keep playing unattended) before clearing the connection, unless
// that device plays its own music.
func DisconnectDevice() {
	rc, _, stop := detachRemote()
	if rc == nil {
		return
	}
	forgetRemoteTrack()
	if stop {
		_, _ = rc.Stop() // halt the remote; ignore error (fire-and-forget)
	}
}

// SetRepeat sets the repeat mode (mode: 0=off, 1=all, 2=one). The mode is
// recorded on the engine-side queue — /status reports it and the engine queue
// honors it when it advances. It is NOT forwarded to a connected remote device
// (B2): while casting, the controller keeps repeat local so the host's single-
// track queue never loops the current track. Read the host's own mode with
// GetRepeat.
func SetRepeat(mode int) {
	m := "off"
	switch mode {
	case 1:
		m = "all"
	case 2:
		m = "one"
	}
	engineSetRepeat(m)
}

// GetRepeat returns the current repeat mode ("off"|"all"|"one"). When routed to
// a Connect device it returns the remote host's mode (the routed snapshot), so
// the app renders the host's real mode while casting; otherwise it returns the
// engine queue's mode.
func GetRepeat() string {
	if routedRemote() != nil {
		if r := remoteSnapshot().Repeat; r != "" {
			return r
		}
	}
	queueMu.Lock()
	defer queueMu.Unlock()
	return engineQ.Repeat().String()
}

// GetShuffle reports whether shuffle is on. When routed to a Connect device it
// returns the remote host's flag (the routed snapshot), so the app renders the
// host's real mode while casting; otherwise the engine queue's flag.
func GetShuffle() bool {
	if routedRemote() != nil {
		return remoteSnapshot().Shuffle
	}
	queueMu.Lock()
	defer queueMu.Unlock()
	return engineQ.Shuffle()
}

// SetShuffle sets shuffle on (non-zero) or off (0). The flag is always recorded
// on the engine-side queue — /status reports it and the engine queue honors it
// when it advances — and it is forwarded to the connected remote device when
// one is selected.
func SetShuffle(on int) {
	engineSetShuffle(on != 0)
	if rc := routedRemote(); rc != nil {
		if st, err := rc.SetShuffle(on != 0); err == nil {
			setRemoteState(rc, st)
		}
	}
}

// ConnectedDevice returns the connected device address ("" if local).
func ConnectedDevice() string {
	mu.Lock()
	defer mu.Unlock()
	return remoteAddr
}

func remotePoller(rc *control.Client, stop chan struct{}) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			if st, err := rc.Status(); err == nil {
				applyRemoteState(rc, st, true)
			}
		}
	}
}

// ---- Web remote (pairing-based phone remote) ----

// WebRemoteSetEnabled opens a dedicated pairing-only phone socket. Turning
// the remote off releases its port and revokes its sessions.
func WebRemoteSetEnabled(on int) {
	setPhoneEnabled(on != 0)
}

// WebRemoteInfo returns a JSON string:
// {"enabled":bool,"code":"123456","url":"http://<lanip>:<port>/remote","port":<int>}.
// code and url are empty when the remote is disabled.
func WebRemoteInfo() string {
	srv := hosts.Server(controlhost.WebRemote)
	if srv == nil {
		b, _ := json.Marshal(map[string]any{"enabled": false, "code": "", "url": "", "port": 0})
		return string(b)
	}
	port := mobileSrvPort(srv)
	url := fmt.Sprintf("http://%s:%d/remote", mobileLANIPv4(), port)
	b, _ := json.Marshal(map[string]any{
		"enabled":     true,
		"code":        srv.PairingCode(),
		"connectCode": hosts.ConnectCode(),
		"url":         url,
		"port":        port,
	})
	return string(b)
}

// WebRemoteQRPNG returns a PNG-encoded QR code for the web remote URL, or nil
// when the remote is disabled. Free-able by the caller (Go GC manages it).
func WebRemoteQRPNG() []byte {
	srv := hosts.Server(controlhost.WebRemote)
	if srv == nil {
		return nil
	}
	port := mobileSrvPort(srv)
	url := fmt.Sprintf("http://%s:%d/remote", mobileLANIPv4(), port)
	png, err := qrcode.Encode(url, qrcode.Medium, 512)
	if err != nil {
		return nil
	}
	return png
}

// Feature transitions are serialized with account refresh. Phone grants
// belong to a separate store and never inherit the local MCP token.
func setPhoneEnabled(on bool) {
	lifecycleMu.Lock()
	defer lifecycleMu.Unlock()

	if !on {
		hosts.StopPhone()
		phoneClient = nil
		return
	}
	c := curClient()
	if c == nil {
		return
	}

	if phoneClient != c {
		hosts.StopPhone()
	}
	err := hosts.EnablePhone(func(cfg control.Config) *control.Server {
		s := control.New(cfg, engineState, engineAccount, engineCommands(), c)
		s.SetVersion(Version)
		s.SetClientInfo(clientID, deviceLabel)
		s.SetEQ(engineEQ())
		return s
	})
	if err != nil {
		odlog.Warn("phone remote: %v", err)
		return
	}
	phoneClient = c
	hosts.OpenConnectWindow()
}

// mobileStartServer starts the optional Connect listener independently of MCP.
func mobileStartServer(addr string) *control.Server {
	// Carry the configured control token into the LAN rebind (B9): without it a
	// token-protected control API would be silently downgraded to token-less
	// (same-account only) auth when the phone remote / Connect host rebinds it onto
	// all interfaces. SameAccountOnly stays on so same-account devices still pair.
	lc := config.LoadControl()
	cfg := control.Config{Addr: addr, Token: lc.Token, SameAccountOnly: true, RequirePairing: lc.RequirePairing}
	c := curClient()
	s := control.New(cfg, engineState, engineAccount, engineCommands(), c)
	s.SetVersion(Version)
	s.SetClientInfo(clientID, deviceLabel)
	s.SetEQ(engineEQ())
	if err := hosts.StartControl(s); err != nil {
		return nil
	}
	return s
}

// Configured LAN access has its own lifetime. If only loopback is configured,
// Connect owns an additional socket and must release it on host-off.
func mobileEnsureLANServer() *control.Server {
	if srv := hosts.Server(controlhost.LAN); srv != nil {
		if !dynamicLAN || mobileServerListening(srv) {
			return srv
		}
		stopConnectHost()
	}
	s := mobileStartServer("0.0.0.0:7654")
	if s == nil {
		s = mobileStartServer("0.0.0.0:0")
	}
	if s != nil {
		dynamicLAN = true
		lanClient = curClient()
	}
	return s
}

// mobileServerListening reports whether srv has a live TCP listener by dialing
// its bound port on loopback (mobileStartServer binds 0.0.0.0, reachable there).
// A published-but-dead server — Start failed, or its listener was closed — fails
// the dial, so mobileEnsureLANServer rebuilds instead of trusting a non-nil
// handle (B11).
func mobileServerListening(srv *control.Server) bool {
	if srv == nil {
		return false
	}
	_, port, err := net.SplitHostPort(srv.Addr())
	if err != nil || port == "" || port == "0" {
		return false
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", port), 300*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// ---- OpenDeezer Connect host (make this device controllable) ----

func stopConnectHost() {
	mu.Lock()
	adv := hostAdv
	hostAdv = nil
	mu.Unlock()
	if adv != nil {
		adv.Close()
	}
	if dynamicLAN {
		hosts.Stop(controlhost.LAN)
		dynamicLAN = false
		lanClient = nil
	}
}

// ConnectHostSetEnabled makes this device a discoverable OpenDeezer Connect
// target on the LAN (on!=0), so other devices signed into the same Deezer
// account can find it in their device picker and drive its playback; or stops
// advertising it (on==0). The control server runs on a LAN address with
// same-account auth. Idempotent. Enabling does nothing while logged out.
func ConnectHostSetEnabled(on int) {
	lifecycleMu.Lock()
	defer lifecycleMu.Unlock()

	if on == 0 {
		stopConnectHost()
		return
	}
	enableConnectHost()
}

func enableConnectHost() {
	if curClient() == nil {
		return
	}
	srv := mobileEnsureLANServer()
	if srv == nil {
		return
	}
	mu.Lock()
	already := hostAdv != nil
	mu.Unlock()
	if already {
		return // already advertising
	}
	adv, err := discovery.Advertise(advertInfo, mobileSrvPort(srv))
	if err != nil {
		stopConnectHost()
		return
	}
	mu.Lock()
	hostAdv = adv
	mu.Unlock()
	if hosts.Server(controlhost.WebRemote) != nil {
		hosts.OpenConnectWindow()
	}
}

// ConnectHostInfo returns a JSON string:
// {"enabled":bool,"addr":"<lanip>:<port>","port":<int>,"name":"<account>"}.
// addr/name are empty when the Connect host is disabled.
func ConnectHostInfo() string {
	srv := hosts.Server(controlhost.LAN)
	mu.Lock()
	enabled := hostAdv != nil
	mu.Unlock()
	if !enabled || srv == nil {
		b, _ := json.Marshal(map[string]any{"enabled": false, "addr": "", "port": 0, "name": ""})
		return string(b)
	}
	port := mobileSrvPort(srv)
	b, _ := json.Marshal(map[string]any{
		"enabled": true,
		"addr":    fmt.Sprintf("%s:%d", mobileLANIPv4(), port),
		"port":    port,
		"name":    engineAccount().Name,
	})
	return string(b)
}

func mobileSrvPort(srv *control.Server) int {
	_, port, err := net.SplitHostPort(srv.Addr())
	if err != nil {
		return 7654
	}
	p, _ := strconv.Atoi(port)
	return p
}

// mobileLANIPv4 returns the primary non-loopback IPv4 of this device.
func mobileLANIPv4() string {
	ifaces, _ := net.Interfaces()
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := iface.Addrs()
		for _, addr := range addrs {
			var ip net.IP
			switch v := addr.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip4 := ip.To4(); ip4 != nil {
				return ip4.String()
			}
		}
	}
	return "127.0.0.1"
}

// ---- equalizer + mono downmix (v1.7) ----

// EQJSON returns the equalizer state:
// {enabled,mono,preampDb,gainsDb:[10],preset,bands:[10],presets:[...]}.
// Same wire shape as corelib's DZEQJSON so every client renders the same UI.
func EQJSON() string {
	p := curPlayer()
	if p == nil {
		return jstr(nil, fmt.Errorf("engine not ready"))
	}
	return jstr(map[string]any{
		"enabled":  p.EQEnabled(),
		"mono":     p.MonoDownmix(),
		"preampDb": p.EQPreampDB(),
		"gainsDb":  p.EQGains(),
		"preset":   p.EQPreset(),
		"bands":    p.EQBands(),
		"presets":  audio.EQPresetNames,
	}, nil)
}

// SetEQJSON applies a partial EQ update. Recognized keys (all optional):
// enabled (bool), mono (bool), preampDb (number), gainsDb ([10]number),
// preset (string), band ({"index":N,"gainDb":X}). Returns false if any present
// key failed to apply.
func SetEQJSON(js string) bool {
	var req struct {
		Enabled  *bool      `json:"enabled"`
		Mono     *bool      `json:"mono"`
		PreampDB *float64   `json:"preampDb"`
		GainsDB  *[]float64 `json:"gainsDb"`
		Preset   *string    `json:"preset"`
		Band     *struct {
			Index  int     `json:"index"`
			GainDB float64 `json:"gainDb"`
		} `json:"band"`
	}
	if err := json.Unmarshal([]byte(js), &req); err != nil {
		return false
	}
	p := curPlayer()
	if p == nil {
		return false
	}
	ok := true
	if req.Enabled != nil {
		p.SetEQEnabled(*req.Enabled)
	}
	if req.Mono != nil {
		p.SetMonoDownmix(*req.Mono)
	}
	if req.PreampDB != nil {
		p.SetEQPreamp(*req.PreampDB)
	}
	if req.Preset != nil && p.SetEQPreset(*req.Preset) != nil {
		ok = false
	}
	if req.GainsDB != nil && p.SetEQGains(*req.GainsDB) != nil {
		ok = false
	}
	if req.Band != nil && p.SetEQGain(req.Band.Index, req.Band.GainDB) != nil {
		ok = false
	}
	return ok
}

// ---- logout ----

// Logout tears the engine session down: stops playback, closes the control
// server (dropping web-remote pairing sessions and the old account's
// same-account auth), stops Connect-host advertising, and forgets the Deezer
// client. A later Init starts services fresh for the new account.
//
// A login still under way when it is called is dropped (its Init returns false); one
// that begins afterwards waits for the end of it and is not affected.
func Logout() {
	logouts.Add(1) // first: whoever logs in from now on is not the one leaving
	lifecycleMu.Lock()
	defer lifecycleMu.Unlock()
	resume := offlineLists.Suspend()
	defer resume()
	if err := offline.Remember(nil); err != nil {
		odlog.Warn("offline owner: %v", err)
	}

	// While a device plays this keeps the session saved when it was connected, so it
	// has to come before the device is released.
	listening.Close()
	if err := saveSession(curClient()); err != nil {
		odlog.Warn("save session: %v", err)
	}
	// Ends the playback, releases the Connect device and stops it (B8), and takes the
	// client away in one step: nothing can start with it afterwards. (C-08)
	replaceListener(func() { setClient(nil) })
	// Pairings and the profile choice belong to the person who logged out.
	peers.ForgetAll()
	_ = config.SaveProfileID("")

	hosts.StopAll()
	phoneClient, lanClient, dynamicLAN = nil, nil, false
	mu.Lock()
	srv := ctrlSrv
	adv := hostAdv
	ctrlSrv, ctrlSrvClient, hostAdv = nil, nil, nil
	ctrlCfg = control.Config{}
	mu.Unlock()
	servicesUp = false // the next Init starts them again
	bindHistoryOwner(nil)
	if adv != nil {
		adv.Close()
	}
	if srv != nil {
		srv.Close()
	}
}
