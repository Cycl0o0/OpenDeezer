package odmobile

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/mediacache"
)

func TestNetworkStopsMobileSaves(t *testing.T) {
	old, cache := curClient(), curMediaCache()
	mc, err := mediacache.New(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		SetCollectionNetwork(true, false)
		setClient(old)
		mu.Lock()
		mediaCache = cache
		mu.Unlock()
	})
	setClient(fakeMobileClient(t, "123"))
	mu.Lock()
	mediaCache = mc
	mu.Unlock()
	dir := t.TempDir()
	SetCollectionNetwork(false, true)
	for _, raw := range []string{DownloadForOffline("1"), DownloadTrack("1", dir), DownloadAlbumTo("1", dir), DownloadPlaylistTo("1", dir)} {
		var result struct {
			Error string
			Code  string
			Paths []string
		}
		if json.Unmarshal([]byte(raw), &result) != nil || result.Code != "network_policy" || result.Error != errDownloadNetwork.Error() || len(result.Paths) != 0 {
			t.Fatal(raw)
		}
	}
	// A blocked permit may pin an existing body, but it cannot cross a
	// callback and fetch a missing one after restrictions have been lifted.
	owner := LibraryListener()
	revision := UpdateDownloadNetwork(false, true, false)
	if err := mc.Fill("2.FLAC", strings.NewReader("body")); err != nil {
		t.Fatal(err)
	}
	if err := mc.PutMeta("2.FLAC", mediacache.StreamMeta{Format: "FLAC", Encrypted: true}); err != nil {
		t.Fatal(err)
	}
	raw := DownloadApproved("pin", "2", "", owner, revision)
	if !strings.Contains(raw, "already_cached") || mc.Info().PinnedBytes != 4 {
		t.Fatal("local pin failed", raw)
	}
	SetCollectionNetwork(true, false)
	if got := DownloadApproved("pin", "1", "", owner, revision); !strings.Contains(got, "network_policy") {
		t.Fatal("blocked permit became a transfer", got)
	}
	for _, allowed := range []bool{true, false} {
		started := make(chan context.Context, 1)
		done := make(chan string, 1)
		go func() {
			done <- downloadBatch(curClient(), offlineLists.DownloadContext(), dir, func(ctx context.Context, _ *deezer.Client, _ string, _ deezer.DownloadOptions) ([]string, error) {
				started <- ctx
				select {
				case <-ctx.Done():
					return []string{"complete"}, ctx.Err()
				case <-time.After(3 * time.Second):
					return nil, context.DeadlineExceeded
				}
			})
		}()
		select {
		case ctx := <-started:
			SetCollectionNetwork(true, false)
			if ctx.Err() != nil {
				t.Fatal("unchanged callback stopped download")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("batch did not start")
		}
		SetCollectionNetwork(allowed, true)
		SetCollectionNetwork(true, false)
		var summary struct {
			Error string
			Paths []string
			Saved int
		}
		raw := <-done
		if json.Unmarshal([]byte(raw), &summary) != nil || summary.Error != errDownloadNetwork.Error() || summary.Saved != 1 || len(summary.Paths) != 1 || summary.Paths[0] != "complete" {
			t.Fatal(raw)
		}
		if offlineLists.DownloadContext().Err() != nil {
			t.Fatal("new download still blocked")
		}
	}
}

func TestApprovalBoundToListenerAndNetwork(t *testing.T) {
	old := curClient()
	t.Cleanup(func() {
		SetCollectionNetwork(true, false)
		setClient(old)
	})
	c := fakeMobileClient(t, "123")
	setClient(c)
	owner := LibraryListener()
	revision := UpdateDownloadNetwork(true, false, false)
	client, ctx := offlineLists.ApprovedDownload(owner, revision)
	if client != c || ctx == nil || ctx.Err() != nil {
		t.Fatal("current approval rejected")
	}
	if UpdateDownloadNetwork(true, false, false) != revision || ctx.Err() != nil {
		t.Fatal("repeat callback invalidated a valid permit")
	}
	reject := func(listener string, token int64) {
		t.Helper()
		for _, kind := range []string{"pin", "track", "album", "playlist"} {
			var reply struct{ Code string }
			raw := DownloadApproved(kind, "1", t.TempDir(), listener, token)
			if json.Unmarshal([]byte(raw), &reply) != nil || reply.Code != "network_policy" {
				t.Fatalf("%s admitted stale approval: %s", kind, raw)
			}
		}
	}
	reject("another listener", revision)
	reject(owner, 0)
	metered := UpdateDownloadNetwork(true, true, false)
	if ctx.Err() == nil {
		t.Fatal("accepted transfer remained live")
	}
	reject(owner, revision)
	next := UpdateDownloadNetwork(true, true, true)
	reject(owner, metered)
	UpdateDownloadNetwork(false, true, false)
	UpdateDownloadNetwork(true, true, false)
	reject(owner, next)
	relogin := UpdateDownloadNetwork(true, true, false)
	setClient(c)
	reject(owner, relogin)
	current := UpdateDownloadNetwork(true, true, false)
	_, active := offlineLists.ApprovedDownload(owner, current)
	resume := offlineLists.Suspend()
	for _, kind := range []string{"pin", "track", "album", "playlist"} {
		raw := DownloadApproved(kind, "1", t.TempDir(), owner, current)
		if !strings.Contains(raw, context.Canceled.Error()) || strings.Contains(raw, "network_policy") {
			t.Fatalf("%s during a switch: %s", kind, raw)
		}
	}
	resume()
	if active == nil || active.Err() == nil {
		t.Fatal("profile switch failed to stop an admitted transfer")
	}
	reject(owner, current)
}
