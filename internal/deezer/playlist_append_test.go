package deezer

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer/pipe"
)

func TestPlaylistAppendConfirmation(t *testing.T) {
	var c *Client
	var edits int
	var access, result = "2", "true"
	var change, switchProfile bool
	c, calls := collabClient(t, "42", func(method, body string) ([]byte, error) {
		switch method {
		case "deezer.pagePlaylist":
			return []byte(strings.Replace(string(gwPlaylistPage("900", access, `"77"`)), `"NB_SONG":50`, `"NB_SONG":2`, 1)), nil
		case "playlist.getSongs":
			if switchProfile {
				c.mu.Lock()
				c.userID = "43"
				c.mu.Unlock()
			}
			if change {
				return gwTracksPage(44, 2), nil
			}
			return gwTracksPage(10, 2), nil
		case "playlist.addSongs":
			edits++
			return []byte(`{"error":[],"results":` + result + `}`), nil
		}
		t.Fatalf("unexpected method %s", method)
		return nil, nil
	})
	c.rootID = "40"
	editor := c.PlaylistEditor()
	ids := []string{"11", "12", "11", "12"}
	plan, err := editor.PrepareAppend("900", ids)
	if err != nil || plan.Duplicates() != 3 || edits != 0 {
		t.Fatal(err, edits)
	}
	ids[0] = "99"
	if !errors.Is(plan.Apply(false), ErrPlaylistDuplicates) || edits != 0 {
		t.Fatal("unreviewed duplicates")
	}
	if err := plan.Apply(true); err != nil || edits != 1 {
		t.Fatal(err, edits)
	}
	sent := (*calls)[len(*calls)-1].body
	if sent != `{"playlist_id":"900","songs":[["11",0],["12",0],["11",0],["12",0]],"offset":-1}` {
		t.Fatal(sent)
	}
	if plan.Apply(true) == nil || edits != 1 {
		t.Fatal("double submit")
	}
	plan, err = editor.PrepareAppend("900", []string{"11"})
	if err != nil {
		t.Fatal(err)
	}
	change = true
	if !errors.Is(plan.Apply(true), ErrPlaylistChanged) || edits != 1 {
		t.Fatal("confirmation applied to another snapshot")
	}
	access = "0"
	if _, err = editor.PrepareAppend("900", []string{"99"}); !errors.Is(err, ErrPlaylistReadOnly) {
		t.Fatal(err)
	}
	access = "2"
	for _, bad := range []string{"false", "null", `{}`, `"false"`} {
		result = bad
		plan, err = editor.PrepareAppend("900", []string{"99"})
		if err != nil || plan.Duplicates() != 0 {
			t.Fatal(err)
		}
		if !errors.Is(plan.Apply(false), ErrPlaylistUnconfirmed) {
			t.Fatal(bad)
		}
		if plan.Apply(false) == nil {
			t.Fatal("replayed unacknowledged add")
		}
	}
	if edits != 5 {
		t.Fatal(edits)
	}
	switchProfile = true
	if _, err = editor.PrepareAppend("900", []string{"10"}); err == nil || edits != 5 {
		t.Fatal("listener switch")
	}
}

func TestPlaylistAppendIncomplete(t *testing.T) {
	for _, bad := range []string{`{"error":[],"results":{}}`, `{"error":[],"results":{"data":[]}}`, `{"error":[],"results":{"data":[{},{}]}}`} {
		c, calls := collabClient(t, "42", func(method, body string) ([]byte, error) {
			if method == "deezer.pagePlaylist" {
				return gwPlaylistPage("900", "1", "42"), nil
			}
			if method == "playlist.getSongs" {
				return []byte(bad), nil
			}
			t.Fatal(method)
			return nil, nil
		})
		c.rootID = "42"
		e := c.PlaylistEditor()
		for _, ids := range [][]string{nil, {"0"}, {"1", "bad"}, {"-10"}, make([]string, maxTracks+1)} {
			if _, err := e.PrepareAppend("900", ids); err == nil || len(*calls) != 0 {
				t.Fatal("invalid batch reached service")
			}
		}
		if _, err := e.PrepareAppend("900", []string{"777"}); err == nil {
			t.Fatal("partial membership treated as complete")
		}
	}
}

func TestPlaylistAlbumTrackIDs(t *testing.T) {
	_, c := newFakeListeners(t, "42")
	for _, in := range []string{`{}`, `{"data":[]}`, `{"data":[{"id":7}],"total":2}`, `{"data":[{"id":7}],"next":"more"}`, `{"data":[{"id":0}]}`, `{"data":[{"id":7},{"id":7},{"id":6}],"total":3}`} {
		c.SetTransport(rtFunc(func(req *http.Request) (*http.Response, error) {
			if req.Method != "GET" || req.URL.Path != "/album/90/tracks" {
				t.Fatal(req.URL.Path)
			}
			return jsonResponse([]byte(in)), nil
		}))
		ids, err := c.PlaylistEditor().AlbumTrackIDs("90")
		if strings.Contains(in, `"total":3`) {
			if err != nil || fmt.Sprint(ids) != "[7 7 6]" {
				t.Fatal(ids, err)
			}
		} else if err == nil {
			t.Fatal("accepted", in)
		}
	}
}

func TestPlaylistAppendReadsPastFirstPageAndDoesNotRetry(t *testing.T) {
	var pages, writes int
	c, _ := collabClient(t, "42", func(method, body string) ([]byte, error) {
		switch method {
		case "deezer.pagePlaylist":
			return []byte(strings.Replace(string(gwPlaylistPage("900", "1", "42")), `"NB_SONG":50`, fmt.Sprintf(`"NB_SONG":%d`, pageSize+1), 1)), nil
		case "playlist.getSongs":
			pages++
			if strings.Contains(body, fmt.Sprintf(`"start":%d`, pageSize)) {
				return gwTracksPage(pageSize+1, 1), nil
			}
			return gwTracksPage(1, pageSize), nil
		case "playlist.addSongs":
			writes++
			return nil, errors.New("fake lost reply")
		default:
			t.Fatal(method)
			return nil, nil
		}
	})
	c.rootID = "42"
	editor := c.PlaylistEditor()
	plan, err := editor.PrepareAppend("900", []string{fmt.Sprint(pageSize + 1)})
	if err != nil || pages != 2 || plan.Duplicates() != 1 || writes != 0 {
		t.Fatal(pages, writes, err)
	}
	copyOfPlan := *plan
	if !errors.Is(plan.Apply(true), ErrPlaylistUnconfirmed) || writes != 1 {
		t.Fatal("transport failure was replayed", writes)
	}
	if copyOfPlan.Apply(true) == nil || writes != 1 {
		t.Fatal("copied plan replayed a write")
	}
}

func TestPlaylistCreateWithTracksPreflight(t *testing.T) {
	_, editor := fakePlaylistEditor(t, func(pipe.Request) string {
		t.Fatal("unreviewed or invalid queue created a playlist")
		return ""
	})
	settings := PlaylistSettings{Title: "Queue", Visibility: PlaylistPrivate}
	if id, err := editor.CreateWithTracks(settings, []string{"3", "3"}, false); id != "" || !errors.Is(err, ErrPlaylistDuplicates) {
		t.Fatal(id, err)
	}
	for _, input := range [][]string{nil, {"1", "0"}, {"1", "podcast"}, make([]string, maxTracks+1)} {
		if id, err := editor.CreateWithTracks(settings, input, true); err == nil || id != "" {
			t.Fatal(id, err)
		}
	}
}

func TestPlaylistAlbumFullPageNeedsAnEnd(t *testing.T) {
	_, c := newFakeListeners(t, "42")
	page := `{"data":[` + strings.Repeat(`{"id":91},`, albumPageSize-1) + `{"id":92}]`
	var calls int
	c.SetTransport(rtFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		switch calls {
		case 1:
			return jsonResponse([]byte(page + "}")), nil
		case 2:
			return jsonResponse([]byte(page + `,"next":"more","total":101}`)), nil
		case 3:
			if req.URL.Query().Get("index") != "100" {
				t.Fatal(req.URL.Path)
			}
			return jsonResponse([]byte(`{"data":[{"id":93}],"total":101}`)), nil
		default:
			t.Fatal("unexpected page")
			return nil, nil
		}
	}))
	editor := c.PlaylistEditor()
	if _, err := editor.AlbumTrackIDs("90"); err == nil {
		t.Fatal("unconfirmed full page")
	}
	ids, err := editor.AlbumTrackIDs("90")
	if err != nil || len(ids) != 101 || ids[99] != "92" || ids[100] != "93" {
		t.Fatal(ids, err)
	}
}
