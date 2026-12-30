package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/mediacache"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/offline"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
)

func TestOfflineCollectionOwnerAtStartup(t *testing.T) {
	dir := t.TempDir()
	config.SetBaseDir(dir)
	t.Cleanup(func() { config.SetBaseDir("") })
	c := fakeCoreClient(t, "123")
	listener := session.OwnerOf(c).Key()
	if err := offline.Remember(c); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "offline-owner.txt"))
	if err != nil || strings.Contains(string(b), "arl-123") {
		t.Fatal("owner record should contain no credentials", err)
	}
	cold := deezer.New("arl-123")
	if offline.LastOwner(cold) != listener || offline.LastOwner(deezer.New("different")) != "" {
		t.Fatal("owner hint crossed accounts")
	}
	if err := cold.SetProfileID("77"); err != nil {
		t.Fatal(err)
	}
	if offline.LastOwner(cold) != "" {
		t.Fatal("owner hint crossed profiles")
	}
	if err := cold.SetProfileID(""); err != nil {
		t.Fatal(err)
	}
	mc, err := mediacache.New(filepath.Join(dir, "audio"), 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{listener, "other"} {
		if err := mc.SaveCollection(mediacache.Collection{Kind: "album", ID: "91", Listener: key, Title: key, Tracks: []mediacache.CollectionTrack{{ID: "4", Title: "Pending"}}}); err != nil {
			t.Fatal(err)
		}
	}
	old := curClient()
	oldCache := curMediaCache()
	t.Cleanup(func() { setClient(old); offlineLists.SetCache(oldCache) })
	setClient(nil)
	offlineLists.SetCache(mc)
	startOffline(cold)
	if offlineLists.Listener() != listener {
		t.Fatal("lost listener on cold launch")
	}
	var res offline.Result
	if err := json.Unmarshal([]byte(mustEncodeCollection(t, offlineLists.Call(listener, `{"action":"list"}`))), &res); err != nil || res.Status != "ok" || res.Collections == nil || len(*res.Collections) != 1 || (*res.Collections)[0].Title != listener || (*res.Collections)[0].Tracks[0].Bytes != 0 {
		t.Fatal(res, err)
	}
	if got := offlineLists.Call(listener, `{"action":"prepare","kind":"liked"}`); got.Status != "offline" {
		t.Fatal(got)
	}
	startOffline(deezer.New("wrong-account"))
	if offlineLists.Listener() != "" {
		t.Fatal("failed login retained a different account's lists")
	}
	setClient(c)
	if got := offlineLists.Call(listener, `{"action":"prepare","kind":"playlist","id":"../7"}`); got.Status != "invalid" {
		t.Fatal(got)
	}
	if got := offlineLists.Call(listener, `{"action":"prepare","kind":"liked"}`); got.Status != "estimate" {
		t.Fatal(got)
	}
	setClient(nil)
	if offlineLists.Listener() != "" || offlineLists.Call(listener, `{"action":"list"}`).Status != "listener" {
		t.Fatal("logout left offline access")
	}
	if err := offline.Remember(nil); err != nil || offline.LastOwner(cold) != "" {
		t.Fatal("owner survived logout", err)
	}
}
func mustEncodeCollection(t *testing.T, r offline.Result) string {
	t.Helper()
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestDesktopCacheFollowsVerifiedOfflineListener(t *testing.T) {
	dir := t.TempDir()
	config.SetBaseDir(dir)
	t.Cleanup(func() { config.SetBaseDir("") })
	mc, err := mediacache.New(filepath.Join(dir, "audio"), 4096)
	if err != nil {
		t.Fatal(err)
	}
	if err := mc.Fill("9.FLAC", strings.NewReader("bytes")); err != nil {
		t.Fatal(err)
	}
	if err := mc.PutMeta("9.FLAC", mediacache.StreamMeta{Format: "FLAC", Encrypted: true, Title: "Nine"}); err != nil {
		t.Fatal(err)
	}
	owner := fakeCoreClient(t, "123")
	list := mediacache.Collection{Listener: session.OwnerOf(owner).Key(), Kind: "album", ID: "46", Tracks: []mediacache.CollectionTrack{{ID: "9"}}}
	if err := mc.SaveCollection(list); err != nil {
		t.Fatal(err)
	}
	previous := curClient()
	mu.Lock()
	oldCache := mediaCache
	mediaCache = mc
	mu.Unlock()
	t.Cleanup(func() {
		mu.Lock()
		mediaCache = oldCache
		mu.Unlock()
		setClient(previous)
	})
	check := func(want int) {
		t.Helper()
		rows := cacheJSON().(map[string]any)["tracks"].([]mediacache.CachedTrack)
		if len(rows) != want {
			t.Fatalf("desktop cache exposed %d rows, want %d", len(rows), want)
		}
	}
	setClient(owner)
	check(1)
	version := DZCacheVersion()
	setClient(fakeCoreClient(t, "456"))
	check(0)
	if DZCacheVersion() == version {
		t.Fatal("profile change left desktop cache snapshot valid")
	}
	setClient(nil)
	check(0)
	if err := offline.Remember(owner); err != nil {
		t.Fatal(err)
	}
	startOffline(deezer.New("arl-123"))
	check(1)
	startOffline(deezer.New("other"))
	check(0)
	if err := mc.Pin("9.FLAC"); err != nil {
		t.Fatal(err)
	}
	check(1)
}
