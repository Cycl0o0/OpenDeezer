package odmobile

import (
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/audio"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/bridge"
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
	})
	if stop {
		// The device must not play on unattended, but it may take seconds to answer
		// and the next listener is waiting.
		go func() { _, _ = rc.Stop() }()
	}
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

// SaveProfileFor stores the profile in use for the next launch once more, after
// SwitchProfile returned 2. It never switches: false when somebody else than the
// listener with this LibraryListener key is logged in by now, or saving failed.
func SaveProfileFor(listener string) bool {
	lifecycleMu.Lock()
	defer lifecycleMu.Unlock()
	c := curClient()
	if c == nil {
		return false
	}
	root, profile := c.Identity()
	if listener == "" || session.FromIdentity(root, profile).Key() != listener {
		return false
	}
	// A switch that ends later takes the lock after this, and stores its own.
	return ok(config.SaveProfileID(profile))
}

// saveActiveProfile stores id for the next launch when c already plays as it: that is
// the app trying again to save a choice. It needs no network, and it must disturb
// neither the playback nor a download.
func saveActiveProfile(c *deezer.Client, id string) (active, saved bool) {
	playsAs := func() bool {
		chosen := c.ProfileID() // "" is the account's own profile
		return id != "" && c.UserID() == id && (chosen == "" || chosen == id)
	}
	if !playsAs() {
		return false, false // a real switch must not wait for the lock here
	}
	lifecycleMu.Lock()
	defer lifecycleMu.Unlock()
	if curClient() != c || !playsAs() {
		return false, false
	}
	if err := config.SaveProfileID(id); err != nil {
		odlog.Warn("save profile: %v", err)
		return true, false
	}
	return true, true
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
	if active, saved := saveActiveProfile(c, strings.TrimSpace(id)); active {
		return saved, nil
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
		listening.Bind(session.OwnerOf(c).Key(), false, listeningSample)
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
	listening.Bind(session.OwnerOf(c).Key(), false, listeningSample)
	// The library now belongs to another user: don't keep serving the old one.
	refreshControlServer(c)
	if err := config.SaveProfileID(c.ProfileID()); err != nil {
		odlog.Warn("save profile: %v", err)
		return false
	}
	return true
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
		out["enabled"], out["bytes"], out["tracks"] = true, in.Bytes, mc.TracksFor(OfflineListenerKey())
		out["attachedMB"], out["dir"] = in.MaxBytes>>20, in.Dir
		out["entries"], out["orphanBodies"], out["pinnedBytes"] = in.Entries, in.OrphanBodies, in.PinnedBytes
	}
	return out
}

// cacheErr is the most recent media-cache failure of this process, for
// CacheJSON's lastError: the cache could not be opened, or an offline download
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

// errCacheOff is DownloadForOffline's answer when no cache is attached.
var errCacheOff = errors.New("media cache disabled")

var errDownloadNetwork = offline.ErrNetwork

// offlineCode names the offline-download failures an app acts on: cache_off (no
// cache attached), busy (the track is being stored right now, usually because
// it is playing), too_large (it can never fit the cache budget), full (the
// tracks already kept offline leave no room for it) and not_cacheable (preview,
// unencrypted or replaced track), network_policy (route restricted). "" for any other.
func offlineCode(err error) string {
	switch {
	case errors.Is(err, errDownloadNetwork):
		return "network_policy"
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

// SaveSession stores the queue, the current track and the position for the
// listener logged in now. Call it when the app goes to the background. With
// nothing played it keeps the previous session.
func SaveSession() bool {
	if err := saveSession(nil); err != nil {
		odlog.Warn("save session: %v", err)
		return false
	}
	return true
}

// SessionJSON returns the saved session of the listener logged in now as
// {"tracks":[...],"index":I,"positionMs":N}, or {} when there is nothing to
// resume. Offer it as a Resume action; never resume without being asked.
func SessionJSON() string { return jstr(sessionJSON(), nil) }

// ResumeSession loads that session into the engine queue and plays on from the
// saved position. Adopt the queue with QueueJSON afterwards. Returns true when
// playback started. Call it off the UI thread.
func ResumeSession() bool {
	if err := resumeSession(); err != nil {
		odlog.Warn("resume session: %v", err)
		return false
	}
	return true
}

// ResumeSessionFor is ResumeSession for the listener with this LibraryListener key.
// It starts nothing when somebody else is logged in by now.
func ResumeSessionFor(listener string) bool {
	if err := resumeSessionFor(listener); err != nil {
		odlog.Warn("resume session: %v", err)
		return false
	}
	return true
}

// ClearSessionFor deletes the saved session of the listener with this
// LibraryListener key. Take the key when they ask, before the work is queued.
// Returns false when deleting failed, and when somebody else is logged in by now.
func ClearSessionFor(listener string) bool { return ok(clearSessionFor(listener)) }

// ClearSession deletes the saved session of whoever is logged in when it runs.
// Prefer ClearSessionFor.
func ClearSession() bool { return ok(session.Clear(session.OwnerOf(curClient()))) }

// Profiles lists the Deezer Family profiles this session can switch to:
// [{userId, name, picture, pictureUrl, isKid, isAdmin, current}]. A non-Family
// account returns []. Call it off the UI thread.
func Profiles() string {
	c := curClient()
	if c == nil {
		return jstr(nil, errors.New("not logged in"))
	}
	ps, err := c.Profiles()
	return jstr(bridge.FromProfiles(ps), err)
}

// SwitchProfile makes the session continue as another Family profile. Playback
// stops and the queue is emptied; the profile's own session can be resumed.
// Returns 0 on failure (the old profile is kept), 1 when switched, 2 when
// switched but not remembered for the next launch. Call it off the UI thread.
func SwitchProfile(userID string) int {
	saved, err := switchProfile(userID)
	switch {
	case err != nil:
		odlog.Warn("switch profile: %v", err)
		return 0
	case !saved:
		return 2
	}
	return 1
}

// CacheJSON describes the media cache: {"enabled":bool,"bytes":N,"tracks":
// [{"id","format","bytes","title","artist","durationMs","pinned"}]}, most
// recently used first. The tracks are those that play with zero network; bytes
// counts everything stored. title and artist are "" and durationMs is 0 when
// unknown. pinned tracks were kept with DownloadForOffline; the others were
// streamed and leave when the space is needed. It needs no login.
//
// It also reports how the cache is set up: "configuredMB" (the saved setting),
// "attachedMB" (the budget in effect, 0 when the cache is off or could not be
// opened), "dir" (its directory), "entries" (stored bodies), "orphanBodies"
// (bodies without metadata: they spare a download but can't play offline, so
// they are not in "tracks"), "pinnedBytes" (what was kept on request, which
// eviction leaves alone; above the budget when that was lowered since) and
// "lastError" (the last cache failure of this process, "" when none). While the
// cache is off, "bytes" is what it still occupies on disk.
func CacheJSON() string { return jstr(cacheJSON(), nil) }

// RemoveCachedTrack deletes a track from the media cache and reports whether it
// was there.
func RemoveCachedTrack(id string) bool {
	mc := curMediaCache()
	return mc != nil && mc.RemoveTrack(id)
}

// ClearMediaCache empties the media cache, also while it is off.
func ClearMediaCache() bool { return ok(clearMediaCache()) }

// CacheVersion returns a counter that moves whenever CacheJSON's tracks may have
// changed: a track became playable offline, was evicted or was removed, the
// cache was switched on or off, or the listener changed. Poll with State
// and reload CacheJSON only when it moves.
func CacheVersion() int64 {
	return offlineLists.CacheVersion()
}
