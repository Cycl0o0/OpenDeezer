package deezer

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer/pipe"
)

func TestAIContentFilter(t *testing.T) {
	for _, tc := range []struct {
		op, reply string
		want      bool
		failure   error
	}{
		{"IsFilterAIContentEnabled", `{"data":{"me":{"id":"2","settings":{"id":"9","isFilterAIContentEnabled":"false"}}}}`, false, nil},
		{"IsFilterAIContentEnabled", `{"data":{"me":{"id":2,"settings":{"id":9,"isFilterAIContentEnabled":true}}}}`, true, nil},
		{"IsFilterAIContentEnabled", `{"data":{"me":{"id":"3","settings":{"id":"9","isFilterAIContentEnabled":true}}}}`, false, ErrAIContentUnknown},
		{"IsFilterAIContentEnabled", `{"data":{"me":{"id":"2","settings":{"id":"9","isFilterAIContentEnabled":null}}}}`, false, ErrAIContentUnknown},
		{"IsFilterAIContentEnabled", `{"data":{"me":{"id":"2","settings":{"id":"9","isFilterAIContentEnabled":"0"}}}}`, false, ErrAIContentUnknown},
		{"EnableFilterAIContent", `{"data":{"enableFilterAIContent":{"__typename":"EnableFilterAIContentOutput","settings":{"id":"9","isFilterAIContentEnabled":"true"}}}}`, true, nil},
		{"DisableFilterAIContent", `{"data":{"disableFilterAIContent":{"__typename":"DisableFilterAIContentOutput","settings":{"id":"9","isFilterAIContentEnabled":true}}}}`, true, nil},
		{"EnableFilterAIContent", `{"data":{"enableFilterAIContent":{"__typename":"EnableFilterAIContentError","isEnableFilterAIContentFailed":true}}}`, false, ErrAIContentRejected},
		{"DisableFilterAIContent", `{"data":{"disableFilterAIContent":{"__typename":"DisableFilterAIContentError","isDisableFilterAIContentFailed":true}}}`, false, ErrAIContentRejected},
		{"DisableFilterAIContent", `{"data":{"disableFilterAIContent":{"__typename":"DisableFilterAIContentError","isDisableFilterAIContentFailed":false}}}`, false, ErrAIContentUnknown},
		{"EnableFilterAIContent", `{"data":{"enableFilterAIContent":{"__typename":"Future","settings":{"id":"9","isFilterAIContentEnabled":true}}}}`, false, ErrAIContentUnknown},
		{"EnableFilterAIContent", `{"data":{"enableFilterAIContent":{"__typename":"EnableFilterAIContentOutput","settings":{"id":"9"}}}}`, false, ErrAIContentUnknown},
		{"EnableFilterAIContent", `{"data":{"enableFilterAIContent":{"__typename":"EnableFilterAIContentOutput","settings":{"id":"9","isFilterAIContentEnabled":true}}},"errors":[{"message":"private"}]}`, false, pipe.ErrOperation},
	} {
		t.Run(tc.op, func(t *testing.T) {
			calls := 0
			c, _ := fakePlaylistEditor(t, func(op pipe.Request) string {
				calls++
				if op.OperationName != tc.op || op.Variables == nil || len(op.Variables) != 0 || !strings.Contains(op.Query, tc.op+" {") || strings.Contains(op.Query, "$") {
					t.Fatal(op)
				}
				return tc.reply
			})
			f := c.AIContentFilter()
			var got bool
			var err error
			if tc.op == "IsFilterAIContentEnabled" {
				got, err = f.Read(context.Background())
			} else {
				got, err = f.Set(context.Background(), tc.op == "EnableFilterAIContent")
			}
			if calls != 1 || !errors.Is(err, tc.failure) || got != tc.want {
				t.Fatal(calls, got, err)
			}
		})
	}
}

func TestAIContentFilterNoReplay(t *testing.T) {
	_, c := newFakeListeners(t, "2")
	filter := c.AIContentFilter()
	if err := c.SwitchProfile("3"); err != nil {
		t.Fatal(err)
	}
	if _, err := filter.Set(context.Background(), true); !errors.Is(err, errListenerChanged) {
		t.Fatal(err)
	}
	c.pipeToken = "synthetic"
	calls := 0
	c.SetTransport(rtFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		resp := jsonResponse([]byte(`{}`))
		resp.StatusCode = 401
		return resp, nil
	}))
	if _, err := c.AIContentFilter().Set(context.Background(), false); !errors.Is(err, pipe.ErrUnauthorized) || calls != 1 {
		t.Fatal(err, calls)
	}
}

func TestAIContentFilterFailedSwitchRevokesApproval(t *testing.T) {
	family, c := newFakeListeners(t, "2")
	before := c.AIContentFilter()
	family.refuse(true)
	var during AIContentFilter
	c.SetTransport(rtFunc(func(r *http.Request) (*http.Response, error) {
		// Native Settings can enter the engine while the login lock is held.
		during = c.AIContentFilter()
		return family.RoundTrip(r)
	}))
	if err := c.SwitchProfile("3"); err == nil || !before.listener.Current() {
		t.Fatal("expected a failed switch preserving the original listener")
	}
	c.pipeToken = "synthetic"
	calls := 0
	c.SetTransport(rtFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		return jsonResponse([]byte(`{"data":{}}`)), nil
	}))
	for _, filter := range []AIContentFilter{before, during} {
		if _, err := filter.Read(context.Background()); !errors.Is(err, errListenerChanged) || calls != 0 {
			t.Fatalf("stale read after refused switch: %v, %d requests", err, calls)
		}
		if _, err := filter.Set(context.Background(), true); !errors.Is(err, errListenerChanged) || calls != 0 {
			t.Fatalf("stale approval after refused switch: %v, %d requests", err, calls)
		}
	}
	if _, err := c.AIContentFilter().Set(context.Background(), true); !errors.Is(err, ErrAIContentUnknown) || calls != 1 {
		t.Fatalf("fresh handle: %v, %d requests", err, calls)
	}
}
