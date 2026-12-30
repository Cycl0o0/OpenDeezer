package mediacache

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// Two clients on one cache directory: here two caches, which know as little of
// each other as two processes do.

func open2(t *testing.T, dir string, budget int64) *Cache {
	t.Helper()
	c, err := New(dir, budget)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func fill2(t *testing.T, c *Cache, key string, size int, pinned bool) {
	t.Helper()
	f := c.Fill
	if pinned {
		f = c.FillPinned
	}
	if err := f(key, bytes.NewReader(bytes.Repeat([]byte("x"), size))); err != nil {
		t.Fatalf("fill %s: %v", key, err)
	}
	if err := c.PutMeta(key, StreamMeta{Format: "MP3_320", Title: key}); err != nil {
		t.Fatalf("meta of %s: %v", key, err)
	}
}

func holds(c *Cache, key string) bool {
	r, _, ok := c.Get(key)
	if ok {
		_ = r.Close()
	}
	return ok
}

func TestSharedBothAdd(t *testing.T) {
	dir := t.TempDir()
	a, b := open2(t, dir, 1000), open2(t, dir, 1000)
	fill2(t, a, "1.MP3_320", 10, true)
	fill2(t, b, "2.MP3_320", 10, true)
	c := open2(t, dir, 1000)
	if !holds(c, "1.MP3_320") || !holds(c, "2.MP3_320") {
		t.Fatalf("after a restart: first %v, second %v", holds(c, "1.MP3_320"), holds(c, "2.MP3_320"))
	}
	if n := len(c.Tracks()); n != 2 {
		t.Fatalf("%d tracks listed, want 2", n)
	}
}

func TestSharedStartDuringADownload(t *testing.T) {
	dir := t.TempDir()
	a := open2(t, dir, 1000)
	w, err := a.Put("1.MP3_320")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("half"))
	open2(t, dir, 1000) // the other client starts
	_, _ = w.Write([]byte("rest"))
	if err := w.Close(); err != nil {
		t.Fatalf("the download was interrupted: %v", err)
	}
	if !holds(open2(t, dir, 1000), "1.MP3_320") {
		t.Fatal("the download is gone")
	}
}

// A client that starts deletes the downloads nobody holds. One that begins just
// then waits for it, instead of being deleted before it is marked as going on.
func TestSharedDownloadWaitsForAStart(t *testing.T) {
	dir := t.TempDir()
	c := open2(t, dir, 1000)
	start := lockDir(dir) // what New holds while it cleans
	if start == nil {
		t.Fatal("no lock")
	}
	got := make(chan error, 1)
	go func() {
		w, err := c.Put("1.MP3_320")
		if err == nil {
			w.Abort()
		}
		got <- err
	}()
	select {
	case err := <-got:
		t.Fatal("the download did not wait:", err)
	case <-time.After(100 * time.Millisecond):
	}
	if tmps, _ := filepath.Glob(filepath.Join(dir, ".tmp-*")); len(tmps) != 0 {
		t.Error("the download was created while the other client was cleaning")
	}
	_ = start.Close()
	if err := <-got; err != nil {
		t.Fatal(err)
	}
}

func TestSharedSeesTheOther(t *testing.T) {
	dir := t.TempDir()
	a, b := open2(t, dir, 1000), open2(t, dir, 1000)
	fill2(t, a, "1.MP3_320", 10, true)
	if len(b.Tracks()) != 1 || !holds(b, "1.MP3_320") {
		t.Fatal("the other client's download is not seen without a restart")
	}
}

func TestSharedRemovalStays(t *testing.T) {
	dir := t.TempDir()
	a := open2(t, dir, 1000)
	fill2(t, a, "1.MP3_320", 10, true)
	b := open2(t, dir, 1000)
	if err := a.Clear(); err != nil {
		t.Fatal(err)
	}
	fill2(t, b, "2.MP3_320", 10, false)
	if n := len(b.Tracks()); n != 1 {
		t.Fatalf("%d tracks listed, want only the new one", n)
	}
	if entries, size := open2(t, dir, 1000).Stats(); entries != 1 || size != 10 {
		t.Fatalf("%d entries, %d bytes after a restart", entries, size)
	}
}

func TestSharedBudget(t *testing.T) {
	dir := t.TempDir()
	a, b := open2(t, dir, 100), open2(t, dir, 100)
	fill2(t, a, "1.MP3_320", 60, true)
	// It does not fit beside what the first client keeps.
	if err := b.Fill("2.MP3_320", bytes.NewReader(make([]byte, 60))); !errors.Is(err, ErrFull) {
		t.Errorf("a second body over the shared budget: %v, want ErrFull", err)
	}
	c := open2(t, dir, 100)
	if _, size := c.Stats(); size > 100 || !holds(c, "1.MP3_320") {
		t.Fatalf("%d bytes, the kept one is there: %v", size, holds(c, "1.MP3_320"))
	}
}

func TestSharedAtOnce(t *testing.T) {
	dir := t.TempDir()
	var wg sync.WaitGroup
	for i := range 4 {
		c := open2(t, dir, 1<<20)
		wg.Go(func() {
			for j := range 10 {
				if err := c.Fill(fmt.Sprintf("%d%d.MP3_320", i+1, j), bytes.NewReader([]byte("body"))); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	if n, _ := open2(t, dir, 1<<20).Stats(); n != 40 {
		t.Fatalf("%d of 40 bodies are left", n)
	}
}

// What a crashed client left behind still goes.
func TestSharedDeadDownload(t *testing.T) {
	dir := t.TempDir()
	open2(t, dir, 1000)
	if err := os.WriteFile(dir+"/.tmp-123", []byte("half"), 0o600); err != nil {
		t.Fatal(err)
	}
	open2(t, dir, 1000)
	if _, err := os.Stat(dir + "/.tmp-123"); err == nil {
		t.Fatal("half a download of a client that is gone was kept")
	}
}

// Bodies found without an index are in the index before the next change reads it.
func TestSharedRebuiltIndex(t *testing.T) {
	dir := t.TempDir()
	fill2(t, open2(t, dir, 1000), "1.MP3_320", 10, false)
	if err := os.WriteFile(dir+"/index.json", []byte(`{"entries":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c := open2(t, dir, 1000)
	fill2(t, c, "2.MP3_320", 10, false)
	if n, _ := c.Stats(); n != 2 {
		t.Fatalf("%d entries, want the one that was found and the new one", n)
	}
}

// Lists kept offline are in the index too: each client sees those of the other,
// once, and a song stored by one of them loses none.
func TestSharedCollections(t *testing.T) {
	dir := t.TempDir()
	a, b := open2(t, dir, 1000), open2(t, dir, 1000)
	if err := a.SaveCollection(snapshot("me", "1", "7", "8")); err != nil {
		t.Fatal(err)
	}
	if err := b.SaveCollection(snapshot("me", "2", "9")); err != nil {
		t.Fatal(err)
	}
	version := a.CollectionVersion()
	for i := range 3 { // each time the index changes, the other reads it again
		fill2(t, b, fmt.Sprintf("%d.MP3_320", 20+i), 10, false)
		a.Tracks()
	}
	if a.CollectionVersion() != version {
		t.Error("a song that the other streamed interrupts what is being saved")
	}
	meta := StreamMeta{Format: "MP3_320", Encrypted: true}
	if err := b.FillCollection(t.Context(), b.CollectionVersion(), "7", meta, bytes.NewReader(make([]byte, 10))); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]*Cache{"a": a, "b": b, "restarted": open2(t, dir, 1000)} {
		lists := c.Collections("me")
		if len(lists) != 2 || lists[0].ID != "1" || lists[1].ID != "2" || lists[0].Tracks[0].Bytes != 10 || lists[0].Tracks[1].Bytes != 0 {
			t.Errorf("%s: %+v", name, lists)
		}
	}

	// A song of a list is kept while the other client fills the cache.
	a.SetMax(40)
	for i := range 9 {
		fill2(t, a, fmt.Sprintf("%d.MP3_320", 40+i), 10, false)
	}
	if !holds(b, "7.MP3_320") {
		t.Error("the song of a list was evicted")
	}

	version = a.CollectionVersion()
	if err := b.ForgetCollection("me", "playlist", "2"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.StartCollection(t.Context(), snapshot("me", "3", "7"), version, nil); !errors.Is(err, ErrCollectionChanged) {
		t.Errorf("saved with a plan made before the other changed the lists: %v", err)
	}
	if err := b.Clear(); err != nil {
		t.Fatal(err)
	}
	if n := len(a.Collections("me")); n != 0 {
		t.Errorf("%d lists after the other cleared the cache", n)
	}
}

// Two clients that save lists at the same time keep both.
func TestSharedCollectionsAtOnce(t *testing.T) {
	dir := t.TempDir()
	var wg sync.WaitGroup
	for i := range 2 {
		c := open2(t, dir, 1000)
		wg.Go(func() {
			for n := range 10 {
				if err := c.SaveCollection(snapshot("me", fmt.Sprint(i*10+n+1), "7")); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	if n := len(open2(t, dir, 1000).Collections("me")); n != 20 {
		t.Fatalf("%d of 20 lists are left", n)
	}
}

// The song is on disk but the index cannot be written: the entry that was there
// before stays, in this program and after a restart.
func TestCollectionSongNotInTheIndex(t *testing.T) {
	dir := t.TempDir()
	c := open2(t, dir, 1000)
	fill2(t, c, "7.MP3_320", 10, false)
	if err := c.SaveCollection(snapshot("me", "1", "8")); err != nil {
		t.Fatal(err)
	}
	version, before := c.CollectionVersion(), c.Info()
	fail := errors.New("no")
	if err := c.fill("7.MP3_320", bytes.NewReader(make([]byte, 30)), false, func() error { return fail }); !errors.Is(err, fail) {
		t.Fatal(err)
	}
	if after := c.Info(); after != before || c.CollectionVersion() != version {
		t.Errorf("before %+v, after %+v", before, after)
	}
	for name, c := range map[string]*Cache{"this program": c, "restarted": open2(t, dir, 1000)} {
		if r, n, ok := c.Get("7.MP3_320"); !ok || n != 10 {
			t.Errorf("%s: %d bytes, %v", name, n, ok)
		} else {
			_ = r.Close()
		}
	}
	if files, _ := os.ReadDir(dir); len(files) != 3 { // the song, the index and its lock
		t.Errorf("%d files", len(files))
	}
}
