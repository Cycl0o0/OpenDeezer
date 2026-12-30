package odmobile

// Starting, stopping and preloading on the local player. Everything here goes
// through guard, so a stream that resolves late can't override a newer play, a
// Stop, a queue edit or a change of listener. corelib/play.go is the desktop twin.

import (
	"errors"
	"fmt"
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

func setClient(c *deezer.Client) {
	mu.Lock()
	queueMu.Lock()
	flowSessions.Clear()
	queueMu.Unlock()
	offlineLists.Bind(c, "")
	client = c
	mu.Unlock()
}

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

// started reports whether err leaves nothing to tell the user: the play started,
// or something newer took its place.
func started(err error) bool {
	return err == nil || errors.Is(err, playguard.ErrSuperseded)
}

// errOwnMusic refuses to send a song to a device that plays its own queue.
var errOwnMusic = errors.New("this device plays its own music")

// playTrack plays one track for req, on the routed Connect device when there is
// one.
func playTrack(req *playguard.Play, id string, durationMS int64) error {
	if rc := routedRemote(); rc != nil {
		if ConnectedOwnMusic() {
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
		return errors.New("engine not ready")
	}
	// Only the id and the duration are known here; the rest (title, artist, album)
	// follows asynchronously.
	listener := c.LibraryWriter() // before the start, which fails if somebody else takes over
	gen, err := engineStart(c, p, deezer.Track{ID: id, DurationMS: durationMS}, req)
	if err != nil {
		return err
	}
	go fetchTrackMeta(c, id, gen)
	// Report the play (log.listen) like the web player — free-tier ad accounting +
	// artist play-counts depend on it. Best-effort, off the hot path.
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
		return errors.New("engine not ready")
	}
	replaced := queuesReplaced.Load()
	owner := podcasts.For(c)
	plan, err := c.PodcastEpisodeStream(id)
	if err != nil {
		odlog.Warn("episode %s: %v", id, err)
		return err
	}
	// setCurrentEpisode (not setCurrentTrack) tags the media kind so this listen
	// lands in history as Kind="episode" and native history replays it via
	// PlayEpisodeMS rather than the music-track resolver.
	gen, err := commitPlay(req, p, plan, deezer.Track{ID: id, DurationMS: durationMS}, replaced, &owner)
	if err != nil {
		return err
	}
	go fetchEpisodeMeta(c, id, gen)
	return nil
}

// engineStart resolves a stream for t and starts it for req, recording it as the
// current track; gen is what setCurrentTrack returned. It returns
// playguard.ErrSuperseded, and leaves the player alone, when something newer took
// over while the stream was resolving. Blocking (network round-trip).
func engineStart(c *deezer.Client, p *audio.Player, t deezer.Track, req *playguard.Play) (gen uint64, err error) {
	replaced := queuesReplaced.Load()
	if t.Kind == "episode" {
		owner := podcasts.For(c)
		plan, err := c.PodcastEpisodeStream(t.ID)
		if err != nil {
			return 0, err
		}
		return commitPlay(req, p, plan, t, replaced, &owner)
	}
	plan, err := preparePlan(c, t.ID)
	if req.Superseded() {
		return 0, playguard.ErrSuperseded // rather than the error of a track nobody wants anymore
	}
	if err != nil {
		odlog.Warn("resolve %s: %v", t.ID, err)
		return 0, err
	}
	return commitPlay(req, p, plan, t, replaced, nil)
}

// commitPlay swaps the resolved stream in and records t as
// what is playing. replaced is the value of queuesReplaced before resolving.
func commitPlay(req *playguard.Play, p *audio.Player, plan *deezer.StreamPlan, t deezer.Track, replaced uint64, episodeOwner *podcasts.Store) (gen uint64, err error) {
	err = req.Commit(func() error {
		// The callers send a play to the Connect device when there is one, but one may
		// have connected since they looked. Nothing starts here while it is connected.
		if routedRemote() != nil || queueRefuses(t.ID, replaced) {
			return playguard.ErrSuperseded
		}
		noteTrackTransition(p) // record the outgoing listen before the swap
		notePlayBase()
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
		gen = setCurrent(t)
		return nil
	})
	return gen, err
}

// queueRefuses reports whether a controller replaced the queue since replaced was
// read, with one that doesn't contain id: starting it now would play something no
// controller shows. The app's own SetQueueJSON doesn't count. It mirrors the app's
// queue at the same time as the app asks for the track, in either order, and is
// never used to take a play back.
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
		if p := curPlayer(); p != nil {
			// Record the in-progress listen before halting: the next Play sees the
			// player Stopped and skips recording, so this is the only chance.
			noteTrackTransition(p)
			p.Stop()
		}
		clearPreloadedTrack()
	})
	notifyControlState()
}

// ---- preload ----

// Preload resolves trackID's stream (exactly like Play does) and arms the
// player's preload, so the transition after the current track ends is gapless /
// crossfaded instead of a full network re-resolve at track end. No-op when both
// gapless and crossfade are off, or when routed to a Connect device. Blocking
// (network round-trip) — call it off the UI thread. The track duration is taken
// from the synced queue (SetQueueJSON) when present, else fetched best-effort.
//
// A call made while a Play is still resolving is meant for the track after that
// one, and waits for it. An error means that nothing is armed: the stream could not
// be resolved, playback was stopped, or by now the synced queue says that another
// track comes next.
func Preload(id string) error {
	next := guard.BeginNext()
	if routedRemote() != nil {
		return nil // remote playback: nothing to preload locally
	}
	c, p := curClient(), curPlayer()
	if c == nil || p == nil {
		return fmt.Errorf("engine not ready")
	}
	if !p.Gapless() && p.CrossfadeMS() == 0 {
		return nil // the player would drop the preload; skip the network resolve
	}
	return preload(next, c, p, id)
}

// preload is Preload once it is known to be of use.
func preload(next *playguard.Next, c *deezer.Client, p *audio.Player, id string) error {
	plan, err := preparePlan(c, id)
	if err != nil {
		return err
	}
	durationMS := queuedDurationMS(id)
	if durationMS == 0 {
		if t, err := c.Track(id); err == nil {
			durationMS = t.DurationMS
		}
	}
	return next.Commit(func() playguard.Verdict { return nextInQueue(id) }, func() {
		p.Preload(plan, durationMS)
		// Stash the armed track's identity, so that a gapless promote can move
		// now-playing onto it even when the app never synced its queue.
		setPreloadedTrack(deezer.Track{ID: id, DurationMS: durationMS})
	})
}

// ClearPreload discards a preloaded next track. Call when the upcoming track is
// no longer determined (shuffle/repeat toggled, queue edited after a preload
// was armed) so a stale preload can't be gaplessly swapped in.
func ClearPreload() { clearEnginePreload() }

// nextInQueue asks the engine queue whether id comes after what is playing. It has
// no opinion while its cursor is not on the playing track.
func nextInQueue(id string) playguard.Verdict {
	playing := currentTrackID()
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
	if p := curPlayer(); p != nil {
		p.ClearPreload()
	}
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
