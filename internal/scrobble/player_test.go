package scrobble

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/lastfm"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func settings(t *testing.T, token string) {
	t.Helper()
	if err := config.WriteFile("listenbrainz.json", fmt.Sprintf(`{"enabled":true,"token":%q}`, token)); err != nil {
		t.Fatal(err)
	}
}
func readEvent(t *testing.T, ch <-chan submission) submission {
	t.Helper()
	select {
	case msg := <-ch:
		return msg
	case <-time.After(2 * time.Second):
		t.Fatal("no listen submitted")
	}
	return submission{}
}
func TestListenBrainzOfflineAndRestart(t *testing.T) {
	dir := t.TempDir()
	config.SetBaseDir(dir)
	defer config.SetBaseDir("")
	const key = "only-in-authorization"
	settings(t, key)
	var seconds atomic.Int64
	now := func() time.Time { return time.Unix(1700000000+seconds.Load(), 0) }
	messages := make(chan submission, 10)
	var online atomic.Bool
	tr := roundTrip(func(req *http.Request) (*http.Response, error) {
		if req.Method != "POST" || req.URL.String() != submitURL || req.Header.Get("Authorization") != "Token "+key || req.Header.Get("Content-Type") != "application/json" {
			t.Error("wrong endpoint or headers")
		}
		raw, _ := io.ReadAll(req.Body)
		req.Body.Close()
		var event submission
		if strings.Contains(string(raw), key) || json.Unmarshal(raw, &event) != nil || len(event.Payload) != 1 {
			t.Error("bad listen payload")
		}
		if event.Type == "playing_now" && strings.Contains(string(raw), "listened_at") {
			t.Error("current playback must omit timestamps")
		}
		messages <- event
		code := 200
		if !online.Load() && event.Type == "single" {
			code = 503
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(`{"status":"ok"}`))}, nil
	})
	player := start(key, tr, now)
	defer player.Close()
	play := lastfm.Play{TrackID: "1", Artist: "Artist", Title: "Track", Album: "Album", DurationMS: 100000, Playing: true, Preview: true}
	player.Observe(play)
	play.Preview = false
	player.Observe(play)
	if v := readEvent(t, messages); v.Type != "playing_now" || v.Payload[0].Track != (metadata{"Artist", "Track", "Album"}) {
		t.Fatal(v)
	}
	seconds.Store(1)
	play.PositionMS = 49000
	player.Observe(play)
	seconds.Store(50)
	play.PositionMS = 98000
	player.Observe(play)
	if v := readEvent(t, messages); v.Type != "single" || v.Payload[0].At != 1700000000 {
		t.Fatal(v)
	}
	player.Observe(play)
	player.Close()
	path := filepath.Join(dir, queueName)
	b, err := os.ReadFile(path)
	var q queue
	if err != nil || strings.Contains(string(b), key) || json.Unmarshal(b, &q) != nil || len(q.Listens) != 1 {
		t.Fatal("expected one private queued listen")
	}
	if info, err := os.Stat(path); err != nil || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		t.Fatal("queue is readable by others")
	}
	// A second player must leave the first writer's queue untouched.
	lock, err := config.TryLockFile(path + ".lock")
	if err != nil {
		t.Fatal(err)
	}
	duplicate := start(key, tr, now)
	select {
	case <-duplicate.done:
	case <-time.After(2 * time.Second):
		t.Fatal("second writer started")
	}
	duplicate.Close()
	_ = lock.Close()
	if len(messages) != 0 {
		t.Fatal("another process replayed the same listen")
	}
	online.Store(true)
	p := start(key, tr, now)
	defer p.Close()
	if event := readEvent(t, messages); event.Type != "single" || event.Payload[0].At != 1700000000 {
		t.Fatal("incorrect replay")
	}
	p.Close()
	b, err = os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &q) != nil || len(q.Listens) != 0 {
		t.Fatal("sent listen still queued")
	}
	if err := os.WriteFile(path, []byte(`{"listens":[{"track":"old account"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	settings(t, "different-owner")
	start("different-owner", tr, now).Close()
	if _, err := os.Stat(path); !os.IsNotExist(err) || len(messages) != 0 {
		t.Fatal("previous owner's tracks survived account replacement")
	}
}

func TestSubmissionOutcomes(t *testing.T) {
	for code, want := range map[int]outcome{200: sent, 400: invalid, 401: rejected, 403: rejected, 429: retry, 500: retry, 307: retry} {
		calls := 0
		tr := roundTrip(func(req *http.Request) (*http.Response, error) {
			calls++
			return &http.Response{StatusCode: code, Header: http.Header{"Location": {"https://elsewhere.invalid/"}}, Body: io.NopCloser(strings.NewReader("{}"))}, nil
		})
		if got := submit(context.Background(), tr, "secret", lastfm.Scrobble{Artist: "A", Track: "B", Timestamp: 1}, false); got != want || calls != 1 {
			t.Fatalf("HTTP %d: outcome %v, %d calls", code, got, calls)
		}
	}
}

func TestNoPreviewOrPause(t *testing.T) {
	var tracker lastfm.PlaybackTracker
	at := time.Unix(1700000000, 0)
	play := lastfm.Play{TrackID: "1", Playing: true, Artist: "artist", Title: "title", DurationMS: 60000}
	for _, step := range []struct {
		sec              int64
		playing, preview bool
	}{{0, true, true}, {30, true, true}, {31, false, false}, {100, true, false}, {101, true, false}} {
		play.Playing = step.playing
		play.Preview = step.preview
		play.PositionMS = step.sec * 1000
		now, earned := tracker.Observe(at.Add(time.Duration(step.sec)*time.Second), play)
		if earned.Timestamp != 0 || (now.Timestamp != 0) != (step.sec == 100) {
			t.Fatal(step)
		}
	}
}

// Closing just as the threshold is reached must leave the unsent listen on
// disk even when the previous now-playing request is still in flight.
func TestCloseDrainsFinalObservation(t *testing.T) {
	dir := t.TempDir()
	config.SetBaseDir(dir)
	defer config.SetBaseDir("")
	settings(t, "owner")
	var elapsed atomic.Int64
	now := func() time.Time { return time.Unix(1700000000+elapsed.Load(), 0) }
	started := make(chan struct{})
	tr := roundTrip(func(req *http.Request) (*http.Response, error) {
		close(started)
		<-req.Context().Done()
		return nil, req.Context().Err()
	})
	p := start("owner", tr, now)
	defer p.Close()
	play := lastfm.Play{TrackID: "1", Artist: "Artist", Title: "Track", Playing: true, DurationMS: 90000}
	p.Observe(play)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("now-playing request missing")
	}
	elapsed.Store(45)
	play.PositionMS = 45000
	p.Observe(play)
	p.Close()
	b, err := os.ReadFile(filepath.Join(dir, queueName))
	var q queue
	if err != nil || json.Unmarshal(b, &q) != nil || len(q.Listens) != 1 {
		t.Fatal("lost final observation on shutdown")
	}
}
