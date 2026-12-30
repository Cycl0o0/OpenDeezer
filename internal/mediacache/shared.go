package mediacache

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
)

// The terminal client and a desktop app use the same directory, often at the
// same time. index.json is what they share: a change first takes lockName, then
// reads what the others wrote, and saves the index before it lets go.

// lockName starts like the index, so that older versions leave it alone when
// they delete the files they do not know.
const lockName = "index.json.lock"

// lockWait is how long a change waits for one of another program, which takes
// milliseconds. After that it goes on alone: a program that was stopped in the
// middle of a change must not keep this one from storing anything.
const lockWait = 2 * time.Second

// lockDir returns nil when there is no lock to be had.
func lockDir(dir string) io.Closer {
	for end := time.Now().Add(lockWait); ; time.Sleep(5 * time.Millisecond) {
		f, err := config.TryLockFile(filepath.Join(dir, lockName))
		if err == nil {
			return f
		}
		if !lockBusy(err) || time.Now().After(end) {
			return nil
		}
	}
}

// changeLocked begins a change: no other program changes the directory until
// done is called, and what they changed before is known. It must not be nested.
func (c *Cache) changeLocked() (done func()) {
	lock := lockDir(c.dir)
	c.readIndexLocked()
	return func() {
		if lock != nil {
			_ = lock.Close()
		}
	}
}

// refreshLocked reads the index again if another program saved it, as far as
// the file's time and size tell. It takes the lock for that: Windows does not
// replace a file that somebody is reading.
func (c *Cache) refreshLocked() {
	fi, err := os.Stat(filepath.Join(c.dir, indexName))
	if err != nil || c.indexInfo != nil && fi.Size() == c.indexInfo.Size() && fi.ModTime().Equal(c.indexInfo.ModTime()) {
		return
	}
	c.changeLocked()()
}

// readIndexLocked takes over what is in the index, unless this Cache wrote it.
// An index that is missing or cannot be read changes nothing.
func (c *Cache) readIndexLocked() {
	p := filepath.Join(c.dir, indexName)
	fi, err := os.Stat(p) // before reading: a later save then has another time
	if err != nil {
		return
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return
	}
	c.indexInfo = fi
	if bytes.Equal(b, c.index) {
		return
	}
	c.index = b
	ix, ok := c.parseIndex(b)
	if !ok {
		return
	}
	c.total = 0
	for k, e := range ix.entries {
		if own, had := c.entries[k]; had && own.path == e.path {
			e.accessSeq = max(e.accessSeq, own.accessSeq) // Get does not save it
			ix.entries[k] = e
		}
		c.total += e.size
	}
	c.entries, c.metas = ix.entries, ix.metas
	c.nextSeq, c.fileSeq = max(c.nextSeq, ix.nextSeq), max(c.fileSeq, ix.fileSeq)
	if len(ix.collections) != len(c.collections) || len(c.collections) > 0 && !reflect.DeepEqual(ix.collections, c.collections) {
		c.collections = ix.collections
		c.collectionVersion++ // a save that is going on was planned with other lists
	}
	c.rebuildHoldsLocked()
	changes.Add(1)
}
