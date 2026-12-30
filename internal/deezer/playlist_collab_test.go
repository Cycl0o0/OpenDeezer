package deezer

// Tests for collaborative playlists: reading the flag and the creator from gw,
// deciding whether the signed-in profile may edit, and what AddToPlaylist /
// RemoveFromPlaylist return when Deezer accepts or refuses the change.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// gwPlaylistPage builds a gw deezer.pagePlaylist answer. status and ownerID are
// spliced in verbatim so a test can pick the JSON type (gw sends STATUS as a
// bare int and PARENT_USER_ID as a string).
func gwPlaylistPage(id, status, ownerID string) []byte {
	return []byte(fmt.Sprintf(`{"error":[],"results":{"DATA":{"PLAYLIST_ID":"%s","TITLE":"Road trip",`+
		`"NB_SONG":50,"PLAYLIST_PICTURE":"abc","PICTURE_TYPE":"playlist","STATUS":%s,`+
		`"PARENT_USER_ID":%s,"PARENT_USERNAME":"Sam","IS_FAVORITE":false},"SONGS":{"data":[]}}}`,
		id, status, ownerID))
}

// gwCall is one gw request seen by a fake transport.
type gwCall struct{ method, body string }

// collabClient returns a client signed in as profile uid whose gw transport is
// answer; every request is recorded in the returned slice.
func collabClient(t *testing.T, uid string, answer func(method, body string) ([]byte, error)) (*Client, *[]gwCall) {
	t.Helper()
	c := New("dummy")
	loggedInPremium(c)
	c.mu.Lock()
	c.userID = uid
	c.mu.Unlock()
	calls := &[]gwCall{}
	c.http = &http.Client{Transport: rtFunc(func(r *http.Request) (*http.Response, error) {
		if !strings.Contains(r.URL.Path, "gw-light.php") {
			return nil, fmt.Errorf("unexpected %s", r.URL)
		}
		var b []byte
		if r.Body != nil {
			b, _ = io.ReadAll(r.Body)
		}
		method := r.URL.Query().Get("method")
		*calls = append(*calls, gwCall{method, string(b)})
		out, err := answer(method, string(b))
		if err != nil {
			return nil, err
		}
		return jsonResponse(out), nil
	})}
	return c, calls
}

func countCalls(calls []gwCall, method string) int {
	n := 0
	for _, c := range calls {
		if c.method == method {
			n++
		}
	}
	return n
}

func TestPlaylistEditableBy(t *testing.T) {
	cases := []struct {
		name string
		p    Playlist
		uid  string
		want bool
	}{
		{"own", Playlist{OwnerID: "42"}, "42", true},
		{"own and collaborative", Playlist{OwnerID: "42", Collaborative: true}, "42", true},
		{"someone else's", Playlist{OwnerID: "7"}, "42", false},
		{"someone else's, collaborative", Playlist{OwnerID: "7", Collaborative: true}, "42", true},
		{"unknown owner", Playlist{}, "42", false},
		{"unknown owner, collaborative", Playlist{Collaborative: true}, "42", true},
		{"not signed in", Playlist{OwnerID: "", Collaborative: true}, "", false},
		{"not signed in, empty owner must not match", Playlist{}, "", false},
	}
	for _, tc := range cases {
		if got := tc.p.EditableBy(tc.uid); got != tc.want {
			t.Errorf("%s: EditableBy(%q) = %v, want %v", tc.name, tc.uid, got, tc.want)
		}
	}
}

func TestPlaylistInfo(t *testing.T) {
	cases := []struct {
		name       string
		status     string // raw JSON
		owner      string // raw JSON
		wantCollab bool
		wantOwner  string
		wantEdit   bool // for profile 42
	}{
		{"public, someone else's", `0`, `"7"`, false, "7", false},
		{"private, own", `1`, `"42"`, false, "42", true},
		{"collaborative, someone else's", `2`, `"7"`, true, "7", true},
		{"collaborative, own", `2`, `"42"`, true, "42", true},
		{"status as a quoted number", `"2"`, `"7"`, true, "7", true},
		{"owner as a bare number", `0`, `42`, false, "42", true},
		{"null status and owner", `null`, `null`, false, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, calls := collabClient(t, "42", func(method, body string) ([]byte, error) {
				return gwPlaylistPage("900", tc.status, tc.owner), nil
			})
			p, err := c.PlaylistInfo("900")
			if err != nil {
				t.Fatalf("PlaylistInfo: %v", err)
			}
			if p.ID != "900" || p.Name != "Road trip" || p.Owner != "Sam" || p.TrackCount != 50 {
				t.Errorf("unexpected playlist: %+v", p)
			}
			if p.ArtworkURL != gwCover("abc") {
				t.Errorf("ArtworkURL = %q", p.ArtworkURL)
			}
			if p.Collaborative != tc.wantCollab {
				t.Errorf("Collaborative = %v, want %v", p.Collaborative, tc.wantCollab)
			}
			if p.OwnerID != tc.wantOwner {
				t.Errorf("OwnerID = %q, want %q", p.OwnerID, tc.wantOwner)
			}
			if got := c.CanEditPlaylist(p); got != tc.wantEdit {
				t.Errorf("CanEditPlaylist = %v, want %v", got, tc.wantEdit)
			}
			if len(*calls) != 1 || (*calls)[0].method != "deezer.pagePlaylist" {
				t.Fatalf("calls = %+v, want one deezer.pagePlaylist", *calls)
			}
			if !strings.Contains((*calls)[0].body, `"playlist_id":"900"`) {
				t.Errorf("request body = %s", (*calls)[0].body)
			}
		})
	}
}

func TestPlaylistInfo_Errors(t *testing.T) {
	t.Run("gw refuses", func(t *testing.T) {
		c, _ := collabClient(t, "42", func(method, body string) ([]byte, error) {
			return []byte(`{"error":{"PERMISSION_ERROR":"42 is not allowed to access 900"},"results":{}}`), nil
		})
		if _, err := c.PlaylistInfo("900"); err == nil {
			t.Fatal("want an error when gw refuses the playlist")
		}
	})
	t.Run("no playlist in the answer", func(t *testing.T) {
		c, _ := collabClient(t, "42", func(method, body string) ([]byte, error) {
			return []byte(`{"error":[],"results":{}}`), nil
		})
		if _, err := c.PlaylistInfo("900"); err == nil {
			t.Fatal("want an error when the answer holds no playlist")
		}
	})
	t.Run("id is escaped", func(t *testing.T) {
		c, calls := collabClient(t, "42", func(method, body string) ([]byte, error) {
			return gwPlaylistPage("900", `0`, `"7"`), nil
		})
		if _, err := c.PlaylistInfo(`9","x":"`); err != nil {
			t.Fatalf("PlaylistInfo: %v", err)
		}
		if !strings.Contains((*calls)[0].body, `"playlist_id":"9\",\"x\":\""`) {
			t.Errorf("id not escaped in body: %s", (*calls)[0].body)
		}
	})
}

func TestPlaylists_OwnerAndCollaborative(t *testing.T) {
	c, _ := collabClient(t, "42", func(method, body string) ([]byte, error) {
		if method != "deezer.pageProfile" {
			return nil, fmt.Errorf("unexpected method %s", method)
		}
		return []byte(`{"error":{},"results":{"TAB":{"playlists":{"data":[` +
			`{"PLAYLIST_ID":"1","TITLE":"Mine","NB_SONG":3,"PLAYLIST_PICTURE":"p","STATUS":1,"PARENT_USER_ID":"42","PARENT_USERNAME":"Me"},` +
			`{"PLAYLIST_ID":"2","TITLE":"Shared","NB_SONG":9,"PLAYLIST_PICTURE":"p","STATUS":2,"PARENT_USER_ID":"7","PARENT_USERNAME":"Sam"},` +
			`{"PLAYLIST_ID":"3","TITLE":"Followed","NB_SONG":40,"PLAYLIST_PICTURE":"p","STATUS":0,"PARENT_USER_ID":"7","PARENT_USERNAME":"Sam"},` +
			`{"PLAYLIST_ID":"4","TITLE":"Bare","NB_SONG":5,"PLAYLIST_PICTURE":"p"}` +
			`]}}}}`), nil
	})
	pls, err := c.Playlists()
	if err != nil {
		t.Fatalf("Playlists: %v", err)
	}
	want := []struct {
		id, ownerID, owner string
		collab, canEdit    bool
	}{
		{"1", "42", "Me", false, true},
		{"2", "7", "Sam", true, true},
		{"3", "7", "Sam", false, false},
		// Saving a playlist does not make the listener its creator.
		{"4", "", "", false, false},
	}
	if len(pls) != len(want) {
		t.Fatalf("got %d playlists, want %d", len(pls), len(want))
	}
	for i, w := range want {
		p := pls[i]
		if p.ID != w.id || p.OwnerID != w.ownerID || p.Owner != w.owner || p.Collaborative != w.collab {
			t.Errorf("playlist %d = %+v, want id=%s ownerID=%s owner=%q collaborative=%v",
				i, p, w.id, w.ownerID, w.owner, w.collab)
		}
		if got := c.CanEditPlaylist(p); got != w.canEdit {
			t.Errorf("playlist %s: CanEditPlaylist = %v, want %v", p.ID, got, w.canEdit)
		}
	}
}

// A collaborative playlist made by someone else takes adds and removes: the
// write goes straight to Deezer, with no lookup in front of it.
func TestPlaylistWrite_CollaborativeAccepted(t *testing.T) {
	ops := []struct {
		name, method string
		do           func(*Client) error
	}{
		{"add", "playlist.addSongs", func(c *Client) error { return c.AddToPlaylist("900", "111") }},
		{"remove", "playlist.deleteSongs", func(c *Client) error { return c.RemoveFromPlaylist("900", "111") }},
	}
	for _, op := range ops {
		t.Run(op.name, func(t *testing.T) {
			c, calls := collabClient(t, "42", func(method, body string) ([]byte, error) {
				return []byte(`{"error":[],"results":true}`), nil
			})
			if err := op.do(c); err != nil {
				t.Fatalf("%s: %v", op.name, err)
			}
			if len(*calls) != 1 || (*calls)[0].method != op.method {
				t.Fatalf("calls = %+v, want one %s", *calls, op.method)
			}
			if want := `{"playlist_id":"900","songs":[["111",0]]}`; (*calls)[0].body != want {
				t.Errorf("body = %s, want %s", (*calls)[0].body, want)
			}
		})
	}
}

func TestPlaylistWrite_Refused(t *testing.T) {
	const denied = `{"error":{"PERMISSION_ERROR":"42 is not allowed to access 900"},"results":{}}`
	const other = `{"error":{"DATA_ERROR":"refused"},"results":{}}`
	cases := []struct {
		name         string
		writeAnswer  string
		page         []byte // deezer.pagePlaylist answer; nil = the lookup fails too
		wantReadOnly bool
		wantLookups  int
	}{
		{"permission error", denied, nil, true, 0},
		{"other refusal, someone else's playlist", other, gwPlaylistPage("900", `0`, `"7"`), true, 1},
		{"other refusal, someone else's collaborative playlist", other, gwPlaylistPage("900", `2`, `"7"`), false, 1},
		{"other refusal, own playlist", other, gwPlaylistPage("900", `1`, `"42"`), false, 1},
		{"other refusal, unknown owner", other, gwPlaylistPage("900", `0`, `null`), false, 1},
		{"other refusal, lookup fails", other, nil, false, 1},
	}
	ops := []struct {
		name string
		do   func(*Client) error
	}{
		{"add", func(c *Client) error { return c.AddToPlaylist("900", "111") }},
		{"remove", func(c *Client) error { return c.RemoveFromPlaylist("900", "111") }},
	}
	for _, tc := range cases {
		for _, op := range ops {
			t.Run(tc.name+"/"+op.name, func(t *testing.T) {
				c, calls := collabClient(t, "42", func(method, body string) ([]byte, error) {
					if method == "deezer.pagePlaylist" {
						if tc.page == nil {
							return []byte(denied), nil
						}
						return tc.page, nil
					}
					return []byte(tc.writeAnswer), nil
				})
				err := op.do(c)
				if err == nil {
					t.Fatal("want an error when Deezer refuses the write")
				}
				if got := errors.Is(err, ErrPlaylistReadOnly); got != tc.wantReadOnly {
					t.Errorf("errors.Is(err, ErrPlaylistReadOnly) = %v, want %v (err: %v)", got, tc.wantReadOnly, err)
				}
				// Deezer's own answer stays reachable either way.
				var ge *gwAPIError
				if !errors.As(err, &ge) {
					t.Errorf("gw error lost: %v", err)
				}
				if got := countCalls(*calls, "deezer.pagePlaylist"); got != tc.wantLookups {
					t.Errorf("playlist lookups = %d, want %d", got, tc.wantLookups)
				}
			})
		}
	}
}

// A transport failure is not a verdict on the playlist: no read-only error and
// no follow-up lookup.
func TestPlaylistWrite_NetworkErrorPassesThrough(t *testing.T) {
	c, calls := collabClient(t, "42", func(method, body string) ([]byte, error) {
		return nil, context.DeadlineExceeded
	})
	err := c.AddToPlaylist("900", "111")
	if !errors.Is(err, ErrNoNetwork) {
		t.Fatalf("err = %v, want ErrNoNetwork", err)
	}
	if errors.Is(err, ErrPlaylistReadOnly) {
		t.Errorf("network failure reported as read-only: %v", err)
	}
	if got := countCalls(*calls, "deezer.pagePlaylist"); got != 0 {
		t.Errorf("playlist lookups = %d, want 0", got)
	}
}

// Search and chart playlists come from REST, which names the creator but not
// the collaborative flag: the user's own results are editable, the rest are not.
func TestRESTPlaylists_CarryOwnerID(t *testing.T) {
	const pl = `{"id":77,"title":"Mix","nb_tracks":12,"picture_medium":"https://img/p.jpg","public":true,` +
		`"user":{"id":42,"name":"Me","type":"user"}},` +
		`{"id":78,"title":"Hits","nb_tracks":50,"picture_medium":"https://img/q.jpg","public":true,` +
		`"user":{"id":7,"name":"Sam","type":"user"}}`
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasPrefix(r.URL.Path, "/chart/"):
			fmt.Fprint(w, `{"tracks":{"data":[]},"albums":{"data":[]},"artists":{"data":[]},"playlists":{"data":[`+pl+`]}}`)
		case r.URL.Path == "/search/playlist":
			fmt.Fprint(w, `{"data":[`+pl+`]}`)
		default:
			fmt.Fprint(w, `{"data":[]}`)
		}
	}))
	defer ts.Close()

	c := New("dummy")
	c.restURLOverride = ts.URL
	c.mu.Lock()
	c.userID = "42"
	c.mu.Unlock()

	check := func(t *testing.T, pls []Playlist) {
		t.Helper()
		if len(pls) != 2 {
			t.Fatalf("got %d playlists, want 2", len(pls))
		}
		if pls[0].OwnerID != "42" || pls[0].Owner != "Me" || pls[1].OwnerID != "7" || pls[1].Owner != "Sam" {
			t.Errorf("owners = %q/%q, %q/%q", pls[0].OwnerID, pls[0].Owner, pls[1].OwnerID, pls[1].Owner)
		}
		if pls[0].Collaborative || pls[1].Collaborative {
			t.Error("REST results must not claim to be collaborative")
		}
		if !c.CanEditPlaylist(pls[0]) || c.CanEditPlaylist(pls[1]) {
			t.Errorf("CanEditPlaylist: own=%v other=%v, want true/false",
				c.CanEditPlaylist(pls[0]), c.CanEditPlaylist(pls[1]))
		}
	}
	t.Run("charts", func(t *testing.T) {
		ch, err := c.Charts("0")
		if err != nil {
			t.Fatalf("Charts: %v", err)
		}
		check(t, ch.Playlists)
	})
	t.Run("search", func(t *testing.T) {
		res, err := c.Search("mix")
		if err != nil {
			t.Fatalf("Search: %v", err)
		}
		check(t, res.Playlists)
	})
}

func TestPlaylistsDiscardFirstPageAfterFamilySwitch(t *testing.T) {
	f, c := newFakeListeners(t, "2")
	pages := 0
	c.SetTransport(rtFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Get("method") != "deezer.pageProfile" {
			return f.RoundTrip(r)
		}
		pages++
		if pages == 1 {
			if err := c.SwitchProfile("3"); err != nil {
				t.Fatal(err)
			}
			return jsonResponse(gwPlaylistsPage(1, 100)), nil
		}
		return jsonResponse(gwPlaylistsPage(101, 1)), nil
	}))
	if lists, err := c.Playlists(); !errors.Is(err, errListenerChanged) || lists != nil || pages != 1 {
		t.Fatalf("profile switch returned %d rows from %d pages: %v", len(lists), pages, err)
	}
}

func TestPlaylistsRejectIncompleteShelf(t *testing.T) {
	c, _ := collabClient(t, "42", func(_, _ string) ([]byte, error) {
		return []byte(`{"error":[],"results":{"TAB":{"playlists":{"data":null}}}}`), nil
	})
	if lists, err := c.Playlists(); err == nil || lists != nil {
		t.Fatalf("unavailable shelf became a result: %v %v", lists, err)
	}
}
