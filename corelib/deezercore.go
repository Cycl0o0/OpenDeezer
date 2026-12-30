// Command deezercore exposes the OpenDeezer engine (login, browse, decrypt +
// decode + playback) as a C-callable library so native GUIs (SwiftUI on macOS,
// GTK/libadwaita on GNOME, Qt on KDE) can drive it in-process.
//
// Build:
//
//	CGO_ENABLED=1 go build -buildmode=c-archive -o libdeezercore.a ./corelib
//
// which also emits libdeezercore.h. All list/search calls return a malloc'd
// JSON string the caller must release with DZFree.
package main

/*
#include <stdlib.h>
#include <string.h>
*/
import "C"

import (
	"context"
	"encoding/json"
	"errors"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/audio"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/bridge"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/fetch"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/history"
	odlog "github.com/Cycl0o0/OpenDeezer/v4/internal/log"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/nativelibrary"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/podcasts"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/update"
)

func main() {} // required for buildmode=c-archive

var errNotReady = errors.New("not logged in")

var (
	mu       sync.Mutex
	client   *deezer.Client
	player   *audio.Player
	finished int // bumped whenever a track ends naturally
)

// lastLoginKind records why the most recent DZInit login attempt failed so the
// native UIs can tell "no internet" apart from "expired ARL" (DZInit itself only
// returns a bare 0/1). Read via DZLoginErrorKind. Atomic: DZInit's Login runs off
// the mu lock. Values match loginKind below.
var lastLoginKind int32

// loginKind maps a Login/DZInit error to the stable code the GUIs branch on:
// 0 = ok, 1 = ARL expired/invalid (send to re-auth), 2 = no internet (show the
// No-Internet screen + Retry), 3 = other (generic failure).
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

// Stable JSON DTOs and Deezer-to-wire conversions live in internal/bridge.
// These aliases keep the sibling c-archive source compatible without
// reintroducing a binding-local wire type or conversion implementation.
type jTrack = bridge.Track

func toJTrack(track deezer.Track) bridge.Track { return bridge.FromTrack(track) }

// jsonStr marshals v (or an {"error":...} object) to a malloc'd C string.
func jsonStr(v any, err error) *C.char {
	if err != nil {
		b, _ := json.Marshal(map[string]string{"error": err.Error()})
		return C.CString(string(b))
	}
	b, e := json.Marshal(v)
	if e != nil {
		eb, _ := json.Marshal(map[string]string{"error": e.Error()})
		return C.CString(string(eb))
	}
	return C.CString(string(b))
}

// ---- exported C API ----

//export DZFree
func DZFree(s *C.char) { C.free(unsafe.Pointer(s)) }

// DZTightenConfig restricts the config directory and the credentials in it to the
// current user. DZInit does it at launch. It changes modes only and never opens a
// file.
//
//export DZTightenConfig
func DZTightenConfig() { config.TightenPermissions() }

// DZFetch downloads raw bytes (e.g. cover art) so GTK/Qt frontends don't need
// their own HTTP stack. Returns a malloc'd buffer (free with DZFreeBytes) and
// writes its length to outLen; returns NULL on error, for anything but http(s),
// and for a body over 8 MiB.
//
//export DZFetch
func DZFetch(url *C.char, outLen *C.int) *C.uchar {
	if outLen == nil {
		return nil
	}
	*outLen = 0
	b, err := fetch.Bytes(context.Background(), C.GoString(url), fetch.MaxImage)
	if err != nil {
		return nil
	}
	p := C.malloc(C.size_t(len(b)))
	if p == nil {
		return nil
	}
	C.memcpy(p, unsafe.Pointer(&b[0]), C.size_t(len(b)))
	*outLen = C.int(len(b))
	return (*C.uchar)(p)
}

//export DZFreeBytes
func DZFreeBytes(p *C.uchar) { C.free(unsafe.Pointer(p)) }

//export DZInit
func DZInit(arl *C.char) C.int {
	// One-time, non-network setup under the lock.
	mu.Lock()
	// This (the c-archive) is embedded in the native GUI processes. The realtime
	// audio callback re-enters Go from CoreAudio's thread; frequent GC there can
	// delay it and cause choppy playback (the standalone TUI doesn't show this).
	// The engine's heap is small, so collect far less often to keep the callback
	// timely. Set once.
	debug.SetGCPercent(400)
	config.TightenPermissions()
	if dir, err := config.Dir(); err == nil {
		_, _ = odlog.OpenFile(dir)
	}
	if player == nil {
		p, err := audio.NewPlayer()
		if err != nil {
			mu.Unlock()
			return 0
		}
		player = p
		// Opt-in on-disk raw-stream cache (media.json: mediaCacheMB > 0), also
		// changed live by DZSetMediaCacheMB. EnsureMedia writes a default media.json
		// on first launch so the setting is visible.
		applyMediaCache(player, config.EnsureMedia().MediaCacheMB)
		// onNaturalFinish (services.go) is the factored callback: it drops an
		// errored finish (B4), records the natural-end listen, persists the
		// finished track's stream meta into the media cache (offline), runs the
		// engine-side auto-advance vs. GUI finished-counter split, publishes the
		// end-of-track edge to /events subscribers, and pushes a fresh snapshot.
		player.SetOnFinish(onNaturalFinish)
	}
	mu.Unlock()

	// Login is a network round-trip (up to 30s): do it WITHOUT holding mu, so it
	// can't block every other engine call meanwhile.
	before := logouts.Load()
	c := deezer.New(C.GoString(arl))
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
			// Still 0: nobody is logged in. But the songs kept on this device can
			// play, see DZOfflineMode.
			// A failed login can also finish after logout. Do not restore
			// offline access from a credential the listener just removed.
			lifecycleMu.Lock()
			if logouts.Load() == before {
				startOffline(c)
			}
			lifecycleMu.Unlock()
		}
		return 0
	}
	atomic.StoreInt32(&lastLoginKind, 0)
	c.SetAdsDisabled(config.LoadAdsDisabled()) // free-tier ads opt-out (persisted)
	if !enter(c, before) {
		return 0
	}
	return 1
}

// DZLoginErrorKind returns why the most recent DZInit failed, so the UI can show
// a No-Internet retry screen instead of pushing the user to re-authenticate:
// 0 = ok / logged in, 1 = ARL expired or invalid, 2 = no internet, 3 = other.
//
//export DZLoginErrorKind
func DZLoginErrorKind() C.int {
	return C.int(atomic.LoadInt32(&lastLoginKind))
}

//export DZLastErrorJSON
func DZLastErrorJSON() *C.char {
	mu.Lock()
	defer mu.Unlock()
	msg := ""
	if player != nil {
		msg = player.LastError()
	}
	return jsonStr(map[string]string{"error": msg}, nil)
}

// DZSetQuality sets the stream quality level: 0=Normal(MP3 128), 1=High(MP3 320),
// 2=HiFi(FLAC, falls back to MP3 if the account/track isn't entitled).
//
//export DZSetQuality
func DZSetQuality(level C.int) {
	mu.Lock()
	c := client
	mu.Unlock()
	if c != nil {
		c.SetQuality(int(level))
	}
}

// DZQuality returns the current quality level (0..2).
//
//export DZQuality
func DZQuality() C.int {
	mu.Lock()
	c := client
	mu.Unlock()
	if c != nil {
		return C.int(c.Quality())
	}
	return 0
}

// DZHighQuality reports whether quality is at least MP3_320 (kept for the
// frontends that use a simple toggle; level 2 also counts as high).
//
//export DZHighQuality
func DZHighQuality() C.int {
	mu.Lock()
	c := client
	mu.Unlock()
	if c != nil && c.HighQuality() {
		return 1
	}
	return 0
}

// DZFormat returns a human label for the current stream's actual format
// (e.g. "FLAC · lossless", "MP3 · 320 kbps"), or "" if nothing is playing.
//
//export DZFormat
func DZFormat() *C.char {
	if routedRemote() != nil {
		return C.CString(deezer.FormatLabel(remoteSnapshot().Format))
	}
	mu.Lock()
	p := player
	mu.Unlock()
	if p == nil {
		return C.CString("")
	}
	return C.CString(deezer.FormatLabel(p.Format()))
}

//export DZUserID
func DZUserID() *C.char {
	mu.Lock()
	defer mu.Unlock()
	if client == nil {
		return C.CString("")
	}
	return C.CString(client.UserID())
}

//export DZListenerKey
func DZListenerKey() *C.char {
	return C.CString(session.OwnerOf(curClient()).Key())
}

// DZEditPlaylist takes a playlist ID and track ID or new title. For create,
// the first argument after action is the title, the second an optional seed track.
//
//export DZEditPlaylist
func DZEditPlaylist(listener, action, item, value *C.char) C.int {
	c := curClient()
	if c == nil {
		return 0
	}
	root, profile := c.Identity()
	key := session.FromIdentity(root, profile).Key()
	if key == "" || key != C.GoString(listener) {
		return 0
	}
	err := c.EditPlaylistFor(root, profile, C.GoString(action), C.GoString(item), C.GoString(value))
	if curClient() != c {
		return 0
	}
	return ok(err)
}

// DZAIContentFilterJSON takes the original DZListenerKey and read, enable or disable.
// Release the result with DZFree.
//
//export DZAIContentFilterJSON
func DZAIContentFilterJSON(listener, action *C.char) *C.char {
	return jsonStr(nativelibrary.AIContentFilter(curClient, C.GoString(listener), C.GoString(action)), nil)
}

// DZPodcastProgressVersion changes after an episode saves its final marker.
// Polling is local and lock-free. Read the shelf with the original listener.
//
//export DZPodcastProgressVersion
func DZPodcastProgressVersion() C.longlong { return C.longlong(podcasts.FinalProgressVersion()) }

// DZPodcastLibraryJSON reads local follows and progress for the original listener.
// Send library or feed as action, follow/unfollow with show {id,name,artworkUrl},
// or played/unplayed with episode id. Only feed needs a network worker.
// Free the returned string with DZFree.
//
//export DZPodcastLibraryJSON
func DZPodcastLibraryJSON(listener, request *C.char) *C.char {
	return jsonStr(nativelibrary.PodcastLibrary(curClient, C.GoString(listener), C.GoString(request)))
}

// DZPlaylistFormJSON reads or saves playlist settings for the initiating listener.
// Move one track with action "move", id, tracks (complete displayed IDs), from
// and to (zero-based). Reload after every answer. Never replay a lost reply.
// Status "differs" means that Deezer accepted the move and shows another order.
// The caller owns the returned JSON string and releases it with DZFree.
//
//export DZPlaylistFormJSON
func DZPlaylistFormJSON(listener, request *C.char) *C.char {
	return jsonStr(nativelibrary.PlaylistForm(curClient, C.GoString(listener), C.GoString(request)), nil)
}

//export DZLibraryJSON
func DZLibraryJSON() *C.char {
	c := curClient()
	library, err := nativelibrary.ReadLibrary(c)
	if curClient() != c {
		return jsonStr(nil, errNotReady)
	}
	return jsonStr(library, err)
}

//export DZSetLibraryFavorite
func DZSetLibraryFavorite(listener, kind, id *C.char, on C.int) C.int {
	c := curClient()
	err := nativelibrary.SetLibraryFavorite(c, C.GoString(listener), C.GoString(kind), C.GoString(id), on != 0)
	if curClient() != c {
		return 0
	}
	return ok(err)
}

//export DZFavoritesJSON
func DZFavoritesJSON() *C.char {
	mu.Lock()
	c := client
	mu.Unlock()
	if c == nil {
		return jsonStr(nil, errNotReady)
	}
	ts, err := c.Favorites()
	return jsonStr(map[string]any{"tracks": bridge.FromTracks(ts)}, err)
}

// DZFavoriteIDsJSON returns the account's liked-track ids as a JSON array of
// strings (e.g. ["123","456"]). It backs truthful heart/like state across the
// desktop GUIs without shipping every track's full metadata. Derived from the
// engine's existing favorites fetch. "[]" when there are none. Release with
// DZFree.
//
//export DZFavoriteIDsJSON
func DZFavoriteIDsJSON() *C.char {
	mu.Lock()
	c := client
	mu.Unlock()
	if c == nil {
		return jsonStr(nil, errNotReady)
	}
	ts, err := c.Favorites()
	if err != nil {
		return jsonStr(nil, err)
	}
	ids := make([]string, 0, len(ts))
	for _, t := range ts {
		if t.ID != "" {
			ids = append(ids, t.ID)
		}
	}
	return jsonStr(ids, nil)
}

//export DZLibraryPlaylistsJSON
func DZLibraryPlaylistsJSON() *C.char {
	c := curClient()
	if c == nil {
		return jsonStr(nil, errNotReady)
	}
	uid := c.UserID()
	ps, err := c.LibraryPlaylists()
	if curClient() != c || uid != c.UserID() {
		return jsonStr(nil, errNotReady)
	}
	return jsonStr(map[string]any{"playlists": bridge.FromPlaylistsFor(ps, uid)}, err)
}

//export DZPlaylistsJSON
func DZPlaylistsJSON() *C.char {
	mu.Lock()
	c := client
	mu.Unlock()
	if c == nil {
		return jsonStr(nil, errNotReady)
	}
	ps, err := c.Playlists()
	return jsonStr(map[string]any{"playlists": bridge.FromPlaylistsFor(ps, c.UserID())}, err)
}

// DZPlaylistInfoJSON returns one playlist's details as {"playlist":{...}} (or
// {"error":"..."}): the usual playlist fields plus "ownerId", "collaborative"
// and "canEdit". canEdit is true when the signed-in profile may add or remove
// tracks, because the playlist is its own or is collaborative; the three keys
// are absent when empty or false.
//
//export DZPlaylistInfoJSON
func DZPlaylistInfoJSON(id *C.char) *C.char {
	c := curClient()
	if c == nil {
		return jsonStr(nil, errNotReady)
	}
	p, err := c.PlaylistInfo(C.GoString(id))
	if err != nil {
		return jsonStr(nil, err)
	}
	return jsonStr(map[string]any{"playlist": bridge.FromPlaylistFor(p, c.UserID())}, nil)
}

//export DZPlaylistTracksJSON
func DZPlaylistTracksJSON(id *C.char) *C.char {
	mu.Lock()
	c := client
	mu.Unlock()
	if c == nil {
		return jsonStr(nil, errNotReady)
	}
	ts, err := c.PlaylistTracks(C.GoString(id))
	return jsonStr(map[string]any{"tracks": bridge.FromTracks(ts)}, err)
}

//export DZAlbumTracksJSON
func DZAlbumTracksJSON(id *C.char) *C.char {
	mu.Lock()
	c := client
	mu.Unlock()
	if c == nil {
		return jsonStr(nil, errNotReady)
	}
	ts, err := c.AlbumTracks(C.GoString(id))
	return jsonStr(map[string]any{"tracks": bridge.FromTracks(ts)}, err)
}

// DZSearchJSON returns the first results of every type: {tracks,albums,artists,
// playlists,podcasts,next}. "next" says where DZSearchMoreJSON goes on, for each
// type with more: {"album":20}.
//
//export DZSearchJSON
func DZSearchJSON(q *C.char) *C.char {
	mu.Lock()
	c := client
	mu.Unlock()
	if c == nil {
		return jsonStr(nil, errNotReady)
	}
	r, err := c.SearchAll(C.GoString(q))
	if err != nil {
		return jsonStr(nil, err)
	}
	return jsonStr(bridge.FromSearch(*r, c.UserID()), nil)
}

// DZResolveLinkJSON reads a Deezer link. A content link returns
// {"kind":"track","id":"123"}. A short link is followed only while every hop
// stays on a Deezer host. Failure returns {"error":"bad_host"},
// {"error":"not_found"}, or {"error":"unsupported"}. Free with DZFree.
//
//export DZResolveLinkJSON
func DZResolveLinkJSON(raw *C.char) *C.char {
	link, err := deezer.ResolveLink(context.Background(), C.GoString(raw))
	if err != nil {
		return jsonStr(nil, errors.New(deezer.LinkCode(err)))
	}
	return jsonStr(link, nil)
}

// DZLooksLikeLink is 1 when raw is one Deezer link and 0 when it is a search.
// A title, a sentence, or a foreign host stays a search.
//
//export DZLooksLikeLink
func DZLooksLikeLink(raw *C.char) C.int {
	if deezer.LooksLikeLink(C.GoString(raw)) {
		return 1
	}
	return 0
}

// DZShareURL is https://www.deezer.com/{kind}/{id}, or "" when kind or id
// cannot be shared. Free with DZFree.
//
//export DZShareURL
func DZShareURL(kind, id *C.char) *C.char {
	return C.CString(deezer.ShareURL(C.GoString(kind), C.GoString(id)))
}

// DZPlay plays a track, on the routed Connect device when there is one. Blocking:
// it resolves the stream over the network. Of several calls under way the one made
// last wins, whichever resolves first. Returns 1 when the track started, or when
// something newer (another play, a Stop, a profile switch) took its place
// meanwhile, and 0 when it could not be played.
//
//export DZPlay
func DZPlay(trackID *C.char, durationMS C.longlong) C.int {
	if started(playTrack(C.GoString(trackID), int64(durationMS))) {
		return 1
	}
	return 0
}

//export DZPause
func DZPause() {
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

//export DZResume
func DZResume() {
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

//export DZTogglePause
func DZTogglePause() {
	if rc := routedRemote(); rc != nil {
		if st, err := rc.PlayPause(); err == nil {
			setRemoteState(rc, st)
		}
		return
	}
	withPlayerNotify(func(p *audio.Player) { p.TogglePause() })
}

//export DZStop
func DZStop() {
	if rc := routedRemote(); rc != nil {
		if st, err := rc.Stop(); err == nil {
			setRemoteState(rc, st)
		}
		return
	}
	stopPlayback()
}

//export DZSeek
func DZSeek(ms C.longlong) {
	if rc := routedRemote(); rc != nil {
		if st, err := rc.SeekMS(int64(ms)); err == nil {
			setRemoteState(rc, st)
		}
		return
	}
	withPlayerNotify(func(p *audio.Player) { p.SeekMS(int64(ms)) })
}

// DZSetRepeat sets the repeat mode (mode: 0=off, 1=all, 2=one). The mode is
// always recorded on the engine-side queue — /status reports it and the engine
// queue honors it when it advances. It is deliberately NOT forwarded to a
// connected remote device: this instance is the controller and owns the queue,
// streaming the host one track at a time. Forwarding Repeat-All would make the
// host loop its single-item queue forever and never accept the next track —
// trapping playback. Repeat is applied locally so the engine's own auto-advance
// (which drives the remote via /play) honors it. (B2)
//
//export DZSetRepeat
func DZSetRepeat(mode C.int) {
	m := "off"
	switch int(mode) {
	case 1:
		m = "all"
	case 2:
		m = "one"
	}
	engineSetRepeat(m)
}

// DZSetShuffle sets shuffle on (1) or off (0). The flag is always recorded on
// the engine-side queue — /status reports it and the engine queue honors it
// when it advances — and it is forwarded to the connected remote device when
// one is selected.
//
//export DZSetShuffle
func DZSetShuffle(on C.int) {
	engineSetShuffle(on != 0)
	if rc := routedRemote(); rc != nil {
		if st, err := rc.SetShuffle(on != 0); err == nil {
			setRemoteState(rc, st)
		}
	}
}

// currentRepeatMode returns the effective repeat mode ("off"|"all"|"one"): the
// routed device's snapshot when casting (so a host GUI reads the real mode),
// else the engine queue's. Pure Go core of DZGetRepeat.
func currentRepeatMode() string {
	if routedRemote() != nil {
		if r := remoteSnapshot().Repeat; r != "" {
			return r
		}
		return "off"
	}
	queueMu.Lock()
	defer queueMu.Unlock()
	return engineQ.Repeat().String()
}

// currentShuffleOn returns the effective shuffle flag: routed snapshot when
// casting, else the engine queue. Pure Go core of DZGetShuffle.
func currentShuffleOn() bool {
	if routedRemote() != nil {
		return remoteSnapshot().Shuffle
	}
	queueMu.Lock()
	defer queueMu.Unlock()
	return engineQ.Shuffle()
}

// DZGetRepeat returns the current repeat mode as "off", "all" or "one". When
// routed to a Connect device the routed snapshot's mode is returned (so a
// casting host GUI reads the real mode); otherwise the engine queue's. The
// result must be released with DZFree.
//
//export DZGetRepeat
func DZGetRepeat() *C.char { return C.CString(currentRepeatMode()) }

// DZGetShuffle returns 1 when shuffle is on, else 0. Routed to a Connect device
// it reflects the routed snapshot; otherwise the engine queue.
//
//export DZGetShuffle
func DZGetShuffle() C.int {
	if currentShuffleOn() {
		return 1
	}
	return 0
}

//export DZState
func DZState() C.int {
	if routedRemote() != nil {
		return C.int(remoteStateInt(remoteSnapshot().State))
	}
	v := 0
	withPlayer(func(p *audio.Player) { v = int(p.State()) })
	return C.int(v)
}

//export DZPositionMS
func DZPositionMS() C.longlong {
	if routedRemote() != nil {
		return C.longlong(remoteSnapshot().PositionMS)
	}
	var v int64
	withPlayer(func(p *audio.Player) { v = p.PositionMS() })
	return C.longlong(v)
}

//export DZDurationMS
func DZDurationMS() C.longlong {
	if routedRemote() != nil {
		return C.longlong(remoteSnapshot().DurationMS)
	}
	var v int64
	withPlayer(func(p *audio.Player) { v = p.DurationMS() })
	return C.longlong(v)
}

//export DZSetVolume
func DZSetVolume(v C.double) {
	if rc := routedRemote(); rc != nil {
		if st, err := rc.SetVolume(float64(v)); err == nil {
			setRemoteState(rc, st)
		}
		return
	}
	withPlayerNotify(func(p *audio.Player) {
		cur := p.Volume()
		p.AddVolume(float64(v) - cur)
	})
}

//export DZVolume
func DZVolume() C.double {
	if routedRemote() != nil {
		return C.double(remoteSnapshot().Volume)
	}
	v, ok := 1.0, false
	withPlayer(func(p *audio.Player) { v, ok = p.Volume(), true })
	if !ok {
		// No player until DZInit creates one: report the persisted level it will
		// start at, so a volume slider built before login shows the real value.
		if saved, has := config.LoadVolume(); has {
			v = saved
		}
	}
	return C.double(v)
}

// DZFinishedCount returns a monotonically increasing count of tracks that ended
// naturally; native UIs poll it to drive auto-advance.
//
//export DZFinishedCount
func DZFinishedCount() C.int {
	mu.Lock()
	defer mu.Unlock()
	return C.int(finished)
}

func withPlayer(fn func(*audio.Player)) {
	mu.Lock()
	p := player
	mu.Unlock()
	if p != nil {
		fn(p)
	}
}

// ---- downloads (premium-only, full track to disk) ----

// DZDownloadTrack downloads trackID to a file in destDir and returns JSON
// {"path":"..."} on success or {"error":"..."} on failure. Pass "" for destDir
// to use the shared default folder (DZDownloadDir). The filename is derived from
// the track title/artist and the resolved format's extension. Blocking — GUIs
// should call it off the UI thread (as they already do for DZPlay). The result
// string must be released with DZFree. Downloads are premium-only; a free
// account gets {"error":"downloads require a paid Deezer plan"}.
//
//export DZDownloadTrack
func DZDownloadTrack(trackID, destDir *C.char) *C.char {
	c := curClient()
	if c == nil {
		return jsonStr(nil, errNotReady)
	}
	dir := C.GoString(destDir)
	if dir == "" {
		dir = config.LoadDownloadDir()
	}
	path, err := c.SaveTrack(context.Background(), C.GoString(trackID), dir)
	if err != nil {
		return jsonStr(nil, err)
	}
	return jsonStr(map[string]string{"path": path}, nil)
}

// batchSummary is the shared JSON summary for the batch downloaders:
// {"saved":N,"failed":N,"dir":"...","error":""}. error is "" on full success
// and carries the batch error message (ErrPartialDownload's counts, a premium
// gate, a cancellation, ...) otherwise.
func batchSummary(saved []string, failed int, dir string, err error) map[string]any {
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	return map[string]any{"saved": len(saved), "failed": failed, "dir": dir, "error": msg}
}

// DZDownloadAlbum downloads every track of albumID to the shared download folder
// (DZDownloadDir) and returns the batch summary
// {"saved":N,"failed":N,"dir":"...","error":""}. Blocking and premium-only, the
// same gate + folder DZDownloadTrack uses (GUIs already call the single-track
// download off the UI thread). On a partial download the per-track failures are
// counted in "failed" and "error" carries the batch message; a free account
// yields saved:0,failed:0 with the premium error. Release with DZFree.
//
//export DZDownloadAlbum
func DZDownloadAlbum(id *C.char) *C.char {
	c := curClient()
	if c == nil {
		return jsonStr(nil, errNotReady)
	}
	dir := config.LoadDownloadDir()
	var failed atomic.Int32 // Progress runs on the batch's worker goroutines
	opts := deezer.DownloadOptions{Progress: func(p deezer.DownloadProgress) {
		if p.Err != nil {
			failed.Add(1)
		}
	}}
	saved, err := c.SaveAlbum(context.Background(), C.GoString(id), dir, opts)
	return jsonStr(batchSummary(saved, int(failed.Load()), dir, err), nil)
}

// DZDownloadPlaylist downloads every track of playlistID to the shared download
// folder and returns the same batch summary as DZDownloadAlbum.
//
//export DZDownloadPlaylist
func DZDownloadPlaylist(id *C.char) *C.char {
	c := curClient()
	if c == nil {
		return jsonStr(nil, errNotReady)
	}
	dir := config.LoadDownloadDir()
	var failed atomic.Int32 // Progress runs on the batch's worker goroutines
	opts := deezer.DownloadOptions{Progress: func(p deezer.DownloadProgress) {
		if p.Err != nil {
			failed.Add(1)
		}
	}}
	saved, err := c.SavePlaylist(context.Background(), C.GoString(id), dir, opts)
	return jsonStr(batchSummary(saved, int(failed.Load()), dir, err), nil)
}

// DZDownloadDir returns the current download folder (env/config/default). The
// result must be released with DZFree.
//
//export DZDownloadDir
func DZDownloadDir() *C.char { return C.CString(config.LoadDownloadDir()) }

// DZSetDownloadDir persists the download folder ("" resets to the default) and
// returns 1 on success, 0 on failure.
//
//export DZSetDownloadDir
func DZSetDownloadDir(path *C.char) C.int { return ok(config.SaveDownloadDir(C.GoString(path))) }

// DZMediaCacheMB returns the on-disk raw-stream cache budget in megabytes
// (media.json; 0 = cache disabled, the default).
//
//export DZMediaCacheMB
func DZMediaCacheMB() C.int { return C.int(config.LoadMedia().MediaCacheMB) }

// DZSetMediaCacheMB saves the raw-stream cache budget in megabytes (0 or a
// negative value switches the cache off) and applies it at once: the next track
// played or preloaded uses it. Shrinking deletes the least recently used streamed
// tracks, never those kept with DZDownloadForOffline; switching off deletes
// nothing (see DZCacheClear). Returns 1 when saved, 0 on failure. A cache that
// was saved but could not be opened shows in DZCacheJSON as attachedMB 0 with a
// lastError.
//
//export DZSetMediaCacheMB
func DZSetMediaCacheMB(mb C.int) C.int { return ok(setMediaCacheMB(int(mb))) }

// DZIsPreview returns 1 when the current track is Deezer's 30-second preview
// (the free-account fallback) rather than the full stream, else 0.
//
//export DZIsPreview
func DZIsPreview() C.int {
	mu.Lock()
	p := player
	mu.Unlock()
	if p != nil && p.IsPreview() {
		return 1
	}
	return 0
}

// DZSetAdsDisabled turns Deezer Free's play-reporting/ads off (1) or on (0) and
// persists the choice. FREE accounts only: reporting plays (log.listen) credits
// artists and drives the ad schedule; disabling it is ad-free but stops
// reporting — the user's at-own-risk choice. Paid accounts are unaffected.
//
//export DZSetAdsDisabled
func DZSetAdsDisabled(disabled C.int) C.int {
	off := disabled != 0
	if c := curClient(); c != nil {
		c.SetAdsDisabled(off)
	}
	return ok(config.SaveAdsDisabled(off))
}

// DZAdsDisabled returns 1 when the free-tier ads/play-reporting opt-out is on.
//
//export DZAdsDisabled
func DZAdsDisabled() C.int {
	if c := curClient(); c != nil {
		if c.AdsDisabled() {
			return 1
		}
		return 0
	}
	if config.LoadAdsDisabled() {
		return 1
	}
	return 0
}

// ---- account / browse / lyrics / loudness (added for the v0.3 roadmap) ----

// DZAccountJSON returns the logged-in plan + entitlements as JSON
// {userId,name,offer,canHq,canHifi,loggedIn} so GUIs can show the tier and
// explain why a quality tier is unavailable.
//
//export DZAccountJSON
func DZAccountJSON() *C.char {
	mu.Lock()
	c := client
	mu.Unlock()
	if c == nil {
		return jsonStr(nil, errNotReady)
	}
	return jsonStr(c.Account(), nil)
}

// DZProfilesJSON lists the Deezer Family profiles this session can switch to:
// [{userId, name, picture, pictureUrl, isKid, isAdmin, current}]. A non-Family
// account returns [].
//
//export DZProfilesJSON
func DZProfilesJSON() *C.char {
	c := curClient()
	if c == nil {
		return jsonStr(nil, errNotReady)
	}
	ps, err := c.Profiles()
	return jsonStr(bridge.FromProfiles(ps), err)
}

// DZSwitchProfile switches the session to a Family profile (its userId) and
// persists the choice so the next launch re-enters it. Returns 0 if the switch
// failed (the previous profile is kept), 1 on success, 2 if the switch succeeded
// but the choice couldn't be saved (the next launch reopens the old profile).
// On 1 or 2 the caller should reload every library view (likes, playlists, Flow).
//
//export DZSwitchProfile
func DZSwitchProfile(userID *C.char) C.int {
	saved, err := switchProfile(C.GoString(userID))
	switch {
	case err != nil:
		odlog.Warn("switch profile: %v", err)
		return 0
	case !saved:
		return 2
	}
	return 1
}

// DZChartsJSON returns the global top tracks/albums/artists/playlists.
//
//export DZChartsJSON
func DZChartsJSON() *C.char {
	mu.Lock()
	c := client
	mu.Unlock()
	if c == nil {
		return jsonStr(nil, errNotReady)
	}
	ch, err := c.Charts("0")
	if err != nil {
		return jsonStr(nil, err)
	}
	return jsonStr(map[string]any{
		"tracks":    bridge.FromTracks(ch.Tracks),
		"albums":    bridge.FromAlbums(ch.Albums),
		"artists":   bridge.FromArtistInfos(ch.Artists),
		"playlists": bridge.FromPlaylistsFor(ch.Playlists, c.UserID()),
	}, nil)
}

// DZHomeJSON aggregates the Home-screen sections in one call so every GUI shows
// the same landing page: {topTracks, topAlbums} from the charts and the user's
// own {playlists}. Best-effort — a section that fails to load comes back empty
// rather than failing the whole page. The greeting + quick-pick cards
// (Liked/Flow/Charts/Podcasts) are client-side.
//
//export DZHomeJSON
func DZHomeJSON() *C.char {
	mu.Lock()
	c := client
	mu.Unlock()
	if c == nil {
		return jsonStr(nil, errNotReady)
	}
	var tracks []deezer.Track
	var albums []deezer.Album
	if ch, err := c.Charts("0"); err == nil && ch != nil {
		tracks, albums = ch.Tracks, ch.Albums
	}
	ps, _ := c.Playlists()
	return jsonStr(map[string]any{
		"topTracks": bridge.FromTracks(tracks),
		"topAlbums": bridge.FromAlbums(albums),
		"playlists": bridge.FromPlaylistsFor(ps, c.UserID()),
	}, nil)
}

// DZCheckUpdateJSON checks GitHub for a newer OpenDeezer release and returns
// {current, latest, hasUpdate, url, notes}. Network failure -> hasUpdate:false.
//
//export DZCheckUpdateJSON
func DZCheckUpdateJSON() *C.char {
	info, _ := update.Check(coreVersion)
	return jsonStr(info, nil)
}

// DZArtistTopJSON returns an artist's most popular tracks.
//
//export DZArtistTopJSON
func DZArtistTopJSON(id *C.char) *C.char {
	mu.Lock()
	c := client
	mu.Unlock()
	if c == nil {
		return jsonStr(nil, errNotReady)
	}
	ts, err := c.ArtistTop(C.GoString(id))
	return jsonStr(map[string]any{"tracks": bridge.FromTracks(ts)}, err)
}

// DZArtistProfileJSON returns an artist profile with top tracks, albums and
// related artists: {artist,top,albums,related}.
//
//export DZArtistProfileJSON
func DZArtistProfileJSON(id *C.char) *C.char {
	mu.Lock()
	c := client
	mu.Unlock()
	if c == nil {
		return jsonStr(nil, errNotReady)
	}
	pg, err := c.ArtistProfile(C.GoString(id))
	if err != nil {
		return jsonStr(nil, err)
	}
	info := bridge.FromArtistInfo(pg.Artist)
	return jsonStr(map[string]any{
		"artist":  info,
		"top":     bridge.FromTracks(pg.Top),
		"albums":  bridge.FromAlbums(pg.Albums),
		"related": bridge.FromArtistInfos(pg.Related),
	}, nil)
}

// DZLyricsJSON returns a track's lyrics: {plain, synced:[{timeMs,text}], isSynced}.
//
//export DZLyricsJSON
func DZLyricsJSON(trackID *C.char) *C.char {
	mu.Lock()
	c := client
	mu.Unlock()
	if c == nil {
		return jsonStr(nil, errNotReady)
	}
	l, err := c.Lyrics(C.GoString(trackID))
	if err != nil {
		return jsonStr(nil, err)
	}
	type jLine struct {
		TimeMS int64  `json:"timeMs"`
		Text   string `json:"text"`
	}
	synced := make([]jLine, len(l.Synced))
	for i, s := range l.Synced {
		synced[i] = jLine{TimeMS: s.TimeMS, Text: s.Text}
	}
	return jsonStr(map[string]any{"plain": l.Plain, "synced": synced, "isSynced": l.IsSynced()}, nil)
}

// DZSetReplayGain enables (1) / disables (0) loudness normalization.
//
//export DZSetReplayGain
func DZSetReplayGain(on C.int) {
	withPlayer(func(p *audio.Player) { p.SetReplayGain(on != 0) })
}

// DZReplayGain reports whether ReplayGain is enabled (1/0).
//
//export DZReplayGain
func DZReplayGain() C.int {
	v := 0
	withPlayer(func(p *audio.Player) {
		if p.ReplayGain() {
			v = 1
		}
	})
	return C.int(v)
}

// ---- library write ops (v0.4) — return 1 on success, 0 on failure ----

func ok(err error) C.int {
	if err != nil {
		return 0
	}
	return 1
}

func curClient() *deezer.Client {
	mu.Lock()
	defer mu.Unlock()
	return client
}

func setClient(c *deezer.Client) {
	mu.Lock()
	queueMu.Lock()
	flowSessions.Clear()
	queueMu.Unlock()
	offlineLists.Bind(c, "")
	client = c
	mu.Unlock()
}

//export DZAddFavorite
func DZAddFavorite(trackID *C.char) C.int {
	c := curClient()
	if c == nil {
		return 0
	}
	return ok(c.AddFavoriteTrack(C.GoString(trackID)))
}

//export DZRemoveFavorite
func DZRemoveFavorite(trackID *C.char) C.int {
	c := curClient()
	if c == nil {
		return 0
	}
	return ok(c.RemoveFavoriteTrack(C.GoString(trackID)))
}

//export DZAddToPlaylist
func DZAddToPlaylist(playlistID, trackID *C.char) C.int {
	c := curClient()
	if c == nil {
		return 0
	}
	return ok(c.AddToPlaylist(C.GoString(playlistID), C.GoString(trackID)))
}

//export DZRemoveFromPlaylist
func DZRemoveFromPlaylist(playlistID, trackID *C.char) C.int {
	c := curClient()
	if c == nil {
		return 0
	}
	return ok(c.RemoveFromPlaylist(C.GoString(playlistID), C.GoString(trackID)))
}

// DZCreatePlaylist creates an empty playlist and returns its id as a JSON
// string {"id":"..."} (or {"error":"..."}).
//
//export DZCreatePlaylist
func DZCreatePlaylist(title *C.char) *C.char {
	c := curClient()
	if c == nil {
		return jsonStr(nil, errNotReady)
	}
	id, err := c.CreatePlaylist(C.GoString(title), nil)
	if err != nil {
		return jsonStr(nil, err)
	}
	return jsonStr(map[string]string{"id": id}, nil)
}

//export DZRenamePlaylist
func DZRenamePlaylist(playlistID, title *C.char) C.int {
	c := curClient()
	if c == nil {
		return 0
	}
	return ok(c.RenamePlaylist(C.GoString(playlistID), C.GoString(title)))
}

//export DZDeletePlaylist
func DZDeletePlaylist(playlistID *C.char) C.int {
	c := curClient()
	if c == nil {
		return 0
	}
	return ok(c.DeletePlaylist(C.GoString(playlistID)))
}

// DZOfflineListenerKey returns the current collection owner, including a
// verified offline launch. Free the result with DZFree.
//
//export DZOfflineListenerKey
func DZOfflineListenerKey() *C.char { return C.CString(offlineLists.Listener()) }

// DZFileExportsJSON manages local file downloads for the captured DZListenerKey.
// Release the reply with DZFree. See internal/offline/exports.md.
//
//export DZFileExportsJSON
func DZFileExportsJSON(listener, request *C.char) *C.char {
	return jsonStr(offlineLists.FileExports(C.GoString(listener), C.GoString(request), false), nil)
}

// DZOfflineCollectionsJSON executes a local controller command. Poll with the
// job returned by prepare. See internal/offline/README.md. Free with DZFree.
//
//export DZOfflineCollectionsJSON
func DZOfflineCollectionsJSON(listener, request *C.char) *C.char {
	return jsonStr(offlineLists.Call(C.GoString(listener), C.GoString(request)), nil)
}

// DZRecommendationsJSON takes the captured DZListenerKey and a recommendation command.
// See internal/nativeflow/README.md. Release the reply with DZFree.
//
//export DZRecommendationsJSON
func DZRecommendationsJSON(listener, request *C.char) *C.char {
	return jsonStr(flowSessions.Recommendations(accessFlow, C.GoString(listener), C.GoString(request)), nil)
}

// DZFlowSessionJSON takes the captured DZListenerKey and a Flow command.
// See internal/nativeflow/README.md. Release the reply with DZFree.
//
//export DZFlowSessionJSON
func DZFlowSessionJSON(listener, request *C.char) *C.char {
	return jsonStr(flowRequest(C.GoString(listener), C.GoString(request)), nil)
}

// DZFlowJSON returns the user's Flow personalized stream: {tracks:[...]}.
//
//export DZFlowJSON
func DZFlowJSON() *C.char {
	c := curClient()
	if c == nil {
		return jsonStr(nil, errNotReady)
	}
	ts, err := c.Flow()
	return jsonStr(map[string]any{"tracks": bridge.FromTracks(ts)}, err)
}

// DZTrackMixJSON returns a "song radio" mix seeded from a track (the seed track
// is kept as the first entry): {tracks:[...]} in the shared wire shape, exactly
// like DZFlowJSON so a GUI reuses its Flow parsing. Browse-style (like
// DZFlowJSON, it fetches from the local client regardless of any routed remote —
// only the /play/mix/* engine path forwards to a device). Release with DZFree.
//
//export DZTrackMixJSON
func DZTrackMixJSON(id *C.char) *C.char {
	c := curClient()
	if c == nil {
		return jsonStr(nil, errNotReady)
	}
	ts, err := c.TrackMix(C.GoString(id))
	return jsonStr(map[string]any{"tracks": bridge.FromTracks(ts)}, err)
}

// DZArtistMixJSON returns an "artist radio" mix seeded from an artist:
// {tracks:[...]} in the shared wire shape, mirroring DZFlowJSON.
//
//export DZArtistMixJSON
func DZArtistMixJSON(id *C.char) *C.char {
	c := curClient()
	if c == nil {
		return jsonStr(nil, errNotReady)
	}
	ts, err := c.ArtistMix(C.GoString(id))
	return jsonStr(map[string]any{"tracks": bridge.FromTracks(ts)}, err)
}

// DZHistoryRecentJSON returns the newest n entries of the machine-local
// listening history as a JSON array (newest first, same stable shape the
// control API's /history/recent serves); n <= 0 returns all. Empty/unavailable
// history yields "[]". Release with DZFree.
//
// Each entry is {trackId,title,artist,album?,kind?,startedAt,durationPlayedSec}.
// "kind" is omitted or "track" for a song and "episode" for a podcast episode —
// a GUI routes replay on it: episode -> DZPlayEpisode(trackId), else DZPlay.
//
//export DZHistoryRecentJSON
func DZHistoryRecentJSON(n C.int) *C.char {
	st := historyStore()
	if st == nil {
		return C.CString("[]")
	}
	entries, err := st.Recent(int(n))
	if err != nil {
		return C.CString("[]")
	}
	return jsonStr(history.PublicEntries(entries), nil)
}

// DZHistoryStatsJSON returns local listening stats over the last sinceDays
// (sinceDays <= 0 = all history) as
// {topTracks:[{trackId,title,artist,plays,totalSec}],
//
//	topArtists:[{artist,plays,totalSec}], totalSeconds:N}. Empty/unavailable
//
// history yields the same shape with empty arrays and totalSeconds:0. topTracks
// and topArtists are music-only (podcast episodes are excluded so a binged show
// can't pollute the charts); totalSeconds is all listening time. Release with
// DZFree.
//
//export DZHistoryStatsJSON
func DZHistoryStatsJSON(sinceDays C.int) *C.char {
	return jsonStr(historyStats(int(sinceDays)), nil)
}

// ---- podcasts (v0.4) ----

// DZSearchPodcastsJSON returns {podcasts:[...]} for a query.
//
//export DZSearchPodcastsJSON
func DZSearchPodcastsJSON(q *C.char) *C.char {
	c := curClient()
	if c == nil {
		return jsonStr(nil, errNotReady)
	}
	ps, err := c.SearchPodcasts(C.GoString(q))
	if err != nil {
		return jsonStr(nil, err)
	}
	return jsonStr(map[string]any{"podcasts": bridge.FromPodcasts(ps)}, nil)
}

// DZPodcastEpisodesJSON returns {episodes:[...]} for a show id.
//
//export DZPodcastEpisodesJSON
func DZPodcastEpisodesJSON(podcastID *C.char) *C.char {
	c := curClient()
	if c == nil {
		return jsonStr(nil, errNotReady)
	}
	es, err := c.PodcastEpisodes(C.GoString(podcastID))
	if err != nil {
		return jsonStr(nil, err)
	}
	return jsonStr(map[string]any{"episodes": bridge.FromEpisodes(es)}, nil)
}

// ---- audio: devices, gapless, crossfade, preload (v0.4) ----

// DZAudioDevicesJSON returns the available output devices:
// {devices:[{id,name,isDefault}]}. id "" is the system default.
//
//export DZAudioDevicesJSON
func DZAudioDevicesJSON() *C.char {
	mu.Lock()
	p := player
	mu.Unlock()
	if p == nil {
		return jsonStr(nil, errNotReady)
	}
	ds, err := p.Devices()
	if err != nil {
		return jsonStr(nil, err)
	}
	type jDev struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		IsDefault bool   `json:"isDefault"`
	}
	out := make([]jDev, len(ds))
	for i, d := range ds {
		out[i] = jDev{ID: d.ID, Name: d.Name, IsDefault: d.IsDefault}
	}
	return jsonStr(map[string]any{"devices": out}, nil)
}

// DZSetAudioDevice switches output to the given device id ("" = default).
//
//export DZSetAudioDevice
func DZSetAudioDevice(id *C.char) C.int {
	mu.Lock()
	p := player
	mu.Unlock()
	if p == nil {
		return 0
	}
	return ok(p.SetDevice(C.GoString(id)))
}

// DZCurrentAudioDevice returns the selected device id ("" = default).
//
//export DZCurrentAudioDevice
func DZCurrentAudioDevice() *C.char {
	mu.Lock()
	p := player
	mu.Unlock()
	if p == nil {
		return C.CString("")
	}
	return C.CString(p.CurrentDevice())
}

//export DZSetGapless
func DZSetGapless(on C.int) { withPlayer(func(p *audio.Player) { p.SetGapless(on != 0) }) }

//export DZGapless
func DZGapless() C.int {
	v := 0
	withPlayer(func(p *audio.Player) {
		if p.Gapless() {
			v = 1
		}
	})
	return C.int(v)
}

// DZAutoplay reports the shared autoplay switch (1 on, 0 off). A missing
// setting is off.
//
//export DZAutoplay
func DZAutoplay() C.int {
	on, _ := config.LoadAutoplay()
	if on {
		return 1
	}
	return 0
}

// DZSetAutoplay stores the switch and marks the question answered.
//
//export DZSetAutoplay
func DZSetAutoplay(on C.int) {
	_ = config.SaveAutoplay(on != 0)
	clearAutoplayOffer()
}

// DZAutoplayOffered reports whether the one-time question has already been
// answered (1) or not (0).
//
//export DZAutoplayOffered
func DZAutoplayOffered() C.int {
	_, offered := config.LoadAutoplay()
	if offered {
		return 1
	}
	return 0
}

// DZAutoplayOffer returns the id of the track whose queue just ended and is
// waiting for an answer, or "" when there is nothing to ask. Free with DZFree.
//
//export DZAutoplayOffer
func DZAutoplayOffer() *C.char {
	return C.CString(currentAutoplayOffer())
}

// DZAutoplayMissCount increments when a refill finds nothing and the seed is
// still the current row. Clients show a sentence once per new value.
//
//export DZAutoplayMissCount
func DZAutoplayMissCount() C.int { return C.int(autoplayMissCount()) }

// DZAnswerAutoplay records the answer. yes != 0 turns autoplay on and, when
// this engine still owns that seed, starts the mix. yes == 0 leaves it off.
//
//export DZAnswerAutoplay
func DZAnswerAutoplay(yes C.int) {
	if yes != 0 {
		_ = config.SaveAutoplay(true)
		if id, req := takeAutoplayOffer(); req != nil {
			go engineRefillFrom(deezer.Track{ID: id}, req)
		}
		return
	}
	clearAutoplayOffer()
	_ = config.MarkAutoplayOffered()
}

//export DZSetCrossfadeMS
func DZSetCrossfadeMS(ms C.int) { withPlayer(func(p *audio.Player) { p.SetCrossfadeMS(int(ms)) }) }

//export DZCrossfadeMS
func DZCrossfadeMS() C.int {
	v := 0
	withPlayer(func(p *audio.Player) { v = p.CrossfadeMS() })
	return C.int(v)
}

// DZEpisodeSpeed returns how fast podcast episodes are played, from 0.5 to 2 (1 is
// normal). The voice keeps its pitch, and music always plays at 1. Positions and
// durations stay in the episode's own time.
//
//export DZEpisodeSpeed
func DZEpisodeSpeed() C.double {
	v := 1.0
	withPlayer(func(p *audio.Player) { v = p.EpisodeSpeed() })
	return C.double(v)
}

// DZSetEpisodeSpeed changes the speed of the current episode and of later ones, and
// saves it. A value outside 0.5 to 2 is moved to the nearest end.
//
//export DZSetEpisodeSpeed
func DZSetEpisodeSpeed(speed C.double) {
	withPlayerNotify(func(p *audio.Player) { p.SetEpisodeSpeed(float64(speed)) })
}

// DZSetSleepTimer arms the sleep timer: pause after `minutes` (with a fade-out),
// or when the current track ends if endOfTrack != 0 (minutes ignored). Pass
// minutes <= 0 with endOfTrack == 0 to cancel.
//
//export DZSetSleepTimer
func DZSetSleepTimer(minutes C.int, endOfTrack C.int) {
	withPlayerNotify(func(p *audio.Player) {
		p.SetSleepTimer(time.Duration(int(minutes))*time.Minute, endOfTrack != 0)
	})
}

// DZCancelSleepTimer disarms the sleep timer.
//
//export DZCancelSleepTimer
func DZCancelSleepTimer() { withPlayerNotify(func(p *audio.Player) { p.CancelSleepTimer() }) }

// DZSleepTimerActive returns 1 if a sleep timer is armed, else 0.
//
//export DZSleepTimerActive
func DZSleepTimerActive() C.int {
	v := 0
	withPlayer(func(p *audio.Player) {
		if p.SleepActive() {
			v = 1
		}
	})
	return C.int(v)
}

// DZSleepTimerEndOfTrack returns 1 if the armed timer is end-of-track mode.
//
//export DZSleepTimerEndOfTrack
func DZSleepTimerEndOfTrack() C.int {
	v := 0
	withPlayer(func(p *audio.Player) {
		if p.SleepEndOfTrack() {
			v = 1
		}
	})
	return C.int(v)
}

// DZSleepTimerRemainingMS returns milliseconds until the timer fires (0 if none).
//
//export DZSleepTimerRemainingMS
func DZSleepTimerRemainingMS() C.longlong {
	var v int64
	withPlayer(func(p *audio.Player) { v = p.SleepRemainingMS() })
	return C.longlong(v)
}

// DZPreload resolves a track and preloads it for a gapless/crossfaded
// transition after the current track ends. Blocking. A call made while a DZPlay is
// still resolving is meant for the track after that one, and waits for it. The
// preload is dropped if, by the time it is resolved, the engine queue says that
// another track comes next.
//
//export DZPreload
func DZPreload(trackID *C.char, durationMS C.longlong) {
	_ = preloadTrack(C.GoString(trackID), int64(durationMS))
}

// DZPlayEpisode resolves + plays a podcast episode (plain, unencrypted stream).
// Mirrors DZPlay, return value included: it sets the episode as the current track
// at once (with id + duration), then enriches title / podcast name / artwork
// asynchronously via the REST /episode endpoint. It returns 0, and leaves everything
// as it is, while a Connect device is connected.
//
//export DZPlayEpisode
func DZPlayEpisode(episodeID *C.char, durationMS C.longlong) C.int {
	if started(playEpisode(C.GoString(episodeID), int64(durationMS))) {
		return 1
	}
	return 0
}

// ---- equalizer + mono downmix (v1.7) ----

// jEQState is the full EQ snapshot shared by every GUI: current settings plus
// the core-owned band/preset tables so the UIs never hardcode them.
type jEQState struct {
	Enabled  bool      `json:"enabled"`
	Mono     bool      `json:"mono"`
	PreampDB float64   `json:"preampDb"`
	GainsDB  []float64 `json:"gainsDb"`
	Preset   string    `json:"preset"`
	Bands    []float64 `json:"bands"`
	Presets  []string  `json:"presets"`
}

// DZEQJSON returns the equalizer state:
// {enabled,mono,preampDb,gainsDb:[10],preset,bands:[10],presets:[...]}.
//
//export DZEQJSON
func DZEQJSON() *C.char {
	var st jEQState
	withPlayer(func(p *audio.Player) {
		st = jEQState{
			Enabled:  p.EQEnabled(),
			Mono:     p.MonoDownmix(),
			PreampDB: p.EQPreampDB(),
			GainsDB:  p.EQGains(),
			Preset:   p.EQPreset(),
			Bands:    p.EQBands(),
			Presets:  audio.EQPresetNames,
		}
	})
	return jsonStr(st, nil)
}

// DZSetEQJSON applies a partial EQ update. Recognized keys (all optional):
// enabled (bool), mono (bool), preampDb (number), gainsDb ([10]number),
// preset (string), band ({"index":N,"gainDb":X}). Returns 1 on success, 0 if
// any present key failed to apply (unknown preset, bad band index/length).
//
//export DZSetEQJSON
func DZSetEQJSON(js *C.char) C.int {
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
	if err := json.Unmarshal([]byte(C.GoString(js)), &req); err != nil {
		return 0
	}
	ok := C.int(0)
	withPlayer(func(p *audio.Player) {
		ok = 1
		if req.Enabled != nil {
			p.SetEQEnabled(*req.Enabled)
		}
		if req.Mono != nil {
			p.SetMonoDownmix(*req.Mono)
		}
		if req.PreampDB != nil {
			p.SetEQPreamp(*req.PreampDB)
		}
		if req.Preset != nil {
			if err := p.SetEQPreset(*req.Preset); err != nil {
				ok = 0
			}
		}
		if req.GainsDB != nil {
			if err := p.SetEQGains(*req.GainsDB); err != nil {
				ok = 0
			}
		}
		if req.Band != nil {
			if err := p.SetEQGain(req.Band.Index, req.Band.GainDB); err != nil {
				ok = 0
			}
		}
	})
	return ok
}

// DZClearPreload discards a preloaded next track. Call when the upcoming track
// is no longer determined (shuffle/repeat toggled after a preload was armed) so
// a stale preload can't be gaplessly swapped in.
//
//export DZClearPreload
func DZClearPreload() { clearEnginePreload() }

// ---- engine queue sync (GUI queue -> engine) ----

// DZQueueSet replaces the engine-side playback queue with the GUI's queue so
// remote controllers see it on /status and /next + /prev walk it. js is a JSON
// array of tracks in the same wire shape every list call returns
// ({id,name,durationMs,artistLine,artistId,artists,albumName,artworkUrl,
// explicit}); only id is required, but durationMs should be set so controllers'
// end-of-track detection works. The cursor resets to 0 — follow with
// DZQueueSetIndex to point it at the playing row. Pass "[]" to clear. Once the
// cursor is aligned with the playing track, the ENGINE owns auto-advance for
// natural finishes (DZFinishedCount no longer bumps for queue-owned finishes;
// poll DZQueueIndex / DZNowPlayingJSON instead). GUIs that never call this keep
// today's behavior exactly. Returns 1 on success, 0 on a parse error.
//
//export DZQueueSet
func DZQueueSet(js *C.char) C.int {
	ts, err := queueTracksFromJSON(C.GoString(js))
	if err != nil {
		return 0
	}
	engineQueueSet(ts)
	return 1
}

// DZQueueSetIndex moves the engine queue's cursor to i (clamped; no-op when the
// queue is empty). Call it whenever the GUI changes the playing row so the
// engine queue tracks what is audible — that alignment is what lets the engine
// own auto-advance and gapless cursor sync for a synced queue.
//
//export DZQueueSetIndex
func DZQueueSetIndex(i C.int) { engineQueueSetIndex(int(i)) }

// DZQueueIndex returns the engine queue's cursor (-1 when empty/unsynced), so a
// GUI can resync its own cursor after an engine-driven advance (natural finish,
// remote /next|/prev, gapless promote).
//
//export DZQueueIndex
func DZQueueIndex() C.int { return C.int(engineQueueIndex()) }

// DZQueueVersion returns a counter bumped on every engine-queue CONTENT change
// (DZQueueSet, remote /queue/add|remove|move, /play/album, /play/mix/*) —
// cursor moves don't bump it. A GUI polls this cheaply and pulls DZQueueJSON
// only when a remote controller actually edited the queue.
//
//export DZQueueVersion
func DZQueueVersion() C.longlong { return C.longlong(engineQueueVersion()) }

// DZQueueJSON returns the engine queue as {"version":N,"index":I,"tracks":[..]}
// (tracks in the shared wire shape), so a GUI can adopt remote queue edits.
// Release with DZFree.
//
//export DZQueueJSON
func DZQueueJSON() *C.char {
	ts, idx, ver := engineQueueSnapshot()
	return jsonStr(map[string]any{
		"version": ver,
		"index":   idx,
		"tracks":  bridge.FromTracks(ts),
	}, nil)
}

// ---- engine queue edits (GUI Up-Next) ----

// DZQueueRemove removes the track at index i from the engine queue. The playing
// row can't be removed (guarded like the control API's /queue/remove — the audio
// would keep playing a track no longer in the queue, desyncing controllers).
// When routed to a Connect device the edit forwards to it. The version bump +
// state notify let a GUI resync its Up-Next via DZQueueVersion/DZQueueJSON.
// Returns 1 when the row was removed, 0 when the index is refused (out of
// range, or the playing row). Callers that still declare this as void ignore
// the value; a following DZQueueJSON shows whether the row is gone.
//
//export DZQueueRemove
func DZQueueRemove(i C.int) C.int {
	if engineQueueRemove(listenerStays(), int(i)) != nil {
		return 0
	}
	return 1
}

// DZQueueMove reorders the engine queue, moving the track at `from` to `to`. The
// cursor, history and shuffle cycle follow the moved track (queue.Move), so what
// is audible never changes; from == to is a no-op. Forwards to a routed Connect
// device. Bumps the version + notifies for GUI resync. Returns 1 when the
// move was accepted (including from == to), 0 when an index is out of range.
//
//export DZQueueMove
func DZQueueMove(from, to C.int) C.int {
	if engineQueueMove(listenerStays(), int(from), int(to)) != nil {
		return 0
	}
	return 1
}

// DZQueueInsertNext splices tracks into the engine queue right after the playing
// row ("play next"), for the GUI Up-Next editor. js is a single wire track
// object {...} or a JSON array [...] of them (same shape every list call
// returns; only id is required). A preloaded next is dropped (the upcoming track
// changed) and the version bumps + state notifies for GUI/controller resync.
// Returns 1 when the insert landed, 0 when the payload is empty or the device
// refused it. Callers that still declare this as void ignore the value.
//
//export DZQueueInsertNext
func DZQueueInsertNext(js *C.char) C.int {
	if engineQueueInsertNext(tracksFromInsertJSON(C.GoString(js))) != nil {
		return 0
	}
	return 1
}

// DZQueueAdd appends id, or inserts it after the playing row when next is 1.
// While a device is connected the edit is forwarded and the local queue is left
// as the list this device is streaming. Returns 1 on success, 0 on failure.
//
//export DZQueueAdd
func DZQueueAdd(id *C.char, next C.int) C.int {
	if engineQueueAdd(listenerStays(), C.GoString(id), next != 0) != nil {
		return 0
	}
	return 1
}

// DZQueueJump plays the queue row i. While a device is connected the jump is
// forwarded to that device. Returns 1 on success, 0 on failure.
//
//export DZQueueJump
func DZQueueJump(i C.int) C.int {
	if engineQueueJump(listenerStays(), int(i)) != nil {
		return 0
	}
	return 1
}

// ---- offline download (cache a full track's ciphertext for zero-network play) ----

// saves is the context of the songs being saved offline, which replaceListener ends.
// Guarded by mu; nil until the first save of a listener.
var (
	saves    context.Context
	endSaves context.CancelFunc
)

var errSaveStopped = errors.New("stopped because the listener changed")

// offlineSave returns the client and the context of what it saves as one. Both are nil
// when nobody is logged in.
func offlineSave() (*deezer.Client, context.Context) {
	mu.Lock()
	defer mu.Unlock()
	if client == nil {
		return nil, nil
	}
	if saves == nil {
		saves, endSaves = context.WithCancel(context.Background())
	}
	return client, saves
}

// stopSaves ends what the last listener is still saving offline.
func stopSaves() {
	mu.Lock()
	defer mu.Unlock()
	if saves != nil {
		endSaves()
		saves, endSaves = nil, nil
	}
}

// DZDownloadForOffline pre-fetches trackID's raw (still-encrypted) ciphertext
// into the on-disk media cache and persists its stream meta, so a later DZPlay
// serves it with zero network (PrepareStreamCached returns a CDNURL=="" plan the
// audio layer plays straight from cache). Returns {"status":...,"key":...} on
// success ("downloaded" when freshly fetched, "cached" when already present) or
// {"error":...}. Full encrypted tracks only — previews, podcast episodes and
// plain streams are never cached (use DZDownloadTrack for a decoded file on
// disk). Requires the media cache enabled (media.json mediaCacheMB>0). Blocking:
// call it off the UI thread. Release the result with DZFree.
//
// The failures a GUI can act on also carry a stable "code" next to "error":
// "cache_off" (no cache attached), "busy" (the track is being stored right now,
// usually because it is playing), "too_large" (it can never fit the cache
// budget), "full" (the tracks already kept offline leave no room for it) and
// "not_cacheable" (preview, unencrypted or replaced track). Any other error
// (network, login) has the message alone. A profile switch or a sign-out ends the
// save, and nothing of an unfinished one stays.
//
//export DZDownloadForOffline
func DZDownloadForOffline(trackID *C.char) *C.char {
	return jsonStr(downloadForOffline(C.GoString(trackID)))
}

func downloadForOffline(id string) (map[string]string, error) {
	if id == "" {
		return nil, errors.New("empty track id")
	}
	mc := curMediaCache()
	if mc == nil {
		// Not recorded as the last cache error: it would hide the reason the
		// cache is off, when there is one.
		return offlineFailure(errCacheOff), nil
	}
	c, ctx := offlineSave()
	if c == nil {
		return nil, errNotReady
	}
	key, fetched, err := c.CacheTrackContext(ctx, id, mc)
	if err != nil && ctx.Err() != nil && offlineCode(err) == "" {
		return offlineFailure(errSaveStopped), nil // the cache is not to blame
	}
	if err != nil {
		odlog.Warn("offline download of %s: %v", id, err)
		noteCacheError(err)
		return offlineFailure(err), nil
	}
	status := "cached"
	if fetched {
		status = "downloaded"
	}
	return map[string]string{"status": status, "key": key}, nil
}
