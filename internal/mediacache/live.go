package mediacache

import (
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sync"
)

// Live is the cache of a running engine, whose setting can change while music
// plays. One process needs a directory open only once, with one budget, and a
// stream that started before the cache was switched off still finishes writing
// into it. So Live keeps the one Cache it opened and hands it out again when the
// setting comes back.
//
// The zero value is ready to use.
type Live struct {
	mu sync.Mutex
	c  *Cache
}

// Apply makes the cache in dir match the setting and returns the cache to use
// from now on: opened, resized to maxBytes, or nil when maxBytes is 0 or less
// (off). onCommit is installed on a cache this call opens (see SetOnCommit).
// Switching off keeps the files: Clear deletes them.
func (l *Live) Apply(dir string, maxBytes int64, onCommit func(c *Cache, key string)) (*Cache, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if maxBytes <= 0 {
		if l.c != nil {
			l.c.invalidateCollections()
		}
		changes.Add(1) // nothing plays from it any more
		return nil, nil
	}
	if l.c != nil && l.c.dir == dir {
		l.c.SetMax(maxBytes)
		changes.Add(1)
		return l.c, nil
	}
	c, err := New(dir, maxBytes)
	if err != nil {
		return nil, err
	}
	if onCommit != nil {
		c.SetOnCommit(func(key string) { onCommit(c, key) })
	}
	if l.c != nil {
		l.c.invalidateCollections()
	}
	l.c = c
	return c, nil
}

// Clear deletes everything stored in dir, also while the cache is off.
func (l *Live) Clear(dir string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.c != nil && l.c.dir == dir {
		return l.c.Clear()
	}
	if _, err := os.Stat(dir); err != nil {
		return nil // never used: nothing to delete
	}
	c, err := New(dir, math.MaxInt64)
	if err != nil {
		return err
	}
	return c.Clear()
}

// DirBytes is the size of the bodies stored in dir, for a cache that is off and
// so has no Info. 0 when there is no such directory.
func DirBytes(dir string) (n int64) {
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // best-effort: count what can be read
		}
		if d.IsDir() {
			if p != dir {
				return filepath.SkipDir
			}
			return nil
		}
		if _, _, ours := parseFileName(d.Name()); ours {
			if fi, err := d.Info(); err == nil {
				n += fi.Size()
			}
		}
		return nil
	})
	return n
}
