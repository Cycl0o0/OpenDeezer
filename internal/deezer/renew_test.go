package deezer

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeListeners is a Family account (default profile 1) that remembers in whose
// library each like landed. Every login opens a new sid with its own tokens;
// expire makes Deezer refuse those handed out so far.
type fakeListeners struct {
	mu      sync.Mutex
	user    map[string]string // sid -> USER_ID
	sids    int
	expired int                     // sids up to this number have a refused token
	refused bool                    // user.loginMulti answers with an error
	likes   []string                // "user:song", in order
	logins  int                     // logins with the ARL alone
	onLike  func(sid string)        // runs before a like is looked at, without mu
	media   func(lic string) string // get_url's answer to a license token
}

func newFakeListeners(t *testing.T, profile string) (*fakeListeners, *Client) {
	t.Helper()
	f := &fakeListeners{user: map[string]string{}}
	c := New("arl-x")
	c.SetTransport(f)
	if err := c.SetProfileID(profile); err != nil {
		t.Fatal(err)
	}
	if err := c.Login(); err != nil {
		t.Fatal(err)
	}
	return f, c
}

func (f *fakeListeners) expire() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.expired = f.sids
}

func (f *fakeListeners) refuse(on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refused = on
}

func (f *fakeListeners) want(t *testing.T, likes ...string) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if !slices.Equal(f.likes, likes) {
		t.Fatalf("likes = %v, want %v", f.likes, likes)
	}
}

func (f *fakeListeners) RoundTrip(r *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(r.Body)
	_, sid, _ := strings.Cut(r.Header.Get("Cookie"), "sid=")
	method := r.URL.Query().Get("method")
	if method == "favorite_song.add" && f.onLike != nil {
		f.onLike(sid)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.URL.Host == "media.deezer.com" {
		_, lic, _ := strings.Cut(string(body), `"license_token":"`)
		lic, _, _ = strings.Cut(lic, `"`)
		return jsonResponse([]byte(f.media(lic))), nil
	}
	if method == "deezer.getUserData" {
		resp := jsonResponse(nil)
		if sid == "" {
			f.sids++
			f.logins++
			sid = fmt.Sprint(f.sids)
			f.user[sid] = "1"
			resp.Header.Add("Set-Cookie", "sid="+sid+"; Path=/")
		}
		resp.Body = io.NopCloser(strings.NewReader(fmt.Sprintf(
			`{"error":{},"results":{"checkForm":"tok-%s-%s","USER":{"USER_ID":"%[2]s","OPTIONS":{"license_token":"lic-%[1]s-%[2]s"}}}}`,
			sid, f.user[sid])))
		return resp, nil
	}
	var n int
	_, _ = fmt.Sscan(sid, &n)
	// A token goes with its sid and its listener: a mix of two sessions is refused.
	if tok := r.URL.Query().Get("api_token"); method != "user.loginMulti" && (n <= f.expired || tok != "tok-"+sid+"-"+f.user[sid]) {
		return jsonResponse([]byte(`{"error":{"VALID_TOKEN_REQUIRED":"Invalid CSRF token"},"results":{}}`)), nil
	}
	switch method {
	case "user.loginMulti":
		if f.refused {
			return jsonResponse([]byte(`{"error":{"PERMISSION":"denied"},"results":{}}`)), nil
		}
		id := strings.TrimSuffix(strings.TrimPrefix(string(body), `{"account_id":`), "}")
		f.user[sid] = id
	case "favorite_song.add":
		song := strings.TrimSuffix(strings.TrimPrefix(string(body), `{"SNG_ID":"`), `"}`)
		f.likes = append(f.likes, f.user[sid]+":"+song)
	case "song.getData":
		return jsonResponse([]byte(`{"error":{},"results":{"TRACK_TOKEN":"t","GAIN":"0"}}`)), nil
	}
	return jsonResponse([]byte(`{"error":[],"results":true}`)), nil
}

func TestExpiredTokenKeepsTheListener(t *testing.T) {
	f, c := newFakeListeners(t, "2")
	f.expire()
	if err := c.AddFavoriteTrack("7"); err != nil {
		t.Fatal(err)
	}
	f.want(t, "2:7")
	if c.UserID() != "2" || c.ProfileID() != "2" {
		t.Fatalf("listener = %q, selection = %q, want 2", c.UserID(), c.ProfileID())
	}
}

// The profile can't be entered again when its token expires. Neither the like under
// way nor a later one may reach the default profile, and the listener stays.
func TestExpiredTokenNeverFallsBackToTheDefaultProfile(t *testing.T) {
	f, c := newFakeListeners(t, "2")
	f.expire()
	f.refuse(true)
	for _, song := range []string{"7", "8"} {
		if err := c.AddFavoriteTrack(song); !errors.Is(err, ErrProfileUnavailable) {
			t.Fatalf("like of %s: err = %v, want ErrProfileUnavailable", song, err)
		}
		if root, user := c.Identity(); root != "1" || user != "2" || c.ProfileID() != "2" {
			t.Fatalf("after %s: identity %q/%q, selection %q", song, root, user, c.ProfileID())
		}
	}
	f.want(t)

	f.refuse(false) // it was temporary
	if err := c.AddFavoriteTrack("9"); err != nil {
		t.Fatal(err)
	}
	f.want(t, "2:9")
}

// A refused stream makes the client log in again although its token is still good.
// That must not change the listener either.
func TestRefusedMediaNeverFallsBackToTheDefaultProfile(t *testing.T) {
	f, c := newFakeListeners(t, "2")
	var asked []string
	f.media = func(lic string) string {
		asked = append(asked, lic)
		return `{"data":[{"errors":[{"code":2002,"message":"no rights"}]}]}`
	}
	f.refuse(true)
	if _, err := c.PrepareStream("5"); !errors.Is(err, ErrProfileUnavailable) {
		t.Fatalf("err = %v, want ErrProfileUnavailable", err)
	}
	if !slices.Equal(asked, []string{"lic-1-2"}) {
		t.Fatalf("license tokens used = %v, want only the listener's own", asked)
	}
	if err := c.AddFavoriteTrack("7"); err != nil {
		t.Fatal(err)
	}
	f.want(t, "2:7")
}

// A like whose token expired, sent just before the listener changed, must not be
// sent again for the new one.
func TestRetryIsDroppedWhenTheListenerChanged(t *testing.T) {
	f, c := newFakeListeners(t, "2")
	f.expire()
	var once sync.Once
	f.onLike = func(string) {
		once.Do(func() {
			if err := c.SwitchProfile("3"); err != nil {
				t.Error(err)
			}
		})
	}
	if err := c.AddFavoriteTrack("7"); !errors.Is(err, errListenerChanged) {
		t.Fatalf("err = %v, want errListenerChanged", err)
	}
	f.want(t)
	if err := c.AddFavoriteTrack("8"); err != nil {
		t.Fatal(err)
	}
	f.want(t, "3:8")
}

// Requests that find the token expired together log in once.
func TestExpiredTokenIsRenewedOnce(t *testing.T) {
	f, c := newFakeListeners(t, "2")
	f.expire()
	const n = 8
	var sent, done sync.WaitGroup
	sent.Add(n)
	f.onLike = func(sid string) {
		if sid == "1" { // the first attempts: refuse none before all are sent
			sent.Done()
			sent.Wait()
		}
	}
	for i := range n {
		done.Add(1)
		go func() {
			defer done.Done()
			if err := c.AddFavoriteTrack(fmt.Sprint(i)); err != nil {
				t.Error(err)
			}
		}()
	}
	done.Wait()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.logins != 2 || len(f.likes) != n {
		t.Fatalf("logins = %d (want 2: the first one and one renewal), likes = %v", f.logins, f.likes)
	}
}

// While profiles are switched back and forth, a request must never go out with the
// token of one listener and the cookie of the other: Deezer would refuse it.
func TestSwitchNeverMixesTwoSessions(t *testing.T) {
	f, c := newFakeListeners(t, "2")
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			if err := c.AddFavoriteTrack("7"); err != nil {
				t.Errorf("like: %v", err)
				return
			}
		}
	}()
	const switches = 200
	for i := range switches {
		if err := c.SwitchProfile([]string{"3", "2"}[i%2]); err != nil {
			t.Fatal(err)
		}
	}
	close(stop)
	<-done
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.logins != switches+1 {
		t.Fatalf("logins = %d, want %d: some request had to renew a good session", f.logins, switches+1)
	}
}

// The client goes on as the listener who is leaving until the step lets the next one in.
func TestSwitchProfileInWaitsForTheStep(t *testing.T) {
	f, c := newFakeListeners(t, "2")
	if err := c.SwitchProfileIn("3", func(root, profile string, enter func()) error {
		if r, p := c.Identity(); root != "1" || profile != "3" || r != "1" || p != "2" || c.ProfileID() != "2" {
			t.Errorf("before: next = %s/%s, the client is %s/%s (selection %q)", root, profile, r, p, c.ProfileID())
		}
		enter()
		if r, p := c.Identity(); r != "1" || p != "3" || c.ProfileID() != "3" {
			t.Errorf("after: the client is %s/%s (selection %q)", r, p, c.ProfileID())
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	before, refused := c.current(), errors.New("not now")
	if err := c.SwitchProfileIn("2", func(string, string, func()) error { return refused }); err != refused {
		t.Fatalf("err = %v, want the step's", err)
	}
	if c.current() != before || c.ProfileID() != "3" {
		t.Fatalf("a refused step left %+v (selection %q)", c.current(), c.ProfileID())
	}
	if err := c.AddFavoriteTrack("7"); err != nil {
		t.Fatal(err)
	}
	f.want(t, "3:7")
	if c.Downloads() == nil {
		t.Fatal("no downloads after a refused step")
	}
}

// A switch asked for during another one's step starts from where that one ends.
func TestSwitchProfileInOneAfterTheOther(t *testing.T) {
	_, c := newFakeListeners(t, "2")
	second := make(chan error, 1)
	if err := c.SwitchProfileIn("3", func(_, _ string, enter func()) error {
		go func() {
			second <- c.SwitchProfileIn("2", func(_, _ string, enter func()) error {
				if c.UserID() != "3" {
					t.Errorf("the second switch starts from %s", c.UserID())
				}
				enter()
				return nil
			})
		}()
		select {
		case err := <-second:
			t.Error("the second switch did not wait:", err)
		case <-time.After(20 * time.Millisecond):
		}
		enter()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := <-second; err != nil || c.UserID() != "2" {
		t.Fatalf("listener = %s, err = %v", c.UserID(), err)
	}
}

func TestRefusedSwitchChangesNothing(t *testing.T) {
	f, c := newFakeListeners(t, "2")
	before := c.current()
	f.refuse(true)
	if err := c.SwitchProfile("3"); !errors.Is(err, ErrProfileUnavailable) {
		t.Fatalf("err = %v, want ErrProfileUnavailable", err)
	}
	if err := c.SwitchProfile("not a number"); err == nil {
		t.Fatal("an invalid id was accepted")
	}
	if c.current() != before || c.ProfileID() != "2" {
		t.Fatalf("session = %+v (selection %q), want %+v", c.current(), c.ProfileID(), before)
	}
	if err := c.AddFavoriteTrack("7"); err != nil {
		t.Fatal(err)
	}
	f.want(t, "2:7")
}

// A token that runs out after LoginWith is renewed with the ARL that was typed,
// not with the one the client was made with.
func TestRenewUsesTheLoginInUse(t *testing.T) {
	f, c := newFakeListeners(t, "")
	if err := c.LoginWith("arl-y"); err != nil {
		t.Fatal(err)
	}
	var cookies []string
	c.SetTransport(rtFunc(func(r *http.Request) (*http.Response, error) {
		cookies = append(cookies, r.Header.Get("Cookie"))
		return f.RoundTrip(r)
	}))
	f.expire()
	if err := c.AddFavoriteTrack("7"); err != nil {
		t.Fatal(err)
	}
	f.want(t, "1:7")
	for _, ck := range cookies {
		if !strings.HasPrefix(ck, "arl=arl-y") {
			t.Errorf("a request went out with %q", ck)
		}
	}
}

// A run of additions started for one listener ends with them. The additions of
// whoever listens now still work.
func TestLibraryWriterStopsWhenTheListenerChanges(t *testing.T) {
	f, c := newFakeListeners(t, "2")
	w := c.LibraryWriter()
	if err := w.AddFavoriteTrack("7"); err != nil {
		t.Fatal(err)
	}
	if err := c.SwitchProfile("3"); err != nil {
		t.Fatal(err)
	}
	if err := w.AddFavoriteTrack("8"); !errors.Is(err, errListenerChanged) {
		t.Fatalf("a like: err = %v, want errListenerChanged", err)
	}
	if _, err := w.CreatePlaylist("Mix", []string{"8"}); !errors.Is(err, errListenerChanged) {
		t.Fatalf("a playlist: err = %v, want errListenerChanged", err)
	}
	for name, change := range map[string]func() error{
		"taking a like back":       func() error { return w.RemoveFavoriteTrack("7") },
		"a song of a playlist":     func() error { return w.RemoveFromPlaylist("5", "7") },
		"deleting a playlist":      func() error { return w.DeletePlaylist("5") },
		"a play for their history": func() error { return w.NowPlaying("7") },
	} {
		if err := change(); !errors.Is(err, errListenerChanged) {
			t.Errorf("%s: err = %v, want errListenerChanged", name, err)
		}
	}
	if err := c.LibraryWriter().AddFavoriteTrack("9"); err != nil {
		t.Fatal(err)
	}
	f.want(t, "2:7", "3:9")
}
