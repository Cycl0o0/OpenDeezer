package deezer

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/fetch"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/mediacache"
)

// ErrNotCacheable marks a track that can't be kept for offline play.
var ErrNotCacheable = errors.New("track not eligible for offline")

// CacheTrack makes trackID playable with zero network: its complete ciphertext
// and its stream metadata both end up in mc. It returns the cache key, and
// fetched=false when the track was already there. Nothing is committed on error.
func (c *Client) CacheTrack(trackID string, mc *mediacache.Cache) (key string, fetched bool, err error) {
	if trackID == "" {
		return "", false, errors.New("empty track id")
	}
	if m, ok := mc.GetMetaForTrack(trackID); ok {
		key = trackID + "." + m.Format
		if rc, _, hit := mc.Get(key); hit {
			_ = rc.Close() // an open handle would block deletion on Windows
			return key, false, nil
		}
		// Metadata outlives its evicted body: download again.
	}
	plan, err := c.PrepareStream(trackID)
	if err != nil {
		return "", false, err
	}
	if key, fetched, err = cachePlan(trackID, plan, mc); err != nil {
		return key, fetched, err
	}
	// The name is only for the list of downloads: do without it if this fails.
	if t, terr := c.Track(trackID); terr == nil {
		if m, ok := mc.GetMeta(key); ok {
			m.Title, m.Artist, m.DurationMS = t.Name, t.ArtistLine(), t.DurationMS
			_ = mc.PutMeta(key, m)
		}
	}
	return key, fetched, nil
}

// cachePlan downloads a resolved plan into mc.
func cachePlan(trackID string, plan *StreamPlan, mc *mediacache.Cache) (string, bool, error) {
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
		return key, false, putPlanMeta(mc, key, plan)
	}
	req, err := http.NewRequest(http.MethodGet, plan.CDNURL, nil)
	if err != nil {
		return "", false, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := fetch.Client(5 * time.Minute).Do(req)
	if err != nil {
		return "", false, classifyNet(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK { // a 206 would be a partial track
		return "", false, fmt.Errorf("CDN returned %s", resp.Status)
	}
	if err := mc.Fill(key, resp.Body); err != nil {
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
