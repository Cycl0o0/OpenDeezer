// Session restore, Family profiles and cache inspection.
package main

import "C"

import (
	"errors"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/audio"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/history"
	odlog "github.com/Cycl0o0/OpenDeezer/v4/internal/log"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/mediacache"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
)

// saveSession stores where the listener c is logged in as left off. It does
// nothing while a Connect device plays: that queue lives on the device.
func saveSession(c *deezer.Client) error {
	if routedRemote() != nil {
		return nil
	}
	var pos int64
	if p := curPlayer(); p != nil && (p.State() == audio.Playing || p.State() == audio.Paused) {
		pos = p.PositionMS()
	}
	cur, kind := currentTrackSnapshot()
	queueMu.Lock()
	ts, idx := append([]deezer.Track(nil), engineQ.Tracks()...), engineQ.Index()
	queueMu.Unlock()
	return session.Save(session.OwnerOf(c), session.Snapshot(ts, idx, cur, kind == history.KindEpisode, pos))
}

// resumeSession loads the saved queue and plays on from the saved position.
func resumeSession() error {
	if routedRemote() != nil {
		return errors.New("a Connect device is playing")
	}
	c, p := curClient(), curPlayer()
	if c == nil || p == nil {
		return errors.New("not logged in")
	}
	s := session.Load(session.OwnerOf(c))
	if s == nil {
		return errors.New("no saved session")
	}
	if !engineLoadAndPlay(c, p, s.Queue(), s.Index) {
		return errors.New("could not start playback")
	}
	if s.PositionMS > 0 {
		p.SeekMS(s.PositionMS)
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

// dropPlayback stops playback and empties the queue, so that the next listener
// on this device neither sees nor saves the previous one's.
func dropPlayback() {
	if p := curPlayer(); p != nil {
		noteTrackTransition(p)
		p.Stop()
	}
	queueMu.Lock()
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

// switchProfile makes the session continue as the Family profile id. saved is
// false if the choice could not be stored for the next launch.
func switchProfile(id string) (saved bool, err error) {
	c := curClient()
	if c == nil {
		return false, errors.New("not logged in")
	}
	before := session.OwnerOf(c)
	if err := saveSession(c); err != nil {
		odlog.Warn("save session: %v", err)
	}
	if err := c.SwitchProfile(id); err != nil {
		return false, err
	}
	odlog.Info("switched Family profile")
	if session.OwnerOf(c) != before {
		dropPlayback()
	}
	bindHistoryOwner(c)
	// The library now belongs to another user: don't keep serving the old one.
	refreshControlServer(c)
	if err := config.SaveProfileID(id); err != nil {
		odlog.Warn("save profile: %v", err)
		return false, nil
	}
	return true, nil
}

// cacheJSON describes the media cache for a settings screen.
func cacheJSON() any {
	mc := curMediaCache()
	if mc == nil {
		return map[string]any{"enabled": false, "bytes": 0, "tracks": []mediacache.CachedTrack{}}
	}
	_, bytes := mc.Stats()
	return map[string]any{"enabled": true, "bytes": bytes, "tracks": mc.Tracks()}
}

// ---- exports ----

// DZSessionSave stores the queue, the current track and the position for the
// listener logged in now. Call it on quit, and when the app goes to the
// background. With nothing played it keeps the previous session. Returns 1
// unless writing failed.
//
//export DZSessionSave
func DZSessionSave() C.int {
	if err := saveSession(curClient()); err != nil {
		odlog.Warn("save session: %v", err)
		return 0
	}
	return 1
}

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

// DZSessionClear deletes the saved session. Returns 1 unless deleting failed.
//
//export DZSessionClear
func DZSessionClear() C.int {
	if err := session.Clear(session.OwnerOf(curClient())); err != nil {
		odlog.Warn("clear session: %v", err)
		return 0
	}
	return 1
}

// DZCacheJSON describes the media cache: {"enabled":bool,"bytes":N,"tracks":
// [{"id","format","bytes","title","artist"}]}, most recently used first. The
// tracks are those that play with zero network; bytes counts everything stored.
// title and artist are "" when unknown. Release with DZFree.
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

// DZCacheClear empties the media cache. Returns 1 on success.
//
//export DZCacheClear
func DZCacheClear() C.int {
	if mc := curMediaCache(); mc != nil && mc.Clear() == nil {
		return 1
	}
	return 0
}
