package odmobile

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
	c := fakeMobileClient(t, "123")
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
	if err := json.Unmarshal([]byte(OfflineCollectionsJSON(listener, `{"action":"list"}`)), &res); err != nil || res.Status != "ok" || res.Collections == nil || len(*res.Collections) != 1 || (*res.Collections)[0].Title != listener || (*res.Collections)[0].Tracks[0].Bytes != 0 {
		t.Fatal(res, err)
	}
	if got := offlineLists.Call(listener, `{"action":"prepare","kind":"liked"}`); got.Status != "offline" {
		t.Fatal(got)
	}
	startOffline(deezer.New("wrong-account"))
	if offlineLists.Listener() != "" {
		t.Fatal("failed login retained a different account's lists")
	}
	SetCollectionNetwork(false, true)
	t.Cleanup(func() { SetCollectionNetwork(true, false) })
	setClient(c)
	if got := offlineLists.Call(listener, `{"action":"prepare","kind":"liked"}`); got.Status != "offline" {
		t.Fatal("login bypassed Wi-Fi restriction", got)
	}
	if got := offlineLists.Call(listener, `{"action":"list"}`); got.Status != "ok" {
		t.Fatal("local lists blocked by Wi-Fi restriction", got)
	}
	SetCollectionNetwork(true, false)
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

func TestOfflineMobileCacheScope(t *testing.T) {
	config.SetBaseDir(t.TempDir())
	t.Cleanup(func() { config.SetBaseDir("") })
	mc, err := mediacache.New(filepath.Join(t.TempDir(), "mc"), 4096)
	if err != nil {
		t.Fatal(err)
	}
	if err := mc.Fill("9.MP3_320", strings.NewReader("bytes")); err != nil {
		t.Fatal(err)
	}
	_ = mc.PutMeta("9.MP3_320", mediacache.StreamMeta{Format: "MP3_320", Encrypted: true, Title: "Nine", Artist: "Art"})
	mu.Lock()
	oldMC := mediaCache
	mediaCache = mc
	mu.Unlock()
	t.Cleanup(func() { mu.Lock(); mediaCache = oldMC; mu.Unlock() })

	previous := curClient()
	t.Cleanup(func() { setClient(previous) })
	listener := fakeMobileClient(t, "72")
	setClient(listener)
	key := session.OwnerOf(listener).Key()
	list := mediacache.Collection{Listener: "foreign", Kind: "album", ID: "46", Tracks: []mediacache.CollectionTrack{{ID: "9"}}}
	if err = mc.SaveCollection(list); err != nil {
		t.Fatal(err)
	}
	count := func(want int) {
		t.Helper()
		var body struct {
			Tracks []mediacache.CachedTrack `json:"tracks"`
		}
		if err := json.Unmarshal([]byte(CacheJSON()), &body); err != nil || len(body.Tracks) != want {
			t.Fatalf("cache rows = %d, want %d, err %v", len(body.Tracks), want, err)
		}
	}
	count(0)
	list.Listener = key
	if err = mc.SaveCollection(list); err != nil {
		t.Fatal(err)
	}
	count(1)
	before := CacheVersion()
	resume := offlineLists.Suspend()
	during := CacheVersion()
	resume()
	if before == during || CacheVersion() == during {
		t.Fatal("profile switch did not invalidate both cache views")
	}
	setClient(nil)
	count(0)
	if err = mc.Pin("9.MP3_320"); err != nil {
		t.Fatal(err)
	}
	count(1)
}
