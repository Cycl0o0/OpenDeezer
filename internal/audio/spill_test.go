package audio

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// spillFolder is an empty temporary folder of this test's own. left puts a file into it
// that was last written age ago.
func spillFolder(t *testing.T) (left func(name string, age time.Duration) string) {
	t.Helper()
	dir := t.TempDir()
	for _, k := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(k, dir)
	}
	return func(name string, age time.Duration) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("audio"), 0o600); err != nil {
			t.Fatal(err)
		}
		aged(t, path, age)
		return path
	}
}

func aged(t *testing.T, path string, age time.Duration) {
	t.Helper()
	then := time.Now().Add(-age)
	if err := os.Chtimes(path, then, then); err != nil {
		t.Fatal(err)
	}
}

func there(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// An episode that a program left behind when it quit goes when the next player starts.
// Nothing else in the folder does.
func TestAbandonedEpisodeGoes(t *testing.T) {
	left := spillFolder(t)
	old := left("opdeezer-podcast-1.tmp", 2*time.Minute)
	stay := []string{
		left("opdeezer-podcast-2.tmp", time.Second), // may not be locked yet
		left("opdeezer-podcast-3.txt", time.Hour),
		left("podcast-4.tmp", time.Hour),
	}
	folder := filepath.Join(filepath.Dir(old), "opdeezer-podcast-5.tmp")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	aged(t, folder, time.Hour)

	if p, err := NewPlayer(); err == nil { // without a sound device it cleans up all the same
		p.Close()
	}
	if there(old) {
		t.Error("the abandoned episode is still there")
	}
	for _, path := range append(stay, folder) {
		if !there(path) {
			t.Errorf("%s is gone", filepath.Base(path))
		}
	}
}

// An episode that is still playing stays, however long ago its download ended. It is
// abandoned as soon as the program that plays it is gone.
func TestOpenEpisodeStays(t *testing.T) {
	spillFolder(t)
	b := newStreamBuffer()
	if err := b.enableDiskSpill(); err != nil {
		t.Fatal(err)
	}
	defer b.close()
	b.append([]byte("audio"))
	path := b.file.Name()
	aged(t, path, 3*time.Hour)

	removeOldSpills()
	if !there(path) {
		t.Fatal("the episode that plays is gone")
	}
	_ = b.file.Close() // all that is left of it when the program ends
	removeOldSpills()
	if there(path) {
		t.Error("the episode of a program that ended is still there")
	}
}
