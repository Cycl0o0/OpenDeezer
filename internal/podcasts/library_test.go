package podcasts

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
)

func TestShowsAndProgressSurviveIndependentWrites(t *testing.T) {
	config.SetBaseDir(t.TempDir())
	t.Cleanup(func() { config.SetBaseDir("") })
	if _, err := For(nil).Read(); !errors.Is(err, ErrNoProfile) {
		t.Fatal(err)
	}
	s := Store{file: "podcasts-test.json"}
	show := Show{ID: "10", Name: "News"}
	if err := s.Follow(show, true); err != nil {
		t.Fatal(err)
	}
	if err := s.Save("10", Progress{PositionMS: 3600000}); err != nil {
		t.Fatal(err)
	}
	show.Name = "Daily News"
	if err := s.Follow(show, true); err != nil {
		t.Fatal(err)
	}
	lib, err := s.Read()
	if err != nil || len(lib.Shows) != 1 || lib.Shows[0].Name != show.Name || !lib.Follows("10") {
		t.Fatal(lib, err)
	}
	if err := s.Follow(show, false); err != nil {
		t.Fatal(err)
	}
	lib, err = s.Read()
	if err != nil || len(lib.Shows) != 0 || lib.Episodes["10"].Resume(7200000) != 3600000 || lib.Episodes["10"].Resume(30000) != 0 {
		t.Fatal(lib, err)
	}
	dir, _ := config.Dir()
	fi, err := os.Stat(filepath.Join(dir, s.file))
	if err != nil || runtime.GOOS != "windows" && fi.Mode().Perm()&0077 != 0 {
		t.Fatal("listener data is not private")
	}
	if err := s.Save("../bad", Progress{}); err == nil {
		t.Fatal("accepted invalid ID")
	}
	if err := s.Save("10", Progress{PositionMS: -5}); err == nil {
		t.Fatal("accepted negative progress")
	}
	if err := config.WriteFile(s.file, "{"); err != nil {
		t.Fatal(err)
	}
	if err := s.Follow(show, true); err == nil {
		t.Fatal("overwrote a corrupt library")
	}
}

func TestDelayedCheckpointCannotUndoFinishOrSeek(t *testing.T) {
	config.SetBaseDir(t.TempDir())
	t.Cleanup(func() { config.SetBaseDir("") })
	s := Store{file: "podcasts-stale.json"}
	p := s.Begin("120")
	older, newer := p.Checkpoint(3500000), p.Checkpoint(12000)
	if err := newer(); err != nil {
		t.Fatal(err)
	}
	if err := older(); err != nil {
		t.Fatal(err)
	}
	lib, err := s.Read()
	if err != nil || lib.Episodes["120"].PositionMS != 12000 {
		t.Fatal(lib, err)
	}
	late := p.Checkpoint(23000)
	if err := p.End(0, true); err != nil {
		t.Fatal(err)
	}
	if err := late(); err != nil {
		t.Fatal(err)
	}
	lib, err = s.Read()
	if err != nil || !lib.Episodes["120"].Played || lib.Episodes["120"].Resume(900000) != 0 {
		t.Fatal(lib, err)
	}
	if err := s.Save("120", Progress{}); err != nil {
		t.Fatal(err)
	}
	lib, err = s.Read()
	if err != nil || len(lib.Episodes) != 0 {
		t.Fatal(lib, err)
	}
}

func TestFeedDeduplicatesAndSurvivesUnavailableShows(t *testing.T) {
	config.SetBaseDir(t.TempDir())
	t.Cleanup(func() { config.SetBaseDir("") })
	entries, missing := Feed([]Show{{ID: "1", Name: "A"}, {ID: "2", Name: "B"}, {ID: "3", Name: "C"}}, func(id string) ([]deezer.Episode, error) {
		switch id {
		case "1":
			return []deezer.Episode{{ID: "11", ReleaseDate: "2026-03-01"}, {ID: "12", ReleaseDate: "2026-01-01"}}, nil
		case "2":
			return nil, errors.New("offline")
		default:
			return []deezer.Episode{{ID: "13", ReleaseDate: "2026-02-01"}, {ID: "11"}, {ID: ""}}, nil
		}
	})
	got := Latest(entries, map[string]Progress{"11": {Played: true}})
	if missing != 1 || len(got) != 3 || got[0].ID != "13" || got[0].PodcastName != "C" || got[1].ID != "12" || got[2].ID != "11" {
		t.Fatal(got, missing)
	}
}

func TestFinalCheckpointWaitsForAnotherWriter(t *testing.T) {
	dir := t.TempDir()
	config.SetBaseDir(dir)
	t.Cleanup(func() { config.SetBaseDir("") })
	s := Store{file: "podcasts-lock.json"}
	file, err := config.TryLockFile(filepath.Join(dir, s.file+".lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	p := s.Begin("440")
	if err := p.End(5000, false); !errors.Is(err, ErrBusy) {
		t.Fatalf("expected contention, got %v", err)
	}
	_ = file.Close()
	if err := p.End(5000, false); err != nil {
		t.Fatal(err)
	}
	lib, err := s.Read()
	if err != nil || lib.Episodes["440"].PositionMS != 5000 {
		t.Fatal("failed write silenced the final retry")
	}
}
