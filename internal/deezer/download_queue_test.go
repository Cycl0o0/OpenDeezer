package deezer

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func queueFixture(t *testing.T) (*Client, *DownloadQueue) {
	t.Helper()
	c := New("dummy")
	loggedInPremium(c)
	c.rootID, c.userID = "123", "123"
	c.http.Transport = rtFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/album/7/tracks" {
			return nil, errors.New("unexpected request")
		}
		return jsonResponse([]byte(`{"data":[{"id":42,"title":"First"},{"id":42,"title":"Again"},{"id":43,"title":"Third"}]}`)), nil
	})
	q := c.Downloads()
	t.Cleanup(q.Close)
	return c, q
}

func waitExport(t *testing.T, q *DownloadQueue, id uint64, ready func(DownloadJob) bool) DownloadJob {
	t.Helper()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for {
		jobs, changed := q.Snapshot()
		for _, j := range jobs {
			if j.ID == id && ready(j) {
				return j
			}
		}
		select {
		case <-timer.C:
			t.Fatalf("timed out: %+v", jobs)
		case <-changed:
		}
	}
}

func settledExport(j DownloadJob) bool { return j.State != "running" && j.State != "queued" }

func TestDownloadQueueRetryOriginalPositions(t *testing.T) {
	c, q := queueFixture(t)
	quality := QualityNormal
	var attempts []string
	var reports []DownloadProgress
	opts := DownloadOptions{Concurrency: 1, Quality: &quality,
		Progress:     func(p DownloadProgress) { reports = append(reports, p) },
		planResolver: func(id string) (*StreamPlan, error) { return &StreamPlan{Format: "MP3_128"}, nil },
		trackSaver: func(_ context.Context, tr Track, dir string, _ *StreamPlan, _ ArtworkFetcher) (string, error) {
			attempts = append(attempts, tr.Name)
			if len(attempts) == 2 {
				return "", ErrPreviewOnly
			}
			return filepath.Join(dir, tr.Name), nil
		},
	}
	id, err := q.Enqueue(t.Context(), "album", "7", t.TempDir(), opts)
	if err != nil {
		t.Fatal(err)
	}
	quality = QualityHigh
	j := waitExport(t, q, id, settledExport)
	if j.State != "failed" || j.Quality != QualityNormal || len(j.Rows) != 3 || !errors.Is(j.Rows[1].Err, ErrPreviewOnly) || j.Rows[0].Path == "" {
		t.Fatal(j)
	}
	j.Rows[0].State = "failed"
	c.http.Transport = rtFunc(func(*http.Request) (*http.Response, error) { return nil, errors.New("listing changed") })
	if err := q.Retry(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	j = waitExport(t, q, id, settledExport)
	if j.State != "completed" || j.Rows[1].Err != nil || !reflect.DeepEqual(attempts, []string{"First", "Again", "Third", "Again"}) {
		t.Fatal(j, attempts)
	}
	if len(reports) != 4 || reports[3].Index != 2 || reports[3].Total != 3 || reports[3].Title != "Again" {
		t.Fatalf("retry progress lost the original row: %+v", reports)
	}
	if q.Retry(t.Context(), id) == nil || !q.Remove(id) || q.Remove(id) {
		t.Fatal("invalid history operation")
	}
}

func TestDownloadQueueCancelAndSwitch(t *testing.T) {
	c, q := queueFixture(t)
	dir := t.TempDir()
	started := make(chan struct{})
	opts := DownloadOptions{Concurrency: 1,
		planResolver: func(id string) (*StreamPlan, error) { return &StreamPlan{}, nil },
		trackSaver: func(ctx context.Context, tr Track, dir string, _ *StreamPlan, _ ArtworkFetcher) (string, error) {
			if tr.Name == "First" {
				return "saved", nil
			}
			close(started)
			<-ctx.Done()
			return "", ctx.Err()
		},
	}
	enqueue := func(ctx context.Context) uint64 {
		id, err := q.Enqueue(ctx, "album", "7", dir, opts)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	id := enqueue(t.Context())
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("no worker")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	waiting := enqueue(ctx)
	other := enqueue(t.Context())
	if q.Remove(id) || q.Retry(t.Context(), id) == nil || !q.Cancel(other) {
		t.Fatal("unexpected admission")
	}
	cancel()
	for _, n := range []uint64{waiting, other} {
		if j := waitExport(t, q, n, settledExport); j.State != "canceled" || len(j.Rows) != 0 {
			t.Fatal(j)
		}
	}
	if !q.Cancel(id) {
		t.Fatal("running cancel")
	}
	j := waitExport(t, q, id, settledExport)
	if j.State != "canceled" || j.Rows[0].State != "completed" || j.Rows[1].State != "canceled" || j.Rows[2].State != "canceled" {
		t.Fatal(j)
	}
	_, changed := q.Snapshot()
	c.beginListenerChange()
	defer c.endListenerChange()
	select {
	case <-changed:
	default:
		t.Fatal("no retirement event")
	}
	if jobs, ch := q.Snapshot(); len(jobs) != 0 || ch != nil || q.Retry(t.Context(), id) == nil {
		t.Fatal("retained history")
	}
	if _, err := c.Downloads().Enqueue(t.Context(), "album", "7", dir, opts); err == nil {
		t.Fatal("accepted during switch")
	}
}

func TestDownloadQueueBytesAndCleanup(t *testing.T) {
	_, q := queueFixture(t)
	dir := t.TempDir()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "40000")
		_, _ = io.WriteString(w, "synthetic")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	defer q.Close()
	opts := DownloadOptions{Concurrency: 1, planResolver: func(id string) (*StreamPlan, error) {
		return &StreamPlan{CDNURL: server.URL, TrackID: id, Format: "MP3_128"}, nil
	}}
	id, err := q.Enqueue(t.Context(), "album", "7", dir, opts)
	if err != nil {
		t.Fatal(err)
	}
	j := waitExport(t, q, id, func(j DownloadJob) bool { return len(j.Rows) > 0 && j.Rows[0].Bytes > 0 })
	if j.Rows[0].Bytes != 9 || j.Rows[0].Total != 40000 || j.Rows[0].State != "running" || !q.Cancel(id) {
		t.Fatal(j)
	}
	if j := waitExport(t, q, id, settledExport); j.State != "canceled" {
		t.Fatal(j)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatal(files, err)
	}
}

func TestDownloadQueueRetireActiveHandle(t *testing.T) {
	c, q := queueFixture(t)
	started, stopped := make(chan struct{}), make(chan struct{})
	opts := DownloadOptions{Concurrency: 1, planResolver: func(string) (*StreamPlan, error) { return &StreamPlan{}, nil },
		trackSaver: func(ctx context.Context, _ Track, _ string, _ *StreamPlan, _ ArtworkFetcher) (string, error) {
			close(started)
			<-ctx.Done()
			close(stopped)
			return "", ctx.Err()
		}}
	id, err := q.Enqueue(t.Context(), "album", "7", t.TempDir(), opts)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("no worker")
	}
	c.beginListenerChange()
	c.endListenerChange()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("no cancellation")
	}
	fresh := c.Downloads()
	defer fresh.Close()
	newID, err := fresh.Enqueue(t.Context(), "album", "7", t.TempDir(), DownloadOptions{planResolver: func(string) (*StreamPlan, error) { return nil, ErrPreviewOnly }})
	if err != nil || newID == id || fresh.Cancel(id) || q.Cancel(id) {
		t.Fatal(id, newID, err)
	}
	if j := waitExport(t, fresh, newID, settledExport); j.State != "failed" {
		t.Fatal(j)
	}
}

func TestDownloadQueueCancelDuringTagging(t *testing.T) {
	f := fakeCatalog{songs: map[string]string{"42": `{"SNG_ID":"42","SNG_TITLE":"Song","ALB_PICTURE":"synthetic"}`}}
	c := f.client(t)
	c.rootID, c.userID = "1", "1"
	q := c.Downloads()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "synthetic") }))
	defer server.Close()
	defer q.Close()
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	opts := DownloadOptions{
		planResolver: func(id string) (*StreamPlan, error) {
			return &StreamPlan{CDNURL: server.URL, TrackID: id, Format: "MP3_128"}, nil
		},
		ArtworkFetcher: func(context.Context, string) ([]byte, error) { cancel(); return nil, context.Canceled },
	}
	id, err := q.Enqueue(ctx, "track", "42", dir, opts)
	if err != nil {
		t.Fatal(err)
	}
	j := waitExport(t, q, id, settledExport)
	if j.State != "canceled" || len(j.Rows) != 1 || j.Rows[0].State != "canceled" {
		t.Fatal(j)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatal(files, err)
	}
}

func TestDownloadQueueCancelAfterLastCommit(t *testing.T) {
	_, q := queueFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	opts := DownloadOptions{
		Concurrency:  1,
		planResolver: func(string) (*StreamPlan, error) { return &StreamPlan{}, nil },
		trackSaver: func(_ context.Context, tr Track, _ string, _ *StreamPlan, _ ArtworkFetcher) (string, error) {
			return tr.Name, nil
		},
		Progress: func(p DownloadProgress) {
			if p.Index == p.Total {
				cancel()
			}
		},
	}
	id, err := q.Enqueue(ctx, "album", "7", t.TempDir(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if j := waitExport(t, q, id, settledExport); j.State != "completed" || j.Err != nil || q.Retry(t.Context(), id) == nil {
		t.Fatal(j)
	}
}

func TestDownloadQueueInterruptsListingOnRouteChange(t *testing.T) {
	c, q := queueFixture(t)
	started := make(chan struct{})
	stopped := make(chan struct{})
	c.http.Transport = rtFunc(func(r *http.Request) (*http.Response, error) {
		close(started)
		defer close(stopped)
		select {
		case <-r.Context().Done():
			return nil, r.Context().Err()
		case <-time.After(3 * time.Second):
			return nil, errors.New("listing outlived its network")
		}
	})
	ctx, revoke := context.WithCancel(t.Context())
	defer revoke()
	id, err := q.Enqueue(ctx, "album", "7", t.TempDir(), DownloadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(4 * time.Second):
		t.Fatal("listing did not start")
	}
	revoke()
	select {
	case <-time.After(time.Second):
		t.Fatal("network change left listing in flight")
	case <-stopped:
	}
	if j := waitExport(t, q, id, settledExport); j.State != "canceled" || len(j.Rows) != 0 {
		t.Fatal(j)
	}
}
