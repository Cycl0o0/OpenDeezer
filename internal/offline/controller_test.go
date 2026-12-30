package offline

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/mediacache"
)

func waitJob(t *testing.T, d *Controller, id, want string) Result {
	t.Helper()
	until := time.Now().Add(4 * time.Second)
	for {
		d.mu.Lock()
		r := d.dispatch(command{Action: "status", Job: id})
		d.mu.Unlock()
		if r.Status == want {
			return r
		}
		if !time.Now().Before(until) || (r.Status != "estimate" && r.Status != "download") {
			t.Fatalf("expected %s, got %+v", want, r)
		}
		time.Sleep(time.Millisecond)
	}
}

func beginFake(d *Controller, w *Worker) Result {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.resetLocked()
	ctx, cancel := context.WithCancel(context.Background())
	return d.begin(ctx, cancel, w, source)
}

func TestControllerRequiresApprovalAndScopesSnapshots(t *testing.T) {
	f := setup(t, 30, "1", "2", "1", "8")
	d := &Controller{listener: "a", cache: f.cache, client: deezer.New("synthetic")}
	j := beginFake(d, f.Worker)
	r := waitJob(t, d, j.Job, "ready")
	if r.Estimate.Required != 7 || len(r.Estimate.Skipped) != 1 || len(f.reads) != 0 || len(f.cache.Collections("a")) != 0 {
		t.Fatal(r)
	}
	if got := d.Call("b", `{"action":"status"}`); got.Status != "listener" || got.Estimate != nil {
		t.Fatal(got)
	}
	call := func(action, job string) Result {
		b, _ := json.Marshal(command{Action: action, Job: job})
		return d.Call("a", string(b))
	}
	if call("start", "").Status != "stale" || call("start", "wrong").Status != "stale" {
		t.Fatal("unapproved download")
	}
	if call("start", j.Job).Status != "download" || call("start", j.Job).Status != "stale" {
		t.Fatal("approval not one-shot")
	}
	done := waitJob(t, d, j.Job, "complete")
	if done.Progress.Downloaded != 7 || len(f.reads) != 2 || done.Progress.Completed != 2 {
		t.Fatal(done)
	}
	lists := call("list", "").Collections
	if lists == nil || len(*lists) != 1 || len((*lists)[0].Tracks) != 4 || (*lists)[0].Tracks[3].Bytes != 0 {
		t.Fatal(lists)
	}
	if got := d.Call("a", `{"action":"forget","kind":"playlist","id":"51"}`); got.Status != "ok" || len(f.cache.Collections("a")) != 0 || f.cache.Info().PinnedBytes != 0 {
		t.Fatal(got)
	}
}

func TestControllerInvalidatesApproval(t *testing.T) {
	f := setup(t, 30, "1")
	d := &Controller{listener: "a", cache: f.cache, client: deezer.New("synthetic")}
	for _, op := range []string{"cancel", "switch", "cache", "bind"} {
		j := beginFake(d, f.Worker)
		waitJob(t, d, j.Job, "ready")
		switch op {
		case "cancel":
			if d.Call("a", `{"action":"cancel","job":"`+j.Job+`"}`).Status != "cancelled" {
				t.Fatal(op)
			}
		case "switch":
			end := d.Suspend()
			finish := d.Suspend()
			end()
			if d.Listener() != "" || d.Call("a", `{"action":"list"}`).Status != "listener" {
				t.Fatal(op)
			}
			finish()
		case "cache":
			d.SetCache(f.cache)
		case "bind":
			d.Bind(d.client, "a")
		}
		if d.Call("a", `{"action":"start","job":"`+j.Job+`"}`).Status != "stale" {
			t.Fatal(op)
		}
	}
	if len(f.cache.Collections("a")) != 0 || len(f.reads) != 0 {
		t.Fatal("stale plan ran")
	}
}

func TestControllerLateApprovalAndProgress(t *testing.T) {
	f := setup(t, 30, "1")
	d := &Controller{listener: "a", cache: f.cache, client: deezer.New("synthetic")}
	started, finish := make(chan struct{}), make(chan struct{})
	f.rows = func(ctx context.Context, kind, id string) ([]deezer.Track, error) {
		close(started)
		<-ctx.Done()
		close(finish)
		return nil, errors.New("private URL")
	}
	j := beginFake(d, f.Worker)
	<-started
	d.mu.Lock()
	old := d.job
	d.mu.Unlock()
	d.Bind(deezer.New("other"), "b")
	<-finish
	d.reporter(old)(Progress{TrackID: "secret"})
	if r := d.Call("b", `{"action":"status"}`); r.Status != "idle" || r.Progress != nil {
		t.Fatal(r)
	}
	if r := d.Call("a", `{"action":"status","job":"`+j.Job+`"}`); r.Status != "listener" {
		t.Fatal(r)
	}
}

func TestControllerFullAndErrorCodes(t *testing.T) {
	f := setup(t, 2, "1")
	d := &Controller{listener: "a", cache: f.cache, client: deezer.New("synthetic")}
	j := beginFake(d, f.Worker)
	waitJob(t, d, j.Job, "ready")
	if r := d.Call("a", `{"action":"start","job":"`+j.Job+`"}`); r.Status != "full" || r.Estimate == nil || len(f.reads) != 0 {
		t.Fatal(r)
	}
	if code(mediacache.ErrCollectionChanged) != "changed" || code(ErrSize) != "size" || code(errors.New("https://private.invalid")) != "failed" {
		t.Fatal("unstable codes")
	}
}

func TestCollectionNetworkRevokesApproval(t *testing.T) {
	f := setup(t, 30, "1")
	d := &Controller{listener: "a", cache: f.cache, client: deezer.New("synthetic")}
	for _, allowed := range []bool{false, true} {
		j := beginFake(d, f.Worker)
		waitJob(t, d, j.Job, "ready")
		d.SetCollectionNetwork(allowed, true)
		d.SetCollectionNetwork(true, false)
		if got := d.Call("a", `{"action":"start","job":"`+j.Job+`"}`); got.Status != "stale" {
			t.Fatal("old approval survived network change", got)
		}
	}
	d.SetCollectionNetwork(true, true)
	j := beginFake(d, f.Worker)
	d.SetCollectionNetwork(true, true)
	if !waitJob(t, d, j.Job, "ready").Metered {
		t.Fatal("estimate lost its metered warning")
	}
}

func TestCollectionNetworkInterruptsTransfer(t *testing.T) {
	f := setup(t, 30, "1", "2")
	d := &Controller{listener: "a", cache: f.cache, client: deezer.New("synthetic")}
	started, stopped := make(chan struct{}), make(chan struct{})
	base := f.http.Transport
	f.http.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/2" && req.Header.Get("Range") == "" {
			close(started)
			<-req.Context().Done()
			close(stopped)
			return nil, req.Context().Err()
		}
		return base.RoundTrip(req)
	})
	j := beginFake(d, f.Worker)
	waitJob(t, d, j.Job, "ready")
	if r := d.Call("a", `{"action":"start","job":"`+j.Job+`"}`); r.Status != "download" {
		t.Fatal(r)
	}
	defer d.SetCache(nil)
	select {
	case <-started:
	case <-time.After(4 * time.Second):
		t.Fatal("transfer never started")
	}
	d.SetCollectionNetwork(false, true)
	select {
	case <-stopped:
	case <-time.After(4 * time.Second):
		t.Fatal("transfer survived network restriction")
	}
	if r := d.Call("a", `{"action":"status"}`); r.Status != "offline" {
		t.Fatal(r)
	}
	rows := (*d.Call("a", `{"action":"list"}`).Collections)[0].Tracks
	if rows[0].Bytes != 3 || rows[1].Bytes != 0 {
		t.Fatal("lost partial collection", rows)
	}
	if r := d.Call("a", `{"action":"forget","kind":"playlist","id":"51"}`); r.Status != "ok" {
		t.Fatal(r)
	}
}

// What stopped a download decides what the app says and whether it asks again.
func TestDownloadContextSaysWhyItEnded(t *testing.T) {
	d := &Controller{}
	d.SetCollectionNetwork(true, false)
	ended := func(what string, ctx context.Context, want error) {
		t.Helper()
		if ctx.Err() == nil || !errors.Is(context.Cause(ctx), want) {
			t.Fatalf("%s: err %v, cause %v, want %v", what, ctx.Err(), context.Cause(ctx), want)
		}
	}

	ctx := d.DownloadContext()
	d.UpdateDownloadNetwork(true, false, true)
	ended("a new route", ctx, ErrNetwork)

	ctx = d.DownloadContext()
	d.SuspendCache()()
	ended("a cleared cache", ctx, ErrNetwork)

	ctx = d.DownloadContext()
	d.Bind(nil, "")
	ended("a sign-out", ctx, context.Canceled)

	ctx = d.DownloadContext()
	resume := d.Suspend()
	ended("a switch of profile", ctx, context.Canceled)
	ended("a download that begins during the switch", d.DownloadContext(), context.Canceled)
	resume()
	if err := d.DownloadContext().Err(); err != nil {
		t.Fatalf("a download after the switch: %v", err)
	}
}
