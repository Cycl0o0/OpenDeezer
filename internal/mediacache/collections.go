package mediacache

import (
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
)

// Collection is one listener's offline snapshot. Listener is session.Owner.Key(),
// never a credential. Tracks retain source order, including repeated songs.
type Collection struct {
	Listener string            `json:"listener"`
	Kind     string            `json:"kind"` // album, playlist or liked
	ID       string            `json:"id"`
	Title    string            `json:"title"`
	Cover    string            `json:"cover,omitempty"`
	Tracks   []CollectionTrack `json:"tracks"`
}

type CollectionTrack struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Artist     string `json:"artist"`
	Cover      string `json:"cover,omitempty"`
	DurationMS int64  `json:"durationMs"`
	// Bytes is the actual size on disk. Zero means missing, including after
	// interruption or an external deletion. Never trust it from the caller.
	Bytes int64 `json:"bytes,omitempty"`
}

func (l Collection) valid() bool {
	if l.Listener == "" || l.ID == "" || (l.Kind != "album" && l.Kind != "playlist" && l.Kind != "liked") || l.Tracks == nil {
		return false
	}
	for _, t := range l.Tracks {
		if t.ID == "" || t.ID == "0" || strings.Contains(t.ID, ".") {
			return false
		}
	}
	return true
}

func (c *Cache) keptLocked(key string, e entry) bool {
	id, _, _ := strings.Cut(key, ".")
	return e.pinned || (key != "" && c.held[id] == key)
}

// Bind at most one full format per song, even when several listeners or
// collections need it. Never take a second copy just because it was played.
func (c *Cache) bindLocked(key string, m StreamMeta) {
	id, _, _ := strings.Cut(key, ".")
	current, needed := c.held[id]
	if !needed {
		return
	}
	if !m.Encrypted || m.Preview {
		if current == key {
			c.held[id] = ""
		}
		return
	}
	if current == "" {
		c.held[id] = key
	}
}

func (c *Cache) rebuildHoldsLocked() {
	c.held = c.holdsForLocked(c.collections)
}

func (c *Cache) holdsForLocked(lists []Collection) map[string]string {
	old := c.held
	held := make(map[string]string)
	for _, list := range lists {
		for _, t := range list.Tracks {
			held[t.ID] = ""
			if _, ok := c.entries[old[t.ID]]; ok { // another program may have removed it
				held[t.ID] = old[t.ID]
			}
		}
	}
	// Keep a direct download in preference to reserving extra space after
	// restart. For equivalent candidates choose the last one played.
	for key, m := range c.metas {
		id, _, _ := strings.Cut(key, ".")
		current, needed := held[id]
		if !needed || !m.Encrypted || m.Preview {
			continue
		}
		e, ok := c.entries[key]
		if !ok {
			continue
		}
		prev, exists := c.entries[current]
		if !exists || (e.pinned && !prev.pinned) || (old[id] == "" && e.pinned == prev.pinned && e.accessSeq > prev.accessSeq) {
			held[id] = key
		}
	}
	return held
}

// Collections returns an independent snapshot without exposing other profiles.
// A missing body keeps its place so that a later sync can repair it.
func (c *Cache) Collections(listener string) []Collection {
	c.mu.Lock()
	c.refreshLocked()
	bodies := make(map[string]entry)
	out := []Collection{}
	for _, list := range c.collections {
		if list.Listener != listener {
			continue
		}
		list.Tracks = slices.Clone(list.Tracks)
		for _, t := range list.Tracks {
			if key := c.held[t.ID]; key != "" {
				bodies[key] = c.entries[key]
			}
		}
		out = append(out, list)
	}
	c.mu.Unlock()

	// Check each body once without holding the index lock or promoting the
	// whole library in the LRU. A refresh must be able to repair short files.
	sizes := make(map[string]int64, len(bodies))
	for key, e := range bodies {
		info, err := os.Stat(e.path)
		if errors.Is(err, os.ErrNotExist) || (err == nil && info.Mode().IsRegular() && info.Size() != e.size) {
			c.dropBody(key, e)
		} else if err == nil && info.Mode().IsRegular() {
			id, _, _ := strings.Cut(key, ".")
			sizes[id] = e.size
		}
	}
	for _, list := range out {
		for i, t := range list.Tracks {
			list.Tracks[i].Bytes = sizes[t.ID]
		}
	}
	return out
}

// SaveCollection replaces a complete listing, preserving already downloaded
// songs shared with other lists. Pending rows bind when PutMeta lands. The
// caller must preflight the size of missing songs before starting downloads.
func (c *Cache) SaveCollection(list Collection) error {
	return c.updateCollection(list, false, nil)
}

// ForgetCollection releases only this profile's claim. Unclaimed bodies
// become ordinary stream entries and can be evicted to satisfy the budget.
func (c *Cache) ForgetCollection(listener, kind, id string) error {
	return c.updateCollection(Collection{Listener: listener, Kind: kind, ID: id}, true, nil)
}

// ErrCollectionChanged invalidates outstanding price quotes and in-flight
// transfers after a clear, removal, or another collection publication.
var ErrCollectionChanged = errors.New("offline collections changed")

// CollectionVersion is process-local, and moves too when another program changes
// the lists. A worker captures it before enumeration.
func (c *Cache) CollectionVersion() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.refreshLocked()
	return c.collectionVersion
}

type collectionQuote struct {
	ctx     context.Context
	version uint64
	sizes   map[string]int64
}

// StartCollection rechecks the approved sizes and pins under the index lock.
// A zero price means a known unavailable row. A formerly cached row that
// disappeared requires a new quote. The returned version fences all fills for this snapshot.
func (c *Cache) StartCollection(ctx context.Context, list Collection, version uint64, sizes map[string]int64) (uint64, error) {
	quote := &collectionQuote{ctx, version, sizes}
	if err := c.updateCollection(list, false, quote); err != nil {
		return 0, err
	}
	return quote.version, nil
}

// Store the membership and the evidence of individual pins in a single
// atomic index replacement. Delay destructive eviction until it succeeds.
func (c *Cache) updateCollection(list Collection, remove bool, quote *collectionQuote) error {
	if !remove {
		if !list.valid() {
			return errors.New("invalid offline collection")
		}
		list.Tracks = slices.Clone(list.Tracks)
		for i := range list.Tracks {
			list.Tracks[i].Bytes = 0
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	defer c.changeLocked()()
	if quote != nil {
		if err := quote.ctx.Err(); err != nil {
			return err
		}
		if quote.version != c.collectionVersion {
			return ErrCollectionChanged
		}
		plan := c.planCollectionLocked(list)
		for _, id := range plan.Missing {
			size, ok := quote.sizes[id]
			if !ok || size < 0 {
				return ErrCollectionChanged
			}
			if size > plan.Available {
				return ErrFull
			}
			plan.Available -= size
		}
	}
	before, held := c.collections, c.held
	previous := c.pinnedLocked("")
	next := c.withoutLocked(list)
	if remove && len(next) == len(before) {
		c.collectionVersion++ // also cancel a first save still estimating
		return nil
	}
	if !remove {
		next = append(next, list)
	}
	c.collections = next
	c.rebuildHoldsLocked()
	if !remove && c.pinnedLocked("") > c.max && c.pinnedLocked("") > previous {
		c.collections, c.held = before, held
		return ErrFull
	}
	if err := c.saveIndexLocked(); err != nil {
		c.collections, c.held = before, held
		return err
	}
	c.collectionVersion++
	if quote != nil {
		quote.version = c.collectionVersion
	}
	if c.evictLocked() {
		_ = c.saveIndexLocked() // entries without a file are dropped when it is read
	}
	changes.Add(1)
	return nil
}

func (c *Cache) withoutLocked(list Collection) []Collection {
	next := make([]Collection, 0, len(c.collections)+1)
	for _, item := range c.collections {
		if item.Listener != list.Listener || item.Kind != list.Kind || item.ID != list.ID {
			next = append(next, item)
		}
	}
	return next
}

// CollectionPlan counts each song once. Available is the space left for
// Missing after replacing the old snapshot, including reclaimable streams.
// The caller supplies sizes for these IDs using its selected audio quality.
type CollectionPlan struct {
	Missing     []string `json:"missing"`
	CachedBytes int64    `json:"cachedBytes"`
	Available   int64    `json:"available"`
}

// PlanCollection does not publish the snapshot or evict any files.
func (c *Cache) PlanCollection(list Collection) (CollectionPlan, error) {
	if !list.valid() {
		return CollectionPlan{}, errors.New("invalid offline collection")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.refreshLocked()
	return c.planCollectionLocked(list), nil
}

func (c *Cache) planCollectionLocked(list Collection) CollectionPlan {
	held := c.holdsForLocked(append(c.withoutLocked(list), list))
	plan := CollectionPlan{Available: c.max, Missing: []string{}}
	for k, e := range c.entries {
		id, _, _ := strings.Cut(k, ".")
		if e.pinned || held[id] == k {
			plan.Available -= e.size
		}
	}
	seen := make(map[string]bool)
	for _, t := range list.Tracks {
		if seen[t.ID] {
			continue
		}
		seen[t.ID] = true
		if key := held[t.ID]; key != "" {
			plan.CachedBytes += c.entries[key].size
		} else {
			plan.Missing = append(plan.Missing, t.ID)
		}
	}
	if plan.Available < 0 {
		plan.Available = 0
	}
	return plan
}

// FillCollection writes an ordinary, unpinned cache entry. Validate the
// publication again at the actual file swap, including after the last Read.
func (c *Cache) FillCollection(ctx context.Context, version uint64, id string, meta StreamMeta, r io.Reader) error {
	if id == "" || strings.Contains(id, ".") || meta.Format == "" || strings.Contains(meta.Format, ".") || !meta.Encrypted || meta.Preview {
		return errors.New("invalid offline track")
	}
	key := id + "." + meta.Format
	commitMetaLocked := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if c.collectionVersion != version {
			return ErrCollectionChanged
		}
		if held, ok := c.held[id]; !ok || held != "" {
			return ErrCollectionChanged
		}
		return c.putMetaLocked(key, meta)
	}
	return c.fill(key, r, false, commitMetaLocked)
}

func (c *Cache) invalidateCollections() {
	c.mu.Lock()
	c.collectionVersion++
	c.mu.Unlock()
}
