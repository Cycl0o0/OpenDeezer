package ui

import (
	"fmt"
	"sync"

	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/i18n"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/mediacache"
)

// Cached tracks and the offline start.
//
// The player mirrors full tracks into the stream cache as they play. A track is
// "cached" once its complete body and its stream metadata are both on disk: it
// then plays with no network at all. This file records that metadata when a body
// is complete, lists the cached tracks, and lets the app start on them when the
// launch login finds no network.

// SetMediaCache hands the model the stream cache the player was given. Call it
// before the program runs. Without one, every play resolves through Deezer and
// the cached-tracks list says the cache is off.
func (m *Model) SetMediaCache(mc *mediacache.Cache) {
	m.cache = mc
	m.bindSaved()
	m.pending = &pendingMetas{}
	if mc != nil {
		pending := m.pending
		mc.SetOnCommit(func(key string) { pending.commit(mc, key) })
	}
}

// pendingMetas holds what to record for the plans that were resolved, by cache
// key, until their audio is complete in the cache. The player's download stores
// the audio on its own goroutine, hence the lock.
type pendingMetas struct {
	mu    sync.Mutex
	byKey map[string]mediacache.StreamMeta
}

func (p *pendingMetas) add(key string, meta mediacache.StreamMeta) {
	p.mu.Lock()
	defer p.mu.Unlock()
	// Tracks that were skipped before their download ended never leave the map:
	// keep it from growing over a long session.
	if p.byKey == nil || len(p.byKey) >= 64 {
		p.byKey = map[string]mediacache.StreamMeta{}
	}
	p.byKey[key] = meta
}

// commit records the metadata of the body mc just stored under key. A refusal
// (the body was evicted before the metadata could be written) keeps the stash
// so a later commit of the same key can retry.
func (p *pendingMetas) commit(mc *mediacache.Cache, key string) {
	p.mu.Lock()
	meta, ok := p.byKey[key]
	p.mu.Unlock()
	if !ok {
		return
	}
	if err := mc.PutMeta(key, meta); err != nil {
		return
	}
	p.forget(key)
}

func (p *pendingMetas) forget(key string) {
	p.mu.Lock()
	delete(p.byKey, key)
	p.mu.Unlock()
}

func (p *pendingMetas) len() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.byKey)
}

// noteCacheable remembers what to record for a freshly resolved plan, so that
// the track becomes playable offline once its whole body is in the cache, even
// when it is skipped before its end. Call it before the player gets the plan.
func (m *Model) noteCacheable(t deezer.Track, plan *deezer.StreamPlan) {
	if m.cache == nil || m.episodeMode {
		return
	}
	meta, ok := deezer.PlanMeta(t.ID, plan)
	if !ok {
		return
	}
	meta.Title, meta.Artist, meta.DurationMS = t.Name, t.ArtistLine(), t.DurationMS
	key := t.ID + "." + meta.Format
	// A preload may have stored the body already. Playing it then hits the cache
	// and never commits again, so the metadata has to be written now.
	if rc, _, hit := m.cache.Get(key); hit {
		_ = rc.Close()
		if err := m.cache.PutMeta(key, meta); err == nil && m.pending != nil {
			m.pending.forget(key)
		}
		return
	}
	if m.pending == nil {
		m.pending = &pendingMetas{}
	}
	m.pending.add(key, meta)
}

func (m *Model) listenerTracks() []mediacache.CachedTrack {
	listener := ""
	if m.validSaved() {
		listener = m.saved.owner
	}
	return m.cache.TracksFor(listener)
}

// cachedCount is how many tracks play with no network.
func (m *Model) cachedCount() int {
	if m.cache == nil {
		return 0
	}
	return len(m.listenerTracks())
}

// offlineMenuRows is the home screen of an offline start: what works without
// Deezer, and a way back online.
func (m *Model) offlineMenuRows() []list.Item {
	items := []list.Item{
		row{kind: rowMenu, title: i18n.T("Cached tracks"), desc: i18n.T("play without a connection"), action: actCached},
		row{kind: rowMenu, title: i18n.T("Reconnect"), desc: i18n.T("No internet connection"), action: actReconnect},
		row{kind: rowMenu, title: i18n.T("Language") + ": " + currentLanguageName(), desc: i18n.T("interface language"), action: actLanguage},
	}
	if m.saved != nil {
		items = append(items, savedMenuItem())
	}
	return items
}

// enterOffline shows the offline home: the launch login found no network, and
// there are cached tracks to play.
func (m *Model) enterOffline() {
	m.offline = true
	m.returnToMenu()
	m.status = i18n.T("No internet connection — only cached tracks can play")
}

// cachedRow renders one cached track: what was recorded with it, and its size.
func cachedRow(ct mediacache.CachedTrack) row {
	t := deezer.Track{ID: ct.ID, Name: ct.Title, DurationMS: ct.DurationMS}
	if t.Name == "" {
		t.Name = i18n.Tf("Track %s", ct.ID) // cached before titles were recorded
	}
	desc := fmtBytes(ct.Bytes)
	if f := deezer.FormatLabel(ct.Format); f != "" {
		desc += " · " + f
	}
	if ct.Artist != "" {
		t.Artists = []deezer.Artist{{Name: ct.Artist}}
		desc = ct.Artist + " · " + desc
	}
	return row{kind: rowCached, title: t.Name, desc: desc, track: t}
}

// openCachedList shows the cached tracks, most recently played first. keep is
// the row to stay on after a removal (0 when opening).
func (m *Model) openCachedList(keep int) {
	if m.cache == nil {
		m.status = i18n.T("The stream cache is off. Set its size in Settings (press ,) and restart.")
		return
	}
	cached := m.listenerTracks()
	items := make([]list.Item, len(cached))
	browse := make([]deezer.Track, len(cached))
	for i, ct := range cached {
		r := cachedRow(ct)
		items[i], browse[i] = r, r.track
	}
	// Held aside until a row is played, like every browse list.
	m.openPage(page{title: i18n.T("Cached tracks"), key: "cached", items: items, cursor: keep, browse: browse})
	if len(items) == 0 {
		m.status = i18n.T("Nothing is cached.")
		return
	}
	_, total := m.cache.Stats()
	m.status = i18n.Tf("%s stored · X remove · C clear cache", fmtBytes(total))
}

// onCachedList reports whether the cached-tracks list is on screen (with at
// least one row: an empty one has nothing to act on).
func (m *Model) onCachedList() bool {
	if m.screen != screenList {
		return false
	}
	items := m.list.Items()
	if len(items) == 0 {
		return false
	}
	r, ok := items[0].(row)
	return ok && r.kind == rowCached
}

// removeCached deletes the highlighted cached track from the disk.
func (m *Model) removeCached() {
	it, ok := m.list.SelectedItem().(row)
	if !ok || it.kind != rowCached || m.cache == nil {
		return
	}
	idx := m.list.Index()
	if !m.cache.RemoveTrack(it.track.ID) {
		m.status = i18n.T("Remove the saved list to release this track.")
		return
	}
	m.openCachedList(idx)
	m.status = i18n.Tf("Removed from cache: %s", it.track.Name)
}

// clearCached empties the cache after the y/n confirmation.
func (m *Model) clearCached() {
	if m.cache == nil {
		return
	}
	m.closeSaved()
	defer m.bindSaved()
	if err := m.cache.Clear(); err != nil {
		m.status = i18n.Tf("Error: %s", err.Error())
		return
	}
	m.openCachedList(0)
	m.status = i18n.T("Cache cleared")
}

// offlineBlocked answers a key that needs Deezer while nobody is logged in: the
// request could only time out, and what the footer would then say about the
// account (plan, entitlements) would be wrong.
func (m *Model) offlineBlocked(key string) bool {
	if !m.offline {
		return false
	}
	switch key {
	case "/", "f", "a", "m", "l", "o", "D", "A":
		m.status = i18n.T("No internet connection")
		return true
	}
	return false
}

// reconnectCmd tries the login again from the offline home.
func (m *Model) reconnectCmd() tea.Cmd {
	if m.loading {
		return nil
	}
	m.loading = true
	m.status = i18n.T("Reconnecting…")
	return m.loginCmd("")
}

// fmtBytes renders a size the way the other clients' cache lists do.
func fmtBytes(n int64) string {
	const kb, mb, gb = 1 << 10, 1 << 20, 1 << 30
	switch {
	case n >= gb:
		return fmt.Sprintf("%.1f GB", float64(n)/gb)
	case n >= mb:
		return fmt.Sprintf("%.1f MB", float64(n)/mb)
	case n >= kb:
		return fmt.Sprintf("%.0f KB", float64(n)/kb)
	default:
		return fmt.Sprintf("%d B", n)
	}
}
