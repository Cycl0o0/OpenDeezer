package mediacache

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

// The temporary writer has consumed the last bytes, but has not swapped
// the body into the index yet. The cache and worker are on opposite sides
// of that boundary, so an earlier cancellation check isn't sufficient.
type atEOF struct {
	body io.Reader
	done func()
}

func (r atEOF) Read(b []byte) (int, error) {
	n, err := r.body.Read(b)
	if err == io.EOF {
		r.done()
	}
	return n, err
}

func TestCollectionCommitFence(t *testing.T) {
	for _, action := range []string{"clear", "cancel", "forget", "replace", "disable", "competing stream"} {
		t.Run(action, func(t *testing.T) {
			dir := t.TempDir()
			var live Live
			c, err := live.Apply(dir, 20, nil)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			list := snapshot("a", "12", "1")
			if _, err = c.StartCollection(ctx, list, c.CollectionVersion(), map[string]int64{"1": 3}); err != nil {
				t.Fatal(err)
			}
			version := c.CollectionVersion()
			meta := StreamMeta{Encrypted: true, Format: "MP3_320"}
			want := ErrCollectionChanged
			r := atEOF{strings.NewReader("abc"), func() {
				switch action {
				case "clear":
					err = c.Clear()
				case "forget":
					err = c.ForgetCollection("a", "playlist", "12")
				case "cancel":
					cancel()
					want = context.Canceled
				case "replace":
					err = c.SaveCollection(snapshot("a", "12", "2"))
				case "disable":
					_, err = live.Apply(dir, 0, nil)
				case "competing stream":
					err = c.Fill("1.FLAC", strings.NewReader("other"))
					if err == nil {
						err = c.PutMeta("1.FLAC", StreamMeta{Encrypted: true, Format: "FLAC"})
					}
				}
				if err != nil {
					t.Fatal(err)
				}
			}}
			if got := c.FillCollection(ctx, version, "1", meta, r); !errors.Is(got, want) {
				t.Fatal(got)
			}
			if rc, _, ok := c.Get("1.MP3_320"); ok {
				rc.Close()
				t.Fatal("late commit")
			}
			if action == "competing stream" && c.Collections("a")[0].Tracks[0].Bytes != 5 {
				t.Fatal("lost the concurrent track")
			}
		})
	}
}

func TestCollectionQuoteRejectsNewlyMissingTrack(t *testing.T) {
	c, err := New(t.TempDir(), 24)
	if err != nil {
		t.Fatal(err)
	}
	if err = c.SaveCollection(snapshot("a", "12", "1")); err != nil {
		t.Fatal(err)
	}
	if err = c.Fill("2.FLAC", strings.NewReader("music")); err != nil {
		t.Fatal(err)
	}
	if err = c.PutMeta("2.FLAC", StreamMeta{Encrypted: true, Format: "FLAC"}); err != nil {
		t.Fatal(err)
	}
	version := c.CollectionVersion()
	list := snapshot("a", "12", "2")
	plan, err := c.PlanCollection(list)
	if err != nil || len(plan.Missing) != 0 {
		t.Fatal(plan, err)
	}
	if !c.RemoveTrack("2") {
		t.Fatal("fixture not removed")
	}
	if _, err = c.StartCollection(t.Context(), list, version, map[string]int64{}); !errors.Is(err, ErrCollectionChanged) {
		t.Fatal(err)
	}
	if c.Collections("a")[0].Tracks[0].ID != "1" {
		t.Fatal("released old membership")
	}
}

func TestCollectionHeldBeforeCommitHook(t *testing.T) {
	c, err := New(t.TempDir(), 3)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SaveCollection(snapshot("a", "12", "1")); err != nil {
		t.Fatal(err)
	}
	c.SetOnCommit(func(key string) {
		if key != "1.FLAC" {
			return
		}
		if err := c.Fill("2.FLAC", strings.NewReader("xyz")); !errors.Is(err, ErrFull) {
			t.Errorf("stream competing with committed download: %v", err)
		}
	})
	meta := StreamMeta{Encrypted: true, Format: "FLAC"}
	if err := c.FillCollection(t.Context(), c.CollectionVersion(), "1", meta, strings.NewReader("abc")); err != nil {
		t.Fatal(err)
	}
	if c.Collections("a")[0].Tracks[0].Bytes != 3 {
		t.Fatal("download lost its reservation")
	}
}
