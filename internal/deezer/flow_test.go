package deezer

import (
	"fmt"
	"net/http"
	"testing"
)

func TestFlowHistoryAndDryBatches(t *testing.T) {
	_, c := newFakeListeners(t, "42")
	replies := []string{
		`{"data":[{"SNG_ID":"7","SNG_TITLE":"first"},{"SNG_ID":7},{"SNG_ID":"8"},{},{"SNG_ID":0}]}`,
		`[{"SNG_ID":7},{"SNG_ID":8}]`,
		`{"data":[{"SNG_ID":"9"},{"SNG_ID":7},{"SNG_ID":9}]}`,
		`[{"SNG_ID":"7"}]`, `[{"SNG_ID":8}]`, `[{"SNG_ID":9}]`,
		`[]`,
		`[{"SNG_ID":7}]`,
	}
	calls := 0
	c.SetTransport(rtFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Query().Get("method") != "radio.getUserRadio" || calls >= len(replies) {
			t.Fatalf("unexpected Flow request #%d", calls+1)
		}
		data := replies[calls]
		calls++
		return jsonResponse([]byte(`{"error":[],"results":` + data + `}`)), nil
	}))
	check := func(fetch func() ([]Track, error), want string, n int) {
		t.Helper()
		rows, err := fetch()
		var ids []string
		for _, row := range rows {
			ids = append(ids, row.ID)
		}
		if err != nil || fmt.Sprint(ids) != want || calls != n {
			t.Fatalf("ids %v, error %v, calls %d", ids, err, calls)
		}
		if n == 1 && rows[0].Name != "first" {
			t.Fatal("lost original metadata")
		}
	}
	check(c.Flow, "[7 8]", 1)
	check(c.FlowMore, "[9]", 3)
	check(c.FlowMore, "[]", 6)
	check(c.FlowMore, "[]", 7)
	check(c.Flow, "[7]", 8)
}

func TestFlowProfileChangeDuringBatch(t *testing.T) {
	_, c := newFakeListeners(t, "42")
	mix := c.NewFlowSession()
	calls := 0
	c.SetTransport(rtFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		c.mu.Lock()
		c.userID = "43"
		c.mu.Unlock()
		return jsonResponse([]byte(`{"error":[],"results":[{"SNG_ID":10}]}`)), nil
	}))
	for range 2 {
		if rows, err := mix.Next(); err == nil || len(rows) != 0 {
			t.Fatalf("listener changed: %v %v", rows, err)
		}
	}
	if calls != 1 || mix.Current() {
		t.Fatalf("stale session issued %d requests", calls)
	}
}

func TestFlowIndependentSessions(t *testing.T) {
	_, c := newFakeListeners(t, "42")
	c.SetTransport(rtFunc(func(*http.Request) (*http.Response, error) {
		return jsonResponse([]byte(`{"error":[],"results":[{"SNG_ID":11}]}`)), nil
	}))
	a, b := c.NewFlowSession(), c.NewFlowSession()
	for _, s := range []*FlowSession{a, b} {
		rows, err := s.Next()
		if err != nil || len(rows) != 1 {
			t.Fatal(rows, err)
		}
	}
}

func TestFlowMoreBeforeLogin(t *testing.T) {
	c := New("")
	if _, err := c.FlowMore(); err == nil {
		t.Fatal("anonymous refill")
	}
	c.mu.Lock()
	c.setSession(session{rootID: "42", userID: "42", apiToken: "fixture"})
	c.mu.Unlock()
	c.SetTransport(rtFunc(func(*http.Request) (*http.Response, error) {
		return jsonResponse([]byte(`{"error":[],"results":[{"SNG_ID":17}]}`)), nil
	}))
	if rows, err := c.FlowMore(); err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
}

func TestFlowLongHistoryAndConcurrentCalls(t *testing.T) {
	_, c := newFakeListeners(t, "42")
	mix := c.NewFlowSession()
	var calls int
	c.SetTransport(rtFunc(func(*http.Request) (*http.Response, error) {
		calls++
		return jsonResponse([]byte(fmt.Sprintf(`{"error":[],"results":[{"SNG_ID":1},{"SNG_ID":%d}]}`, calls))), nil
	}))
	const batches = 130
	results := make(chan []Track, batches)
	for range batches {
		go func() {
			rows, err := mix.Next()
			if err != nil {
				t.Error(err)
			}
			results <- rows
		}()
	}
	ids := make(map[string]bool)
	for range batches {
		rows := <-results
		if len(rows) != 1 || ids[rows[0].ID] {
			t.Fatalf("duplicate or empty batch: %v", rows)
		}
		ids[rows[0].ID] = true
	}
	if len(ids) != batches || !ids["1"] {
		t.Fatal("lost rows")
	}
}
