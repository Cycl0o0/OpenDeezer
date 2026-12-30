package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
)

func TestDesktopReviewExpiresOnReplacement(t *testing.T) {
	old := curClient()
	t.Cleanup(func() { setClient(old) })
	c := fakeCoreClient(t, "42")
	setClient(c)
	listener := session.OwnerOf(c).Key()
	reads := 0
	c.SetTransport(coreRTFunc(func(r *http.Request) (*http.Response, error) {
		var body string
		switch r.URL.Path {
		case "/login/renew":
			body = `{"jwt":"synthetic"}`
		case "/api":
			var op struct{ OperationName string }
			if err := json.NewDecoder(r.Body).Decode(&op); err != nil || op.OperationName != "ArtistExclusionsTab" {
				t.Fatal(op, err)
			}
			reads++
			body = `{"data":{"me":{"id":"42","bannedFromRecommendation":{"artists":{"edges":[],"pageInfo":{"hasNextPage":false}}}}}}`
		default:
			t.Fatal("unexpected request")
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
	before := engineQueueVersion()
	open := `{"action":"open","tab":"excludedArtists"}`
	page := flowSessions.Recommendations(accessFlow, listener, open)
	if page.Status != "ok" || page.Handle == "" || page.Items == nil || len(page.Items) != 0 || page.More {
		t.Fatal(page)
	}
	closePage := fmt.Sprintf(`{"action":"close","tab":"excludedArtists","handle":%q}`, page.Handle)
	if r := flowSessions.Recommendations(accessFlow, "wrong", closePage); r.Status != "listener" {
		t.Fatal(r)
	}
	if r := flowSessions.Recommendations(accessFlow, listener, closePage); r.Status != "ok" {
		t.Fatal(r)
	}
	if r := flowSessions.Recommendations(accessFlow, listener, closePage); r.Status != "stale" {
		t.Fatal(r)
	}
	if reads != 1 || before != engineQueueVersion() {
		t.Fatal("unexpected read or queue edit")
	}
}
