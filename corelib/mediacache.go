// The media cache of a running engine: opened, resized and closed while music
// plays, and told what each stored body is.
package main

import (
	"path/filepath"
	"strings"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/audio"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	odlog "github.com/Cycl0o0/OpenDeezer/v4/internal/log"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/mediacache"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/offline"
)

// cacheLive owns the one cache instance of this process (see mediacache.Live).
var cacheLive mediacache.Live

var offlineLists offline.Controller

// mediaCacheDir is where the media cache lives.
func mediaCacheDir() (string, error) {
	dir, err := config.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "mediacache"), nil
}

// applyMediaCache makes the engine's cache match a budget of mb megabytes (0 or
// less = off) and hands it to both users: the player p, which streams through it,
// and preparePlan, which plans offline plays from it. It applies from the next
// track on; what is playing keeps the cache it started with. Best-effort: when
// the cache can't be opened, playback runs uncached and lastError says why. Call
// it with mu held.
func applyMediaCache(p interface{ SetStreamCache(audio.StreamCache) }, mb int) {
	dir, err := mediaCacheDir()
	if err != nil {
		odlog.Warn("media cache: no data directory: %v", err)
		noteCacheError(err)
		return
	}
	resume := offlineLists.SuspendCache()
	defer resume()
	mc, err := cacheLive.Apply(dir, int64(mb)<<20, cacheCommitted)
	noteCacheError(err)
	mediaCache = mc
	offlineLists.SetCache(mc)
	if mc == nil {
		p.SetStreamCache(nil) // an untyped nil: a nil *Cache would not read as off
		if err != nil {
			odlog.Warn("media cache: %v", err)
		} else {
			odlog.Info("media cache off (mediaCacheMB is %d)", mb)
		}
		return
	}
	p.SetStreamCache(mc)
	odlog.Info("media cache on (%d MB) in %s", mb, dir)
}

// setMediaCacheMB saves the budget and applies it to the running engine. Before
// DZInit there is no player yet: it applies the saved value itself.
func setMediaCacheMB(mb int) error {
	m := config.LoadMedia()
	m.MediaCacheMB = max(mb, 0)
	if err := config.SaveMedia(m); err != nil {
		return err
	}
	mu.Lock()
	defer mu.Unlock()
	if player != nil {
		applyMediaCache(player, m.MediaCacheMB)
	}
	return nil
}

// cacheCommitted runs when a complete body was stored in mc: a streamed track
// whose download just ended, however little of it was listened to. Recording its
// metadata now, and not when the track ends, is what makes a skipped track
// playable offline and visible in the list of cached tracks. Bodies nobody
// resolved a plan for here (offline downloads) record their own.
func cacheCommitted(mc *mediacache.Cache, key string) {
	id, format, ok := strings.Cut(key, ".")
	if !ok {
		return
	}
	pendingMetaMu.Lock()
	m, ok := pendingMeta[id]
	pendingMetaMu.Unlock()
	if !ok || m.Format != format {
		return
	}
	t, named := knownTrack(id)
	if named {
		m.Title, m.Artist, m.DurationMS = t.Name, t.ArtistLine(), t.DurationMS
	}
	if err := mc.PutMeta(key, m); err != nil {
		// Leave the stash. The body may commit a moment later, or the natural
		// finish may retry once the audio is actually there.
		odlog.Info("media cache: %s is not kept for offline: %v", key, err)
		return
	}
	pendingMetaMu.Lock()
	if cur, still := pendingMeta[id]; still && cur.Format == format {
		delete(pendingMeta, id)
	}
	pendingMetaMu.Unlock()
	if named {
		return
	}
	// An ad-hoc play the queue knows nothing about: ask for its title, off this
	// goroutine, which is the download's.
	go func() {
		c := curClient()
		if c == nil || !c.LoggedIn() {
			return
		}
		if t, err := c.Track(id); err == nil && t.Name != "" {
			m.Title, m.Artist, m.DurationMS = t.Name, t.ArtistLine(), t.DurationMS
			_ = mc.PutMeta(key, m) // refused if the body was evicted meanwhile
		}
	}()
}

// knownTrack finds the title of a track the engine is playing or has queued.
func knownTrack(id string) (deezer.Track, bool) {
	if t := currentTrack(); t.ID == id && t.Name != "" {
		return t, true
	}
	queueMu.Lock()
	defer queueMu.Unlock()
	for _, t := range engineQ.Tracks() {
		if t.ID == id && t.Name != "" {
			return t, true
		}
	}
	return deezer.Track{}, false
}

// clearMediaCache deletes every cached body, also when the cache is off.
func clearMediaCache() error {
	resume := offlineLists.SuspendCache()
	defer resume()
	if mc := curMediaCache(); mc != nil {
		return mc.Clear()
	}
	dir, err := mediaCacheDir()
	if err != nil {
		return err
	}
	return cacheLive.Clear(dir)
}
