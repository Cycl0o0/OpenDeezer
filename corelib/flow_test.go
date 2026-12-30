package main

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
)

func TestNativeFlowActivationAndRelogin(t *testing.T) {
	resetEngineQueue()
	old := curClient()
	t.Cleanup(func() { setClient(old); resetEngineQueue() })
	c := fakeCoreClient(t, "42")
	setClient(c)
	c.SetTransport(coreRTFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"error":[],"results":{"data":[{"SNG_ID":"31"},{"SNG_ID":"31"},{"SNG_ID":"32"}],"tuner":"mix"}}`))}, nil
	}))
	key := session.OwnerOf(c).Key()
	preview := flowRequest(key, `{"action":"start"}`)
	if preview.Status != "ok" || len(preview.Tracks) != 2 {
		t.Fatal(preview)
	}
	before := engineQueueVersion()
	action := fmt.Sprintf(`{"action":"activate","handle":%q,"version":%d,"index":1}`, preview.Handle, before)
	bound := flowRequest(key, action)
	if bound.Status != "ok" || bound.Version != before+1 || engineQueueIndex() != 1 {
		t.Fatal(bound)
	}
	if result := flowRequest(key, action); result.Status != "changed" {
		t.Fatal("double activation", result)
	}
	setClient(fakeCoreClient(t, "42"))
	if r := flowRequest(key, fmt.Sprintf(`{"action":"ban","handle":%q,"track":"31","confirmed":true}`, preview.Handle)); r.Status != "changed" {
		t.Fatal("retained old feedback after login", r)
	}
	if engineQueueVersion() != bound.Version {
		t.Fatal("preferences changed playback")
	}
}
