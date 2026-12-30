package deezer

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer/pipe"
)

func TestFlowTunerDiscovery(t *testing.T) {
	_, c := newFakeListeners(t, "42")
	c.pipeToken = "synthetic"
	var requests []string
	var radio []string
	c.SetTransport(rtFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "pipe.deezer.com" {
			var op pipe.Request
			if err := json.NewDecoder(req.Body).Decode(&op); err != nil {
				t.Fatal(err)
			}
			requests = append(requests, op.OperationName)
			switch op.OperationName {
			case "Tuner":
				return jsonResponse([]byte(`{"data":{"me":{"id":"42","flowTuner":{"discoveryTuner":"FUTURE_27"}}}}`)), nil
			case "FlowTunerHeader":
				id := op.Variables["flowConfigId"]
				return jsonResponse([]byte(fmt.Sprintf(`{"data":{"flowConfig":{"id":%q,"title":"Mix %s"}}}`, id, id))), nil
			}
			t.Fatal("unexpected operation", op)
		}
		if req.URL.Query().Get("method") != "radio.getUserRadio" {
			t.Fatal("unexpected destination")
		}
		var body map[string]string
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body["user_id"] != "42" {
			t.Fatal(err, body)
		}
		if len(radio) == 0 && len(body) != 1 {
			t.Fatal("ordinary request supplied a tuner")
		}
		radio = append(radio, body["tuner"])
		return jsonResponse([]byte(`{"error":[],"results":{"data":[{"SNG_ID":"7"}],"tuner":"initial"}}`)), nil
	}))
	f := c.NewFlowSession()
	if rows, err := f.Next(); err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	choices, err := f.Tuners(t.Context())
	if err != nil || len(choices) != 2 || choices[0].ID != "initial" || choices[1].Title != "Mix future_27" || len(requests) != 3 {
		t.Fatalf("choices %+v, requests %v, error %v", choices, requests, err)
	}
	choices[1].ID = "edited"
	mix, err := choices[1].NewSession()
	if err != nil {
		t.Fatal(err)
	}
	if rows, err := mix.Next(); err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	if rows, err := mix.Next(); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	if fmt.Sprint(radio) != "[ future_27 future_27 future_27 future_27]" {
		t.Fatal(radio)
	}
	c.mu.Lock()
	c.userID = "43"
	c.mu.Unlock()
	if _, err := choices[1].NewSession(); err == nil {
		t.Fatal("stale tuner accepted")
	}
	if _, err := mix.Next(); err == nil {
		t.Fatal("continued after switch")
	}
}

func TestFlowTunerOptionalResponses(t *testing.T) {
	for _, response := range []string{
		`{"data":{"me":null}}`,
		`{"data":{"me":{"id":"2","flowTuner":{"discoveryTuner":" "}}}}`,
		`{"data":{"me":{"id":"2","flowTuner":{"discoveryTuner":"guest"}}}}`,
		`{"data":{"me":{"id":"2","flowTuner":{"discoveryTuner":"guest"}}},"errors":[{"message":"partial"}]}`,
		`{"data":{"me":{"id":"55","flowTuner":{"discoveryTuner":"guest"}}}}`,
	} {
		c, _ := fakePlaylistEditor(t, func(op pipe.Request) string {
			if op.OperationName == "Tuner" {
				return response
			}
			if op.OperationName != "FlowTunerHeader" || op.Variables["flowConfigId"] != "guest" {
				t.Fatal(op)
			}
			return `{"data":{"flowConfig":{"id":"other","title":"Wrong"}}}`
		})
		f := c.NewFlowSession()
		opts, _ := f.Tuners(context.Background())
		if len(opts) != 0 || !f.Current() {
			t.Fatalf("unexpected choice or invalidated session %v", opts)
		}
	}
}

func TestFlowTunerDuplicateAndPartialHeaders(t *testing.T) {
	for _, setting := range []string{"ALPHA", "BETA"} {
		headers := 0
		c, _ := fakePlaylistEditor(t, func(op pipe.Request) string {
			switch op.OperationName {
			case "Tuner":
				return fmt.Sprintf(`{"data":{"me":{"id":"2","flowTuner":{"discoveryTuner":%q}}}}`, setting)
			case "FlowTunerHeader":
				headers++
				if op.Variables["flowConfigId"] == "alpha" {
					return `{"data":{"flowConfig":{"id":"alpha","title":"Alpha"}}}`
				}
				return `{"data":null,"errors":[{"message":"fixture"}]}`
			default:
				t.Fatal("unexpected operation")
			}
			return ""
		})
		mix := c.NewFlowSession()
		mix.reported = "alpha"
		opts, err := mix.Tuners(t.Context())
		if len(opts) != 1 || opts[0].ID != "alpha" {
			t.Fatal(opts, err)
		}
		if setting == "ALPHA" && (headers != 1 || err != nil) || setting == "BETA" && (headers != 2 || err == nil) {
			t.Fatal(setting, headers, err)
		}
	}
}
