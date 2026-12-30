package offline

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/mediacache"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type fixture struct {
	*Worker
	dir    string
	ids    []string
	bodies map[string]string
	reads  []string
	probes []string
	active bool
}

var source = Source{Kind: "playlist", ID: "51", Title: "Road", Cover: "art"}

func setup(t *testing.T, budget int64, ids ...string) *fixture {
	t.Helper()
	dir := t.TempDir()
	c, err := mediacache.New(dir, budget)
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{Worker: &Worker{cache: c, listener: "a", profile: "22"}, dir: dir, ids: ids, active: true, bodies: map[string]string{"1": "abc", "2": "defg", "3": "hijkl"}}
	f.current = func() bool { return f.active }
	f.rows = func(_ context.Context, kind, id string) ([]deezer.Track, error) {
		var rows []deezer.Track
		for _, id := range f.ids {
			rows = append(rows, deezer.Track{ID: id, Name: "track" + id, ArtworkURL: "art" + id, DurationMS: 32000, Artists: []deezer.Artist{{Name: "singer"}}})
		}
		return rows, nil
	}
	f.resolve = func(ctx context.Context, id string) (*deezer.StreamPlan, error) {
		p := &deezer.StreamPlan{TrackID: id, CDNURL: "https://cdn.invalid/" + id, Format: "MP3_320", Encrypted: true}
		switch id {
		case "6":
			p.TrackID = "2"
		case "7":
			p.Preview = true
		case "8":
			return nil, deezer.ErrUnavailable
		case "9":
			p.Encrypted = false
		}
		return p, nil
	}
	f.http = &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
		id := strings.TrimPrefix(req.URL.Path, "/")
		body, ok := f.bodies[id]
		if !ok || req.Host != "cdn.invalid" || req.Method != "GET" || req.Header.Get("Accept-Encoding") != "identity" {
			t.Fatalf("unexpected synthetic request: %v", req.URL.Path)
		}
		h := make(http.Header)
		code := 200
		if req.Header.Get("Range") == "bytes=0-0" {
			f.probes = append(f.probes, id)
			h.Set("Content-Range", fmt.Sprintf("bytes 0-0/%d", len(body)))
			code = 206
			body = body[:1]
		} else {
			f.reads = append(f.reads, id)
		}
		return &http.Response{StatusCode: code, Header: h, ContentLength: int64(len(body)), Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	return f
}

func (f *fixture) prepare(t *testing.T) *Plan {
	t.Helper()
	p, err := f.Prepare(t.Context(), source, nil)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestOfflineQuoteRefreshAndRestart(t *testing.T) {
	f := setup(t, 7, "1", "2", "1", "6", "7", "8", "9")
	p := f.prepare(t)
	e := p.Estimate()
	if e.Rows != 7 || e.Missing != 2 || e.Required != 7 || e.Available != 7 || !slices.Equal(e.Skipped, []string{"6", "7", "8", "9"}) || !slices.Equal(f.probes, []string{"1", "2"}) || len(f.cache.Collections("a")) != 0 || len(f.reads) > 0 {
		t.Fatal(e, f.probes)
	}
	var last Progress
	if err := p.Run(t.Context(), func(v Progress) { last = v }); err != nil {
		t.Fatal(err)
	}
	if last.Phase != "complete" || last.Completed != 2 || last.Downloaded != 7 || last.Skipped != 4 || len(f.reads) != 2 {
		t.Fatal(last, f.reads)
	}
	if err := p.Run(t.Context(), nil); !errors.Is(err, mediacache.ErrCollectionChanged) {
		t.Fatalf("replayed: %v", err)
	}
	f.cache, _ = mediacache.New(f.dir, 7)
	lists := f.cache.Collections("a")
	if len(lists) != 1 || len(lists[0].Tracks) != 7 || len(f.cache.Collections("b")) != 0 {
		t.Fatal(lists)
	}
	track, ok := deezer.OfflineTrack("1", f.cache)
	if !ok || track.Name != "track1" || track.ArtistLine() != "singer" || track.DurationMS != 32000 {
		t.Fatal(track)
	}
	rows := lists[0].Tracks
	if rows[0].Bytes != 3 || rows[2] != rows[0] || rows[1].Bytes != 4 || rows[3].Bytes != 0 || rows[0].Artist != "singer" || rows[0].Cover != "art1" {
		t.Fatal(rows)
	}
	if _, ok := deezer.OfflinePlan("6", f.cache); ok {
		t.Fatal("substitute playable under original id")
	}
	f.ids = []string{"3", "3", "2"}
	p = f.prepare(t)
	if p.Estimate().Cached != 1 || p.Estimate().Required != 5 || p.Estimate().Available != 3 {
		t.Fatal(p.Estimate())
	}
	if err := p.Run(t.Context(), nil); !errors.Is(err, mediacache.ErrFull) {
		t.Fatal(err)
	}
	if f.cache.Collections("a")[0].Tracks[0].ID != "1" {
		t.Fatal("over-budget sync erased old snapshot")
	}
	f.cache.SetMax(9)
	p = f.prepare(t)
	if err := p.Run(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	rows = f.cache.Collections("a")[0].Tracks
	if len(rows) != 3 || rows[0].ID != "3" || rows[1] != rows[0] || rows[2].ID != "2" || !slices.Equal(f.reads, []string{"1", "2", "3"}) {
		t.Fatal(rows, f.reads)
	}
	if err := f.cache.ForgetCollection("a", "playlist", "51"); err != nil {
		t.Fatal(err)
	}
	f.cache.SetMax(0)
	if _, n := f.cache.Stats(); n != 0 {
		t.Fatal("collection left direct pins", n)
	}
}

func TestOfflineCancelAndRepair(t *testing.T) {
	f := setup(t, 40, "1", "2", "1")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	p := f.prepare(t)
	err := p.Run(ctx, func(v Progress) {
		if v.TrackID == "2" && v.InFlight > 0 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	rows := f.cache.Collections("a")[0].Tracks
	if rows[0].Bytes != 3 || rows[1].Bytes != 0 || rows[2].Bytes != 3 {
		t.Fatal(rows)
	}
	f.cache, _ = mediacache.New(f.dir, 40)
	p = f.prepare(t)
	if p.Estimate().Required != 4 || p.Estimate().CachedBytes != 3 {
		t.Fatal(p.Estimate())
	}
	if err = p.Run(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.reads, []string{"1", "2", "2"}) {
		t.Fatal(f.reads)
	}
	f.ids = nil
	if err = f.prepare(t).Run(t.Context(), nil); err != nil || len(f.cache.Collections("a")[0].Tracks) != 0 {
		t.Fatal(err)
	}
}

func TestOfflineClearAndListenerFence(t *testing.T) {
	for _, when := range []string{"estimate", "approve", "read", "logout", "forget", "swap"} {
		t.Run(when, func(t *testing.T) {
			f := setup(t, 12, "1", "2")
			clear := func() {
				if err := f.cache.Clear(); err != nil {
					t.Fatal(err)
				}
			}
			p, err := f.Prepare(t.Context(), source, func(Progress) {
				if when == "estimate" {
					clear()
				}
			})
			if err == nil {
				if when == "approve" {
					clear()
				}
				if when == "logout" {
					f.active = false
				}
				if when == "swap" {
					f.cache.SetOnCommit(func(string) { clear() })
				}
				err = p.Run(t.Context(), func(v Progress) {
					if v.InFlight > 0 {
						switch when {
						case "read":
							clear()
						case "forget":
							if err := f.cache.ForgetCollection("a", "playlist", "51"); err != nil {
								t.Fatal(err)
							}
						}
					}
				})
			}
			if !errors.Is(err, ErrChanged) && !errors.Is(err, mediacache.ErrCollectionChanged) {
				t.Fatal(err)
			}
			if len(f.cache.Collections("a")) != 0 || len(f.cache.Collections("b")) != 0 {
				t.Fatal("stale list")
			}
			if _, size := f.cache.Stats(); size != 0 {
				t.Fatal("late write", size)
			}
		})
	}
}

func TestOfflineStrictTransfer(t *testing.T) {
	for _, test := range []string{"partial", "short", "extra", "unknown", "timeout", "oversize", "budget", "profile", "unavailable"} {
		t.Run(test, func(t *testing.T) {
			f := setup(t, 16, "1")
			p := f.prepare(t)
			switch test {
			case "budget":
				f.cache.SetMax(2)
			case "unavailable":
				f.resolve = func(context.Context, string) (*deezer.StreamPlan, error) {
					return &deezer.StreamPlan{TrackID: "9", Encrypted: true, CDNURL: "https://cdn.invalid/1", Format: "FLAC"}, nil
				}
			default:
				f.http.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
					status := 200
					body := "abc"
					n := int64(-1)
					switch test {
					case "partial":
						status = 206
					case "short":
						body = "ab"
					case "extra":
						body = "abcd"
					case "unknown":
						body = ""
					case "timeout":
						return nil, errors.New("synthetic transport issue")
					case "oversize":
						n = 7
					case "profile":
						f.active = false
					}
					return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), ContentLength: n}, nil
				})
			}
			if err := p.Run(t.Context(), nil); err == nil {
				t.Fatal("unexpected success")
			}
			if _, bytes := f.cache.Stats(); bytes != 0 {
				t.Fatal(bytes)
			}
			if test == "budget" && len(f.cache.Collections("a")) > 0 {
				t.Fatal("budget changed before approval")
			}
		})
	}
}

func TestOfflineRepairAfterMissingBody(t *testing.T) {
	f := setup(t, 16, "1")
	if err := f.prepare(t).Run(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	paths, err := os.ReadDir(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range paths {
		if !strings.HasPrefix(file.Name(), "index") {
			if err := os.Remove(filepath.Join(f.dir, file.Name())); err != nil {
				t.Fatal(err)
			}
		}
	}
	p := f.prepare(t)
	if p.Estimate().Required != 3 {
		t.Fatal(p.Estimate())
	}
	if err = p.Run(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if f.cache.Collections("a")[0].Tracks[0].Bytes != 3 {
		t.Fatal("repair missed")
	}
}

func TestOfflineListenerGeneration(t *testing.T) {
	f := setup(t, 12, "1")
	c := deezer.New("synthetic")
	active := true
	// Fake every request, including login. No endpoint or account is contacted.
	c.SetTransport(roundTrip(func(req *http.Request) (*http.Response, error) {
		data := `{"error":{},"results":{"checkForm":"test","USER":{"USER_ID":"22","OPTIONS":{"license_token":"fake"}}}}`
		if req.URL.Query().Get("method") == "favorite_song.getList" {
			raw, err := io.ReadAll(req.Body)
			if err != nil || !strings.Contains(string(raw), `"user_id":"22"`) {
				t.Fatal("unexpected liked listener")
			}
			data = `{"error":[],"results":{"data":[],"total":"0"}}`
		} else if req.URL.Query().Get("method") != "deezer.getUserData" {
			t.Fatal("unexpected method")
		}
		h := make(http.Header)
		h.Set("Set-Cookie", "sid=1; Path=/")
		return &http.Response{StatusCode: 200, Header: h, Body: io.NopCloser(strings.NewReader(data))}, nil
	}))
	if _, err := New(c, f.cache, "never", func() bool { return true }); !errors.Is(err, ErrChanged) {
		t.Fatal("anonymous quote")
	}
	if err := c.Login(); err != nil {
		t.Fatal(err)
	}
	if _, err := New(c, f.cache, "previous", func() bool { return true }); !errors.Is(err, ErrChanged) {
		t.Fatal("stale selection was rebound")
	}
	w, err := New(c, f.cache, session.OwnerOf(c).Key(), func() bool { return active })
	if err != nil {
		t.Fatal(err)
	}
	src := Source{Kind: "liked", ID: "999"}
	p, err := w.Prepare(t.Context(), src, nil)
	if err != nil || p.list.ID != "22" || p.list.Listener == "" || p.list.Listener == "22" {
		t.Fatal("wrong listener", err)
	}
	active = false
	if err = p.Run(t.Context(), nil); !errors.Is(err, ErrChanged) {
		t.Fatal("login replaced", err)
	}
	active = true
	c.SetQuality((c.Quality() + 1) % 3)
	if err = p.Run(t.Context(), nil); !errors.Is(err, ErrChanged) {
		t.Fatal("quality changed", err)
	}
	if len(f.cache.Collections(w.listener)) != 0 {
		t.Fatal("published expired quote")
	}
}

func TestOfflineEstimateUnknownAndApproval(t *testing.T) {
	f := setup(t, 8, "1", "2")

	p, err := f.Prepare(t.Context(), source, func(v Progress) {
		if v.Downloaded != 0 || v.Estimated < 3 {
			t.Fatal("an estimate is not a transfer", v)
		}
	})
	if err != nil {
		t.Fatal(err)
	}

	f.http.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Range": {"bytes 0-0/5"}}, ContentLength: 1, Body: io.NopCloser(strings.NewReader("a"))}, nil
	})
	if _, err = f.Prepare(t.Context(), source, nil); !errors.Is(err, ErrSize) {
		t.Fatal(err)
	}
	if err = f.cache.FillPinned("3.MP3_320", strings.NewReader("xyz")); err != nil {
		t.Fatal(err)
	}
	if err = p.Run(t.Context(), nil); !errors.Is(err, mediacache.ErrFull) {
		t.Fatal("direct download consumed budget", err)
	}
	if len(f.cache.Collections("a")) != 0 {
		t.Fatal("quote not rechecked")
	}
}

func TestOfflineDisabledCacheInvalidatesPlan(t *testing.T) {
	f := setup(t, 7, "1")
	var live mediacache.Live
	c, err := live.Apply(t.TempDir(), 7, nil)
	if err != nil {
		t.Fatal(err)
	}
	f.cache = c
	p := f.prepare(t)
	if _, err = live.Apply(f.dir, 0, nil); err != nil {
		t.Fatal(err)
	}
	if err = p.Run(t.Context(), nil); !errors.Is(err, mediacache.ErrCollectionChanged) {
		t.Fatal(err)
	}
}

func TestOfflineResolveAndPriceStopAtListenerChange(t *testing.T) {
	for _, step := range []string{"before", "resolve", "estimate", "transfer", "refresh"} {
		t.Run(step, func(t *testing.T) {
			f := setup(t, 8, "1", "2")
			old := f.resolve
			f.resolve = func(ctx context.Context, id string) (*deezer.StreamPlan, error) {
				if !f.active {
					t.Fatal("resolved using a new listener")
				}
				if step == "resolve" {
					f.active = false
				}
				return old(ctx, id)
			}
			if step == "before" {
				f.active = false
			}
			p, err := f.Prepare(t.Context(), source, func(Progress) {
				if step == "estimate" {
					f.active = false
				}
			})
			if err == nil {
				err = p.Run(t.Context(), func(v Progress) {
					if step == "transfer" && v.InFlight > 0 || step == "refresh" && v.Completed == 1 {
						f.active = false
					}
				})
			}
			if !errors.Is(err, ErrChanged) {
				t.Fatal(err)
			}
			if step != "refresh" {
				if _, n := f.cache.Stats(); n != 0 {
					t.Fatal("body leaked", n)
				}
			}
		})
	}
}

type lateEOF struct{ change func() }

func (r lateEOF) Read([]byte) (int, error) { r.change(); return 0, io.EOF }

func TestOfflineLateEOFAtProfileSwitch(t *testing.T) {
	f := setup(t, 13, "1")
	p := f.prepare(t)
	f.http.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
		content := io.MultiReader(strings.NewReader("abc"), lateEOF{func() { f.active = false }})
		return &http.Response{StatusCode: 200, ContentLength: -1, Body: io.NopCloser(content)}, nil
	})
	if err := p.Run(t.Context(), nil); !errors.Is(err, ErrChanged) {
		t.Fatal(err)
	}
	if _, bytes := f.cache.Stats(); bytes != 0 {
		t.Fatal("published track after profile switch", bytes)
	}
}
