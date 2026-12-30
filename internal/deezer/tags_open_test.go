package deezer

import (
	"os"
	"path/filepath"
	"testing"
)

// A file too short to hold a tag is left alone, and it is not kept open: Windows can
// neither rename nor remove a file that is, and the download would stay a .part.
func TestTagMP3LetsGoOfAFileItCannotRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "song.mp3.part")
	if err := os.WriteFile(path, []byte("synthetic"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := tagMP3(path, fileTags{}, nil); err == nil {
		t.Fatal("a file of nine bytes was tagged")
	}
	if err := os.Rename(path, path+".moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path + ".moved"); err != nil {
		t.Fatal(err)
	}
}
