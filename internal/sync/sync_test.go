package sync

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/bridge"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
)

// Ids long enough not to show up in a snapshot by chance.
const (
	alice    = "4815162342"
	aliceKid = "4815162399"
	bob      = "2718281828"
)

var exportedAt = time.UnixMilli(1798370000000)

// device returns a function that makes a fresh config directory the current one,
// as if the code that follows ran on another device.
func device(t *testing.T) (use func(), dir string) {
	t.Helper()
	dir = filepath.Join(t.TempDir(), "opendeezer")
	t.Cleanup(func() { config.SetBaseDir("") })
	return func() { config.SetBaseDir(dir) }, dir
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// login returns a client logged in to the account root as profile, against a
// stand-in for Deezer. Every call is a login of its own, as on another device.
func login(t *testing.T, root, profile string) *deezer.Client {
	t.Helper()
	user := root // whom the session answers as
	c := deezer.New("arl-" + root)
	c.SetTransport(transport(func(r *http.Request) (*http.Response, error) {
		h := http.Header{"Content-Type": {"application/json"}}
		body := `{"error":{},"results":{}}`
		switch q := r.URL.RawQuery; {
		case strings.Contains(q, "method=deezer.getUserData"):
			if !strings.Contains(r.Header.Get("Cookie"), "sid=") {
				user = root
				h.Set("Set-Cookie", "sid=s"+root+"; Path=/")
			}
			body = `{"error":{},"results":{"checkForm":"tok","USER":{"USER_ID":"` + user +
				`","BLOG_NAME":"U","OPTIONS":{"license_token":"lic"}}}}`
		case strings.Contains(q, "method=user.loginMulti"):
			user = profile
			body = `{"error":[],"results":true}`
		}
		return &http.Response{StatusCode: 200, Status: "200 OK", Header: h, Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
	if err := c.SetProfileID(profile); err != nil {
		t.Fatal(err)
	}
	if err := c.Login(); err != nil {
		t.Fatal(err)
	}
	if r, p := c.Identity(); r != root || p != profile {
		t.Fatalf("logged in as %s/%s, want %s/%s", r, p, root, profile)
	}
	return c
}

func listener(t *testing.T, root, profile string) Listener {
	t.Helper()
	l := ListenerOf(login(t, root, profile))
	if l == (Listener{}) {
		t.Fatalf("%s/%s is nobody", root, profile)
	}
	return l
}

func tracks(n int) []deezer.Track {
	out := make([]deezer.Track, n)
	for i := range out {
		id := strconv.Itoa(i + 1)
		out[i] = deezer.Track{ID: id, Name: "Song " + id, DurationMS: 200000, AlbumName: "Al", Explicit: i%2 == 0,
			ArtworkURL: "https://x/c.jpg", Artists: []deezer.Artist{{ID: "7", Name: "A"}, {ID: "8", Name: "B"}}}
	}
	return out
}

// save stores a session for l on the current device and returns it.
func save(t *testing.T, l Listener, ts []deezer.Track, index int, positionMS int64) *session.State {
	t.Helper()
	s := session.New(ts, index, positionMS)
	if err := session.Save(l.owner, s); err != nil {
		t.Fatal(err)
	}
	return s
}

// forged marshals a snapshot the way another device could have written it,
// without the checks of Encode.
func forged(t *testing.T, l Listener, s session.State, change func(*Snapshot)) []byte {
	t.Helper()
	snap := Snapshot{Version: Version, Account: l.account, Profile: l.profile, ExportedAt: exportedAt.UnixMilli(), State: s}
	if change != nil {
		change(&snap)
	}
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestRoundTrip(t *testing.T) {
	laptop, _ := device(t)
	phone, _ := device(t)

	laptop()
	onLaptop := listener(t, alice, alice)
	want := tracks(5)
	sent := save(t, onLaptop, want, 2, 61000)
	data, err := Export(onLaptop, "Laptop")
	if err != nil {
		t.Fatal(err)
	}
	if s := session.Load(onLaptop.owner); !reflect.DeepEqual(s, sent) {
		t.Fatalf("exporting changed the session: %+v", s)
	}

	phone()
	onPhone := listener(t, alice, alice)
	save(t, onPhone, tracks(1), 0, 9000) // what the phone played last
	shown, err := Decode(onPhone, data)
	if err != nil {
		t.Fatal(err)
	}
	if s := session.Load(onPhone.owner); s == nil || len(s.Tracks) != 1 {
		t.Fatalf("Decode replaced the phone's session: %+v", s)
	}
	snap, err := Import(onPhone, data)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(snap, shown) {
		t.Fatalf("Import and Decode disagree:\n%+v\n%+v", snap, shown)
	}
	if snap.Device != "Laptop" || snap.ExportedAt <= 0 || snap.Version != Version {
		t.Fatalf("snapshot %+v", snap)
	}
	if snap.Current().ID != "3" || snap.Index != 2 || snap.PositionMS != 61000 {
		t.Fatalf("imported track %s at %d, position %d", snap.Current().ID, snap.Index, snap.PositionMS)
	}
	got := session.Load(onPhone.owner)
	if !reflect.DeepEqual(got, sent) {
		t.Fatalf("the phone's session differs from the laptop's:\n%+v\n%+v", got, sent)
	}
	if q := got.Queue(); !reflect.DeepEqual(q, want) {
		t.Fatalf("queue changed:\n%+v\n%+v", q, want)
	}

	// And back: what the phone exports is what it imported.
	back, err := Export(onPhone, "Phone")
	if err != nil {
		t.Fatal(err)
	}
	laptop()
	if snap, err := Import(onLaptop, back); err != nil || !reflect.DeepEqual(&snap.State, sent) || snap.Device != "Phone" {
		t.Fatalf("back on the laptop: %+v, %v", snap, err)
	}
}

func TestSnapshotFromAnotherAccountIsRejected(t *testing.T) {
	laptop, _ := device(t)
	phone, phoneDir := device(t)

	laptop()
	a := listener(t, alice, alice)
	save(t, a, tracks(3), 1, 30000)
	data, err := Export(a, "Laptop")
	if err != nil {
		t.Fatal(err)
	}

	phone()
	b := listener(t, bob, bob)
	own := save(t, b, tracks(1), 0, 5000)
	if snap, err := Decode(b, data); snap != nil || !errors.Is(err, ErrOtherAccount) {
		t.Fatalf("Decode: %+v, %v", snap, err)
	}
	if snap, err := Import(b, data); snap != nil || !errors.Is(err, ErrOtherAccount) {
		t.Fatalf("Import: %+v, %v", snap, err)
	}
	if s := session.Load(b.owner); !reflect.DeepEqual(s, own) {
		t.Fatalf("B's session was touched: %+v", s)
	}
	if files, _ := os.ReadDir(phoneDir); len(files) != 1 {
		t.Fatalf("files on B's device: %v", files)
	}
	// A snapshot that names nobody is not a way around it.
	for _, change := range []func(*Snapshot){
		func(s *Snapshot) { s.Account = "" },
		func(s *Snapshot) { s.Profile = "" },
		func(s *Snapshot) { s.Account, s.Profile = "", "" },
		func(s *Snapshot) { s.Account = b.account }, // right account, A's profile digest
		func(s *Snapshot) { s.Profile = b.profile }, // right profile, A's account digest
	} {
		if snap, err := Import(b, forged(t, a, *own, change)); snap != nil || err == nil {
			t.Errorf("imported %+v", snap)
		}
	}
}

func TestSnapshotFromAnotherProfileIsRejected(t *testing.T) {
	use, _ := device(t)
	use()
	parent, kid := listener(t, alice, alice), listener(t, alice, aliceKid)
	// The same profile id reached through another account is another listener.
	stranger := listener(t, bob, aliceKid)

	save(t, parent, tracks(3), 1, 30000)
	fromParent, err := Export(parent, "")
	if err != nil {
		t.Fatal(err)
	}
	fromKid, err := Encode(kid, session.New(tracks(2), 0, 0), "", exportedAt)
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		to   Listener
		data []byte
		want error
	}{
		"parent to kid":      {kid, fromParent, ErrOtherProfile},
		"kid to parent":      {parent, fromKid, ErrOtherProfile},
		"parent to stranger": {stranger, fromParent, ErrOtherAccount},
		"kid to stranger":    {stranger, fromKid, ErrOtherAccount},
	} {
		if snap, err := Import(tc.to, tc.data); snap != nil || !errors.Is(err, tc.want) {
			t.Errorf("%s: %+v, %v, want %v", name, snap, err, tc.want)
		}
	}
	if session.Load(kid.owner) != nil || session.Load(stranger.owner) != nil {
		t.Fatal("a rejected snapshot was saved")
	}
	if s := session.Load(parent.owner); s == nil || len(s.Tracks) != 3 {
		t.Fatalf("the parent's session was touched: %+v", s)
	}
	// The kid's own snapshot, on the kid's next login, is taken.
	if snap, err := Import(listener(t, alice, aliceKid), fromKid); err != nil || len(snap.Tracks) != 2 {
		t.Fatalf("kid to kid: %+v, %v", snap, err)
	}
}

func TestNobodySendsOrTakesNothing(t *testing.T) {
	use, dir := device(t)
	use()
	me := listener(t, alice, alice)
	state := session.New(tracks(2), 0, 0)
	data, err := Encode(me, state, "", exportedAt)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range []Listener{{}, ListenerOf(nil), ListenerOf(deezer.New("x"))} {
		if l != (Listener{}) {
			t.Errorf("listener %+v, want nobody", l)
		}
		if _, err := Export(l, ""); !errors.Is(err, ErrNobody) {
			t.Errorf("Export: %v", err)
		}
		if _, err := Encode(l, state, "", exportedAt); !errors.Is(err, ErrNobody) {
			t.Errorf("Encode: %v", err)
		}
		if _, err := Decode(l, data); !errors.Is(err, ErrNobody) {
			t.Errorf("Decode: %v", err)
		}
		if _, err := Import(l, data); !errors.Is(err, ErrNobody) {
			t.Errorf("Import: %v", err)
		}
	}
	if files, _ := os.ReadDir(dir); len(files) != 0 {
		t.Errorf("files written: %v", files)
	}
}

func TestExportNeedsASavedSession(t *testing.T) {
	use, _ := device(t)
	use()
	me := listener(t, alice, alice)
	if _, err := Export(me, ""); !errors.Is(err, ErrNoSession) {
		t.Fatalf("Export: %v", err)
	}
	if _, err := Encode(me, nil, "", exportedAt); !errors.Is(err, ErrNoSession) {
		t.Fatalf("Encode(nil): %v", err)
	}
	if _, err := Encode(me, &session.State{Tracks: bridge.FromTracks(tracks(2)), Index: 2}, "", exportedAt); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Encode of a session without a current track: %v", err)
	}
}

func TestDamagedSnapshotIsRejected(t *testing.T) {
	use, _ := device(t)
	use()
	me := listener(t, alice, alice)
	good := *session.New(tracks(3), 1, 30000)
	valid := forged(t, me, good, nil)
	if _, err := Decode(me, valid); err != nil {
		t.Fatalf("the snapshot the cases start from: %v", err)
	}
	change := func(f func(*Snapshot)) []byte { return forged(t, me, good, f) }
	big := slices.Concat(valid, bytes.Repeat([]byte(" "), MaxBytes))

	for name, tc := range map[string]struct {
		data []byte
		want error
	}{
		"empty":             {nil, ErrInvalid},
		"cut short":         {valid[:len(valid)/2], ErrInvalid},
		"null":              {[]byte("null"), ErrInvalid},
		"an array":          {[]byte("[]"), ErrInvalid},
		"a saved session":   {[]byte(`{"tracks":[{"id":"1"}],"index":0,"positionMs":0}`), ErrInvalid},
		"trailing data":     {slices.Concat(valid, []byte("{}")), ErrInvalid},
		"version as text":   {bytes.Replace(valid, []byte(`"version":1`), []byte(`"version":"1"`), 1), ErrInvalid},
		"too large":         {big, ErrTooLarge},
		"no version":        {change(func(s *Snapshot) { s.Version = 0 }), ErrInvalid},
		"negative version":  {change(func(s *Snapshot) { s.Version = -1 }), ErrInvalid},
		"newer version":     {change(func(s *Snapshot) { s.Version = Version + 1 }), ErrVersion},
		"no account":        {change(func(s *Snapshot) { s.Account = "" }), ErrInvalid},
		"no profile":        {change(func(s *Snapshot) { s.Profile = "" }), ErrInvalid},
		"no tracks":         {change(func(s *Snapshot) { s.Tracks = nil }), ErrInvalid},
		"index before":      {change(func(s *Snapshot) { s.Index = -1 }), ErrInvalid},
		"index after":       {change(func(s *Snapshot) { s.Index = len(s.Tracks) }), ErrInvalid},
		"negative position": {change(func(s *Snapshot) { s.PositionMS = -1 }), ErrInvalid},
		"track without id": {change(func(s *Snapshot) {
			s.Tracks = append([]bridge.Track(nil), s.Tracks...)
			s.Tracks[2].ID = " "
		}), ErrInvalid},
		"negative duration": {change(func(s *Snapshot) {
			s.Tracks = append([]bridge.Track(nil), s.Tracks...)
			s.Tracks[0].DurationMS = -1
		}), ErrInvalid},
	} {
		if snap, err := Import(me, tc.data); snap != nil || !errors.Is(err, tc.want) {
			t.Errorf("%s: %+v, %v, want %v", name, snap, err, tc.want)
		}
		if s := session.Load(me.owner); s != nil {
			t.Fatalf("%s: saved %+v", name, s)
		}
	}
}

// A snapshot is written by another device: its queue gets the bounds of a queue
// saved here, whatever its size.
func TestImportBoundsTheQueue(t *testing.T) {
	use, _ := device(t)
	use()
	me := listener(t, alice, alice)
	all := tracks(5000)
	const index, position = 4000, 1500
	want := session.New(all, index, position)
	if len(want.Tracks) >= len(all) || want.PositionMS != 0 {
		t.Fatalf("session.New no longer bounds a queue: %d tracks, position %d", len(want.Tracks), want.PositionMS)
	}
	unbounded := session.State{Tracks: bridge.FromTracks(all), Index: index, PositionMS: position}

	snap, err := Import(me, forged(t, me, unbounded, nil))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(&snap.State, want) || snap.Current().ID != all[index].ID {
		t.Fatalf("imported %d tracks, current %s, position %d", len(snap.Tracks), snap.Current().ID, snap.PositionMS)
	}
	if got := session.Load(me.owner); !reflect.DeepEqual(got, want) {
		t.Fatalf("saved %d tracks", len(got.Tracks))
	}
	// Encode bounds the same way, so that a sender never makes more than a
	// receiver keeps.
	data, err := Encode(me, &unbounded, "", exportedAt)
	if err != nil {
		t.Fatal(err)
	}
	var sent Snapshot
	if err := json.Unmarshal(data, &sent); err != nil || !reflect.DeepEqual(&sent.State, want) {
		t.Fatalf("encoded %d tracks (%v)", len(sent.Tracks), err)
	}
	// A track that only carries an artist line still shows an artist.
	lean := session.State{Tracks: []bridge.Track{{ID: "9", Name: "N", ArtistLine: "Somebody", ArtistID: "4"}}}
	snap, err = Decode(me, forged(t, me, lean, nil))
	if err != nil {
		t.Fatal(err)
	}
	if q := snap.Queue(); len(q) != 1 || len(q[0].Artists) != 1 || q[0].Artists[0] != (deezer.Artist{ID: "4", Name: "Somebody"}) {
		t.Fatalf("queue %+v", q)
	}
}

func TestSnapshotDoesNotSpellOutTheListener(t *testing.T) {
	use, _ := device(t)
	use()
	parent, kid := listener(t, alice, alice), listener(t, alice, aliceKid)
	if parent.account != kid.account || parent.profile == kid.profile {
		t.Fatalf("digests parent=%+v kid=%+v", parent, kid)
	}
	if other := listener(t, bob, bob); other.account == parent.account || other.profile == parent.profile {
		t.Fatalf("two accounts share a digest: %+v", other)
	}
	for _, l := range []Listener{parent, kid} {
		data, err := Encode(l, session.New(tracks(3), 0, 0), "Laptop", exportedAt)
		if err != nil {
			t.Fatal(err)
		}
		// Neither the ids nor the name of the local session file travel.
		key := l.owner.Key()
		for _, secret := range []string{alice, aliceKid, key, key[:strings.LastIndexByte(key, '-')]} {
			if bytes.Contains(data, []byte(secret)) {
				t.Errorf("the snapshot contains %q:\n%s", secret, data)
			}
		}
	}
}

func TestDeviceLabelIsMadeSafeToShow(t *testing.T) {
	use, _ := device(t)
	use()
	me := listener(t, alice, alice)
	state := *session.New(tracks(1), 0, 0)
	raw := "  Living\x1b[31m room\r\n\t" + strings.Repeat("é", 100)

	data, err := Encode(me, &state, raw, exportedAt)
	if err != nil {
		t.Fatal(err)
	}
	sent, err := Decode(me, data)
	if err != nil {
		t.Fatal(err)
	}
	// A device that does not clean its label is cleaned on arrival.
	received, err := Decode(me, forged(t, me, state, func(s *Snapshot) { s.Device = raw }))
	if err != nil {
		t.Fatal(err)
	}
	for _, got := range []string{sent.Device, received.Device} {
		if !strings.HasPrefix(got, "Living[31m room") || len([]rune(got)) != maxDevice {
			t.Errorf("label %q", got)
		}
		if strings.IndexFunc(got, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
			t.Errorf("label %q has unprintable characters", got)
		}
	}
	if snap, err := Decode(me, forged(t, me, state, nil)); err != nil || snap.Device != "" {
		t.Errorf("no label: %q, %v", snap.Device, err)
	}
}

// Artwork URLs come from the other device and go to an image loader, so one that
// points into the local network is dropped. The track itself is kept.
func TestImportDropsLocalArtwork(t *testing.T) {
	use, _ := device(t)
	use()
	l := ListenerOf(login(t, alice, alice))
	const cover = "https://cdn.example/cover.jpg"
	s := session.New([]deezer.Track{
		{ID: "1", ArtworkURL: "http://cdn.example/cover.jpg"},
		{ID: "2", ArtworkURL: cover},
		{ID: "3", ArtworkURL: "https://192.168.1.1/reboot"},
	}, 1, 0)
	data, err := json.Marshal(Snapshot{Version: Version, Account: l.account, Profile: l.profile, State: *s})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Import(l, data); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, tr := range session.Load(l.owner).Tracks {
		got = append(got, tr.ID+" "+tr.ArtworkURL)
	}
	if want := []string{"1 ", "2 " + cover, "3 "}; !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}
