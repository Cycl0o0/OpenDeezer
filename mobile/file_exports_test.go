package odmobile

import (
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"
)

func TestFileExportsJSON(t *testing.T) {
	old := curClient()
	t.Cleanup(func() { SetCollectionNetwork(true, false); setClient(old) })
	c := fakeStreamClient(t, "https://invalid.invalid/")
	setClient(c)
	listener := LibraryListener()
	call := func(cmd map[string]any, want string) map[string]any {
		t.Helper()
		raw, err := json.Marshal(cmd)
		if err != nil {
			t.Fatal(err)
		}
		reply := FileExportsJSON(listener, string(raw))
		var out map[string]any
		if json.Unmarshal([]byte(reply), &out) != nil || out["status"] != want {
			t.Fatalf("%s: %s", raw, reply)
		}
		return out
	}
	list := map[string]any{"action": "list"}
	scope := call(list, "ok")["scope"]
	if scope == nil {
		t.Fatal("no scope")
	}
	revision := UpdateDownloadNetwork(true, false, false)
	cmd := map[string]any{"action": "enqueue", "kind": "album", "id": "7", "directory": t.TempDir(), "quality": 0, "metadata": true, "lyrics": true, "revision": revision}
	call(cmd, "listener")
	cmd["scope"] = scope
	UpdateDownloadNetwork(false, true, true)
	call(cmd, "network_policy")
	revision = UpdateDownloadNetwork(true, false, true)
	call(cmd, "network_policy")
	cmd["revision"] = revision
	// The fake listener has no album listing. A synthetic rejection must
	// produce a settled job that can be retried under a new approval.
	id := call(cmd, "ok")["job"]
	rows := map[string]any{"action": "rows", "scope": scope, "job": id}
	wait := func() {
		t.Helper()
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			jobs := call(rows, "ok")["jobs"].([]any)
			job := jobs[0].(map[string]any)
			if job["quality"] != float64(0) {
				t.Fatal(job)
			}
			if job["state"] == "failed" {
				return
			}
			if job["state"] == "completed" {
				t.Fatal("unexpected success", job)
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatal("job did not settle")
	}
	wait()
	retry := map[string]any{"action": "retry", "scope": scope, "job": id, "revision": revision}
	fresh := UpdateDownloadNetwork(true, true, true)
	call(retry, "network_policy")
	retry["revision"] = fresh
	call(retry, "ok")
	wait()
	// Cache maintenance must fence offline collections without invalidating
	// the open Downloads view or canceling an unrelated file export.
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	defer close(release)
	c.SetTransport(mobileRTFunc(func(req *http.Request) (*http.Response, error) {
		started <- struct{}{}
		select {
		case <-req.Context().Done():
			return nil, req.Context().Err()
		case <-release:
			return nil, io.ErrUnexpectedEOF
		}
	}))
	cmd["revision"] = fresh
	fileID := call(cmd, "ok")["job"]
	select {
	case <-started:
	case <-time.After(4 * time.Second):
		t.Fatal("listing did not start")
	}
	pin := offlineLists.DownloadContext()
	func() {
		defer offlineLists.SuspendCache()()
		if got := offlineLists.Call(listener, `{"action":"list"}`); got.Status != "listener" {
			t.Fatal("cache operation admitted during maintenance", got.Status)
		}
		call(map[string]any{"action": "list", "scope": scope}, "ok")
	}()
	if pin.Err() == nil || call(list, "ok")["scope"] != scope {
		t.Fatal("cache maintenance retired file exports")
	}
	if jobs, _ := c.Downloads().Snapshot(); jobs[len(jobs)-1].State != "running" {
		t.Fatal("file export stopped during cache clear")
	}
	UpdateDownloadNetwork(false, true, false)
	deadline := time.Now().Add(4 * time.Second)
	for {
		jobs, changed := c.Downloads().Snapshot()
		if jobs[len(jobs)-1].State == "canceled" {
			break
		}
		select {
		case <-changed:
		case <-time.After(time.Until(deadline)):
			t.Fatal("network change did not cancel listing")
		}
	}
	call(map[string]any{"action": "remove", "scope": scope, "job": fileID}, "ok")
	call(map[string]any{"action": "remove", "scope": scope, "job": id}, "ok")
	call(rows, "changed")
	resume := offlineLists.Suspend()
	call(list, "listener")
	resume()
	call(cmd, "listener")
	if call(list, "ok")["scope"] == scope {
		t.Fatal("stale draft after suspension")
	}
	q := c.Downloads()
	setClient(fakeMobileClient(t, "123"))
	if _, ch := q.Snapshot(); ch != nil {
		t.Fatal("listener queue still active")
	}
	call(list, "listener")
	listener = LibraryListener()
	list["scope"] = scope
	call(list, "listener")
	delete(list, "scope")
	if call(list, "ok")["jobs"] != nil {
		t.Fatal("replacement inherited queue")
	}
}
