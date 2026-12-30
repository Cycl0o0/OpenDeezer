package odmobile

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/nativelibrary"
)

func TestPlaylistAdditionJSON(t *testing.T) {
	c := fakeMobileClient(t, "500")
	mu.Lock()
	old := client
	client = c
	mu.Unlock()
	t.Cleanup(func() { mu.Lock(); client = old; mu.Unlock() })
	listener := LibraryListener()
	existing := "10"
	var writes []string
	c.SetTransport(mobileRTFunc(func(r *http.Request) (*http.Response, error) {
		var body string
		switch r.URL.Query().Get("method") {
		case "deezer.pagePlaylist":
			body = `{"error":[],"results":{"DATA":{"PLAYLIST_ID":"900","TITLE":"Test","NB_SONG":1,"STATUS":1,"PARENT_USER_ID":"500"},"SONGS":{"data":[]}}}`
		case "playlist.getSongs":
			body = `{"error":{},"results":{"data":[{"SNG_ID":"` + existing + `","SNG_TITLE":"Song","DURATION":"100","ART_ID":"7","ART_NAME":"A","ALB_TITLE":"Alb"}]}}`
		case "playlist.addSongs":
			b, _ := io.ReadAll(r.Body)
			writes = append(writes, string(b))
			body = `{"error":[],"results":true}`
		default:
			switch r.URL.Path {
			case "/album/87/tracks":
				body = `{"total":2,"data":[{"id":10},{"id":11}]}`
			case "/login/renew":
				body = `{"jwt":"synthetic"}`
			case "/api":
				body = `{"data":{"createPlaylist":{"playlist":{"id":"43","title":"Saved","description":"","isPrivate":true,"isCollaborative":false}}}}`
			default:
				t.Fatalf("unexpected request %s", r.URL.Path)
			}
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
	call := func(req, status string) string {
		t.Helper()
		var reply nativelibrary.PlaylistResult
		raw := PlaylistFormJSON(listener, req)
		if json.Unmarshal([]byte(raw), &reply) != nil || reply.Status != status {
			t.Fatalf("%s: got %s, want %s", req, raw, status)
		}
		if status == "duplicates" && (reply.Token == "" || reply.Repeats != 1) {
			t.Fatal(raw)
		}
		return reply.Token
	}
	confirm := func(token string) string { return `{"action":"confirm","token":"` + token + `"}` }
	const appendRequest = `{"action":"append","id":"900","tracks":["11","10"]}`
	token := call(appendRequest, "duplicates")
	call(`{"action":"confirm","token":"`+token+`","tracks":["12"]}`, "invalid")
	call(`{"action":"cancel","token":"`+token+`"}`, "cancelled")
	call(confirm(token), "changed")
	token = call(appendRequest, "duplicates")
	existing = "12"
	call(confirm(token), "changed")
	existing = "10"
	token = call(appendRequest, "duplicates")
	album := call(`{"action":"append","id":"900","album":"87"}`, "duplicates")
	call(confirm(token), "changed")
	if len(writes) != 0 {
		t.Fatal(writes)
	}
	call(confirm(album), "ok")
	call(confirm(album), "changed")
	token = call(appendRequest, "duplicates")
	replacement := fakeMobileClient(t, "500")
	mu.Lock()
	client = replacement
	mu.Unlock()
	call(confirm(token), "changed")
	mu.Lock()
	client = c
	mu.Unlock()
	call(`{"action":"cancel","token":"`+token+`"}`, "cancelled")
	call(`{"action":"append","id":"900","tracks":["14"]}`, "ok")
	if len(writes) != 2 || !strings.Contains(writes[0], `"songs":[["10",0],["11",0]]`) {
		t.Fatal(writes)
	}
	const queue = `{"action":"createWithTracks","settings":{"title":"Saved","description":"","visibility":"private"},"tracks":["21","21","20"]}`
	token = call(queue, "duplicates")
	call(confirm(token), "ok")
	call(confirm(token), "changed")
	if len(writes) != 3 || !strings.Contains(writes[2], `"songs":[["21",0],["21",0],["20",0]]`) {
		t.Fatal(writes)
	}
}
