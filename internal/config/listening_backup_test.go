package config

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestListeningFilesProtectedBeforeReplacement(t *testing.T) {
	useTempConfigDir(t)
	root, err := Dir()
	if err != nil {
		t.Fatal(err)
	}
	failed := errors.New("backup flag rejected")
	calls := 0
	protect := func(path string) error {
		calls++
		info, err := os.Stat(path)
		if err != nil || info.Size() != 0 || filepath.Dir(path) != filepath.Join(root, sharingStage) {
			t.Fatal("listener data reached disk before protection", err)
		}
		return failed
	}
	for _, name := range []string{"lastfm.json", "lastfm-session.json", "lastfm-queue.json", "listenbrainz.json", "listenbrainz-queue.json", "listening.json"} {
		if err := writeFile(name, "old"); err != nil {
			t.Fatal(err)
		}
		if err := writePrepared(name, "new", protect); !errors.Is(err, failed) {
			t.Fatal(name, err)
		}
		got, err := os.ReadFile(filepath.Join(root, name))
		if err != nil || string(got) != "old" {
			t.Fatal(name, "previous contents lost", err)
		}
	}
	if err := writePrepared("media.json", "ok", protect); err != nil || calls != 6 {
		t.Fatal(err, calls)
	}
	files, err := os.ReadDir(filepath.Join(root, sharingStage))
	if err != nil || len(files) != 0 {
		t.Fatal("stale staged data", err)
	}
}
