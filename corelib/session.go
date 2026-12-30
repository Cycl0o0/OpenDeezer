// Session restore, Family profiles and cache inspection.
package main

import "C"

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/audio"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/control"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/history"
	odlog "github.com/Cycl0o0/OpenDeezer/v4/internal/log"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/mediacache"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/offline"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/peers"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
)

// lifecycleMu makes each change of who is logged in, and of the control server that
// goes with it, one step: the end of DZInit, a logout, the end of a profile switch,
// and changing the remote-control or phone-remote settings. Otherwise a server that is
// still starting is published after the logout that should have closed it. It comes
// before every other lock, guard included. Never hold it during a login, which can
// take as long as the network does, or send a request with it: switchProfile takes it
// with the client's login lock held. The mobile bridge has the same.
var lifecycleMu sync.Mutex

// logouts counts the logouts, so that a login under way since before one of them can
// tell that it is no longer wanted.
var logouts atomic.Uint64

// held keeps the listener and the playback together: replaceListener changes both in one
// step, and saveSession reads both in one step. It comes after guard and before mu.
var held sync.Mutex

// ownerIf returns the listener logged in now if key is theirs. What belongs to the
// owner it returns stays theirs, whoever the client answers for a moment later.
func ownerIf(key string) (session.Owner, bool) {
	owner := session.OwnerOf(curClient())
	if key == "" || owner.Key() != key {
		return session.Owner{}, false
	}
	return owner, true
}

// listenerStays returns a check that the listener of this moment is still the one in
// use. A switch empties the queue with the lock of guard held, so whoever changes it for
// a phone runs the check under that lock too: the phone was paired with this listener.
func listenerStays() func() bool {
	c := curClient()
	owner := session.OwnerOf(c)
	return func() bool { return curClient() == c && session.OwnerOf(c) == owner }
}

// always is listenerStays for whoever listens by then: this device's own controls.
func always() bool { return true }

// clearSessionFor deletes the saved session of the listener with this key, or
// nothing when somebody else is logged in.
func clearSessionFor(key string) error {
	owner, is := ownerIf(key)
	if !is {
		return errOtherListener
	}
	return session.Clear(owner)
}

// resumeSessionFor is resumeSession for the listener with this key.
func resumeSessionFor(key string) error {
	owner, is := ownerIf(key)
	if !is {
		return errOtherListener
	}
	return resumeSessionOf(owner)
}

var errOtherListener = errors.New("another listener is logged in")

// saveSession stores where the listener c is logged in for left off, or with a nil c
// whoever is logged in now. It does nothing while a Connect device plays: that queue
// lives on the device. Nor does it when c has been replaced as the engine's client: what
// it played was saved then, and the queue is somebody else's now.
func saveSession(c *deezer.Client) error {
	if routedRemote() != nil {
		return nil
	}
	held.Lock()
	now := curClient()
	if c != nil && c != now {
		held.Unlock()
		return nil
	}
	owner := session.OwnerOf(now)
	var pos int64
	if p := curPlayer(); p != nil && (p.State() == audio.Playing || p.State() == audio.Paused) {
		pos = p.PositionMS()
		p.SaveProgress()
	}
	cur, kind := currentTrackSnapshot()
	queueMu.Lock()
	ts, idx := append([]deezer.Track(nil), engineQ.Tracks()...), engineQ.Index()
	queueMu.Unlock()
	held.Unlock()
	return session.Save(owner, session.Snapshot(ts, idx, cur, kind == history.KindEpisode, pos))
}

// resumeSession loads the saved queue and plays on from the saved position.
func resumeSession() error { return resumeSessionOf(session.OwnerOf(curClient())) }

func resumeSessionOf(owner session.Owner) error {
	if routedRemote() != nil {
		return errors.New("a Connect device is playing")
	}
	c, p := curClient(), curPlayer()
	if c == nil || p == nil {
		return errors.New("not logged in")
	}
	s := session.Load(owner)
	if s == nil {
		return errors.New("no saved session")
	}
	// In one step with the request: whoever signs out or switches from now on
	// supersedes it.
	req := beginPlayAt(func() bool { return curClient() == c && session.OwnerOf(c) == owner })
	if req == nil {
		return errors.New("another listener took over")
	}
	defer req.End()
	if err := engineLoadAndPlay(req, c, p, s.Queue(), s.Index); err != nil {
		return fmt.Errorf("could not start playback: %w", err)
	}
	if s.PositionMS > 0 {
		// Only into this track: a newer play may already have replaced it.
		_ = req.Do(func() { p.SeekMS(s.PositionMS) })
	}
	notifyControlState()
	return nil
}

// sessionJSON is the wire form of the saved session: its tracks, index and
// positionMs, or {} when there is none.
func sessionJSON() any {
	if s := session.Load(session.OwnerOf(curClient())); s != nil {
		return s
	}
	return map[string]any{}
}

// replaceListener ends the playback of the listener in use, here and on a Connect
// device, and empties the queue, so that the next listener on this device neither
// sees, saves nor controls the previous one's. What the previous one asked for and
// is still resolving won't start either. swap brings the next listener in, in the same
// step: nothing can start with the previous one's client, queue or device in between.
func replaceListener(swap func()) {
	var rc *control.Client
	var stop bool
	guard.Halt(func() {
		rc, _, stop = detachRemote() // first: from now on a late reply can't bring its track back
		held.Lock()                  // no save finds one listener's queue and the other one's name
		defer held.Unlock()
		clearPlayback()
		swap()
		stopSaves() // after swap: until then a new one is still for the last listener
	})
	if stop {
		// The device must not play on unattended, but it may take seconds to answer
		// and the next listener is waiting.
		go func() { _, _ = rc.Stop() }()
	}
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
	listening.Bind(session.OwnerOf(c).Key(), true, listeningSample)

	odlog.Info("logged in: %s (%s)", c.Account().Name, c.Account().Offer)
	// Start engine-hosted services (Discord RP + control API) once.
	startServices(c)
	// On a re-login with a different ARL, rebuild the control server around the
	// new client so an account switch stops serving the previous account's
	// library (startServices runs under a sync.Once and won't re-run). No-op on
	// the first login and on a same-account re-login.
	refreshControlServer(c)
	startTailnet(c)
	return true
}

// adoptClient makes c, which has just logged in, the client of the engine. When it
// is for another listener than before, the previous one's playback ends first.
func adoptClient(c *deezer.Client) {
	old := curClient()
	if old == nil || !old.LoggedIn() || session.OwnerOf(old) == session.OwnerOf(c) {
		setClient(c)
		return
	}
	if err := saveSession(old); err != nil {
		odlog.Warn("save session: %v", err)
	}
	replaceListener(func() { setClient(c) })
	if oldRoot, _ := old.Identity(); oldRoot != "" {
		if newRoot, _ := c.Identity(); newRoot != "" && newRoot != oldRoot {
			peers.ForgetAll()
		}
	}
}

// clearPlayback stops the player and empties the queue. Call it inside guard.Halt.
func clearPlayback() {
	clearAutoplayOffer()
	if p := curPlayer(); p != nil {
		noteTrackTransition(p)
		p.Stop()
	}
	clearPreloadedTrack()
	queueMu.Lock()
	flowSessions.Clear()
	engineQ.Set(nil, 0)
	queueMu.Unlock()
	setCurrentTrack(deezer.Track{}) // also notifies controllers
}

// logout ends the session of the listener logged in now, for a front end's Sign
// Out. It saves where they left off while the player still knows the position
// (stopping resets it; nothing is saved while a Connect device plays), then
// releases the device and empties the queue. With the queue and the current
// track gone, nothing later can save over that session: not the next login and
// not a save on quit. A stopped player reports position 0, so such a save put
// the listener back at the start of the song.
//
// Then it stops serving them: the control API and its LAN responder are closed,
// the devices paired for them are forgotten and the engine lets go of the
// logged-in client, so nothing answers for this account until someone logs in.
// A request already under way keeps the client it started with and finishes; a song
// being saved offline stops. A login
// still under way is dropped (its DZInit returns 0); one that begins afterwards waits
// for the end of the logout and is not affected.
func logout() {
	logouts.Add(1) // first: whoever logs in from now on is not the one leaving
	lifecycleMu.Lock()
	defer lifecycleMu.Unlock()
	resume := offlineLists.Suspend()
	defer resume()
	if err := offline.Remember(nil); err != nil {
		odlog.Warn("offline owner: %v", err)
	}
	c := curClient()
	if c == nil {
		return
	}
	if err := saveSession(c); err != nil {
		odlog.Warn("save session: %v", err)
	}
	// Ends the playback, releases the Connect device and lets go of the client in one
	// step: a play that is still resolving can't start after the listener has left.
	replaceListener(func() { setClient(nil) })
	listening.Close()
	stopTailnet()
	stopControlServer()
	peers.ForgetAll() // the next login can no longer tell whose they were
	bindHistoryOwner(nil)
	odlog.Info("logged out")
}

// forgetRemoteTrack clears the current track after a Connect device is released,
// unless it is the one this device's queue points at. The host's own music would
// otherwise be saved over the listener's session as a single track.
func forgetRemoteTrack() {
	queueMu.Lock()
	t, ok := engineQ.Current()
	queueMu.Unlock()
	if !ok || t.ID != currentTrack().ID {
		setCurrentTrack(deezer.Track{})
	}
}

// switchProfile makes the session continue as the Family profile id. saved is
// false if the choice could not be stored for the next launch.
//
// Until Deezer has accepted, everything goes on for the previous listener. The client
// answers for the next one from the moment the queue is empty, not before.
func switchProfile(id string) (saved bool, err error) {
	c := curClient()
	if c == nil {
		return false, errors.New("not logged in")
	}
	listening.Close()
	resume := offlineLists.Suspend()
	defer resume()
	err = c.SwitchProfileIn(id, func(root, profile string, enter func()) error {
		lifecycleMu.Lock() // only now: Deezer may take long to answer
		defer lifecycleMu.Unlock()
		if curClient() != c {
			return errors.New("the session was replaced in the meantime")
		}
		saved = enterProfile(c, session.FromIdentity(root, profile), enter)
		return nil
	})
	if err == nil {
		return saved, nil
	}
	lifecycleMu.Lock()
	defer lifecycleMu.Unlock()
	if curClient() == c { // a switch that fails after a logout must not restart presence
		listening.Bind(session.OwnerOf(c).Key(), true, listeningSample)
	}
	return false, err
}

// enterProfile is the end of switchProfile, with lifecycleMu held: c becomes next when
// it calls enter.
func enterProfile(c *deezer.Client, next session.Owner, enter func()) (saved bool) {
	// A Family switch can reuse the client and the account id. Invalidate
	// paired remotes before anything of the new listener can be read.
	hosts.RevokeGrants()
	if next != session.OwnerOf(c) {
		if err := saveSession(c); err != nil {
			odlog.Warn("save session: %v", err)
		}
		replaceListener(enter)
	} else {
		enter()
	}
	odlog.Info("switched Family profile")
	if err := offline.Remember(c); err != nil {
		odlog.Warn("offline owner: %v", err)
	}
	bindHistoryOwner(c)
	listening.Bind(session.OwnerOf(c).Key(), true, listeningSample)
	// The library now belongs to another user: don't keep serving the old one.
	refreshControlServer(c)
	if err := config.SaveProfileID(c.ProfileID()); err != nil {
		odlog.Warn("save profile: %v", err)
		return false
	}
	return true
}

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

// offlineMode is whether the engine runs without a Deezer session.
func offlineMode() bool {
	c := curClient()
	return c != nil && !c.LoggedIn()
}

// cacheJSON describes the media cache for a settings screen. Next to what is
// stored it says how the cache is set up, so "off", "on and empty" and "set but
// not applied" can be told apart: configuredMB is the saved setting, attachedMB
// the budget of the cache this process really opened (0 when none).
func cacheJSON() any {
	out := map[string]any{
		"enabled": false, "bytes": 0, "tracks": []mediacache.CachedTrack{},
		"configuredMB": config.LoadMedia().MediaCacheMB, "attachedMB": 0,
		"dir": "", "entries": 0, "orphanBodies": 0, "pinnedBytes": 0,
		"lastError": lastCacheError(),
	}
	mc := curMediaCache()
	if dir, err := mediaCacheDir(); err == nil {
		out["dir"] = dir // where it would be opened
		if mc == nil {
			out["bytes"] = mediacache.DirBytes(dir) // off, but still taking space
		}
	}
	if mc != nil {
		in := mc.Info()
		out["enabled"], out["bytes"], out["tracks"] = true, in.Bytes, mc.TracksFor(offlineLists.Listener())
		out["attachedMB"], out["dir"] = in.MaxBytes>>20, in.Dir
		out["entries"], out["orphanBodies"], out["pinnedBytes"] = in.Entries, in.OrphanBodies, in.PinnedBytes
	}
	return out
}

// cacheErr is the most recent media-cache failure of this process, for
// DZCacheJSON's lastError: the cache could not be opened, or an offline download
// failed. Its own lock, since the cache is attached with mu held.
var (
	cacheErrMu sync.Mutex
	cacheErr   string
)

// noteCacheError records err as the last cache failure; nil clears it. The text
// is shown in settings and copied into bug reports, and a network error quotes
// the request URL with its api_token, so it is stored redacted.
func noteCacheError(err error) {
	msg := ""
	if err != nil {
		msg = odlog.Redact(err.Error())
	}
	cacheErrMu.Lock()
	cacheErr = msg
	cacheErrMu.Unlock()
}

func lastCacheError() string {
	cacheErrMu.Lock()
	defer cacheErrMu.Unlock()
	return cacheErr
}

// errCacheOff is DZDownloadForOffline's answer when no cache is attached.
var errCacheOff = errors.New("media cache disabled (set mediaCacheMB in media.json)")

// offlineCode names the offline-download failures an app acts on: cache_off (no
// cache attached), busy (the track is being stored right now, usually because
// it is playing), too_large (it can never fit the cache budget), full (the
// tracks already kept offline leave no room for it) and not_cacheable (preview,
// unencrypted or replaced track). "" for any other.
func offlineCode(err error) string {
	switch {
	case errors.Is(err, errCacheOff):
		return "cache_off"
	case errors.Is(err, mediacache.ErrBusy):
		return "busy"
	case errors.Is(err, mediacache.ErrTooLarge):
		return "too_large"
	case errors.Is(err, mediacache.ErrFull):
		return "full"
	case errors.Is(err, deezer.ErrNotCacheable):
		return "not_cacheable"
	}
	return ""
}

// offlineFailure is the answer to a failed offline download: the message under
// "error", readable as it is in every other answer, and for the failures
// offlineCode knows a "code" next to it. The code stays out of the message
// because most front ends show the message as it comes.
func offlineFailure(err error) map[string]string {
	out := map[string]string{"error": err.Error()}
	if code := offlineCode(err); code != "" {
		out["code"] = code
	}
	return out
}

// ---- exports ----

// DZSessionSave stores the queue, the current track and the position for the
// listener logged in now. Call it on quit, and when the app goes to the
// background. With nothing played it keeps the previous session. Returns 1
// unless writing failed.
//
//export DZSessionSave
func DZSessionSave() C.int {
	if err := saveSession(nil); err != nil {
		odlog.Warn("save session: %v", err)
		return 0
	}
	return 1
}

// DZLogout ends the session of the listener logged in now: it saves where they
// left off, stops playback, leaves a Connect device and empties the queue, then
// closes the control API (remote control, the phone web remote, Connect) and
// forgets the login, as if DZInit had not been called. The next DZInit starts
// the control API again when the settings enable it. Call it when the listener
// signs out, instead of DZSessionSave and DZStop, and wait for it before the
// next DZInit. Blocking: call it off the UI thread. A Connect device is told to
// stop in the background.
//
//export DZLogout
func DZLogout() { logout() }

// DZSessionJSON returns the saved session of the listener logged in now as
// {"tracks":[...],"index":I,"positionMs":N} (tracks in the shared wire shape), or
// {} when there is nothing to resume. Offer it as a Resume action; never resume
// without being asked. Release with DZFree.
//
//export DZSessionJSON
func DZSessionJSON() *C.char { return jsonStr(sessionJSON(), nil) }

// DZSessionResume loads that session into the engine queue and plays on from the
// saved position. Adopt the queue with DZQueueJSON afterwards. Returns 1 when
// playback started. Blocking: call it off the UI thread.
//
//export DZSessionResume
func DZSessionResume() C.int {
	if err := resumeSession(); err != nil {
		odlog.Warn("resume session: %v", err)
		return 0
	}
	return 1
}

// DZSessionResumeFor is DZSessionResume for the listener with this DZListenerKey.
// Returns 0 and starts nothing when somebody else is logged in by now.
//
//export DZSessionResumeFor
func DZSessionResumeFor(listener *C.char) C.int {
	if err := resumeSessionFor(C.GoString(listener)); err != nil {
		odlog.Warn("resume session: %v", err)
		return 0
	}
	return 1
}

// DZSessionClearFor deletes the saved session of the listener with this
// DZListenerKey. Take the key when they ask, before the work is queued. Returns 0
// when deleting failed, and when somebody else is logged in by now.
//
//export DZSessionClearFor
func DZSessionClearFor(listener *C.char) C.int {
	if err := clearSessionFor(C.GoString(listener)); err != nil {
		odlog.Warn("clear session: %v", err)
		return 0
	}
	return 1
}

// DZSessionClear deletes the saved session of whoever is logged in when it runs.
// Prefer DZSessionClearFor. Returns 1 unless deleting failed.
//
//export DZSessionClear
func DZSessionClear() C.int {
	if err := session.Clear(session.OwnerOf(curClient())); err != nil {
		odlog.Warn("clear session: %v", err)
		return 0
	}
	return 1
}

// DZOfflineMode returns 1 while the engine runs without a Deezer session: the
// last DZInit found no network (it returned 0 and DZLoginErrorKind is 2), and no
// earlier one had logged in. In that state DZPlay, DZPreload and the engine queue
// play the tracks DZCacheJSON lists and refuse every other one; whatever needs
// Deezer (library, search, lyrics, Flow) fails as it does when the network drops.
// Nothing is recorded in the history and no session is saved, because nobody is
// logged in. Call DZInit again to go online; what is playing keeps playing.
//
//export DZOfflineMode
func DZOfflineMode() C.int {
	if offlineMode() {
		return 1
	}
	return 0
}

// DZCacheJSON describes the media cache: {"enabled":bool,"bytes":N,"tracks":
// [{"id","format","bytes","title","artist","durationMs","pinned"}]}, most
// recently used first. The tracks are those that play with zero network; bytes
// counts everything stored. title and artist are "" and durationMs is 0 when
// unknown. pinned tracks were kept with DZDownloadForOffline; the others were
// streamed and leave when the space is needed. It needs no login. Release with
// DZFree.
//
// It also reports how the cache is set up: "configuredMB" (the saved setting),
// "attachedMB" (the budget in effect, 0 when the cache is off or could not be
// opened), "dir" (its directory), "entries" (stored bodies), "orphanBodies"
// (bodies without metadata: they spare a download but can't play offline, so
// they are not in "tracks"), "pinnedBytes" (what was kept on request, which
// eviction leaves alone; above the budget when that was lowered since) and
// "lastError" (the last cache failure of this process, "" when none). While the
// cache is off, "bytes" is what it still occupies on disk.
//
//export DZCacheJSON
func DZCacheJSON() *C.char { return jsonStr(cacheJSON(), nil) }

// DZCacheRemove deletes a track from the media cache. Returns 1 if it was there.
//
//export DZCacheRemove
func DZCacheRemove(trackID *C.char) C.int {
	if mc := curMediaCache(); mc != nil && mc.RemoveTrack(C.GoString(trackID)) {
		return 1
	}
	return 0
}

// DZCacheClear empties the media cache, also while it is off. Returns 1 on
// success.
//
//export DZCacheClear
func DZCacheClear() C.int { return ok(clearMediaCache()) }

// DZCacheVersion returns a counter that moves whenever DZCacheJSON's tracks may
// have changed: a track became playable offline, was evicted or was removed, the
// cache was switched on or off, or the listener changed. Poll with DZState
// and reload DZCacheJSON only when it moves.
//
//export DZCacheVersion
func DZCacheVersion() C.longlong { return C.longlong(offlineLists.CacheVersion()) }
