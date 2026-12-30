package audio

import "io"

// StreamCache is an optional on-disk cache of raw CDN stream bodies, keyed by
// "trackID.format" (e.g. "12345.MP3_320"). The stored bytes are exactly what
// the CDN served — still stripe-encrypted ciphertext for tracks — so nothing
// decrypted ever lands on disk; decryption still happens in the normal
// playback pipeline. *mediacache.Cache satisfies this interface; the audio
// package depends only on the interface so the cache stays a pluggable opt-in.
type StreamCache interface {
	// Get returns a reader over the cached body and its size when key is
	// present. The caller must close the reader.
	Get(key string) (io.ReadCloser, int64, bool)
	// TeeReader returns a reader that consumes src while mirroring the bytes
	// into the cache under key, committing the entry on clean EOF and
	// discarding the partial write on any read/write error. Implementations
	// return src unchanged when they cannot start the write (e.g. one is
	// already in progress for key).
	TeeReader(key string, src io.Reader) io.Reader
}

// SetStreamCache attaches an optional raw-stream cache used by every source
// created afterwards (Play/Preload). nil — the default — disables caching.
// Only full encrypted track streams are cached; previews and plain passthrough
// streams (podcasts) never touch the cache.
//
// It may be called at any time, also while a track plays: a source keeps the
// cache it was created with, so the change applies from the next one on.
func (p *Player) SetStreamCache(c StreamCache) {
	if c == nil {
		p.streamCache.Store(nil)
		return
	}
	p.streamCache.Store(&c)
}

// StreamCache returns the attached raw-stream cache, or nil.
func (p *Player) StreamCache() StreamCache {
	if c := p.streamCache.Load(); c != nil {
		return *c
	}
	return nil
}
