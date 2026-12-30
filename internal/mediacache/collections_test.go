package mediacache

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func snapshot(listener, id string, ids ...string) Collection {
	list := Collection{Listener: listener, Kind: "playlist", ID: id, Title: "Road", Cover: "art", Tracks: []CollectionTrack{}}
	for _, song := range ids {
		list.Tracks = append(list.Tracks, CollectionTrack{ID: song, Title: "Track " + song, Cover: "cover", Bytes: 99})
	}
	return list
}

func TestCollectionClaims(t *testing.T) {
	dir := t.TempDir()
	open := func() *Cache {
		c, err := New(dir, 10)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	c := open()
	save := func(l Collection) {
		t.Helper()
		if err := c.SaveCollection(l); err != nil {
			t.Fatal(err)
		}
	}
	body := func(key string) {
		t.Helper()
		putBody(t, c, key, "12345")
		if err := c.PutMeta(key, StreamMeta{Encrypted: true}); err != nil {
			t.Fatal(err)
		}
	}
	body("1.MP3")
	l := snapshot("a", "4", "1", "2", "1")
	save(l)
	l.Tracks[0].ID = "9"
	save(snapshot("b", "4", "1"))
	save(snapshot("a", "5", "1"))
	c = open()
	lists := c.Collections("a")
	if len(lists) != 2 || len(c.Collections("b")) != 1 || len(c.Collections("")) != 0 || len(lists[0].Tracks) != 3 || lists[0].Tracks[0].ID != "1" || lists[0].Tracks[1].Bytes != 0 || lists[0].Tracks[2].Bytes != 5 || lists[0].Cover != "art" {
		t.Fatal(lists)
	}
	lists[0].Tracks[0].Title = "edited"
	if c.Collections("a")[0].Tracks[0].Title != "Track 1" {
		t.Fatal("mutable snapshot")
	}
	body("2.MP3")
	if c.Info().PinnedBytes != 10 || !c.Tracks()[0].Pinned {
		t.Fatal(c.Info())
	}
	if err := c.Fill("3.MP3", strings.NewReader("x")); !errors.Is(err, ErrFull) {
		t.Fatal(err)
	}
	if c.RemoveTrack("1") {
		t.Fatal("single removal released shared pin")
	}
	if err := c.Pin("1.MP3"); err != nil {
		t.Fatal(err)
	}
	c = open()
	save(snapshot("a", "4", "2"))
	if err := c.ForgetCollection("a", "playlist", "5"); err != nil {
		t.Fatal(err)
	}
	if !c.RemoveTrack("1") || c.Info().PinnedBytes != 10 {
		t.Fatal("lost other listener")
	}
	if err := c.ForgetCollection("b", "playlist", "4"); err != nil {
		t.Fatal(err)
	}
	c.SetMax(5)
	if _, ok := c.Playable("1"); ok {
		t.Fatal("unclaimed song retained over budget")
	}
	if _, ok := c.Playable("2"); !ok {
		t.Fatal("evicted saved song")
	}
	if err := c.Pin("2.MP3"); err != nil {
		t.Fatal(err)
	}
	if err := c.ForgetCollection("a", "playlist", "4"); err != nil {
		t.Fatal(err)
	}
	c = open()
	if c.Info().PinnedBytes != 5 || len(c.Collections("a")) != 0 {
		t.Fatal("lost independent pin")
	}
}

func TestCollectionRepairAndClear(t *testing.T) {
	dir := t.TempDir()
	c, err := New(dir, 10)
	if err != nil {
		t.Fatal(err)
	}
	if err = c.SaveCollection(snapshot("a", "1", "7")); err != nil {
		t.Fatal(err)
	}
	c, err = New(dir, 10)
	if err != nil || len(c.Collections("a")) != 1 {
		t.Fatal("lost pending manifest", err)
	}
	putBody(t, c, "7.low", "abc")
	if err = c.PutMeta("7.low", StreamMeta{Encrypted: true, Preview: true}); err != nil {
		t.Fatal(err)
	}
	if c.Info().PinnedBytes != 0 {
		t.Fatal("preview was pinned")
	}
	putBody(t, c, "7.full", "defg")
	if err = c.PutMeta("7.full", StreamMeta{Encrypted: true}); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(c.entries["7.full"].path); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := c.Get("7.full"); ok || c.Collections("a")[0].Tracks[0].Bytes != 0 {
		t.Fatal("missing body marked ready")
	}
	putBody(t, c, "7.full", "new")
	if err = c.PutMeta("7.full", StreamMeta{Encrypted: true}); err != nil {
		t.Fatal(err)
	}
	if c.Info().PinnedBytes != 3 {
		t.Fatal(c.Info())
	}
	if err = c.Clear(); err != nil {
		t.Fatal(err)
	}
	if len(c.Collections("a")) != 0 {
		t.Fatal("clear retained snapshot")
	}
}

func TestCollectionRejectsFailedReplacement(t *testing.T) {
	dir := t.TempDir()
	c, err := New(dir, 10)
	if err != nil {
		t.Fatal(err)
	}
	if err = c.SaveCollection(snapshot("a", "1", "7")); err != nil {
		t.Fatal(err)
	}
	if err = c.SaveCollection(Collection{Listener: "a", Kind: "playlist", ID: "1"}); err == nil {
		t.Fatal("accepted missing tracks")
	}
	index := filepath.Join(dir, "index.json")
	if err = os.Remove(index); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(index, 0700); err != nil {
		t.Fatal(err)
	}
	if err = c.SaveCollection(snapshot("a", "1", "8")); err == nil {
		t.Fatal("ignored failed rename")
	}
	if c.Collections("a")[0].Tracks[0].ID != "7" {
		t.Fatal("destroyed previous snapshot")
	}
}

func TestCollectionPlanCountsUniqueBodiesAndReleasesOldRows(t *testing.T) {
	c, err := New(t.TempDir(), 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"1", "2", "3"} {
		putBody(t, c, id+".full", "xxx")
		if err := c.PutMeta(id+".full", StreamMeta{Encrypted: true}); err != nil {
			t.Fatal(err)
		}
	}
	if err = c.SaveCollection(snapshot("a", "4", "1", "2")); err != nil {
		t.Fatal(err)
	}
	if err = c.SaveCollection(snapshot("b", "4", "2")); err != nil {
		t.Fatal(err)
	}
	plan, err := c.PlanCollection(snapshot("a", "4", "3", "3", "7", "7"))
	if err != nil || plan.CachedBytes != 3 || plan.Available != 4 || len(plan.Missing) != 1 || plan.Missing[0] != "7" {
		t.Fatal(plan, err)
	}
	if c.Collections("a")[0].Tracks[0].ID != "1" || c.Info().PinnedBytes != 6 {
		t.Fatal("preflight changed saved songs")
	}
}

func TestConcurrentCollectionMembership(t *testing.T) {
	c, err := New(t.TempDir(), 10)
	if err != nil {
		t.Fatal(err)
	}
	putBody(t, c, "1.full", "song")
	if err = c.PutMeta("1.full", StreamMeta{Encrypted: true}); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 2)
	for _, profile := range []string{"a", "b"} {
		go func() {
			for range 5 {
				if err := c.SaveCollection(snapshot(profile, "4", "1")); err != nil {
					done <- err
					return
				}
				if err := c.ForgetCollection(profile, "playlist", "4"); err != nil {
					done <- err
					return
				}
			}
			done <- c.SaveCollection(snapshot(profile, "4", "1"))
		}()
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	c.SetMax(1)
	for _, profile := range []string{"a", "b"} {
		lists := c.Collections(profile)
		if len(lists) != 1 || lists[0].Tracks[0].Bytes != 4 {
			t.Fatal(profile, lists)
		}
	}
	if err = c.ForgetCollection("a", "playlist", "4"); err != nil {
		t.Fatal(err)
	}
	if c.Info().PinnedBytes != 4 {
		t.Fatal("second owner lost its claim")
	}
	if err = c.ForgetCollection("b", "playlist", "4"); err != nil {
		t.Fatal(err)
	}
	if c.Info().Bytes != 0 {
		t.Fatal("last release left cache above budget")
	}
}

func TestCollectionSnapshotChecksLocalBodies(t *testing.T) {
	c, err := New(t.TempDir(), 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"1.full", "2.full", "3.full", "4.full"} {
		putBody(t, c, key, "data")
		if err := c.PutMeta(key, StreamMeta{Encrypted: true}); err != nil {
			t.Fatal(err)
		}
	}
	for _, list := range []Collection{snapshot("a", "1", "1", "2", "3", "1"), snapshot("b", "2", "4")} {
		if err := c.SaveCollection(list); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(c.entries["1.full"].path); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(c.entries["2.full"].path, 1); err != nil {
		t.Fatal(err)
	}
	before := Changes()
	rows := c.Collections("a")[0].Tracks
	for i, want := range []int64{0, 0, 4, 0} {
		if rows[i].Bytes != want {
			t.Errorf("row %d reports %d bytes, want %d", i, rows[i].Bytes, want)
		}
	}
	if Changes() == before || c.Info().PinnedBytes != 8 {
		t.Fatal("lost files still occupy the download budget")
	}
	plan, err := c.PlanCollection(snapshot("a", "1", "1", "2", "3", "1"))
	if err != nil || strings.Join(plan.Missing, ",") != "1,2" {
		t.Fatal("refresh must repair both damaged tracks exactly once", plan, err)
	}
}

func TestCollectionRefreshChecksReplacementBody(t *testing.T) {
	c, err := New(t.TempDir(), 50)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SaveCollection(snapshot("a", "1", "1")); err != nil {
		t.Fatal(err)
	}
	const key = "1.full"
	save := func() {
		t.Helper()
		putBody(t, c, key, "data")
		if err := c.PutMeta(key, StreamMeta{Encrypted: true}); err != nil {
			t.Fatal(err)
		}
	}
	save()
	old := c.entries[key]
	save()
	c.dropBody(key, old)
	if c.Collections("a")[0].Tracks[0].Bytes != 4 {
		t.Fatal("late disk check discarded replacement")
	}
	if err := os.Truncate(c.entries[key].path, 2); err != nil {
		t.Fatal(err)
	}
	if r, _, hit := c.Get(key); hit {
		r.Close()
		t.Fatal("refresh accepted truncated body without opening shelf")
	}
	if c.Info().PinnedBytes != 0 {
		t.Fatal("short body still retained")
	}
}
