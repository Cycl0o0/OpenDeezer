package main

// Starting, stopping and preloading on the local player. Everything here goes
// through guard, so a stream that resolves late can't override a newer play, a
// Stop, a queue edit or a change of listener.

import (
	"errors"
	"sync/atomic"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/audio"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	odlog "github.com/Cycl0o0/OpenDeezer/v4/internal/log"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/nativeflow"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/playguard"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/podcasts"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/queue"
)

// guard orders the requests for the local player. Its lock comes before every
// other lock of this package: never call it while holding mu, curMu, queueMu or
// preloadMu.
var guard = playguard.New()

// flowSessions shares the queue lock with the local mirror. Activation and tail
// appends are ordered with preload and device changes.
var flowSessions nativeflow.Store

func accessFlow(write bool, fn func(*deezer.Client, *queue.Queue)) {
	access := func() bool {
		mu.Lock()
		defer mu.Unlock()
		queueMu.Lock()
		defer queueMu.Unlock()
		if remoteCli != nil {
			fn(client, nil)
			return false
		}
		before := engineQ.Version()
		fn(client, engineQ)
		return before != engineQ.Version()
	}
	if !write {
		access()
		return
	}
	guard.ChangeNextIf(func() bool {
		if !access() {
			return false
		}
		dropWrongPreload()
		return true
	})
}

func flowRequest(listener, request string) nativeflow.Result {
	result := flowSessions.Call(accessFlow, listener, request)
	if result.Status == "ok" && result.Version != 0 {
		notifyControlState()
	}
	return result
}

// queuesReplaced counts the queues a controller put in place of the engine queue
// (POST /queue/set). See queueRefuses.
var queuesReplaced atomic.Uint64

// playStream starts a resolved stream on the player. Tests replace it, since a
// real player needs an audio device.
var playStream = (*audio.Player).Play

// beginPlay registers a request to play. Whatever was preloaded no longer comes
// next: the current track must not run into it while the pick resolves.
func beginPlay() *playguard.Play {
	return beginPlayAt(func() bool { return true })
}

// beginPlayAt is beginPlay for a request that moves the queue cursor, or that only
// counts under some condition; it returns nil when move reports that there is nothing
// to move to.
func beginPlayAt(move func() bool) *playguard.Play {
	return guard.BeginWith(func() bool {
		if !move() {
			return false
		}
		dropPreload()
		return true
	})
}

// started maps the result of a play to what the C API reports. Being replaced by
// something newer is not a failure to show the user.
func started(err error) bool {
	return err == nil || errors.Is(err, playguard.ErrSuperseded)
}

// playTrack plays one track, on the routed Connect device when there is one.
func playTrack(id string, durationMS int64) error {
	req := beginPlay()
	defer req.End()
	if rc := routedRemote(); rc != nil {
		if playsOwnMusic() {
			return errOwnMusic
		}
		st, err := rc.PlayTrack(id)
		if err != nil {
			return err
		}
		setRemoteState(rc, st)
		return nil
	}
	c, p := curClient(), curPlayer()
	if c == nil || p == nil {
		return errNotReady
	}
	// Only the id and the duration are known here; the rest (title, artist, album)
	// follows asynchronously.
	listener := c.LibraryWriter() // before the start, which fails if somebody else takes over
	if err := engineStart(c, p, deezer.Track{ID: id, DurationMS: durationMS}, req); err != nil {
		return err
	}
	go fetchTrackMeta(c, id)
	// Report the play to Deezer (log.listen), like the web player — free-tier ad
	// accounting + artist play-counts depend on it. Best-effort, off the hot path.
	go func() { _ = listener.NowPlaying(id) }()
	return nil
}

// errEpisodeOnDevice refuses an episode while a Connect device is connected. Devices
// can only be asked to play tracks, and an episode started here instead would play
// over the device's music, with Pause, Stop and Seek going to the device.
var errEpisodeOnDevice = errors.New("episodes can't play on a Connect device: disconnect it first")

// playEpisode plays a podcast episode (a plain stream) on this device.
func playEpisode(id string, durationMS int64) error {
	// In one step with the request: a device that connects from now on supersedes it.
	req := beginPlayAt(func() bool { return routedRemote() == nil })
	if req == nil {
		odlog.Warn("episode %s: %v", id, errEpisodeOnDevice)
		return errEpisodeOnDevice
	}
	defer req.End()
	c, p := curClient(), curPlayer()
	if c == nil || p == nil {
		return errNotReady
	}
	replaced := queuesReplaced.Load()
	owner := podcasts.For(c)
	plan, err := c.PodcastEpisodeStream(id)
	if err != nil {
		return err
	}
	// setCurrentEpisode (not setCurrentTrack) tags the media kind, so that this
	// listen lands in history as Kind="episode" and native history screens replay
	// it via DZPlayEpisode.
	ep := deezer.Track{ID: id, DurationMS: durationMS}
	if err := commitPlay(req, p, plan, ep, replaced, &owner); err != nil {
		return err
	}
	go fetchEpisodeMeta(c, id)
	return nil
}

// engineStart resolves a stream for t and starts it for req, recording it as the
// current track. It returns playguard.ErrSuperseded, and leaves the player alone,
// when something newer took over while the stream was resolving. Blocking (network
// round-trip); callers must be off the realtime audio path.
func engineStart(c *deezer.Client, p *audio.Player, t deezer.Track, req *playguard.Play) error {
	replaced := queuesReplaced.Load()
	if t.Kind == "episode" {
		owner := podcasts.For(c)
		plan, err := c.PodcastEpisodeStream(t.ID)
		if err != nil {
			return err
		}
		return commitPlay(req, p, plan, t, replaced, &owner)
	}
	plan, err := preparePlan(c, t.ID)
	if req.Superseded() {
		return playguard.ErrSuperseded // rather than the error of a track nobody wants anymore
	}
	if err != nil {
		return err
	}
	return commitPlay(req, p, plan, t, replaced, nil)
}

// commitPlay swaps the resolved stream in and records t as
// what is playing. replaced is the value of queuesReplaced before resolving.
func commitPlay(req *playguard.Play, p *audio.Player, plan *deezer.StreamPlan, t deezer.Track, replaced uint64, episodeOwner *podcasts.Store) error {
	return req.Commit(func() error {
		// The callers send a play to the Connect device when there is one, but one may
		// have connected since they looked. Nothing starts here while it is connected.
		if routedRemote() != nil || queueRefuses(t.ID, replaced) {
			return playguard.ErrSuperseded
		}
		noteTrackTransition(p) // record the outgoing listen before the swap
		setCurrent := setCurrentTrack
		var startErr error
		if episodeOwner != nil {
			setCurrent = setCurrentEpisode
			startErr = p.PlayWithProgress(plan, t.DurationMS, episodeOwner.Begin(t.ID))
		} else {
			startErr = playStream(p, plan, t.DurationMS)
		}
		if startErr != nil {
			return startErr
		}
		clearPreloadedTrack() // the swap discarded any pending preload; drop its stash too
		setCurrent(t)
		return nil
	})
}

// queueRefuses reports whether a controller replaced the queue since replaced was
// read, with one that doesn't contain id: starting it now would play something no
// controller shows. The GUIs' own DZQueueSet doesn't count. They mirror their queue
// at the same time as they ask for the track, in either order, and never use it to
// take a play back.
func queueRefuses(id string, replaced uint64) bool {
	if queuesReplaced.Load() == replaced {
		return false
	}
	queueMu.Lock()
	defer queueMu.Unlock()
	for _, t := range engineQ.Tracks() {
		if t.ID == id {
			return false
		}
	}
	return true
}

// stopPlayback stops the local player and cancels whatever was about to start.
func stopPlayback() { stopPlaybackIf(always) }

func stopPlaybackIf(stays func() bool) {
	guard.HaltIf(stays, func() {
		withPlayer(func(p *audio.Player) {
			// Record the in-progress listen before halting: the next Play sees the
			// player Stopped and skips recording, so this is the only chance.
			noteTrackTransition(p)
			p.Stop()
		})
		clearPreloadedTrack()
	})
	notifyControlState()
}

// ---- preload ----

// preloadTrack resolves a track and arms it on the player for a gapless or
// crossfaded transition after the current one. It returns playguard.ErrSuperseded
// when that track no longer comes next.
func preloadTrack(id string, durationMS int64) error {
	next := guard.BeginNext()
	if routedRemote() != nil {
		return nil // the device plays its own audio: nothing to preload here
	}
	c, p := curClient(), curPlayer()
	if c == nil || p == nil {
		return errNotReady
	}
	plan, err := preparePlan(c, id)
	if err != nil {
		return err
	}
	return next.Commit(func() playguard.Verdict { return nextInQueue(id) }, func() {
		p.Preload(plan, durationMS)
		// Stash the armed track's identity, so that a gapless promote can move
		// now-playing onto it even when the GUI never synced its queue.
		setPreloadedTrack(deezer.Track{ID: id, DurationMS: durationMS})
	})
}

// nextInQueue asks the engine queue whether id comes after what is playing. It has
// no opinion while its cursor is not on the playing track.
func nextInQueue(id string) playguard.Verdict {
	playing := currentTrack().ID
	queueMu.Lock()
	defer queueMu.Unlock()
	if cur, ok := engineQ.Current(); !ok || cur.ID == "" || cur.ID != playing {
		return playguard.Unknown
	}
	if t, ok := engineQ.PeekNext(); ok && t.ID == id {
		return playguard.Follows
	}
	return playguard.Differs
}

// clearEnginePreload discards the player's armed preload AND its stashed identity
// together, so the two can never disagree, along with a preload still resolving
// that the queue doesn't confirm. Use it on every path where the upcoming track is
// no longer determined (queue edits, repeat/shuffle toggles).
func clearEnginePreload() { guard.ChangeNext(dropPreload) }

// dropPreload is clearEnginePreload for callers already inside guard.
func dropPreload() {
	withPlayer(func(p *audio.Player) { p.ClearPreload() })
	clearPreloadedTrack()
}

// dropWrongPreload discards the armed preload if the queue says that another track
// comes next. Call it inside guard.
func dropWrongPreload() {
	preloadMu.Lock()
	id := preloadedTrack.ID
	preloadMu.Unlock()
	if id != "" && nextInQueue(id) == playguard.Differs {
		dropPreload()
	}
}
