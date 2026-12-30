package ui

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/audio"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/queue"
)

func flowModel(t *testing.T) *Model {
	t.Helper()
	m := interactionModel(screenMenu)
	m.player = &audio.Player{}
	m.client = loggedInFakeClient(t, "140", nil)
	m.client.SetTransport(uiRTFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Query().Get("method") != "radio.getUserRadio" {
			t.Fatal("unexpected method")
		}
		return fakeJSONResp(`{"error":[],"results":[{"SNG_ID":11},{"SNG_ID":12}]}`), nil
	}))
	m.Update(m.flowCmd()())
	if m.flow != nil || m.q.Len() != 0 || m.browseFlow == nil {
		t.Fatal("browsing must not start playback")
	}
	m.playBrowsed("11", false)
	if m.flow == nil {
		t.Fatal("missing Flow queue")
	}
	return m
}

func TestFlowRefillAtTail(t *testing.T) {
	m := flowModel(t)
	m.q.SetIndex(1)
	m.playing = true
	m.loading = false
	m.client.SetTransport(uiRTFunc(func(*http.Request) (*http.Response, error) {
		return fakeJSONResp(`{"error":[],"results":{"data":[{"SNG_ID":"11"},{"SNG_ID":"13"}]}}`), nil
	}))
	cmd := m.prefetchFlow()
	if cmd == nil || m.prefetchFlow() != nil {
		t.Fatal("must have one pending refill")
	}
	m.Update(cmd())
	if m.q.Index() != 1 || m.q.Len() != 3 || m.q.Tracks()[2].ID != "13" || len(m.browse) != 2 {
		t.Fatal("wrong tail or changed browse list")
	}
	if m.advance() == nil || m.q.Index() != 2 {
		t.Fatal("did not play new track")
	}
	// Two pages of earlier songs must not start a self-sustaining retry loop.
	m.Update(m.prefetchFlow()())
	if m.q.Len() != 3 || m.prefetchFlow() != nil {
		t.Fatal("duplicate loop")
	}
}

func TestFlowLateReply(t *testing.T) {
	for _, change := range []string{"stop", "replace", "edit", "repeat", "shuffle", "wait"} {
		t.Run(change, func(t *testing.T) {
			m := flowModel(t)
			m.q.SetIndex(1)
			f := m.flow
			f.pending = true
			m.playing = true
			m.loading = false
			m.waitForFlow(trackFinishedMsg{trackID: "12"})
			switch change {
			case "stop":
				m.cancelPendingPlay()
			case "replace":
				m.q.Set([]deezer.Track{{ID: "99"}}, 0)
			case "edit":
				m.q.Append(deezer.Track{ID: "10"})
			case "repeat":
				m.q.SetRepeat(queue.RepeatAll)
			case "shuffle":
				m.q.SetShuffle(true)
			}
			n := m.q.Len()
			cmd := m.finishFlowBatch(flowBatchMsg{flow: f, tracks: []deezer.Track{{ID: "14"}}})
			if change == "wait" {
				if cmd == nil || m.q.Index() != 2 {
					t.Fatal("natural finish did not resume")
				}
			} else if cmd != nil || (change != "stop" && m.q.Len() != n) || (change == "stop" && m.q.Index() != 1) {
				t.Fatal("late refill took over playback")
			}
		})
	}
}

func TestFlowStopBeforeFinishAndResumeAfterModeChange(t *testing.T) {
	m := flowModel(t)
	m.q.SetIndex(1)
	m.playing = true
	m.loading = false
	m.flow.pending = true
	m.cancelPendingPlay()
	m.playing = false
	m.waitForFlow(trackFinishedMsg{trackID: "12"})
	if m.flow.resume {
		t.Fatal("delayed finish rearmed playback after stop")
	}
	m.q.SetShuffle(true)
	m.finishFlowBatch(flowBatchMsg{flow: m.flow, tracks: []deezer.Track{{ID: "15"}}})
	if m.q.Len() != 2 || m.prefetchFlow() != nil {
		t.Fatal("shuffle must keep the original queue")
	}
	m.q.SetShuffle(false)
	m.Update(m.prefetchFlow()())
	if m.q.Len() != 3 || m.q.Tracks()[2].ID != "15" || m.q.Index() != 1 || m.playing {
		t.Fatal("discarded a deferred row or restarted playback")
	}
}

func TestFlowBrowseDoesNotHijackPlayback(t *testing.T) {
	m := flowModel(t)
	active := m.flow
	m.Update(m.flowCmd()())
	if m.flow != active || m.browseFlow == active.mix {
		t.Fatal("browsing shared the active cursor")
	}
	m.Update(tracksMsg{title: "Flow", tracks: []deezer.Track{{ID: "21"}}})
	m.playBrowsed("21", false)
	if m.flow != nil || m.prefetchFlow() != nil {
		t.Fatal("a playlist named Flow started radio")
	}
}

func TestFlowStopBeforeQueuedFinish(t *testing.T) {
	m := flowModel(t)
	m.playing = true
	m.loading = false
	m.q.SetIndex(1)
	m.flow.pending = true
	m.cancelPendingPlay()
	m.playing = false
	m.finishFlowBatch(flowBatchMsg{flow: m.flow, tracks: []deezer.Track{{ID: "17"}}})
	m.Update(trackFinishedMsg{trackID: "12"})
	if m.q.Index() != 1 || m.loading || m.playing {
		t.Fatal("queued finish after stop advanced into a refill")
	}
}

func TestFlowTunerRowsStayWithBrowseSession(t *testing.T) {
	m := interactionModel(screenMenu)
	m.player = &audio.Player{}
	m.client = loggedInFakeClient(t, "140", nil)
	m.client.SetTransport(uiRTFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Host {
		case "auth.deezer.com":
			return fakeJSONResp(`{"jwt":"fixture"}`), nil
		case "pipe.deezer.com":
			var op struct{ OperationName string }
			if err := json.NewDecoder(req.Body).Decode(&op); err != nil {
				t.Fatal(err)
			}
			switch op.OperationName {
			case "Tuner":
				return fakeJSONResp(`{"data":{"me":{"id":"140","flowTuner":{"discoveryTuner":"MIX_12"}}}}`), nil
			case "FlowTunerHeader":
				return fakeJSONResp(`{"data":{"flowConfig":{"id":"mix_12","title":"Fixture"}}}`), nil
			case "CustomizableFlowConfig":
				return fakeJSONResp(`{"data":{"flowConfig":{"id":"mix_12","hasCustomizableClusterConfigurations":true}}}`), nil
			case "FlowConfig":
				return fakeJSONResp(`{"data":{"flowConfig":{"id":"mix_12","clusterConfigurations":{"edges":[],"pageInfo":{"hasNextPage":false}}}}}`), nil
			}
			t.Fatal(op.OperationName)
		}
		if req.URL.Query().Get("method") != "radio.getUserRadio" {
			t.Fatal("unexpected method")
		}
		var body map[string]string
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["tuner"] == "mix_12" {
			return fakeJSONResp(`{"error":[],"results":[{"SNG_ID":23}] }`), nil
		}
		return fakeJSONResp(`{"error":[],"results":[{"SNG_ID":22}]}`), nil
	}))
	_, fetch := m.Update(m.flowCmd()())
	if fetch == nil || len(m.list.Items()) != 1 {
		t.Fatal("first page waited on settings")
	}
	late := fetch()
	_, fresh := m.Update(m.flowCmd()())
	m.Update(late)
	if len(m.list.Items()) != 1 {
		t.Fatal("late discovery modified another mix")
	}
	m.Update(fresh())
	if len(m.list.Items()) != 2 || len(m.browse) != 1 || m.q.Len() != 0 {
		t.Fatal("options entered the playback queue")
	}
	m.list.Select(1)
	inspect := m.openFlowPanel("v")
	if inspect == nil {
		t.Fatal("missing groups action")
	}
	m.Update(inspect())
	if m.flowPanel == nil || m.flowPanel.busy || m.flowPanel.resettable || len(m.flowPanel.lines) != 4 {
		t.Fatal(m.flowPanel)
	}
	if m.flowPanelKey("r") != nil || m.flowPanel.asking {
		t.Fatal("reset offered for an untouched mix")
	}
	m.flowPanelKey("esc")

	_, cmd := m.activate()
	if cmd == nil {
		t.Fatal("missing tuner action")
	}
	m.Update(cmd())
	if len(m.browse) != 1 || m.browse[0].ID != "23" || m.q.Len() != 0 {
		t.Fatal("tuner did not browse independently")
	}
}
