// Package mediacache implements an opt-in, on-disk, thread-safe LRU cache for
// raw Deezer CDN stream payloads.
//
// Keys are of the form "trackID.format" (e.g. "12345.MP3_320" or "67890.FLAC").
// The stored bytes are exactly the response body bytes fetched from the CDN
// (stripe-encrypted ciphertext for tracks; plaintext for some podcasts/previews).
// Decryption (via deezer.NewStripeDecryptor) and all higher-level decode/playback
// still occur in the normal pipeline; the cache never stores plaintext audio.
//
// Persistence: entries survive process restarts. On New the directory is
// scanned to rebuild the in-memory index. Recency is approximated by file
// mtime for the initial ordering after a restart; during a run Get/Put update
// both mtime (via Chtimes) and an in-memory sequence number for precise LRU.
//
// On-disk filenames: every committed entry gets its OWN unique filename
// (a hex-encoding of the key plus a monotonic sequence, e.g.
// "31322e4d50335f333230-2a"). The actual path is stored in the index entry
// and Get opens exactly that path. Replacing a key never reuses or overwrites
// the previous file — a new commit renames its temp to a brand-new name and
// only then swaps the index pointer, leaving the old file to be reclaimed
// best-effort. This is what makes replace/evict safe on Windows, where an open
// file cannot be renamed over or deleted (see TestReplaceWhileReaderOpen).
//
// Atomicity: Put returns a WriteCloser that writes to a temp file. The entry
// only becomes visible to Get (and is added to the LRU) when Close() returns
// successfully after an atomic rename to a fresh, unique final name. Partial
// writes, crashes, or Close without full data leave no visible entry (temps
// are cleaned on New and on failed commits).
//
// Eviction: performed synchronously on successful Put commit. We evict the
// least-recently-used *complete* entries until under maxBytes. We never evict
// a key that currently has an in-progress Put (tracked cheaply via an
// in-memory set). We do not track open Get readers (to avoid refcounting
// overhead); on Unix an unlinked file remains readable by existing fds until
// they are closed. On Windows a busy file cannot be deleted, so that victim's
// eviction (and the best-effort removal of a replaced entry's old file) is
// skipped and the file is left as an orphan; the next New reclaims it once no
// reader holds it. This never blocks a commit or a rename.
//
// Concurrency: all public methods are safe for concurrent use. No background
// goroutines are spawned. Several programs may have the same directory open:
// see shared.go.
//
// Recovery: New rebuilds the index from index.json (falling back to a
// filesystem scan if it is missing or corrupt), drops entries whose file is
// missing or size-mismatched, and reclaims (best-effort deletes) any data file
// that is not referenced by a live index entry — orphans left by a crashed
// replace or by a delete that a reader was blocking. An undeletable orphan is
// left in place and retried on the next New. A temp file that another program is
// still writing stays.
//
// Usage from the coordinator (see integration notes at end of file):
//   - The cache lives under the normal config dir (e.g. <config.Dir()>/mediacache).
//   - It is OFF by default; a config toggle (size>0) creates it.
//   - In the source download path the body is obtained from cache when possible
//     or wrapped with TeeReader on miss before being fed to decrypt/plain path.
//   - PrepareStream (token dance + CDN URL resolution) can be skipped or
//     short-circuited when a hit is known in advance (the higher layer may keep
//     a tiny side cache of "known cached track+format" metadata).
package mediacache

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
)

// removeFile is os.Remove, indirected so tests can simulate removal failures
// (e.g. a Windows sharing violation while a reader still has the file open).
var removeFile = os.Remove

// fileSep separates the hex-encoded key from the monotonic sequence in an
// on-disk filename. Both sides are drawn from the hex alphabet ([0-9a-f]) plus
// the sequence's decimal-less hex digits, so the separator is unambiguous and
// no data filename can collide with "index.json", "index.json.tmp*", "*.tmp",
// or ".tmp-*" (temps used by CreateTemp), keeping the recovery scan simple.
const fileSep = "-"

const indexName = "index.json"

// encodeKey hex-encodes an arbitrary cache key into a filesystem-safe token.
// Hex is fully reversible, so a filesystem-only rebuild (when index.json is
// absent or corrupt) can recover the original key from the filename.
func encodeKey(key string) string { return hex.EncodeToString([]byte(key)) }

// parseFileName reverses the "<hexKey>-<hexSeq>" scheme. ok is false for names
// that are not ours (temps, index files, or anything not matching the scheme).
func parseFileName(name string) (key string, seq uint64, ok bool) {
	i := strings.LastIndex(name, fileSep)
	if i <= 0 || i == len(name)-1 {
		return "", 0, false
	}
	kb, err := hex.DecodeString(name[:i])
	if err != nil {
		return "", 0, false
	}
	seq, err = strconv.ParseUint(name[i+1:], 16, 64)
	if err != nil {
		return "", 0, false
	}
	return string(kb), seq, true
}

// newFilePathLocked allocates a fresh, unique on-disk path for a commit of key. It
// never returns the name of an existing file, so os.Rename onto it can never
// overwrite (and thus never fail against) a file a reader currently holds open.
func (c *Cache) newFilePathLocked(key string) string {
	enc := encodeKey(key)
	for {
		c.fileSeq++
		p := filepath.Join(c.dir, enc+fileSep+strconv.FormatUint(c.fileSeq, 16))
		if _, err := os.Stat(p); errors.Is(err, os.ErrNotExist) {
			return p
		}
		// Extremely unlikely collision with a surviving orphan from a prior
		// run whose index was lost: bump the sequence and try again.
	}
}

// Cache is an on-disk LRU cache of raw stream payloads.
type Cache struct {
	dir         string
	max         int64
	mu          sync.Mutex
	entries     map[string]entry
	total       int64
	nextSeq     uint64
	fileSeq     uint64              // monotonic; makes every committed file name unique
	writing     map[string]struct{} // keys with active Put writers (protect from eviction)
	metas       map[string]StreamMeta
	collections []Collection
	held        map[string]string // track ID -> reserved body key, empty until available
	// onCommit runs after an entry was stored (see SetOnCommit).
	onCommit func(key string)
	// index and indexInfo are index.json as this Cache last read or wrote it.
	index     []byte
	indexInfo os.FileInfo

	collectionVersion uint64
}

type entry struct {
	path      string
	size      int64
	accessSeq uint64 // higher = more recent (precise LRU in this process)
	// pinned marks a body the user asked to keep (FillPinned, Pin): eviction
	// never takes it, only RemoveTrack and Clear do.
	pinned bool
}

// changes counts what Changes reports. It is per process, not per Cache, so a
// frontend's copy stays comparable when the cache is switched off and on again.
var changes atomic.Int64

// Changes returns a counter that moves whenever the list Tracks returns may have
// changed: a body stored, evicted or removed, metadata recorded, a cache opened
// or cleared. It is cheap: a frontend that marks cached tracks can poll it and
// reload its list only when it moved.
func Changes() int64 { return changes.Load() }

type indexData struct {
	Collections []Collection          `json:"collections,omitempty"`
	Entries     map[string]indexEntry `json:"entries"`
	NextSeq     uint64                `json:"nextSeq"`
	FileSeq     uint64                `json:"fileSeq"`
	Metas       map[string]StreamMeta `json:"metas,omitempty"`
}

type indexEntry struct {
	File      string `json:"file"` // on-disk basename (unique per commit)
	Size      int64  `json:"size"`
	AccessSeq uint64 `json:"accessSeq"`
	Pinned    bool   `json:"pinned,omitempty"`
}

// StreamMeta is the minimal subset of StreamPlan fields persisted per cache
// key so that a cached ciphertext can yield a fully playable plan with no
// PrepareStream / token / get_url network round-trips.
type StreamMeta struct {
	Format     string
	Encrypted  bool
	GainDB     float64
	Preview    bool
	DurationMS int64  // milliseconds; 0 if unknown (playback callers often supply separately)
	Title      string `json:",omitempty"` // for listing the cache; "" if unknown
	Artist     string `json:",omitempty"`
}

// New creates or opens the cache in dir. maxBytes is the soft limit: entries are
// evicted here and on every Put commit to stay at or below it, except pinned
// ones (see FillPinned). dir is created if needed.
// Partial, zero-length, and temp files are cleaned; a corrupt index is ignored.
func New(dir string, maxBytes int64) (*Cache, error) {
	if dir == "" {
		return nil, errors.New("mediacache: empty dir")
	}
	if maxBytes < 0 {
		return nil, errors.New("mediacache: maxBytes must be >= 0")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	// Versions before 4.0 created the directory world-readable. Tightening it is
	// best-effort and skips symlinks: a filesystem without modes must not disable
	// the cache.
	if fi, err := os.Lstat(dir); err == nil && fi.Mode().Type() == os.ModeDir {
		_ = os.Chmod(dir, 0o700)
	}
	c := &Cache{
		dir:     dir,
		max:     maxBytes,
		entries: make(map[string]entry),
		writing: make(map[string]struct{}),
		metas:   make(map[string]StreamMeta),
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	lock := lockDir(dir)
	c.recoverLocked()
	// The budget may have shrunk since the last run.
	if c.evictLocked() {
		_ = c.saveIndexLocked() // entries without a file are dropped when it is read
	}
	if lock != nil {
		_ = lock.Close()
	}
	changes.Add(1)
	return c, nil
}

// SetMax changes the budget of an open cache. Shrinking evicts at once, least
// recently used first; pinned entries stay even when they alone exceed the new
// budget (Info reports both numbers), and nothing more can be pinned meanwhile.
func (c *Cache) SetMax(maxBytes int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	defer c.changeLocked()()
	c.max = max(maxBytes, 0)
	if c.evictLocked() {
		_ = c.saveIndexLocked() // entries without a file are dropped when it is read
		changes.Add(1)
	}
}

// SetOnCommit installs f, called with the key each time a complete body was
// stored, by a stream or by Fill. The engine uses it to record the metadata of a
// streamed track as soon as its audio is there, however long it is then
// listened to. f runs on the writer's goroutine without the cache's lock, so it
// may call back into the cache; it must not block for long, since for a stream
// that goroutine is the download. nil removes it.
func (c *Cache) SetOnCommit(f func(key string)) {
	c.mu.Lock()
	c.onCommit = f
	c.mu.Unlock()
}

func (c *Cache) recoverLocked() {
	c.cleanTempsLocked()

	rebuilt := false
	if ix, ok := c.loadIndexLocked(); ok && (len(ix.entries) > 0 || len(ix.collections) > 0) {
		c.entries, c.metas, c.collections = ix.entries, ix.metas, ix.collections
		c.total = 0
		for _, e := range c.entries {
			c.total += e.size
		}
		c.nextSeq, c.fileSeq = ix.nextSeq, ix.fileSeq
		c.rebuildHoldsLocked()
	} else {
		// Fallback: rebuild from filesystem using mtimes for initial recency
		// order (index.json missing or corrupt).
		c.rebuildFromFSLocked()
		rebuilt = true
	}

	// Any data file not referenced by a live entry is an orphan: a leftover
	// from a crashed replace, or a file whose delete a reader was blocking.
	c.reclaimOrphansLocked()
	if rebuilt && len(c.entries) > 0 {
		_ = c.saveIndexLocked() // the next change starts from what is in the index
	}
}

// reclaimOrphansLocked best-effort deletes every data file in the cache dir
// that is not referenced by a live index entry. Index/temp files are left to
// their own cleanup. An undeletable orphan (e.g. a reader still holds it open
// on Windows) is left in place; the next New retries it.
func (c *Cache) reclaimOrphansLocked() {
	live := make(map[string]struct{}, len(c.entries))
	var maxSeq uint64
	for _, e := range c.entries {
		live[filepath.Base(e.path)] = struct{}{}
	}
	des, err := os.ReadDir(c.dir)
	if err != nil {
		return
	}
	for _, de := range des {
		if de.IsDir() {
			continue
		}
		name := de.Name()
		if strings.HasPrefix(name, "index.json") ||
			strings.HasSuffix(name, ".tmp") || strings.HasPrefix(name, ".tmp-") {
			continue
		}
		// Keep fileSeq above any sequence still present on disk so a future
		// commit can never regenerate a name that collides with an orphan.
		if _, seq, ok := parseFileName(name); ok && seq > maxSeq {
			maxSeq = seq
		}
		if _, ok := live[name]; ok {
			continue
		}
		// Orphan: best-effort delete. If a reader still holds it open (Windows)
		// the remove fails and we simply leave it — the next New retries it.
		_ = removeFile(filepath.Join(c.dir, name))
	}
	if maxSeq >= c.fileSeq {
		c.fileSeq = maxSeq
	}
}

func (c *Cache) cleanTempsLocked() {
	des, err := os.ReadDir(c.dir)
	if err != nil {
		return
	}
	for _, de := range des {
		if de.IsDir() {
			continue
		}
		name := de.Name()
		if strings.HasSuffix(name, ".tmp") || strings.HasPrefix(name, ".tmp-") ||
			strings.HasPrefix(name, "index.json.tmp") {
			if p := filepath.Join(c.dir, name); !config.FileHeld(p) {
				_ = os.Remove(p)
			}
		}
	}
}

// savedIndex is what index.json holds that can be used.
type savedIndex struct {
	entries          map[string]entry
	metas            map[string]StreamMeta
	collections      []Collection
	nextSeq, fileSeq uint64
}

func (c *Cache) loadIndexLocked() (ix savedIndex, ok bool) {
	p := filepath.Join(c.dir, indexName)
	c.indexInfo, _ = os.Stat(p)
	b, err := os.ReadFile(p)
	if err != nil {
		return savedIndex{}, false
	}
	c.index = b
	return c.parseIndex(b)
}

func (c *Cache) parseIndex(b []byte) (ix savedIndex, ok bool) {
	// Use raw for metas so a corrupt meta entry (bad type or value) does not
	// nuke the entire index; we drop only the bad meta(s).
	var raw struct {
		Collections json.RawMessage            `json:"collections"`
		Entries     map[string]indexEntry      `json:"entries"`
		NextSeq     uint64                     `json:"nextSeq"`
		FileSeq     uint64                     `json:"fileSeq"`
		Metas       map[string]json.RawMessage `json:"metas"`
	}
	if json.Unmarshal(b, &raw) != nil || raw.Entries == nil {
		return savedIndex{}, false
	}
	valid := make(map[string]entry)
	maxSeq := raw.NextSeq
	maxFileSeq := raw.FileSeq
	for k, ie := range raw.Entries {
		if k == "" || ie.File == "" {
			continue
		}
		// index.json is plain data on disk: only accept the names this package
		// generates for that very key, so an edited index can't point an entry
		// (and later its eviction) at a file outside the cache directory.
		if fk, _, pok := parseFileName(ie.File); !pok || fk != k {
			continue
		}
		pth := filepath.Join(c.dir, ie.File)
		fi, serr := os.Lstat(pth)
		if serr != nil || !fi.Mode().IsRegular() || fi.Size() != ie.Size {
			// Missing or size-mismatched: drop the entry. The (possibly
			// corrupt) file is now unreferenced and reclaimOrphansLocked
			// deletes it.
			continue
		}
		valid[k] = entry{path: pth, size: ie.Size, accessSeq: ie.AccessSeq, pinned: ie.Pinned}
		if ie.AccessSeq > maxSeq {
			maxSeq = ie.AccessSeq
		}
		if _, seq, pok := parseFileName(ie.File); pok && seq > maxFileSeq {
			maxFileSeq = seq
		}
	}
	validMetas := make(map[string]StreamMeta)
	for k, rm := range raw.Metas {
		if _, hasBody := valid[k]; !hasBody {
			// Metadata whose audio is gone (or never arrived) would promise a
			// track that can't play: forget it with the body.
			continue
		}
		var m StreamMeta
		if json.Unmarshal(rm, &m) == nil {
			validMetas[k] = m
		}
		// corrupt meta for this k is dropped; body (if any) remains usable
	}
	var lists, validLists []Collection
	if json.Unmarshal(raw.Collections, &lists) == nil {
		for _, list := range lists {
			if list.valid() {
				validLists = append(validLists, list)
			}
		}
	}
	return savedIndex{valid, validMetas, validLists, maxSeq + 1, maxFileSeq}, true
}

func (c *Cache) rebuildFromFSLocked() {
	c.entries = make(map[string]entry)
	c.metas = make(map[string]StreamMeta)
	c.total = 0
	c.nextSeq = 1
	c.fileSeq = 0

	des, err := os.ReadDir(c.dir)
	if err != nil {
		return
	}

	type cand struct {
		e   entry
		mt  time.Time
		seq uint64
	}
	// Multiple files may map to the same key (orphans from a crashed replace).
	// Keep the newest (highest sequence) per key; the rest stay unreferenced
	// and are reclaimed by reclaimOrphansLocked.
	best := make(map[string]cand)
	for _, de := range des {
		if de.IsDir() {
			continue
		}
		name := de.Name()
		if strings.HasSuffix(name, ".tmp") || strings.HasPrefix(name, ".tmp-") ||
			strings.HasPrefix(name, "index.json") {
			continue
		}
		key, seq, ok := parseFileName(name)
		if !ok {
			continue // not one of ours; reclaimOrphansLocked handles it
		}
		if seq > c.fileSeq {
			c.fileSeq = seq
		}
		pth := filepath.Join(c.dir, name)
		fi, serr := os.Lstat(pth)
		if serr != nil || !fi.Mode().IsRegular() || fi.Size() == 0 {
			continue // symlink, zero-length, or partial; leave for reclaimOrphansLocked
		}
		if ex, seen := best[key]; !seen || seq > ex.seq {
			best[key] = cand{
				e:   entry{path: pth, size: fi.Size()},
				mt:  fi.ModTime(),
				seq: seq,
			}
		}
	}

	// sort oldest (smallest mtime) first so we can assign low seqs to LRU
	cands := make([]cand, 0, len(best))
	for _, cd := range best {
		cands = append(cands, cd)
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].mt.Before(cands[j].mt) })

	for i, cd := range cands {
		key, _, _ := parseFileName(filepath.Base(cd.e.path))
		cd.e.accessSeq = uint64(i + 1)
		c.entries[key] = cd.e
		c.total += cd.e.size
	}
	if len(cands) > 0 {
		c.nextSeq = uint64(len(cands)) + 1
	}
}

func (c *Cache) saveIndexLocked() error {
	d := indexData{
		Collections: c.collections,
		Entries:     make(map[string]indexEntry, len(c.entries)),
		NextSeq:     c.nextSeq,
		FileSeq:     c.fileSeq,
		Metas:       make(map[string]StreamMeta, len(c.metas)),
	}
	for k, e := range c.entries {
		d.Entries[k] = indexEntry{File: filepath.Base(e.path), Size: e.size, AccessSeq: e.accessSeq, Pinned: e.pinned}
	}
	for k, m := range c.metas {
		d.Metas[k] = m
	}
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(c.dir, "index.json.tmp*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	p := filepath.Join(c.dir, indexName)
	if err := os.Rename(tmpName, p); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	c.index = b
	c.indexInfo, _ = os.Stat(p)
	return nil
}

// Get returns a reader for a cached entry (if present), its size, and true.
// A hit bumps the entry to most-recent (both in-memory seq and file mtime).
// The caller must Close the returned ReadCloser.
func (c *Cache) Get(key string) (io.ReadCloser, int64, bool) {
	if key == "" {
		return nil, 0, false
	}
	c.mu.Lock()
	c.refreshLocked()
	e, ok := c.entries[key]
	if !ok {
		c.mu.Unlock()
		return nil, 0, false
	}
	sz := e.size
	// bump recency
	c.nextSeq++
	e.accessSeq = c.nextSeq
	c.entries[key] = e
	pth := e.path
	c.mu.Unlock()

	// update mtime for restart recency (best-effort)
	now := time.Now()
	_ = os.Chtimes(pth, now, now)

	f, err := os.Open(pth)
	if err != nil {
		c.dropBody(key, e)
		return nil, 0, false
	}
	// A refresh probes the body through Get even if no list was opened.
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() || info.Size() != sz {
		_ = f.Close()
		if err == nil && info.Mode().IsRegular() {
			c.dropBody(key, e)
		}
		return nil, 0, false
	}
	return f, sz, true
}

// A writer may have installed a replacement while the old path was being
// checked. Never release the new body's collection hold or metadata.
func (c *Cache) dropBody(key string, e entry) {
	c.mu.Lock()
	if cur, ok := c.entries[key]; ok && cur.path == e.path {
		delete(c.entries, key)
		c.bindLocked(key, StreamMeta{})
		delete(c.metas, key)
		c.total -= e.size
		changes.Add(1)
	}
	c.mu.Unlock()
	_ = os.Remove(e.path)
}

// ErrBusy is returned (wrapped) by Put, and so by Fill, while another writer is
// storing the same key: typically the player, streaming that very track.
var ErrBusy = errors.New("mediacache: put already in progress")

// Put returns a WriteCloser that receives the raw bytes. The bytes are written
// to a temporary file. Only when Close returns nil is the entry atomically
// renamed into place, added to the index, and made visible to Get. The caller
// is responsible for calling Close. If Close is never called (or returns an
// error) no partial entry is left. A caller whose source failed midway must
// call Abort instead of Close: Close commits whatever was written.
//
// An entry that can't fit fails its Write (ErrTooLarge, or ErrFull when the
// pinned entries leave no room for it) and commits nothing: one very long track
// must not push everything else out of the cache.
func (c *Cache) Put(key string) (Writer, error) { return c.put(key, false, nil) }

func (c *Cache) put(key string, pinned bool, commitMetaLocked func() error) (Writer, error) {
	if key == "" {
		return nil, errors.New("mediacache: empty key")
	}
	c.mu.Lock()
	if _, busy := c.writing[key]; busy {
		c.mu.Unlock()
		return nil, fmt.Errorf("%w for %s", ErrBusy, key)
	}
	c.writing[key] = struct{}{}
	c.mu.Unlock()

	// Any previous complete entry for this key stays visible (and accounted)
	// until the replacement commits in putWriter.Close, which renames its temp
	// to a BRAND-NEW unique file and only then swaps the index pointer. The old
	// file is never overwritten or deleted on this path (only best-effort
	// afterwards), so an abandoned or failed rewrite never destroys a good
	// cached copy and a reader holding the old file is never disturbed. The
	// writing marker above keeps the old entry safe from eviction meanwhile.

	// Another program that starts deletes the temp files nobody holds: it must not
	// look between the two calls.
	lock := lockDir(c.dir)
	tmp, err := os.CreateTemp(c.dir, ".tmp-")
	if err == nil {
		config.HoldFile(tmp)
	}
	if lock != nil {
		_ = lock.Close()
	}
	if err != nil {
		c.unmarkWriting(key)
		return nil, err
	}

	return &putWriter{
		commitMetaLocked: commitMetaLocked,
		c:                c,
		key:              key,
		tmp:              tmp,
		pinned:           pinned,
	}, nil
}

// Writer receives one entry's raw bytes (see Put). Finish it with exactly one of
// Close, which commits the entry, or Abort, which discards it. Aborting after
// Close is a no-op, so "defer w.Abort()" is a safe cleanup.
type Writer interface {
	io.WriteCloser
	Abort()
}

// ErrTooLarge is returned by Fill for a body that can never fit the budget.
var ErrTooLarge = errors.New("mediacache: track is larger than the whole cache")

// ErrFull is returned when a body would fit the budget but the pinned entries
// leave too little of it. Removing a pinned track or raising the budget helps.
var ErrFull = errors.New("mediacache: pinned tracks fill the cache")

// Fill stores everything r yields under key. Unlike a bare Put it is all or
// nothing: a read error, a write error, an empty body or one larger than the
// cache commits nothing, and a previous entry for key survives.
func (c *Cache) Fill(key string, r io.Reader) error { return c.fill(key, r, false, nil) }

// FillPinned is Fill for a body the user asked to keep: once stored, it is not
// evicted to make room for what is streamed later. It fails with ErrFull rather
// than dropping another pinned body.
func (c *Cache) FillPinned(key string, r io.Reader) error { return c.fill(key, r, true, nil) }

func (c *Cache) fill(key string, r io.Reader, pinned bool, commitMetaLocked func() error) error {
	w, err := c.put(key, pinned, commitMetaLocked)
	if err != nil {
		return err
	}
	defer w.Abort()
	n, err := io.Copy(w, r)
	if err != nil {
		return err
	}
	if n == 0 {
		return errors.New("mediacache: empty body")
	}
	return w.Close()
}

// Pin keeps an entry that is already stored, as FillPinned would have. It
// reports ErrNoBody for a key that is not cached and ErrFull when the pinned
// entries leave no room for it.
func (c *Cache) Pin(key string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	defer c.changeLocked()()
	e, ok := c.entries[key]
	if !ok {
		return ErrNoBody
	}
	if e.pinned {
		return nil
	}
	if err := c.roomLocked(key, e.size); err != nil {
		return err
	}
	streamed := e
	e.pinned = true
	c.entries[key] = e
	if err := c.saveIndexLocked(); err != nil {
		c.entries[key] = streamed // it would be evicted after a restart
		return err
	}
	changes.Add(1)
	return nil
}

// roomLocked reports whether size bytes can be stored under key next to the
// pinned entries, which are never evicted: nil, ErrTooLarge or ErrFull. What key
// holds now does not count, a commit replaces it.
func (c *Cache) roomLocked(key string, size int64) error {
	if size > c.max {
		return ErrTooLarge
	}
	if size > c.max-c.pinnedLocked(key) {
		return ErrFull
	}
	return nil
}

// pinnedLocked is the total size of the pinned entries other than except.
func (c *Cache) pinnedLocked(except string) (n int64) {
	for k, e := range c.entries {
		if c.keptLocked(k, e) && k != except {
			n += e.size
		}
	}
	return n
}

type putWriter struct {
	c       *Cache
	key     string
	tmp     *os.File
	pinned  bool
	abort   bool
	closed  bool
	written int64

	commitMetaLocked func() error // optional collection metadata commit under c.mu
}

func (w *putWriter) Write(p []byte) (int, error) {
	if w.closed || w.abort {
		return 0, errors.New("mediacache: write after close")
	}
	w.c.mu.Lock()
	err := w.c.roomLocked(w.key, w.written+int64(len(p)))
	w.c.mu.Unlock()
	if err != nil {
		return 0, err // stop writing now instead of filling the disk first
	}
	n, err := w.tmp.Write(p)
	w.written += int64(n)
	return n, err
}

func (w *putWriter) Abort() {
	if w.closed {
		return
	}
	w.abort = true
	_ = w.Close()
}

func (w *putWriter) Close() error {
	if w.closed {
		return nil
	}
	w.closed = true
	defer w.c.unmarkWriting(w.key)

	name := w.tmp.Name()
	if w.abort || w.written == 0 {
		_ = w.tmp.Close()
		_ = os.Remove(name)
		return nil
	}
	if err := w.commit(name); err != nil {
		_ = os.Remove(name)
		return err
	}
	changes.Add(1)
	w.c.mu.Lock()
	hook := w.c.onCommit
	w.c.mu.Unlock()
	if hook != nil {
		hook(w.key)
	}
	return nil
}

func (w *putWriter) commit(name string) error {
	c := w.c
	c.mu.Lock()
	defer c.mu.Unlock()
	// The temp file is only free for others to delete once it is closed: by then
	// they have to wait.
	defer c.changeLocked()()
	if err := w.tmp.Close(); err != nil { // a deferred write error (disk full): the file may be short
		return err
	}
	// Checked again: the budget may have shrunk, or another pinned entry landed,
	// since the last Write.
	if err := c.roomLocked(w.key, w.written); err != nil {
		return err
	}

	// Atomic install onto a BRAND-NEW unique name. Because final never names an
	// existing file, this rename can never overwrite (and thus never fail
	// against) a file a concurrent reader holds open — the key Windows fix.
	final := c.newFilePathLocked(w.key)
	if err := os.Rename(name, final); err != nil {
		return err
	}
	old, hadOld := c.entries[w.key]
	if hadOld {
		c.total -= old.size
	}
	c.total += w.written
	c.nextSeq++
	c.entries[w.key] = entry{
		path:      final,
		size:      w.written,
		accessSeq: c.nextSeq,
		pinned:    w.pinned || old.pinned,
	}
	// Publish collection membership and playback metadata before another
	// writer can claim this space. Keep the old file until the index succeeds.
	if w.commitMetaLocked != nil {
		if err := w.commitMetaLocked(); err != nil {
			c.total -= w.written
			if hadOld {
				c.entries[w.key] = old
				c.total += old.size
			} else {
				delete(c.entries, w.key)
			}
			_ = os.Remove(final)
			return err
		}
	}

	c.evictLocked()
	if c.saveIndexLocked() != nil {
		// The new body plays until this program ends. The index still names the
		// old one: leave its file, or neither would be there after a restart.
		return nil
	}
	// Best-effort remove the OLD file now that no live entry references it. A
	// reader may still hold it open (guaranteed to fail on Windows); if so we
	// leave it as an orphan for the next New to reclaim. Whatever the outcome
	// (removed, already gone, or open-and-undeletable) we never fail the commit
	// on it.
	if hadOld && old.path != final {
		_ = removeFile(old.path)
	}
	return nil
}

func (c *Cache) unmarkWriting(key string) {
	c.mu.Lock()
	delete(c.writing, key)
	c.mu.Unlock()
}

// TeeReader returns a reader that consumes src while simultaneously writing a
// copy through the cache under key. On clean EOF the cache entry is committed.
// On any error (or non-EOF termination) the partial cache write is discarded.
// The returned reader does not close src; the caller remains responsible for
// src's lifecycle (typical for http response bodies).
func (c *Cache) TeeReader(key string, src io.Reader) io.Reader {
	if c == nil || key == "" {
		return src
	}
	wc, err := c.Put(key)
	if err != nil {
		return src
	}
	return &teeReader{src: src, wc: wc}
}

type teeReader struct {
	src io.Reader
	wc  Writer
	err error
}

func (t *teeReader) Read(p []byte) (int, error) {
	n, rerr := t.src.Read(p)
	if n > 0 && t.err == nil {
		if _, werr := t.wc.Write(p[:n]); werr != nil {
			t.err = werr
		}
	}
	if rerr != nil {
		// decide commit vs discard
		if rerr == io.EOF && t.err == nil {
			_ = t.wc.Close()
		} else {
			t.wc.Abort()
		}
		return n, rerr
	}
	return n, nil
}

// evictLocked removes least-recent entries (by accessSeq) until under limit and
// reports whether it removed any. It skips keys that are currently being written
// and pinned ones, so the cache can stay above a budget that was lowered below
// what the user asked to keep. The caller saves the index.
func (c *Cache) evictLocked() (evicted bool) {
	for c.total > c.max && len(c.entries) > 0 {
		var victim string
		var victimSeq uint64
		for k, e := range c.entries {
			if _, busy := c.writing[k]; busy || c.keptLocked(k, e) {
				continue
			}
			if victim == "" || e.accessSeq < victimSeq {
				victim = k
				victimSeq = e.accessSeq
			}
		}
		if victim == "" {
			break
		}
		e := c.entries[victim]
		if err := removeFile(e.path); err != nil && !errors.Is(err, os.ErrNotExist) {
			// The file could not be deleted (e.g. Windows sharing violation
			// while a reader has it open). Keep the entry and its accounting
			// intact so the index never desyncs from disk — dropping only the
			// bookkeeping would orphan the file and let recover() reload it
			// past maxBytes. Stop here (a retry would pick the same LRU victim
			// and spin); the next Put commit retries eviction.
			break
		}
		c.total -= e.size
		delete(c.entries, victim)
		delete(c.metas, victim)
		evicted = true
	}
	return evicted
}

// Stats returns the current number of entries and total bytes stored.
func (c *Cache) Stats() (entries int, bytes int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.refreshLocked()
	return len(c.entries), c.total
}

// Info is a snapshot of the cache for a status screen or a bug report.
type Info struct {
	Dir      string // where the cache lives
	MaxBytes int64  // the budget it was opened with
	Entries  int    // stored bodies
	Bytes    int64  // their total size
	// OrphanBodies counts the bodies without metadata. They spare a download
	// when the track is streamed again, but can't play without a connection, so
	// Tracks leaves them out.
	OrphanBodies int
	// PinnedBytes is the part of Bytes that eviction leaves alone. Above MaxBytes
	// when the budget was lowered below what the user asked to keep.
	PinnedBytes int64
}

// Info reports where the cache is and what it holds.
func (c *Cache) Info() Info {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.refreshLocked()
	in := Info{Dir: c.dir, MaxBytes: c.max, Entries: len(c.entries), Bytes: c.total, PinnedBytes: c.pinnedLocked("")}
	for k := range c.entries {
		if _, ok := c.metas[k]; !ok {
			in.OrphanBodies++
		}
	}
	return in
}

// Clear removes all entries (best-effort) and resets the cache. It does not
// remove the directory itself.
func (c *Cache) Clear() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	defer c.changeLocked()()
	c.collectionVersion++
	paths := make([]string, 0, len(c.entries))
	for _, e := range c.entries {
		paths = append(paths, e.path)
	}
	c.entries = make(map[string]entry)
	c.metas = make(map[string]StreamMeta)
	c.collections, c.held = nil, nil
	c.total = 0
	c.nextSeq = 1
	// also nuke any stray data files (temps cleaned separately)
	des, _ := os.ReadDir(c.dir)
	for _, de := range des {
		if de.IsDir() {
			continue
		}
		name := de.Name()
		if !strings.HasPrefix(name, "index.json") && !strings.HasSuffix(name, ".tmp") && !strings.HasPrefix(name, ".tmp-") {
			paths = append(paths, filepath.Join(c.dir, name))
		}
	}
	for _, p := range paths {
		_ = os.Remove(p)
	}
	changes.Add(1)
	return c.saveIndexLocked() // the saved lists would be back after a restart
}

// ErrNoBody is returned by PutMeta for a key whose audio is not in the cache.
var ErrNoBody = errors.New("mediacache: no cached body for this key")

// PutMeta stores (or overwrites) the minimal stream metadata for a cache key.
// It is persisted in index.json immediately. The key's body must already be
// committed, else ErrNoBody: metadata marks a track as playable from the cache
// alone, which is only true once its audio is there (a stream that was
// interrupted and resumed plays to the end without ever being stored).
func (c *Cache) PutMeta(key string, m StreamMeta) error {
	if key == "" {
		return errors.New("mediacache: empty key")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	defer c.changeLocked()()
	return c.putMetaLocked(key, m)
}

// putMetaLocked is PutMeta inside a change that has begun (see changeLocked).
func (c *Cache) putMetaLocked(key string, m StreamMeta) error {
	if _, ok := c.entries[key]; !ok {
		return ErrNoBody
	}
	if c.metas == nil {
		c.metas = make(map[string]StreamMeta)
	}
	previous, had := c.metas[key]
	id, _, _ := strings.Cut(key, ".")
	old, wanted := c.held[id]
	c.metas[key] = m
	c.bindLocked(key, m)
	if err := c.saveIndexLocked(); err != nil {
		if wanted {
			c.held[id] = old
		}
		if had {
			c.metas[key] = previous
		} else {
			delete(c.metas, key)
		}
		return err
	}
	changes.Add(1)
	return nil
}

// CachedTrack is a track that plays with zero network: its complete body and its
// stream metadata are both present.
type CachedTrack struct {
	ID     string `json:"id"`
	Format string `json:"format"`
	Bytes  int64  `json:"bytes"`
	Title  string `json:"title"` // "" for entries cached before 4.0
	Artist string `json:"artist"`
	// DurationMS is 0 when unknown: a frontend that plays from this list passes
	// it on, and a player reads the length from the stream when it is 0.
	DurationMS int64 `json:"durationMs"`
	// Pinned is whether the user asked to keep it (see FillPinned). The others
	// were streamed and leave when the space is needed.
	Pinned bool `json:"pinned"`
}

// Tracks lists the tracks playable from the cache alone, most recently used
// first. A body without metadata is left out: it still needs Deezer to resolve.
// A track kept in several formats is one row: the format that plays (see
// Playable) with the size of all of them, including any copy a collection needs.
func (c *Cache) Tracks() []CachedTrack { return c.tracksFor("", false) }

// TracksFor keeps ordinary streaming history and direct pins shared, but hides
// bodies retained solely for collections belonging to other listeners.
func (c *Cache) TracksFor(listener string) []CachedTrack { return c.tracksFor(listener, true) }

func (c *Cache) tracksFor(listener string, scoped bool) []CachedTrack {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.refreshLocked()
	local := make(map[string]bool)
	if scoped {
		for _, ls := range c.collections {
			if ls.Listener == listener {
				for _, song := range ls.Tracks {
					local[song.ID] = true
				}
			}
		}
	}
	keys := make([]string, 0, len(c.entries))
	for k := range c.entries {
		if _, ok := c.metas[k]; ok {
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		return c.entries[keys[i]].accessSeq > c.entries[keys[j]].accessSeq
	})
	out := make([]CachedTrack, 0, len(keys))
	row := make(map[string]int, len(keys)) // track id -> index in out
	for _, k := range keys {
		id, format, ok := strings.Cut(k, ".")
		if !ok {
			continue
		}
		if scoped && !local[id] && c.held[id] != "" && !c.entries[k].pinned {
			continue
		}
		if i, dup := row[id]; dup {
			out[i].Bytes += c.entries[k].size
			out[i].Pinned = out[i].Pinned || c.keptLocked(k, c.entries[k])
			continue
		}
		row[id] = len(out)
		out = append(out, CachedTrack{
			ID: id, Format: format, Bytes: c.entries[k].size,
			Title: c.metas[k].Title, Artist: c.metas[k].Artist,
			DurationMS: c.metas[k].DurationMS,
			Pinned:     c.keptLocked(k, c.entries[k]),
		})
	}
	return out
}

// RemoveTrack releases a direct download and deletes formats that no saved
// collection still needs. It reports whether anything changed. The index forgets
// the track even when the file itself can't be deleted yet (open on Windows); the
// next New reclaims it.
func (c *Cache) RemoveTrack(trackID string) bool {
	if trackID == "" {
		return false
	}
	pref := trackID + "."
	var paths []string
	found := false
	c.mu.Lock()
	done := c.changeLocked()
	for k, e := range c.entries {
		if strings.HasPrefix(k, pref) {
			if c.held[trackID] == k {
				// Removing a single download releases only its own claim.
				if e.pinned {
					e.pinned = false
					c.entries[k] = e
					found = true
				}
				continue
			}
			paths = append(paths, e.path)
			c.total -= e.size
			delete(c.entries, k)
			found = true
		}
	}
	for k := range c.metas {
		if strings.HasPrefix(k, pref) && c.held[trackID] != k {
			delete(c.metas, k)
			found = true
		}
	}
	if found {
		_ = c.saveIndexLocked() // entries without a file are dropped when it is read
		changes.Add(1)
	}
	done()
	c.mu.Unlock()
	for _, p := range paths {
		_ = removeFile(p)
	}
	return found
}

// GetMeta returns stored metadata for the key and whether it was present.
func (c *Cache) GetMeta(key string) (StreamMeta, bool) {
	if key == "" {
		return StreamMeta{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.refreshLocked()
	m, ok := c.metas[key]
	return m, ok
}

// GetMetaForTrack is Playable under its older name: metadata alone can't play,
// so a key whose body is not cached does not count.
func (c *Cache) GetMetaForTrack(trackID string) (StreamMeta, bool) { return c.Playable(trackID) }

// Playable returns the metadata of a format of trackID whose complete body is
// on disk too, which is what playing with zero network needs. Metadata whose
// body is gone does not count. A body file deleted behind the cache's back is
// only noticed when Get opens it. Of several formats the most recently used one
// is returned.
func (c *Cache) Playable(trackID string) (StreamMeta, bool) {
	if trackID == "" {
		return StreamMeta{}, false
	}
	pref := trackID + "."
	c.mu.Lock()
	defer c.mu.Unlock()
	c.refreshLocked()
	var (
		best  StreamMeta
		seq   uint64
		found bool
	)
	for k, m := range c.metas {
		if !strings.HasPrefix(k, pref) {
			continue
		}
		e, ok := c.entries[k]
		if !ok || (found && e.accessSeq < seq) {
			continue
		}
		// The player looks the body up under "<id>.<Format>": name the format
		// the body is stored under.
		m.Format = strings.TrimPrefix(k, pref)
		best, seq, found = m, e.accessSeq, true
	}
	return best, found
}

// -----------------------------------------------------------------------------
// Integration notes for the coordinator (DO NOT edit audio/deezer here).
//
// The cache is deliberately self-contained. Wire it from the layer that owns
// playback and stream plans (today: internal/audio + callers of deezer.Client).
//
// 1. Cache location & toggle
//    dir, _ := config.Dir()
//    cacheDir := filepath.Join(dir, "mediacache")
//    var mc *mediacache.Cache
//    if enabled && max > 0 {
//        mc, _ = mediacache.New(cacheDir, max)
//    }
//
// 2. In the download path (see internal/audio/player.go:804 func (s *source) download())
//    - The HTTP request is built with plan.CDNURL (from deezer.StreamPlan).
//    - Body bytes are fed either plain or through deezer.NewStripeDecryptor.Feed
//      into s.sb.append(...).
//    - To use the cache:
//      key := plan.TrackID + "." + plan.Format   // e.g. "12345.MP3_320"
//      if mc != nil {
//          if rc, _, hit := mc.Get(key); hit {
//              defer rc.Close()
//              // replace the source of bytes with the cached reader
//              // (see loops at ~830 and ~860)
//              src := rc
//              // ... feed from src instead of resp.Body ...
//              return
//          }
//          // miss: perform the request as today
//          resp, err := ...
//          defer resp.Body.Close()
//          var src io.Reader = resp.Body
//          if !plan.Preview {  // or always; previews are small
//              src = mc.TeeReader(key, resp.Body)
//          }
//          // then use src in the existing read loops (plain or decrypt path)
//      }
//
// 3. PrepareStream interaction (internal/deezer/client.go:929)
//    PrepareStream does the (relatively expensive) token + resolveMediaURL dance
//    (or falls back to preview). On a known cache hit the coordinator can avoid
//    the network round-trips for the URL if it also remembers the minimal
//    metadata (format, Encrypted flag, GainDB) that was used when the entry was
//    originally cached. The stream cache itself only stores the body bytes.
//
//    As of the mediacache meta support: call PutMeta after (or alongside) a
//    successful cache fill with the plan fields used. Later use
//    client.PrepareStreamCached(trackID, mc) which returns a plan (CDNURL="")
//    sourced purely from GetMetaForTrack when present, falling back to the
//    real PrepareStream only on miss. See PrepareStreamCached doc for the
//    exact contract.
//
// 4. Other notes
//    - Do not feed decrypted bytes to the cache.
//    - The existing SaveTrack/SaveAlbum paths (internal/deezer/download.go) write
//      final tagged audio files; they are orthogonal to this raw-stream cache.
//    - Default OFF. Only instantiate when the user has opted in via config.
//    - The package has no dependency on audio or deezer; it is a pure cache.
//
//    Audio download path (player.go etc) should consult the cached plan first:
//      plan, _ := deezerClient.PrepareStreamCached(trackID, mc)
//      key := plan.TrackID + "." + plan.Format
//      if rc, sz, hit := mc.Get(key); hit {
//          // serve entirely from rc (ciphertext); no HTTP, no Prepare net
//          ...
//      } else if plan.CDNURL == "" {
//          // meta said cached but body missing (rare): fall back or error
//      } else {
//          // normal HTTP + optional TeeReader( key, body )
//      }
//    This yields zero-network playback for a cached track (no token/get_url).
//
// This design lets the other agent keep the playback pipeline unchanged while
// the cache is integrated in a follow-up step.
