package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/mediacache"
)

// slowSong logs the listener 100 in, whose song 101 comes in two halves: asked is
// signalled after the first, and the second waits for release. The cache is empty.
func slowSong(t *testing.T) (mc *mediacache.Cache, asked, release chan struct{}) {
	t.Helper()
	asked, release = make(chan struct{}, 4), make(chan struct{})
	gone := make(chan struct{}) // a save that never stops must not hold up the end of the test
	half := bytes.Repeat([]byte{7}, 4096)
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "8192")
		_, _ = w.Write(half)
		w.(http.Flusher).Flush()
		asked <- struct{}{}
		select {
		case <-release:
			_, _ = w.Write(half)
		case <-r.Context().Done():
		case <-gone:
		}
	}))
	t.Cleanup(func() { close(gone); cdn.Close() })

	user := "100"
	c := deezer.New("arl-100")
	c.SetTransport(coreRTFunc(func(r *http.Request) (*http.Response, error) {
		h := http.Header{"Content-Type": {"application/json"}}
		reply := `{"error":[],"results":true}`
		switch q := r.URL.RawQuery; {
		case strings.Contains(q, "method=deezer.getUserData"):
			h.Set("Set-Cookie", "sid=s; Path=/")
			reply = `{"error":{},"results":{"checkForm":"tok","USER":{"USER_ID":"` + user + `","BLOG_NAME":"U","OPTIONS":{"license_token":"lic","web_hq":true}}}}`
		case strings.Contains(q, "method=user.loginMulti"):
			body, _ := io.ReadAll(r.Body)
			if strings.Contains(string(body), refusedProfile) {
				reply = `{"error":{"PERMISSION":"denied"},"results":{}}`
			} else {
				user = "101"
			}
		case strings.Contains(q, "method=song.getData"):
			reply = `{"error":{},"results":{"SNG_ID":"101","SNG_TITLE":"One","ART_NAME":"Band","TRACK_TOKEN":"tt101"}}`
		case r.URL.Host == "media.deezer.com":
			reply = `{"data":[{"media":[{"media_type":"FULL","cipher":{"type":"BF_CBC_STRIPE"},"format":"MP3_128","sources":[{"url":"` + cdn.URL + `"}]}]}]}`
		}
		return &http.Response{StatusCode: 200, Status: "200 OK", Header: h, Body: io.NopCloser(strings.NewReader(reply))}, nil
	}))
	if err := c.Login(); err != nil {
		t.Fatal(err)
	}
	mc, err := mediacache.New(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	config.SetBaseDir(filepath.Join(t.TempDir(), "opendeezer"))
	oldC := curClient()
	setClient(c)
	mu.Lock()
	oldMC := mediaCache
	mediaCache = mc
	mu.Unlock()
	noteCacheError(nil)
	t.Cleanup(func() {
		stopSaves()
		setClient(oldC)
		mu.Lock()
		mediaCache = oldMC
		mu.Unlock()
		noteCacheError(nil)
		resetEngineQueue()
		setCurrentTrack(deezer.Track{})
		config.SetBaseDir("")
	})
	return mc, asked, release
}

func save(t *testing.T, asked <-chan struct{}) <-chan map[string]string {
	t.Helper()
	done := make(chan map[string]string, 1)
	go func() {
		reply, err := downloadForOffline("101")
		if err != nil {
			reply = map[string]string{"error": err.Error()}
		}
		done <- reply
	}()
	select {
	case <-asked:
	case reply := <-done:
		t.Fatalf("the song was not fetched: %v", reply)
	case <-time.After(30 * time.Second):
		t.Fatal("the song was not fetched")
	}
	return done
}

func saved(t *testing.T, done <-chan map[string]string) map[string]string {
	t.Helper()
	select {
	case reply := <-done:
		return reply
	case <-time.After(30 * time.Second):
		t.Fatal("the save goes on")
		return nil
	}
}

// A song that is being saved offline stops with the listener who asked for it.
func TestSaveOfflineEndsWithItsListener(t *testing.T) {
	for name, leave := range map[string]func(*testing.T){
		"another profile": func(t *testing.T) {
			if _, err := switchProfile("101"); err != nil {
				t.Fatal(err)
			}
		},
		"another account": func(t *testing.T) { adoptClient(fakeCoreClient(t, "200")) },
		"signed out":      func(*testing.T) { logout() },
	} {
		t.Run(name, func(t *testing.T) {
			mc, asked, _ := slowSong(t)
			done := save(t, asked)
			leave(t)
			if reply := saved(t, done); reply["error"] != errSaveStopped.Error() || reply["code"] != "" {
				t.Errorf("the save answers %v", reply)
			}
			if n, size := mc.Stats(); n != 0 || size != 0 {
				t.Errorf("%d files, %d bytes are left", n, size)
			}
			if got := lastCacheError(); got != "" {
				t.Errorf("shown as a fault of the cache: %s", got)
			}
		})
	}
}

// It goes on while the listener stays, and the next one can save the same song.
func TestSaveOfflineGoesOnForWhoStays(t *testing.T) {
	mc, asked, release := slowSong(t)
	done := save(t, asked)
	if _, err := switchProfile("101"); err != nil {
		t.Fatal(err)
	}
	if reply := saved(t, done); reply["error"] == "" {
		t.Fatalf("the last listener's save answers %v", reply)
	}
	done = save(t, asked)
	if _, err := switchProfile(refusedProfile); err == nil {
		t.Fatal("the switch was not refused")
	}
	offlineLists.SuspendCache()() // as a new cache size does
	close(release)
	if reply := saved(t, done); reply["status"] != "downloaded" {
		t.Errorf("the save answers %v", reply)
	}
	if n, _ := mc.Stats(); n != 1 {
		t.Errorf("%d songs are saved, want 1", n)
	}
}
