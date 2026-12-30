package deezer

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer/pipe"
)

func TestPipeCredentialIsolationAndFamilyRetry(t *testing.T) {
	f, c := newFakeListeners(t, "2")
	auth, ops := 0, 0
	c.SetTransport(rtFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "auth.deezer.com":
			auth++
			_, sid, _ := strings.Cut(r.Header.Get("Cookie"), "sid=")
			f.mu.Lock()
			uid := f.user[sid]
			f.mu.Unlock()
			return jsonResponse([]byte(fmt.Sprintf(`{"jwt":"fake-%s-%s"}`, uid, sid))), nil
		case "pipe.deezer.com":
			ops++
			if r.Header.Get("Authorization") != "Bearer fake-"+c.UserID()+"-"+c.current().sid {
				t.Fatal("stale bearer")
			}
			if ops == 1 {
				denied := jsonResponse([]byte(`{}`))
				denied.StatusCode = 401
				return denied, nil
			}
			return jsonResponse([]byte(`{"data":{"ok":true}}`)), nil
		default:
			return f.RoundTrip(r)
		}
	}))
	op := pipe.Request{OperationName: "Fixture", Query: "query Fixture { ok }"}
	var data struct{ OK bool }
	if err := c.GraphQL(t.Context(), op, &data); err != nil || !data.OK || ops != 2 || auth != 2 || c.UserID() != "2" {
		t.Fatal("failed explicit renewal", err)
	}
	old := c.current()
	if err := c.SwitchProfile("3"); err != nil {
		t.Fatal(err)
	}
	if err := c.graphAttempt(t.Context(), old, op, &data); !errors.Is(err, errListenerChanged) {
		t.Fatal("old operation crossed Family switch", err)
	}
	if err := c.GraphQL(t.Context(), op, &data); err != nil || auth != 3 || ops != 3 {
		t.Fatal("new profile reused old token", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := c.GraphQL(ctx, op, &data); err != context.Canceled || ops != 3 {
		t.Fatal("request ignored cancellation")
	}
}

func TestGraphQLRefusedRenewalDoesNotFallBack(t *testing.T) {
	f, c := newFakeListeners(t, "2")
	f.refuse(true)
	writes := 0
	c.SetTransport(rtFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "auth.deezer.com":
			return jsonResponse([]byte(`{"jwt":"dummy"}`)), nil
		case "pipe.deezer.com":
			writes++
			resp := jsonResponse([]byte(`{}`))
			resp.StatusCode = 401
			return resp, nil
		default:
			return f.RoundTrip(r)
		}
	}))
	if err := c.GraphQL(t.Context(), pipe.Request{OperationName: "Artist", Query: "query Artist { ok }"}, &struct{}{}); !errors.Is(err, ErrProfileUnavailable) || writes != 1 || c.UserID() != "2" {
		t.Fatalf("profile changed on refused renewal: calls %d, err %v", writes, err)
	}
}
