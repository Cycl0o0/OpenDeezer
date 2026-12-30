package odmobile

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/nativeflow"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/queue"
)

// Exercise the public JSON entry with the engine queue, never a player or account.
type flowFixture struct {
	listener string
	radio    func(string) string
	graph    func(string, map[string]any) string
}

func mobileMix(t *testing.T) *flowFixture {
	t.Helper()
	c := fakeMobileClient(t, "42")
	old := curClient()
	setClient(c)
	queueMu.Lock()
	oldQueue := engineQ
	engineQ = queue.New()
	queueMu.Unlock()
	t.Cleanup(func() {
		setClient(old)
		queueMu.Lock()
		engineQ = oldQueue
		queueMu.Unlock()
	})
	f := &flowFixture{listener: LibraryListener()}
	c.SetTransport(mobileRTFunc(func(r *http.Request) (*http.Response, error) {
		var body string
		switch {
		case r.URL.Query().Get("method") == "radio.getUserRadio":
			var args map[string]string
			if err := json.NewDecoder(r.Body).Decode(&args); err != nil || args["user_id"] != "42" {
				return nil, fmt.Errorf("unexpected radio request")
			}
			body = f.radio(args["tuner"])
		case r.URL.Path == "/login/renew":
			body = `{"jwt":"synthetic"}`
		case r.URL.Path == "/api":
			var op struct {
				OperationName string
				Variables     map[string]any
			}
			if err := json.NewDecoder(r.Body).Decode(&op); err != nil {
				return nil, err
			}
			body = f.graph(op.OperationName, op.Variables)
		default:
			return nil, fmt.Errorf("unexpected transport")
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
	return f
}

func (f *flowFixture) call(raw string) nativeflow.Result {
	var result nativeflow.Result
	if err := json.Unmarshal([]byte(FlowSessionJSON(f.listener, raw)), &result); err != nil {
		return nativeflow.Result{Status: "decoding error"}
	}
	return result
}

func (f *flowFixture) expect(t *testing.T, raw, want string) nativeflow.Result {
	t.Helper()
	result := f.call(raw)
	if result.Status != want {
		t.Fatalf("%s: got %+v, want %s", raw, result, want)
	}
	return result
}

const firstMix = `{"error":[],"results":{"data":[{"SNG_ID":"31"},{"SNG_ID":"31"},{"SNG_ID":"32"}],"tuner":"mix"}}`
const extraMix = `{"error":[],"results":[{"SNG_ID":"31"},{"SNG_ID":"33"}]}`

func flowQueuePayload(t *testing.T, m nativeflow.Result) string {
	t.Helper()
	wire, err := json.Marshal(m.Tracks)
	if err != nil {
		t.Fatal(err)
	}
	return string(wire)
}

func (f *flowFixture) activate(t *testing.T, m nativeflow.Result) string {
	t.Helper()
	version := QueueVersion()
	bound := f.expect(t, fmt.Sprintf(`{"action":"activate","handle":%q,"version":%d,"index":0}`, m.Handle, version), "ok")
	if int64(bound.Version) != version+1 || int64(bound.Version) != QueueVersion() {
		t.Fatal("activation did not install exactly once", bound)
	}
	version = QueueVersion()
	return fmt.Sprintf(`{"action":"next","handle":%q,"version":%d}`, m.Handle, version)
}

func TestNativeFlowPreviewAndContinuation(t *testing.T) {
	f := mobileMix(t)
	var calls int
	f.radio = func(tuner string) string {
		calls++
		switch calls {
		case 1, 2:
			return firstMix
		case 3:
			return extraMix
		default:
			return firstMix
		}
	}
	if !strings.Contains(FlowSessionJSON("other", `{"action":"start"}`), "listener") {
		t.Fatal("wrong listener admitted")
	}
	preview := f.expect(t, `{"action":"start"}`, "ok")
	if preview.Handle == "" || len(preview.Tracks) != 2 {
		t.Fatal(preview)
	}
	before := QueueVersion()
	if err := SetQueueJSON(flowQueuePayload(t, preview)); err != nil {
		t.Fatal(err)
	}
	f.expect(t, fmt.Sprintf(`{"action":"activate","handle":%q,"version":%d,"index":0}`, preview.Handle, before), "changed")
	f.expect(t, fmt.Sprintf(`{"action":"activate","handle":%q,"version":%d,"index":3}`, preview.Handle, QueueVersion()), "invalid")
	next := f.activate(t, preview)
	second := f.expect(t, `{"action":"start"}`, "ok")
	if second.Handle == preview.Handle {
		t.Fatal("preview replaced playing handle")
	}
	version := QueueVersion()
	result := f.expect(t, next, "ok")
	if len(result.Tracks) != 1 || result.Tracks[0].ID != "33" || result.Version != uint64(version+1) || QueueIndex() != 0 {
		t.Fatal(result, QueueJSON())
	}
	f.expect(t, next, "changed")
	next = fmt.Sprintf(`{"action":"next","handle":%q,"version":%d}`, preview.Handle, result.Version)
	f.expect(t, next, "empty")
	f.expect(t, next, "empty")
	if calls != 6 || QueueVersion() != version+1 {
		t.Fatal("duplicate-only spin", calls)
	}
	f.expect(t, fmt.Sprintf(`{"action":"close","handle":%q}`, second.Handle), "ok")
	f.expect(t, fmt.Sprintf(`{"action":"tuners","handle":%q}`, second.Handle), "changed")
}

func TestNativeFlowDoesNotStartPlaybackOrSpendRowsEarly(t *testing.T) {
	f := mobileMix(t)
	var calls int
	f.radio = func(string) string {
		calls++
		if calls == 1 {
			return `{"error":[],"results":[{"SNG_ID":41},{"SNG_ID":42},{"SNG_ID":43},{"SNG_ID":44}]}`
		}
		return extraMix
	}
	version := QueueVersion()
	m := f.expect(t, `{"action":"start"}`, "ok")
	if QueueVersion() != version || QueueIndex() != -1 {
		t.Fatal("browsing affected playback")
	}
	next := f.activate(t, m)
	f.expect(t, next, "paused")
	if calls != 1 {
		t.Fatal("polled before reaching the tail")
	}
	SetQueueIndex(2)
	f.expect(t, next, "ok")
	if calls != 2 || QueueIndex() != 2 {
		t.Fatal("append moved cursor", calls)
	}
}

func TestNativeFlowRaces(t *testing.T) {
	for _, change := range []string{"same tracks", "queue edit", "new client", "close", "shuffle", "new mix"} {
		t.Run(change, func(t *testing.T) {
			f := mobileMix(t)
			started, release := make(chan struct{}), make(chan struct{})
			var calls atomic.Int32
			f.radio = func(string) string {
				if calls.Add(1) == 2 {
					close(started)
					<-release
					return extraMix
				}
				return firstMix
			}
			first := f.expect(t, `{"action":"start"}`, "ok")
			next := f.activate(t, first)
			done := make(chan nativeflow.Result, 1)
			go func() { done <- f.call(next) }()
			select {
			case <-started:
			case <-time.After(3 * time.Second):
				close(release)
				t.Fatal("no refill")
			}
			f.expect(t, next, "busy")
			switch change {
			case "same tracks":
				if err := SetQueueJSON(flowQueuePayload(t, first)); err != nil {
					t.Fatal(err)
				}
			case "queue edit":
				QueueMove(0, 1)
			case "new client":
				setClient(fakeMobileClient(t, "42"))
			case "close":
				f.expect(t, fmt.Sprintf(`{"action":"close","handle":%q}`, first.Handle), "ok")
			case "shuffle":
				queueMu.Lock()
				engineQ.SetShuffle(true)
				queueMu.Unlock()
			case "new mix":
				f.activate(t, f.expect(t, `{"action":"start"}`, "ok"))
			}
			before := QueueJSON()
			close(release)
			result := <-done
			if result.Status == "ok" || len(result.Tracks) > 0 || QueueJSON() != before {
				t.Fatal(change, result)
			}
			if change == "shuffle" {
				queueMu.Lock()
				engineQ.SetShuffle(false)
				queueMu.Unlock()
				f.expect(t, next, "ok")
				if calls.Load() != 2 {
					t.Fatal("lost deferred page")
				}
			}
		})
	}
}

func TestNativeFlowDiscoveryAndPreferences(t *testing.T) {
	f := mobileMix(t)
	var mixes, feedback []string
	var resets int
	f.radio = func(id string) string { mixes = append(mixes, id); return firstMix }
	f.graph = func(op string, v map[string]any) string {
		switch op {
		case "Tuner":
			return `{"data":{"me":{"id":"42","flowTuner":{"discoveryTuner":"MIX"}}}}`
		case "FlowTunerHeader":
			if v["flowConfigId"] != "mix" {
				t.Fatal(v)
			}
			return `{"data":{"flowConfig":{"id":"mix","title":"Synthetic mix"}}}`
		case "CustomizableFlowConfig":
			return `{"data":{"flowConfig":{"id":"mix","hasCustomizableClusterConfigurations":true}}}`
		case "FlowConfig":
			id := v["filter"].(string)
			return fmt.Sprintf(`{"data":{"flowConfig":{"id":"mix","clusterConfigurations":{"pageInfo":{"hasNextPage":%t,"endCursor":%q},"edges":[{"node":{"id":"row-%s","isEnabled":false,"isEditedByUser":%t,"cluster":{"id":%q,"title":"Mix group"}}}]}}}}`, false, "", id, resets == 0, id)
		case "ResetFlowConfig":
			resets++
			return `{"data":{"resetFlowConfigClusters":{"__typename":"TestReceipt"}}}`
		case "BanTrackFromRecommendation", "UnbanTrackFromRecommendation":
			feedback = append(feedback, op)
			if v["trackId"] != "31" {
				t.Fatal(v)
			}
			if op == "BanTrackFromRecommendation" {
				return `{"data":{"banTrackFromRecommendation":{"track":{"id":"31","isBannedFromRecommendation":true}}}}`
			}
			return `{"data":{"unbanTrackFromRecommendation":{"track":{"id":"31","isBannedFromRecommendation":false}}}}`
		default:
			t.Fatalf("unexpected operation %s", op)
			return ""
		}
	}
	m := f.expect(t, `{"action":"start"}`, "ok")
	act := func(action, extra, want string) nativeflow.Result {
		t.Helper()
		return f.expect(t, fmt.Sprintf(`{"action":%q,"handle":%q%s}`, action, m.Handle, extra), want)
	}
	const choice = `,"tuner":"mix"`
	const confirm = `,"confirmed":true`
	act("tune", choice, "invalid")
	act("ban", `,"track":"31"`, "invalid")
	act("ban", `,"track":"80"`+confirm, "invalid")
	act("ban", `,"track":"31","confirmed":true,"extra":1`, "invalid")
	if len(feedback) != 0 {
		t.Fatal("unreviewed write")
	}
	act("ban", `,"track":"31"`+confirm, "ok")
	act("allow", `,"track":"31"`+confirm, "ok")
	if len(feedback) != 2 {
		t.Fatal(feedback)
	}
	opts := act("tuners", "", "ok")
	if len(opts.Tuners) != 1 || opts.Tuners[0].Title != "Synthetic mix" {
		t.Fatal(opts)
	}
	act("settings", `,"tuner":"other"`, "invalid")
	act("reset", choice+confirm, "changed")
	info := act("settings", choice, "ok")
	if info.Settings == nil || len(info.Settings.Considered) != 1 || len(info.Settings.Excluded) != 1 {
		t.Fatal(info)
	}
	act("reset", choice, "invalid")
	act("reset", choice+confirm, "ok")
	act("reset", choice+confirm, "changed")
	if resets != 1 {
		t.Fatal("reset replayed")
	}
	selected := act("tune", choice, "ok")
	if selected.Handle == m.Handle || len(selected.Tracks) != 2 || fmt.Sprint(mixes) != "[ mix]" {
		t.Fatal(selected, mixes)
	}
}

func TestNativeFlowCloseDuringFeedback(t *testing.T) {
	f := mobileMix(t)
	f.radio = func(string) string { return firstMix }
	started, release := make(chan struct{}), make(chan struct{})
	var writes atomic.Int32
	f.graph = func(op string, vars map[string]any) string {
		if op != "BanTrackFromRecommendation" || vars["trackId"] != "31" {
			t.Errorf("unexpected write: %s", op)
			return "{}"
		}
		if writes.Add(1) == 1 {
			close(started)
			<-release
		}
		return `{"data":{"banTrackFromRecommendation":{"track":{"id":"31","isBannedFromRecommendation":true}}}}`
	}
	mix := f.expect(t, `{"action":"start"}`, "ok")
	command := fmt.Sprintf(`{"action":"ban","handle":%q,"track":"31","confirmed":true}`, mix.Handle)
	done := make(chan nativeflow.Result, 1)
	go func() { done <- f.call(command) }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		close(release)
		t.Fatal("no feedback request")
	}
	f.expect(t, command, "busy")
	f.expect(t, fmt.Sprintf(`{"action":"close","handle":%q}`, mix.Handle), "ok")
	close(release)
	result := <-done
	if result.Status != "changed" || result.Handle != "" || writes.Load() != 1 {
		t.Fatal(result, writes.Load())
	}
	f.expect(t, command, "changed")
}

func TestNativeFlowRefreshInvalidatesReview(t *testing.T) {
	f := mobileMix(t)
	f.radio = func(string) string { return firstMix }
	var fail bool
	f.graph = func(op string, v map[string]any) string {
		if fail {
			return `{"errors":[{"message":"fixture unavailable"}]}`
		}
		switch op {
		case "Tuner":
			return `{"data":{"me":{"id":"42","flowTuner":{"discoveryTuner":"MIX"}}}}`
		case "FlowTunerHeader":
			return `{"data":{"flowConfig":{"id":"mix","title":"Synthetic mix"}}}`
		case "CustomizableFlowConfig":
			return `{"data":{"flowConfig":{"id":"mix","hasCustomizableClusterConfigurations":true}}}`
		case "FlowConfig":
			id := v["filter"].(string)
			return fmt.Sprintf(`{"data":{"flowConfig":{"id":"mix","clusterConfigurations":{"pageInfo":{"hasNextPage":%t,"endCursor":%q},"edges":[{"node":{"id":"row-%s","isEnabled":false,"isEditedByUser":%t,"cluster":{"id":%q,"title":"Mix group"}}}]}}}}`, false, "", id, true, id)
		default:
			t.Fatalf("unexpected operation %s", op)
			return ""
		}
	}
	m := f.expect(t, `{"action":"start"}`, "ok")
	act := func(action, extra, want string) {
		t.Helper()
		f.expect(t, fmt.Sprintf(`{"action":%q,"handle":%q%s}`, action, m.Handle, extra), want)
	}
	const tuner = `,"tuner":"mix"`
	act("tuners", "", "ok")
	act("settings", tuner, "ok")
	fail = true
	act("tuners", "", "unavailable")
	act("reset", tuner+`,"confirmed":true`, "invalid")
	act("tune", tuner, "invalid")
}
