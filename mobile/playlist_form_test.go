package odmobile

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/nativelibrary"
)

func TestPlaylistFormJSON(t *testing.T) {
	c := fakeMobileClient(t, "500")
	mu.Lock()
	old := client
	client = c
	mu.Unlock()
	t.Cleanup(func() { mu.Lock(); client = old; mu.Unlock() })
	listener := LibraryListener()
	replacement := fakeMobileClient(t, "501")
	replaceOnRead := false
	calls := 0
	writes := 0
	owner := "500"
	const fields = `"id":"43","title":"Saved","description":"","isPrivate":true,"isCollaborative":false`
	c.SetTransport(mobileRTFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		var body string
		switch r.URL.Host {
		case "auth.deezer.com":
			body = `{"jwt":"synthetic"}`
		case "pipe.deezer.com":
			var op struct{ OperationName string }
			if err := json.NewDecoder(r.Body).Decode(&op); err != nil {
				t.Fatal(err)
			}
			switch op.OperationName {
			case "PlaylistById":
				if replaceOnRead {
					mu.Lock()
					client = replacement
					mu.Unlock()
				}
				body = `{"data":{"playlistsByIds":[{` + fields + `,"owner":{"id":"` + owner + `"}}]}}`
			case "CreatePlaylist":
				writes++
				body = `{"data":{"createPlaylist":{"playlist":{` + fields + `}}}}`
			case "UpdatePlaylist":
				writes++
				body = `{"errors":[{"message":"sensitive failure"}]}`
			default:
				t.Fatal(op.OperationName)
			}
		default:
			t.Fatal("unexpected service")
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
	check := func(key, req, status string) nativelibrary.PlaylistResult {
		t.Helper()
		var got nativelibrary.PlaylistResult
		raw := PlaylistFormJSON(key, req)
		if json.Unmarshal([]byte(raw), &got) != nil || got.Status != status || strings.Contains(raw, "sensitive") {
			t.Fatalf("got %s, expected %s", raw, status)
		}
		return got
	}
	const read = `{"action":"details","id":"43"}`
	const settings = `{"title":"Saved","description":"","visibility":"private"}`
	check("wrong", read, "listener")
	for _, bad := range []string{"{", `{"action":"update","settings":` + settings + `}`, `{"action":"create","settings":{"title":"x","description":""}}`, `{"action":"create","settings":{"title":"x","visibility":"public"}}`} {
		check(listener, bad, "invalid")
	}
	if calls != 0 {
		t.Fatal("invalid input reached service")
	}
	got := check(listener, read, "ok")
	if got.Details == nil || got.Details.ID != "43" || got.Details.Settings.Visibility != "private" {
		t.Fatal(got)
	}
	update := func(status string) {
		before, _ := json.Marshal(got.Details)
		check(listener, `{"action":"update","before":`+string(before)+`,"settings":{"title":"Edited","description":"text","visibility":"public"}}`, status)
	}
	got.Details.Settings.Title = "stale"
	update("changed")
	got.Details.Settings.Title = "Saved"
	owner = "501"
	check(listener, read, "readonly")
	update("readonly")
	if writes != 0 {
		t.Fatal("stale or unauthorized write")
	}
	owner = "500"
	update("unconfirmed")
	if r := check(listener, `{"action":"create","settings":`+settings+`}`, "ok"); r.ID != "43" || writes != 2 {
		t.Fatal(r, writes)
	}
	replaceOnRead = true
	if got := check(listener, read, "listener"); got.Details != nil {
		t.Fatal("outgoing details leaked")
	}
}
