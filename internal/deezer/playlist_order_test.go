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
		{"conflict", ok, initial, ErrPlaylistOrderDiffers},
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
			wantReads := attempts + 1
			if tc.name == "partial after" {
				wantReads++ // asks for the row that is missing
			}
			if !errors.Is(err, tc.want) || errors.Is(err, ErrPlaylistOrderDiffers) != (tc.name == "conflict") ||
				writes != attempts || reads != wantReads || countCalls(*calls, "deezer.pagePlaylist") != attempts+1 {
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
				for i := 13; i <= PlaylistMoveLimit+10; i++ {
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
			if name == "oversize" && (!errors.Is(err, ErrPlaylistOrderLimit) || len(*calls) != 0) {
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

// longPlaylist is a playlist at Deezer, as recorded: a list sent for a move takes the
// place of as many songs at the beginning.
type longPlaylist struct {
	ids    []string
	sent   []int // the lengths of the lists
	answer int   // rows in one answer, 0 for all
	spoil  func(ids []string)
}

func (p *longPlaylist) client(t *testing.T) *Client {
	t.Helper()
	c, _ := collabClient(t, "42", func(method, body string) ([]byte, error) {
		switch method {
		case "deezer.pagePlaylist":
			return []byte(strings.Replace(string(gwPlaylistPage("900", "1", `"42"`)), `"NB_SONG":50`, fmt.Sprintf(`"NB_SONG":%d`, len(p.ids)), 1)), nil
		case "playlist.getSongs":
			var ask struct{ Start, Nb int }
			if err := json.Unmarshal([]byte(body), &ask); err != nil {
				t.Fatal(err)
			}
			if p.answer > 0 {
				ask.Nb = min(ask.Nb, p.answer)
			}
			rows := []map[string]string{}
			for _, id := range p.ids[ask.Start:min(len(p.ids), ask.Start+ask.Nb)] {
				rows = append(rows, map[string]string{"SNG_ID": id})
			}
			return json.Marshal(map[string]any{"error": []string{}, "results": map[string]any{"data": rows, "total": len(p.ids)}})
		case "playlist.updateOrder":
			var cmd map[string]any
			if err := json.Unmarshal([]byte(body), &cmd); err != nil {
				t.Fatal(err)
			}
			list, _ := cmd["order"].([]any)
			order := make([]string, len(list))
			for i, id := range list {
				order[i], _ = id.(string)
			}
			if len(cmd) != 3 || cmd["position"] != "0" || cmd["playlist_id"] != "900" || len(order) > len(p.ids) ||
				!slices.Equal(slices.Sorted(slices.Values(order)), slices.Sorted(slices.Values(p.ids[:len(order)]))) {
				t.Fatalf("not the beginning of the playlist: %s", body)
			}
			p.sent = append(p.sent, len(order))
			copy(p.ids, order)
			if p.spoil != nil {
				p.spoil(p.ids)
			}
			return []byte(`{"error":[],"results":true}`), nil
		}
		t.Fatal(method)
		return nil, nil
	})
	c.rootID = "40"
	return c
}

func numbered(n int) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = fmt.Sprint(i + 1)
	}
	return ids
}

// A song goes anywhere in a playlist of any length. What is sent is what the web player
// sends: whole pages of 40 from the first song on, or the whole playlist.
func TestPlaylistMoveLong(t *testing.T) {
	for _, tc := range []struct{ songs, from, to, sent int }{
		{2, 0, 1, 2}, {40, 0, 39, 40}, {41, 0, 39, 40}, {41, 40, 0, 41},
		{206, 0, 6, 40}, {206, 67, 1, 80}, {206, 1, 79, 80}, {206, 1, 80, 120}, {206, 159, 1, 160}, {206, 205, 0, 206}, {206, 0, 205, 206},
		{2000, 3, 1999, 2000}, {2000, 1200, 1100, 1240}, {PlaylistMoveLimit, PlaylistMoveLimit - 1, 0, PlaylistMoveLimit},
	} {
		for _, answer := range []int{0, 200} {
			name := fmt.Sprintf("%d of %d to %d, %d a time", tc.from, tc.songs, tc.to, answer)
			p := &longPlaylist{ids: numbered(tc.songs), answer: answer}
			before := numbered(tc.songs)
			want := slices.Insert(slices.Delete(numbered(tc.songs), tc.from, tc.from+1), tc.to, before[tc.from])
			got, err := p.client(t).PlaylistEditor().MoveTrack("900", before, tc.from, tc.to, nil)
			if err != nil || !slices.Equal(got, want) || !slices.Equal(p.ids, want) {
				t.Errorf("%s: %v", name, err)
			}
			if !slices.Equal(p.sent, []int{tc.sent}) {
				t.Errorf("%s: sent lists of %v, want %d", name, p.sent, tc.sent)
			}
		}
	}
}

// Deezer says yes and has another order afterwards. The caller hears that and gets the
// order as it is.
func TestPlaylistMoveElsewhere(t *testing.T) {
	for name, spoil := range map[string]func([]string){
		"in the list":    func(ids []string) { ids[2], ids[3] = ids[3], ids[2] },
		"after the list": func(ids []string) { ids[150], ids[151] = ids[151], ids[150] },
		"not moved":      func(ids []string) { copy(ids, numbered(len(ids))) },
		"a song twice":   func(ids []string) { ids[3] = ids[2] },
	} {
		p := &longPlaylist{ids: numbered(206), spoil: spoil}
		got, err := p.client(t).PlaylistEditor().MoveTrack("900", numbered(206), 0, 6, nil)
		if !errors.Is(err, ErrPlaylistOrderDiffers) || !slices.Equal(got, p.ids) || len(p.sent) != 1 {
			t.Errorf("%s: %v, %d writes, %v", name, err, len(p.sent), got)
		}
	}
	// A song twice, anywhere in it: nothing is sent.
	p := &longPlaylist{ids: append(numbered(205), "7")}
	if _, err := p.client(t).PlaylistEditor().MoveTrack("900", slices.Clone(p.ids), 0, 1, nil); !errors.Is(err, ErrPlaylistDuplicates) || len(p.sent) != 0 {
		t.Errorf("a song twice: %v, %v", err, p.sent)
	}
}
