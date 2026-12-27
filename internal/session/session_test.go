package session

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
)

func tempConfig(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "opendeezer")
	config.SetBaseDir(dir)
	t.Cleanup(func() { config.SetBaseDir("") })
	return dir
}

func tracks(n int) []deezer.Track {
	out := make([]deezer.Track, n)
	for i := range out {
		id := strconv.Itoa(i + 1)
		out[i] = deezer.Track{ID: id, Name: "Song " + id, DurationMS: 200000, AlbumName: "Al",
			ArtworkURL: "https://x/c.jpg", Artists: []deezer.Artist{{ID: "7", Name: "A"}, {ID: "8", Name: "B"}}}
	}
	return out
}

func TestRoundTrip(t *testing.T) {
	dir := tempConfig(t)
	o := owner("1", "1")
	want := tracks(3)
	if err := Save(o, New(want, 1, 61000)); err != nil {
		t.Fatal(err)
	}
	s := Load(o)
	if s == nil || s.Index != 1 || s.PositionMS != 61000 || s.Current().ID != "2" {
		t.Fatalf("loaded %+v", s)
	}
	if got := s.Queue(); !reflect.DeepEqual(got, want) {
		t.Fatalf("queue changed:\n%+v\n%+v", got, want)
	}
	if runtime.GOOS != "windows" {
		for path, mode := range map[string]os.FileMode{dir: 0o700, o.path(): 0o600} {
			if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != mode {
				t.Errorf("%s: %v %v, want %v", path, fi.Mode().Perm(), err, mode)
			}
		}
	}
	// Quitting without having played keeps it; Clear drops it.
	if err := Save(o, New(nil, -1, 0)); err != nil || Load(o) == nil {
		t.Fatalf("an empty queue erased the session (%v)", err)
	}
	if err := Clear(o); err != nil || Load(o) != nil || Clear(o) != nil {
		t.Fatal("Clear failed")
	}
}

// Two people share a computer. After the upgrade B signs in first: A's old
// resume.json must neither show up for B nor disappear.
func TestUpgradeDoesNotShowOneListenersMusicToAnother(t *testing.T) {
	dir := tempConfig(t)
	if err := config.WriteFile("resume.json", `{"id":"99","name":"A's song","positionMs":60000}`); err != nil {
		t.Fatal(err)
	}
	a, b := owner("100", "100"), owner("200", "200")
	if s := Load(b); s != nil {
		t.Fatalf("B sees %+v", s)
	}
	if err := Save(b, New(tracks(1), 0, 5000)); err != nil {
		t.Fatal(err)
	}
	if s := Load(a); s != nil {
		t.Fatalf("A sees B's session: %+v", s)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "resume.json")); err != nil || !strings.Contains(string(got), "A's song") {
		t.Fatalf("resume.json was touched: %q %v", got, err)
	}
}

func TestProfilesOfOneAccountAreSeparate(t *testing.T) {
	tempConfig(t)
	parent, kid := owner("100", "100"), owner("100", "101")
	if err := Save(parent, New(tracks(2), 0, 0)); err != nil {
		t.Fatal(err)
	}
	if Load(kid) != nil {
		t.Fatal("the kid profile sees the parent's session")
	}
	// The same person reached through another account's login is another listener.
	if owner("300", "101") == kid {
		t.Fatal("the root account must be part of the owner")
	}
	if strings.Contains(parent.file, "100-100") || !strings.HasSuffix(parent.file, "-100.json") {
		t.Fatalf("file name %q", parent.file)
	}
	if parent.Key() == "" || parent.Key() == kid.Key() || (Owner{}).Key() != "" {
		t.Fatalf("keys parent=%q kid=%q", parent.Key(), kid.Key())
	}
}

func TestNobodyHasNoSession(t *testing.T) {
	dir := tempConfig(t)
	for _, o := range []Owner{{}, owner("", "1"), owner("1", ""), owner("0", "0"), owner("1", "../x"), OwnerOf(nil), OwnerOf(deezer.New("x"))} {
		if o != (Owner{}) {
			t.Errorf("owner %+v, want nobody", o)
		}
		if err := Save(o, New(tracks(1), 0, 0)); err != nil || Load(o) != nil {
			t.Errorf("saved for nobody (%v)", err)
		}
	}
	if files, _ := os.ReadDir(dir); len(files) != 0 {
		t.Errorf("files written: %v", files)
	}
}

func TestDamagedFileIsNoSession(t *testing.T) {
	tempConfig(t)
	o := owner("1", "1")
	for _, content := range []string{"", "{", "null", `{"tracks":[],"index":0}`, `{"tracks":[{"id":"1"}],"index":1}`,
		`{"tracks":[{"id":"1"}],"index":-1}`, `{"tracks":[{"id":""}],"index":0}`, `{"tracks":[{"id":"1"}],"positionMs":-5}`} {
		if err := config.WriteFile(o.file, content); err != nil {
			t.Fatal(err)
		}
		if s := Load(o); s != nil {
			t.Errorf("%q loaded as %+v", content, s)
		}
	}
}

func TestNewKeepsTheWindowAroundTheCurrentTrack(t *testing.T) {
	all := tracks(maxTracks * 3)
	for _, i := range []int{0, 10, maxTracks, len(all) - 1} {
		s := New(all, i, 0)
		if len(s.Tracks) != maxTracks || s.Current().ID != all[i].ID {
			t.Errorf("index %d: %d tracks, current %s want %s", i, len(s.Tracks), s.Current().ID, all[i].ID)
		}
	}
	if s := New(all[:2], 0, minPositionMS-1); s.PositionMS != 0 {
		t.Errorf("position %d, want a fresh start", s.PositionMS)
	}
}

func TestSnapshot(t *testing.T) {
	q := tracks(3)
	other := deezer.Track{ID: "50"}
	for name, tc := range map[string]struct {
		queue   []deezer.Track
		index   int
		current deezer.Track
		episode bool
		wantID  string // "" = nothing to save
		wantLen int
		wantPos int64
	}{
		"queue":             {q, 1, q[1], false, "2", 3, 9000},
		"nothing played":    {nil, -1, deezer.Track{}, false, "", 0, 0},
		"queue not begun":   {q, 0, deezer.Track{}, false, "", 0, 0},
		"outside the queue": {q, 1, other, false, "50", 1, 9000},
		"no queue":          {nil, -1, other, false, "50", 1, 9000},
		"episode":           {q, 1, other, true, "", 0, 0},
	} {
		s := Snapshot(tc.queue, tc.index, tc.current, tc.episode, 9000)
		if s == nil {
			if tc.wantID != "" {
				t.Errorf("%s: nothing saved", name)
			}
			continue
		}
		if s.Current().ID != tc.wantID || len(s.Tracks) != tc.wantLen || s.PositionMS != tc.wantPos {
			t.Errorf("%s: %+v", name, s)
		}
	}
}
