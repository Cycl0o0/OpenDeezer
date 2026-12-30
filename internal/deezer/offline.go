package deezer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/fetch"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/mediacache"
)

// ctxReader aborts a cache Fill before commit if ctx is cancelled right up to
// EOF, so a cancelled offline download never leaves an orphan body behind.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (cr ctxReader) Read(p []byte) (int, error) {
	if err := cr.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := cr.r.Read(p)
	if cerr := cr.ctx.Err(); cerr != nil {
		return n, cerr
	}
	return n, err
}

// ErrNotCacheable marks a track that can't be kept for offline play.
var ErrNotCacheable = errors.New("track not eligible for offline")

// ErrNotOffline is returned (wrapped) when a track would have to come from
// Deezer but there is no session to ask with: the engine started without a
// network, and the track is not complete on this device. Test with IsNotOffline.
var ErrNotOffline = errors.New("not kept offline")

// IsNotOffline reports whether err (or anything it wraps) is ErrNotOffline.
func IsNotOffline(err error) bool { return errors.Is(err, ErrNotOffline) }

// OfflinePlan returns the plan that plays trackID from mc with zero network, or
// ok=false when its body or its stream metadata is missing. It needs no client:
// the decryption key derives from the track id.
func OfflinePlan(trackID string, mc *mediacache.Cache) (plan *StreamPlan, ok bool) {
	if mc == nil {
		return nil, false
	}
	m, ok := mc.Playable(trackID)
	if !ok || !m.Encrypted || m.Preview {
		// Only full encrypted tracks are served from the cache (see cachePlan).
		return nil, false
	}
	// Open the body once: a file that vanished from disk is only noticed (and
	// forgotten, with its metadata) when someone tries to read it. A cache-only
	// plan for it could only fail as offline, even with a working connection.
	rc, _, hit := mc.Get(trackID + "." + m.Format)
	if !hit {
		return nil, false
	}
	_ = rc.Close() // an open handle would block deletion on Windows
	return &StreamPlan{TrackID: trackID, Format: m.Format, GainDB: m.GainDB, Encrypted: true}, true
}

// OfflineTracks lists what plays from mc with zero network as tracks a queue can
// hold, most recently used first. Only what was recorded with the body is known:
// the title, the artist line and the duration, and none of them for songs cached
// before 4.0.
func OfflineTracks(mc *mediacache.Cache) []Track {
	if mc == nil {
		return nil
	}
	cached := mc.Tracks()
	out := make([]Track, 0, len(cached))
	for _, ct := range cached {
		out = append(out, offlineTrack(ct))
	}
	return out
}

// OfflineTrack is the cached track id as OfflineTracks would list it, and
// ok=false when it does not play offline.
func OfflineTrack(trackID string, mc *mediacache.Cache) (Track, bool) {
	if mc == nil {
		return Track{}, false
	}
	m, ok := mc.Playable(trackID)
	if !ok {
		return Track{}, false
	}
	return offlineTrack(mediacache.CachedTrack{ID: trackID, Title: m.Title, Artist: m.Artist, DurationMS: m.DurationMS}), true
}

func offlineTrack(ct mediacache.CachedTrack) Track {
	t := Track{ID: ct.ID, Name: ct.Title, DurationMS: ct.DurationMS}
	if ct.Artist != "" {
		t.Artists = []Artist{{Name: ct.Artist}}
	}
	return t
}

// PlanMeta is the metadata to record for plan once its body is complete in the
// cache, so that the track id then plays offline. ok=false for what is never
// kept: previews, unencrypted streams, a plan that already came from the cache,
// and a replacement Deezer served under another id (its media and decryption key
// belong to that id).
func PlanMeta(trackID string, plan *StreamPlan) (m mediacache.StreamMeta, ok bool) {
	if trackID == "" || plan == nil || plan.CDNURL == "" || !plan.Encrypted || plan.Preview || plan.TrackID != trackID {
		return mediacache.StreamMeta{}, false
	}
	return mediacache.StreamMeta{Format: plan.Format, Encrypted: true, GainDB: plan.GainDB}, true
}

// CacheTrack makes trackID playable with zero network: its complete ciphertext
// and its stream metadata both end up in mc, pinned so that later streams do not
// evict them. It returns the cache key, and fetched=false when the track was
// already there (it is pinned then too). Nothing is committed on error.
func (c *Client) CacheTrack(trackID string, mc *mediacache.Cache) (key string, fetched bool, err error) {
	return c.CacheTrackContext(context.Background(), trackID, mc)
}

// DownloadClient binds export metadata, pagination and stream resolution to
// this transfer without changing the transport used by ongoing playback.
func (c *Client) DownloadClient(ctx context.Context) (*Client, error) {
	return c.LibraryReader().collectionClient(ctx)
}

// CacheTrackContext allows pinning an existing file without network permission.
// Cancellation stops a pending media request and aborts its partial cache write.
func (c *Client) CacheTrackContext(ctx context.Context, trackID string, mc *mediacache.Cache) (key string, fetched bool, err error) {
	if trackID == "" {
		return "", false, errors.New("empty track id")
	}
	if m, ok := mc.GetMetaForTrack(trackID); ok {
		key = trackID + "." + m.Format
		if rc, _, hit := mc.Get(key); hit {
			_ = rc.Close() // an open handle would block deletion on Windows
			return key, false, mc.Pin(key)
		}
		// Metadata outlives its evicted body: download again.
	}
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	if ctx.Done() != nil && c.LoggedIn() { // else PrepareStream says that nobody is
		c, err = c.DownloadClient(ctx)
		if err != nil {
			return "", false, err
		}
	}
	plan, err := c.PrepareStream(trackID)
	if cerr := ctx.Err(); cerr != nil { // not "no network", as the request says
		return "", false, cerr
	}
	if err != nil {
		return "", false, err
	}
	if key, fetched, err = cachePlan(ctx, trackID, plan, mc); err != nil {
		return key, fetched, err
	}
	// The name is only for the list of downloads: do without it if this fails.
	if ctx.Err() != nil {
		return key, fetched, nil
	}
	if t, terr := c.Track(trackID); terr == nil {
		if m, ok := mc.GetMeta(key); ok {
			m.Title, m.Artist, m.DurationMS = t.Name, t.ArtistLine(), t.DurationMS
			_ = mc.PutMeta(key, m)
		}
	}
	return key, fetched, nil
}

// cachePlan downloads a resolved plan into mc.
func cachePlan(ctx context.Context, trackID string, plan *StreamPlan, mc *mediacache.Cache) (string, bool, error) {
	if !plan.Encrypted || plan.Preview {
		return "", false, fmt.Errorf("%w (preview or unencrypted stream)", ErrNotCacheable)
	}
	if plan.TrackID != trackID {
		// Deezer substituted another release. Its media is keyed by its own id, so
		// finding it again needs a lookup: it would not play without a network.
		return "", false, fmt.Errorf("%w (Deezer replaced it with track %s)", ErrNotCacheable, plan.TrackID)
	}
	key := plan.TrackID + "." + plan.Format
	if rc, _, hit := mc.Get(key); hit {
		_ = rc.Close()
		if err := mc.Pin(key); err != nil {
			return key, false, err
		}
		return key, false, putPlanMeta(mc, key, plan)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, plan.CDNURL, nil)
	if err != nil {
		return "", false, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := fetch.Client(5 * time.Minute).Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return "", false, ctx.Err()
		}
		return "", false, classifyNet(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK { // a 206 would be a partial track
		return "", false, fmt.Errorf("CDN returned %s", resp.Status)
	}
	err = mc.FillPinned(key, ctxReader{ctx: ctx, r: resp.Body})
	if cerr := ctx.Err(); cerr != nil && err != nil {
		return "", false, cerr
	}
	if err != nil {
		return "", false, err
	}
	return key, true, putPlanMeta(mc, key, plan)
}

func putPlanMeta(mc *mediacache.Cache, key string, plan *StreamPlan) error {
	return mc.PutMeta(key, mediacache.StreamMeta{
		Format:    plan.Format,
		Encrypted: plan.Encrypted,
		GainDB:    plan.GainDB,
		Preview:   plan.Preview,
	})
}
