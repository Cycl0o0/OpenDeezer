package odmobile

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/nativelibrary"
)

func TestPlaylistMoveJSON(t *testing.T) {
	c := fakeMobileClient(t, "500")
	mu.Lock()
	old := client
	client = c
	mu.Unlock()
	t.Cleanup(func() { mu.Lock(); client = old; mu.Unlock() })
	listener := LibraryListener()
	writes := 0
	replace, stuck := false, false
	c.SetTransport(mobileRTFunc(func(r *http.Request) (*http.Response, error) {
		var body string
		switch r.URL.Query().Get("method") {
		case "deezer.pagePlaylist":
			body = `{"error":[],"results":{"DATA":{"PLAYLIST_ID":"900","NB_SONG":2,"STATUS":1,"PARENT_USER_ID":"500"}}}`
		case "playlist.getSongs":
			body = `{"error":[],"results":{"data":[{"SNG_ID":"10"},{"SNG_ID":"11"}]}}`
			if writes > 0 && !stuck {
				body = `{"error":[],"results":{"data":[{"SNG_ID":"11"},{"SNG_ID":"10"}]}}`
			}
			if replace {
				mu.Lock()
				client = old
				mu.Unlock()
			}
		case "playlist.updateOrder":
			writes++
			body = `{"error":[],"results":true}`
		default:
			t.Fatal(r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
	call := func(req, status string) {
		t.Helper()
		var result nativelibrary.PlaylistResult
		raw := PlaylistFormJSON(listener, req)
		if json.Unmarshal([]byte(raw), &result) != nil || result.Status != status || result.Token != "" {
			t.Fatal(raw)
		}
		if status == "ok" && !slices.Equal(result.Order, []string{"11", "10"}) {
			t.Fatal(raw)
		}
		if status == "listener" && result.Order != nil {
			t.Fatal("old rows leaked")
		}
	}
	const move = `{"action":"move","id":"900","tracks":["10","11"],"from":0,"to":1}`
	call(strings.Replace(move, `"from":0,`, "", 1), "invalid")
	call(strings.Replace(move, `"to":1`, `"to":null`, 1), "invalid")
	call(strings.Replace(move, `"11"`, `"10"`, 1), "repeated")
	call(strings.Replace(move, `"from":0`, `"token":"x","from":0`, 1), "invalid")
	stuck = true
	call(move, "differs")
	writes, stuck = 0, false
	call(move, "ok")
	call(move, "changed")
	replace = true
	call(strings.Replace(move, `"10","11"`, `"11","10"`, 1), "listener")
	if writes != 1 {
		t.Fatal("writes", writes)
	}
}
