package lastfm

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
)

// tempConfig points the config dir at a fresh directory and returns it.
func tempConfig(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "opendeezer")
	config.SetBaseDir(dir)
	t.Cleanup(func() { config.SetBaseDir("") })
	return dir
}

// fakeSubmitter stands in for Last.fm. Each call takes the next scripted error
// (nil once the script runs out) and is reported on calls.
type fakeSubmitter struct {
	mu     sync.Mutex
	script []error
	sent   [][]Scrobble
	keys   []string
	calls  chan struct{}
}

func newFakeSubmitter(script ...error) *fakeSubmitter {
	return &fakeSubmitter{script: script, calls: make(chan struct{}, 100)}
}

func (*fakeSubmitter) NowPlaying(context.Context, string, Scrobble) error { return nil }

func (f *fakeSubmitter) Scrobble(_ context.Context, key string, batch []Scrobble) (Result, error) {
	f.mu.Lock()
	var err error
	if len(f.script) > 0 {
		err, f.script = f.script[0], f.script[1:]
	}
	f.sent = append(f.sent, append([]Scrobble(nil), batch...))
	f.keys = append(f.keys, key)
	f.mu.Unlock()
	f.calls <- struct{}{}
	if err != nil {
		return Result{}, err
	}
	return Result{Accepted: len(batch)}, nil
}

// waitCalls blocks until n more submissions have been attempted.
func (f *fakeSubmitter) waitCalls(t *testing.T, n int) {
	t.Helper()
	for range n {
		select {
		case <-f.calls:
		case <-time.After(30 * time.Second):
			t.Fatal("timed out waiting for a submission")
		}
	}
}

func (f *fakeSubmitter) attempts() [][]Scrobble {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][]Scrobble(nil), f.sent...)
}

// clock is a settable time source shared with the worker goroutine.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Add(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

// listen plays p through s for d, one observation a second.
func listen(s *Scrobbler, c *clock, p Play, d time.Duration) {
	p.Playing = true
	s.Observe(p)
	for ; d > 0; d -= time.Second {
		c.Add(time.Second)
		p.PositionMS += 1000
		s.Observe(p)
	}
}

// eventually polls cond until it holds.
// retrySoon is for the tests that watch the queue file: on Windows a look at it can
// keep it from being removed, which is then tried again after this long.
const retrySoon = 20 * time.Millisecond

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func loginTestSession(t *testing.T, key string) Session {
	t.Helper()
	s := Session{Name: "listener", Key: key}
	if err := SaveSession(s); err != nil {
		t.Fatal(err)
	}
	return s
}

func queueOnDisk(t *testing.T, dir string) []Scrobble {
	t.Helper()
	if _, err := os.Stat(filepath.Join(dir, queueFile)); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return loadQueue("listener")
}

func TestNilScrobblerIsANoOp(t *testing.T) {
	var s *Scrobbler
	s.Observe(Play{TrackID: "1", Playing: true})
	s.Close()
}

// Off by default: no config means no scrobbler, no file and no directory.
func TestStartIsOffByDefault(t *testing.T) {
	dir := tempConfig(t)
	if s := Start(config.Lastfm{}); s != nil {
		t.Fatal("Start with the zero config returned a scrobbler")
	}
	// A key and a stored session are still not consent without Enabled.
	if err := SaveSession(Session{Name: "listener", Key: "SK"}); err != nil {
		t.Fatal(err)
	}
	if s := Start(config.Lastfm{APIKey: "KEY", APISecret: "SECRET"}); s != nil {
		t.Fatal("Start with Enabled=false returned a scrobbler")
	}
	if q := queueOnDisk(t, dir); q != nil {
		t.Fatalf("queue file appeared: %v", q)
	}
}

func TestStartNeedsKeyAndSession(t *testing.T) {
	tempConfig(t)
	if s := Start(config.Lastfm{Enabled: true}); s != nil {
		t.Fatal("Start without an API key returned a scrobbler")
	}
	if s := Start(config.Lastfm{Enabled: true, APIKey: "KEY"}); s != nil {
		t.Fatal("Start without the shared secret returned a scrobbler")
	}
	if s := Start(config.Lastfm{Enabled: true, APIKey: "KEY", APISecret: "SECRET"}); s != nil {
		t.Fatal("Start without a session returned a scrobbler")
	}
	if err := SaveSession(Session{Name: "listener", Key: "SK"}); err != nil {
		t.Fatal(err)
	}
	s := Start(config.Lastfm{Enabled: true, APIKey: "KEY", APISecret: "SECRET"})
	if s == nil {
		t.Fatal("Start with everything set returned nil")
	}
	s.Close()
}

func TestSessionFileIsOwnerOnly(t *testing.T) {
	dir := tempConfig(t)
	if _, ok := LoadSession(); ok {
		t.Fatal("a session exists before login")
	}
	if err := SaveSession(Session{}); err == nil {
		t.Fatal("an empty session key was saved")
	}
	want := Session{Name: "listener", Key: "SK"}
	if err := SaveSession(want); err != nil {
		t.Fatal(err)
	}
	if got, ok := LoadSession(); !ok || got != want {
		t.Fatalf("LoadSession = %+v, %v", got, ok)
	}
	if runtime.GOOS != "windows" {
		for path, mode := range map[string]os.FileMode{dir: 0o700, filepath.Join(dir, sessionFile): 0o600} {
			if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != mode {
				t.Errorf("%s: mode %v, %v; want %v", path, fi.Mode().Perm(), err, mode)
			}
		}
	}
	// Logging out leaves neither the key nor the queue behind.
	if err := saveQueue(want, []Scrobble{{Artist: "a", Track: "t", Timestamp: 1}}); err != nil {
		t.Fatal(err)
	}
	if Pending() != 1 {
		t.Fatalf("Pending = %d, want 1", Pending())
	}
	if err := ClearSession(); err != nil {
		t.Fatal(err)
	}
	if _, ok := LoadSession(); ok || Pending() != 0 {
		t.Fatal("session or queue survived ClearSession")
	}
	for _, name := range []string{sessionFile, queueFile} {
		if _, err := os.Stat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s still exists: %v", name, err)
		}
	}
	if err := ClearSession(); err != nil {
		t.Fatalf("ClearSession with nothing stored: %v", err)
	}
}

func TestScrobblesAfterHalf(t *testing.T) {
	dir := tempConfig(t)
	api := newFakeSubmitter()
	c := &clock{now: t0}
	s := newScrobbler(api, loginTestSession(t, "SK"), nil, c.Now, retrySoon)
	defer s.Close()

	p := song(180_000)
	listen(s, c, p, 89*time.Second)
	time.Sleep(20 * time.Millisecond)
	if n := len(api.attempts()); n != 0 {
		t.Fatalf("%d submissions before half the track", n)
	}
	p.PositionMS = 89_000
	listen(s, c, p, 91*time.Second)
	api.waitCalls(t, 1)
	sent := api.attempts()
	want := Scrobble{Artist: "Air", Track: "Sexy Boy", Album: "Moon Safari", Timestamp: t0.Unix(), DurationSec: 180}
	if len(sent) != 1 || len(sent[0]) != 1 || sent[0][0] != want {
		t.Fatalf("sent %+v, want one scrobble %+v", sent, want)
	}
	if api.keys[0] != "SK" {
		t.Fatalf("session key = %q", api.keys[0])
	}
	eventually(t, "the queue file to be removed", func() bool { return queueOnDisk(t, dir) == nil })
}

func TestPreviewIsNeverSent(t *testing.T) {
	dir := tempConfig(t)
	api := newFakeSubmitter()
	c := &clock{now: t0}
	s := newScrobbler(api, loginTestSession(t, "SK"), nil, c.Now, time.Hour)
	p := song(50_000)
	p.Preview = true
	listen(s, c, p, 30*time.Second)
	s.Close()
	if n := len(api.attempts()); n != 0 {
		t.Fatalf("a preview was submitted %d times", n)
	}
	if q := queueOnDisk(t, dir); q != nil {
		t.Fatalf("a preview was queued: %+v", q)
	}
}

// Offline: the scrobble waits in an owner-only file and goes out on retry.
func TestOfflineScrobbleIsKeptAndRetried(t *testing.T) {
	dir := tempConfig(t)
	offline := errors.New("dial tcp: no route to host")
	api := newFakeSubmitter(offline, offline)
	c := &clock{now: t0}
	s := newScrobbler(api, loginTestSession(t, "SK"), nil, c.Now, 20*time.Millisecond)
	defer s.Close()

	listen(s, c, song(180_000), 90*time.Second)
	api.waitCalls(t, 1)
	eventually(t, "the scrobble to reach the queue file", func() bool { return len(queueOnDisk(t, dir)) == 1 })
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(filepath.Join(dir, queueFile)); err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("queue file: mode %v, %v; want 0600", fi.Mode().Perm(), err)
		}
	}
	api.waitCalls(t, 2) // one more failure, then success
	eventually(t, "the queue to empty", func() bool { return queueOnDisk(t, dir) == nil })
	sent := api.attempts()
	if len(sent) != 3 {
		t.Fatalf("%d attempts, want 3", len(sent))
	}
	for _, batch := range sent {
		if len(batch) != 1 || batch[0] != sent[0][0] {
			t.Fatalf("retries changed the scrobble: %+v", sent)
		}
	}
}

func TestQueueFromAnEarlierRunIsSent(t *testing.T) {
	dir := tempConfig(t)
	c := &clock{now: t0}
	fresh := Scrobble{Artist: "Air", Track: "Sexy Boy", Timestamp: t0.Add(-time.Hour).Unix()}
	stale := Scrobble{Artist: "Air", Track: "Too Old", Timestamp: t0.Add(-15 * 24 * time.Hour).Unix()}
	if err := saveQueue(loginTestSession(t, "SK"), []Scrobble{stale, fresh}); err != nil {
		t.Fatal(err)
	}
	api := newFakeSubmitter()
	s := newScrobbler(api, loginTestSession(t, "SK"), loadQueue("listener"), c.Now, retrySoon)
	defer s.Close()
	api.waitCalls(t, 1)
	// Last.fm refuses listens older than two weeks: that one is dropped unsent.
	if sent := api.attempts(); len(sent) != 1 || len(sent[0]) != 1 || sent[0][0] != fresh {
		t.Fatalf("sent %+v, want only %+v", sent, fresh)
	}
	eventually(t, "the queue to empty", func() bool { return queueOnDisk(t, dir) == nil })
}

func TestLargeQueueGoesInBatches(t *testing.T) {
	tempConfig(t)
	c := &clock{now: t0}
	var pending []Scrobble
	for i := range MaxBatch + 20 {
		pending = append(pending, Scrobble{Artist: "a", Track: "t", Timestamp: t0.Unix() - int64(i)})
	}
	api := newFakeSubmitter()
	s := newScrobbler(api, loginTestSession(t, "SK"), pending, c.Now, time.Hour)
	defer s.Close()
	api.waitCalls(t, 2)
	sent := api.attempts()
	if len(sent) != 2 || len(sent[0]) != MaxBatch || len(sent[1]) != 20 {
		t.Fatalf("batches of %d and %d, want %d and 20", len(sent[0]), len(sent[1]), MaxBatch)
	}
	if sent[0][0] != pending[0] || sent[1][0] != pending[MaxBatch] {
		t.Fatal("batches are out of order")
	}
}

// A revoked session stops the sending but keeps what was played for the next
// login.
func TestRejectedCredentialsPauseSending(t *testing.T) {
	dir := tempConfig(t)
	api := newFakeSubmitter(&APIError{Code: codeInvalidSession, Message: "Invalid session key"})
	c := &clock{now: t0}
	s := newScrobbler(api, loginTestSession(t, "SK"), nil, c.Now, 5*time.Millisecond)
	defer s.Close()

	listen(s, c, song(180_000), 90*time.Second)
	api.waitCalls(t, 1)
	second := Play{TrackID: "2", Artist: "Air", Title: "Kelly Watch the Stars", DurationMS: 200_000}
	listen(s, c, second, 100*time.Second)
	eventually(t, "both scrobbles to be queued", func() bool { return len(queueOnDisk(t, dir)) == 2 })
	time.Sleep(50 * time.Millisecond) // several retry periods
	if n := len(api.attempts()); n != 1 {
		t.Fatalf("%d submissions after the session was rejected, want 1", n)
	}
}

// A batch Last.fm will never accept must not block the ones behind it.
func TestRefusedBatchIsDropped(t *testing.T) {
	dir := tempConfig(t)
	api := newFakeSubmitter(&APIError{Code: 6, Message: "Invalid parameters"})
	c := &clock{now: t0}
	s := newScrobbler(api, loginTestSession(t, "SK"), nil, c.Now, retrySoon)
	defer s.Close()

	listen(s, c, song(180_000), 90*time.Second)
	api.waitCalls(t, 1)
	eventually(t, "the refused scrobble to be dropped", func() bool { return queueOnDisk(t, dir) == nil })
	second := Play{TrackID: "2", Artist: "Air", Title: "Kelly Watch the Stars", DurationMS: 200_000}
	listen(s, c, second, 100*time.Second)
	api.waitCalls(t, 1)
	sent := api.attempts()
	if len(sent) != 2 || len(sent[1]) != 1 || sent[1][0].Track != "Kelly Watch the Stars" {
		t.Fatalf("sent %+v", sent)
	}
}

// slowSubmitter blocks until its context ends, like a request on a dead link.
type slowSubmitter struct{ started chan struct{} }

func (*slowSubmitter) NowPlaying(context.Context, string, Scrobble) error { return nil }

func (s *slowSubmitter) Scrobble(ctx context.Context, _ string, _ []Scrobble) (Result, error) {
	close(s.started)
	<-ctx.Done()
	return Result{}, ctx.Err()
}

// Quitting mid-request must not lose the scrobble or hang.
func TestCloseKeepsUnsentScrobbles(t *testing.T) {
	if testing.Short() {
		t.Skip("waits out the close grace period")
	}
	dir := tempConfig(t)
	api := &slowSubmitter{started: make(chan struct{})}
	c := &clock{now: t0}
	s := newScrobbler(api, loginTestSession(t, "SK"), nil, c.Now, time.Hour)
	listen(s, c, song(180_000), 90*time.Second)
	<-api.started

	done := make(chan struct{})
	go func() { s.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(closeGrace + 5*time.Second):
		t.Fatal("Close did not return")
	}
	if q := queueOnDisk(t, dir); len(q) != 1 || q[0].Track != "Sexy Boy" {
		t.Fatalf("queue after Close = %+v, want the unsent scrobble", q)
	}
	s.Close()                                    // a second Close is harmless
	listen(s, c, song(180_000), 200*time.Second) // observing after Close must not block
}

// A scrobble earned on the last tick before quitting is on disk after Close.
func TestCloseSavesAJustEarnedScrobble(t *testing.T) {
	dir := tempConfig(t)
	offline := errors.New("offline")
	script := make([]error, 50)
	for i := range script {
		script[i] = offline
	}
	c := &clock{now: t0}
	s := newScrobbler(newFakeSubmitter(script...), loginTestSession(t, "SK"), nil, c.Now, time.Hour)
	listen(s, c, song(180_000), 90*time.Second)
	s.Close()
	if q := queueOnDisk(t, dir); len(q) != 1 {
		t.Fatalf("queue after Close = %+v, want one scrobble", q)
	}
}

// The real client and the scrobbler together, against a stand-in for Last.fm:
// one listened track becomes one signed track.scrobble request.
func TestEndToEnd(t *testing.T) {
	dir := tempConfig(t)
	got := make(chan url.Values, 4)
	api := fakeAPI(t, func(w http.ResponseWriter, form url.Values) {
		if form.Get("method") == "track.updateNowPlaying" {
			if form.Get("track") != "Sexy Boy" {
				t.Error("preview leaked")
			}
			_, _ = io.WriteString(w, `{"nowplaying":{}}`)
			return
		}
		got <- form
		_, _ = w.Write([]byte(`{"scrobbles":{"@attr":{"accepted":1,"ignored":0}}}`))
	})
	c := &clock{now: t0}
	s := newScrobbler(api, loginTestSession(t, "SESSIONKEY"), nil, c.Now, retrySoon)
	defer s.Close()

	// A preview first: it must produce no request at all.
	preview := Play{TrackID: "7", Artist: "Air", Title: "Preview Only", DurationMS: 50_000, Preview: true}
	listen(s, c, preview, 30*time.Second)
	started := c.Now()
	listen(s, c, song(180_000), 180*time.Second)

	var form url.Values
	select {
	case form = <-got:
	case <-time.After(30 * time.Second):
		t.Fatal("no request reached the server")
	}
	want := map[string]string{
		"method": "track.scrobble", "api_key": "KEY", "sk": "SESSIONKEY", "format": "json",
		"artist[0]": "Air", "track[0]": "Sexy Boy", "album[0]": "Moon Safari", "duration[0]": "180",
		"timestamp[0]": strconv.FormatInt(started.Unix(), 10),
	}
	for k, v := range want {
		if form.Get(k) != v {
			t.Errorf("%s = %q, want %q", k, form.Get(k), v)
		}
	}
	sig := form.Get("api_sig")
	form.Del("api_sig")
	if sig != sign(form, "SECRET") {
		t.Error("the request signature does not match")
	}
	eventually(t, "the queue to empty", func() bool { return queueOnDisk(t, dir) == nil })
	select {
	case extra := <-got:
		t.Fatalf("a second request was sent: %v", extra)
	case <-time.After(50 * time.Millisecond):
	}
}

// Scrobbles earned under one Last.fm account never go out under another.
func TestAnotherAccountDoesNotInheritTheQueue(t *testing.T) {
	tempConfig(t)
	login := func(name string) Session {
		t.Helper()
		s := Session{Name: name, Key: "key-" + name}
		if err := SaveSession(s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	alice := login("alice")
	if err := saveQueue(alice, []Scrobble{{Artist: "A", Track: "T", Timestamp: 1}}); err != nil {
		t.Fatal(err)
	}
	login("Alice") // the same account again, after a revoked session
	if n := Pending(); n != 1 {
		t.Fatalf("logging in again kept %d scrobbles, want 1", n)
	}
	old, err := readStored(queueFile)
	if err != nil {
		t.Fatal(err)
	}
	login("bob")
	if err := config.WriteFile(queueFile, string(old)); err != nil {
		t.Fatal(err)
	}
	if n := Pending(); n != 0 {
		t.Fatalf("bob inherited %d of alice's scrobbles", n)
	}
}

func TestStaleWorkerCannotSubmitOrOverwriteAfterLogin(t *testing.T) {
	tempConfig(t)
	alice := loginTestSession(t, "SK")
	api := newFakeSubmitter()
	c := &clock{now: t0}
	s := newScrobbler(api, alice, nil, c.Now, time.Hour)
	bob := Session{Name: "bob", Key: "other"}
	if err := SaveSession(bob); err != nil {
		t.Fatal(err)
	}
	if err := saveQueue(bob, []Scrobble{{Track: "bob's song", Timestamp: t0.Unix()}}); err != nil {
		t.Fatal(err)
	}
	listen(s, c, song(180_000), 90*time.Second)
	s.Close()
	if len(api.attempts()) != 0 {
		t.Fatal("sent a listen after session replacement")
	}
	if q := loadQueue(bob.Name); len(q) != 1 || q[0].Track != "bob's song" {
		t.Fatalf("replaced new account's queue: %v", q)
	}
}

func TestRunningPlayerKeepsListensAfterSameAccountReauthorizes(t *testing.T) {
	tempConfig(t)
	api := newFakeSubmitter()
	c := &clock{now: t0}
	s := newScrobbler(api, loginTestSession(t, "old"), nil, c.Now, time.Hour)
	loginTestSession(t, "new")
	listen(s, c, song(180_000), 90*time.Second)
	s.Close()
	if len(api.attempts()) != 0 || Pending() != 1 {
		t.Fatal("expected a queued listen without submitting with the old session")
	}
}

// On Windows a file that another program has open can be neither replaced nor removed.
// The queue is saved again a little later, without waiting for the next song: listens
// that were sent would otherwise be sent once more at the next start.
func TestQueueThatCannotBeSavedIsSavedLater(t *testing.T) {
	dir := tempConfig(t)
	c := &clock{now: t0}
	waiting := []Scrobble{{Artist: "Air", Track: "Sexy Boy", Timestamp: t0.Unix()}}
	session := loginTestSession(t, "SK")
	if err := saveQueue(session, waiting); err != nil {
		t.Fatal(err)
	}
	release := blockRemoval(t, dir)
	api := newFakeSubmitter()
	s := newScrobbler(api, session, waiting, c.Now, retrySoon)
	defer s.Close()
	api.waitCalls(t, 1)
	time.Sleep(50 * time.Millisecond)
	if queueOnDisk(t, dir) == nil {
		t.Fatal("the queue was removed although the file is in use")
	}
	release()
	eventually(t, "the queue to empty", func() bool { return queueOnDisk(t, dir) == nil })
	if n := len(api.attempts()); n != 1 {
		t.Errorf("sent %d times, want once", n)
	}
}

// blockRemoval keeps the queue file from being removed until release is called.
func blockRemoval(t *testing.T, dir string) (release func()) {
	t.Helper()
	var once sync.Once
	if runtime.GOOS == "windows" {
		f, err := os.Open(filepath.Join(dir, queueFile))
		if err != nil {
			t.Fatal(err)
		}
		release = func() { once.Do(func() { _ = f.Close() }) }
	} else {
		if os.Getuid() == 0 {
			t.Skip("root may remove files from any folder")
		}
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		release = func() { once.Do(func() { _ = os.Chmod(dir, 0o700) }) }
	}
	t.Cleanup(release)
	return release
}
