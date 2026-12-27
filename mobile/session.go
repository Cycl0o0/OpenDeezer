package odmobile

import (
	"errors"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/audio"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/bridge"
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

// SaveSession stores the queue, the current track and the position for the
// listener logged in now. Call it when the app goes to the background. With
// nothing played it keeps the previous session.
func SaveSession() bool {
	if err := saveSession(curClient()); err != nil {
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

// ClearSession deletes the saved session.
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
// [{"id","format","bytes","title","artist"}]}, most recently used first. The
// tracks are those that play with zero network; bytes counts everything stored.
// title and artist are "" when unknown.
func CacheJSON() string { return jstr(cacheJSON(), nil) }

// RemoveCachedTrack deletes a track from the media cache and reports whether it
// was there.
func RemoveCachedTrack(id string) bool {
	mc := curMediaCache()
	return mc != nil && mc.RemoveTrack(id)
}

// ClearMediaCache empties the media cache.
func ClearMediaCache() bool {
	mc := curMediaCache()
	return mc != nil && mc.Clear() == nil
}
