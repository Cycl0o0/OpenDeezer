package deezer

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestPlaylistMove(t *testing.T) {
	const ok = `{"error":[],"results":true}`
	const stale = `{"error":{"VALID_TOKEN_REQUIRED":"expired"},"results":{}}`
	before := []string{"10", "11", "12"}
	after := []string{"11", "12", "10"}
	initial := string(gwTracksPage(10, 3))
	final := `{"error":[],"results":{"total":3,"data":[{"SNG_ID":"11"},{"SNG_ID":"12"},{"SNG_ID":"10"}]}}`
	for _, tc := range []struct {
		name, reply, readback string
		want                  error
	}{
		{"verified", ok, final, nil},
		{"307", ok, final, ErrPlaylistUnconfirmed},
		{"308", ok, final, ErrPlaylistUnconfirmed},
		{"lost", "", final, ErrPlaylistUnconfirmed},
		{"wrong type", `{"error":[],"results":"true"}`, final, ErrPlaylistUnconfirmed},
		{"malformed", `{"error":[],"results":`, final, ErrPlaylistUnconfirmed},
		{"missing envelope", `{"results":true}`, final, ErrPlaylistUnconfirmed},
		{"negative", `{"error":[],"results":false}`, initial, ErrPlaylistUnconfirmed},
		{"token in text", `{"error":{"OTHER":"TOKEN"},"results":true}`, final, ErrPlaylistUnconfirmed},
		{"conflict", ok, initial, ErrPlaylistChanged},
		{"permission", `{"error":{"PERMISSION_DENIED":"denied"}}`, initial, ErrPlaylistReadOnly},
		{"partial after", ok, string(gwTracksPage(10, 2)), ErrPlaylistUnconfirmed},
		{"failed read", ok, "", ErrPlaylistUnconfirmed},
		{"token plus result", `{"error":{"VALID_TOKEN_REQUIRED":"expired"},"results":true}`, final, ErrPlaylistUnconfirmed},
		{"refresh", stale, final, nil},
		{"refresh, other words", `{"error":{"GATEWAY_ERROR":"invalid api token"},"results":{}}`, final, nil},
		{"other gateway error", `{"error":{"GATEWAY_ERROR":"api token"},"results":{}}`, final, ErrPlaylistUnconfirmed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writes, reads := 0, 0
			var c *Client
			c, calls := collabClient(t, "42", func(method, body string) ([]byte, error) {
				switch method {
				case "deezer.pagePlaylist":
					return []byte(strings.Replace(string(gwPlaylistPage("900", "1", `"42"`)), `"NB_SONG":50`, `"NB_SONG":3`, 1)), nil
				case "playlist.getSongs":
					reads++
					if writes == 0 || strings.HasPrefix(tc.name, "refresh") && writes == 1 {
						return []byte(initial), nil
					}
					return []byte(tc.readback), nil
				case "playlist.updateOrder":
					writes++
					if body != `{"playlist_id":"900","position":"0","order":["11","12","10"]}` {
						t.Fatal(body)
					}
					if strings.HasPrefix(tc.name, "refresh") {
						if writes == 2 {
							return []byte(ok), nil
						}
						c.mu.Lock()
						c.apiToken = "refreshed"
						c.mu.Unlock()
					}
					if tc.reply == "" {
						return nil, io.ErrUnexpectedEOF
					}
					return []byte(tc.reply), nil
				}
				t.Fatalf("unexpected %s", method)
				return nil, nil
			})
			c.rootID = "40"
			// A redirect can replay the POST inside http.Client.Do before
			// the editor has a chance to check the reply or read back.
			if tc.name == "307" || tc.name == "308" {
				base := c.http.Transport
				c.SetTransport(rtFunc(func(req *http.Request) (*http.Response, error) {
					resp, err := base.RoundTrip(req)
					if req.URL.Query().Get("method") == "playlist.updateOrder" && writes == 1 {
						resp.StatusCode = http.StatusTemporaryRedirect
						if tc.name == "308" {
							resp.StatusCode = http.StatusPermanentRedirect
						}
						resp.Header.Set("Location", req.URL.String())
					}
					return resp, err
				}))
			}
			observed, err := c.PlaylistEditor().MoveTrack("900", before, 0, 2, nil)
			attempts := 1
			if strings.HasPrefix(tc.name, "refresh") {
				attempts++
			}
			if !errors.Is(err, tc.want) || writes != attempts || reads != attempts+1 || countCalls(*calls, "deezer.pagePlaylist") != reads {
				t.Fatalf("err %v writes %d reads %d calls %v", err, writes, reads, *calls)
			}
			if tc.readback == final && !slices.Equal(observed, after) || tc.readback == initial && !slices.Equal(observed, before) {
				t.Fatalf("observed %v", observed)
			}
			if !slices.Equal(before, []string{"10", "11", "12"}) {
				t.Fatal("mutated selection")
			}
		})
	}
}

func TestPlaylistMoveGuards(t *testing.T) {
	for _, name := range []string{"repeated selection", "repeated server", "bad id", "oversize", "lost access", "partial", "new order", "unknown song", "wrong count", "listener", "replaced", "no move", "out of range", "token race"} {
		t.Run(name, func(t *testing.T) {
			ids := []string{"10", "11", "12"}
			from, to := 2, 0
			active := true
			var c *Client
			writes := 0
			c, calls := collabClient(t, "42", func(method, body string) ([]byte, error) {
				switch method {
				case "deezer.pagePlaylist":
					owner := `"42"`
					if name == "lost access" {
						owner = `"401"`
					}
					return []byte(strings.Replace(string(gwPlaylistPage("900", "1", owner)), `"NB_SONG":50`, `"NB_SONG":3`, 1)), nil
				case "playlist.getSongs":
					page := string(gwTracksPage(10, 3))
					switch name {
					case "repeated server":
						page = strings.Replace(page, `"12"`, `"11"`, 1)
					case "unknown song":
						page = strings.Replace(page, `"12"`, `"0"`, 1)
					case "partial":
						page = string(gwTracksPage(10, 2))
					case "wrong count":
						page = strings.Replace(page, `"data":`, `"total":4,"data":`, 1)
					case "new order":
						page = string(gwTracksPage(11, 3))
					case "listener":
						c.mu.Lock()
						c.userID = "43"
						c.mu.Unlock()
					case "replaced":
						active = false
					case "token race":
						if writes == 1 {
							page = string(gwTracksPage(11, 3))
						}
					}
					return []byte(page), nil
				case "playlist.updateOrder":
					writes++
					if name != "token race" || writes > 1 {
						t.Fatal("unsafe submission", body)
					}
					if body != `{"playlist_id":"900","position":"0","order":["12","10","11"]}` {
						t.Fatal(body)
					}
					c.mu.Lock()
					c.apiToken = "new"
					c.mu.Unlock()
					return []byte(`{"error":{"VALID_TOKEN_REQUIRED":"expired"},"results":{}}`), nil
				}
				t.Fatal(method)
				return nil, nil
			})
			c.rootID = "40"
			switch name {
			case "repeated selection":
				ids[1] = "10"
			case "bad id":
				ids[2] = "-1"
			case "oversize":
				for i := 13; i <= 50; i++ {
					ids = append(ids, fmt.Sprint(i))
				}
			case "no move":
				from = to
			case "out of range":
				to = 3
			}
			_, err := c.PlaylistEditor().MoveTrack("900", ids, from, to, func() bool { return active })
			if err == nil {
				t.Fatal("accepted invalid move")
			}
			if name == "token race" && (writes != 1 || !errors.Is(err, ErrPlaylistChanged)) {
				t.Fatal(err, *calls)
			}
			if name == "repeated selection" && (!errors.Is(err, ErrPlaylistDuplicates) || len(*calls) != 0) {
				t.Fatal(err, *calls)
			}
		})
	}
}

func TestPlaylistMoveFullPage(t *testing.T) {
	var ids []string
	for n := 1; n <= 40; n++ {
		ids = append(ids, fmt.Sprint(n))
	}
	expected := append(slices.Clone(ids[1:]), "1")
	written := false
	c, _ := collabClient(t, "42", func(method, body string) ([]byte, error) {
		switch method {
		case "deezer.pagePlaylist":
			return []byte(strings.Replace(string(gwPlaylistPage("900", "1", `"42"`)), `"NB_SONG":50`, `"NB_SONG":40`, 1)), nil
		case "playlist.getSongs":
			if written {
				rows := make([]map[string]string, len(expected))
				for i, id := range expected {
					rows[i] = map[string]string{"SNG_ID": id}
				}
				return json.Marshal(map[string]any{"error": []string{}, "results": map[string]any{"data": rows, "total": 40}})
			}
			return gwTracksPage(1, 40), nil
		case "playlist.updateOrder":
			var cmd struct{ Order []string }
			if written || json.Unmarshal([]byte(body), &cmd) != nil || !slices.Equal(cmd.Order, expected) {
				t.Fatal(body)
			}
			written = true
			return []byte(`{"error":[],"results":true}`), nil
		}
		t.Fatal(method)
		return nil, nil
	})
	c.rootID = "40"
	actual, err := c.PlaylistEditor().MoveTrack("900", ids, 0, 39, nil)
	if err != nil || !written || !slices.Equal(actual, expected) {
		t.Fatal(actual, err)
	}
}
