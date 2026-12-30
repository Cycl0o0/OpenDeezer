package lastfm

import (
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
)

// Play is one observation of local playback, taken about once a second by the
// host. The zero Play means "nothing to scrobble": hosts pass it when nothing
// is loaded, for podcast episodes, and while playback is routed to another
// device (that device does its own scrobbling).
type Play struct {
	TrackID string
	Artist  string // the primary artist
	Title   string
	Album   string
	// DurationMS is the full track length from the catalogue, not the length
	// of the audio being played. 0 means unknown.
	DurationMS int64
	PositionMS int64
	// Playing is true only while audio is advancing: not paused, loading,
	// stopped or failed.
	Playing bool
	// Preview is true when the audio is Deezer's 30-second preview instead of
	// the full track. A preview is never scrobbled.
	Preview bool
}

// PlayOf builds the observation for a music track from what the host's audio
// player reports. Last.fm matches on a single artist name, so a track credited
// to several artists is sent under the first one, its main artist.
func PlayOf(t deezer.Track, playing bool, positionMS int64, preview bool) Play {
	p := Play{
		TrackID:    t.ID,
		Title:      t.Name,
		Album:      t.AlbumName,
		DurationMS: t.DurationMS,
		PositionMS: positionMS,
		Playing:    playing,
		Preview:    preview,
	}
	if len(t.Artists) > 0 {
		p.Artist = t.Artists[0].Name
	}
	return p
}

const (
	// minTrackMS: Last.fm only takes tracks longer than 30 seconds.
	minTrackMS = 30 * 1000
	// maxNeedMS: four minutes of listening is enough whatever the length.
	maxNeedMS = 4 * 60 * 1000
	// restartMS: a jump back to within this much of the start is a new play.
	restartMS = 3 * 1000
)

// needMS is how much listening a track of this length takes to count: half of
// it or four minutes, whichever comes first. ok is false for a track too short
// to scrobble at all. An unknown length leaves only the four-minute rule.
func needMS(durationMS int64) (need int64, ok bool) {
	if durationMS <= 0 {
		return maxNeedMS, true
	}
	if durationMS <= minTrackMS {
		return 0, false
	}
	return min(durationMS/2, maxNeedMS), true
}

// tracker turns a stream of observations into at most one scrobble per play.
//
// It counts time actually listened, not the playback position: seeking to the
// middle of a track earns nothing. Between two observations it credits the
// smaller of the position advance and the wall-clock time elapsed, so a seek,
// a pause, a stalled stream or a suspended machine can only lower the count.
type tracker struct {
	id         string
	artist     string
	title      string
	album      string
	durationMS int64

	started    time.Time // first audio of this play; zero until it is heard
	playedMS   int64     // time listened in this play
	lastPos    int64     // position at the last playing observation
	lastAt     time.Time // when that observation was taken
	wasPlaying bool      // the previous observation was a playing one
	done       bool      // this play has been scrobbled
}

// observe records one observation and returns a scrobble when this play has
// just earned one.
func (t *tracker) observe(now time.Time, p Play) (Scrobble, bool) {
	if p.TrackID == "" {
		*t = tracker{}
		return Scrobble{}, false
	}
	if p.TrackID != t.id {
		*t = tracker{id: p.TrackID}
	}
	// Titles can arrive after playback starts (a GUI plays by id, then looks
	// the track up), so keep the fullest metadata seen for this track.
	if p.Artist != "" {
		t.artist = p.Artist
	}
	if p.Title != "" {
		t.title = p.Title
	}
	if p.Album != "" {
		t.album = p.Album
	}
	if p.DurationMS > 0 {
		t.durationMS = p.DurationMS
	}
	if !p.Playing {
		t.wasPlaying = false
		return Scrobble{}, false
	}

	switch {
	case t.started.IsZero(), p.PositionMS < t.lastPos && p.PositionMS < restartMS:
		// The first audio of this track, or it went back to the start (repeat,
		// restart, stop then play): a new play, counted from zero.
		t.started, t.playedMS, t.done = now, 0, false
	case t.wasPlaying && !p.Preview:
		advanced := p.PositionMS - t.lastPos
		elapsed := now.Sub(t.lastAt).Milliseconds()
		if advanced > 0 && elapsed > 0 {
			t.playedMS += min(advanced, elapsed)
		}
	}
	t.lastPos, t.lastAt, t.wasPlaying = p.PositionMS, now, true

	if t.done || p.Preview || t.artist == "" || t.title == "" {
		return Scrobble{}, false
	}
	need, ok := needMS(t.durationMS)
	if !ok || t.playedMS < need {
		return Scrobble{}, false
	}
	t.done = true
	return Scrobble{
		Artist:      t.artist,
		Track:       t.title,
		Album:       t.album,
		Timestamp:   t.started.Unix(),
		DurationSec: t.durationMS / 1000,
	}, true
}

// PlaybackTracker shares the local listening-time rules with other providers.
// Observe returns a best-effort now-playing edge and a durable earned listen.
// A zero timestamp means there is no event of that kind on this observation.
type PlaybackTracker struct {
	state     tracker
	announced bool
}

func (p *PlaybackTracker) Observe(now time.Time, play Play) (current, earned Scrobble) {
	if play.Preview || play.TrackID == "" {
		*p = PlaybackTracker{}
		return
	}
	t := &p.state
	if t.id != play.TrackID || play.Playing && play.PositionMS < t.lastPos && play.PositionMS < restartMS {
		p.announced = false
	}
	earned, _ = t.observe(now, play)
	if _, ok := needMS(t.durationMS); ok && play.Playing && !p.announced && t.artist != "" && t.title != "" {
		p.announced = true
		current = Scrobble{Artist: t.artist, Track: t.title, Album: t.album, Timestamp: now.Unix(), DurationSec: t.durationMS / 1000}
	}
	return
}

// KeepsAnnouncement reports whether the prior pending playing-now edge
// still belongs to this observation, including during delayed metadata lookup.
func (p *PlaybackTracker) KeepsAnnouncement(v Play) bool {
	return v.Playing && !v.Preview && v.TrackID != "" && v.TrackID == p.state.id && (v.PositionMS >= p.state.lastPos || v.PositionMS >= restartMS)
}
