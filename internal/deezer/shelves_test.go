package deezer

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer/pipe"
)

func TestProfileShelves(t *testing.T) {
	c, calls := collabClient(t, "203", func(method, body string) ([]byte, error) {
		if method != "deezer.pageProfile" {
			t.Fatalf("unexpected method %s", method)
		}
		var q struct {
			UserID    json.Number `json:"user_id"`
			Tab       string
			Index, NB int
		}
		if err := json.Unmarshal([]byte(body), &q); err != nil || q.UserID.String() != "203" || q.NB != 100 {
			t.Fatal("wrong listener/page", q, err)
		}
		switch q.Tab {
		case "albums":
			switch q.Index {
			case 0:
				return []byte(`{"error":[],"results":{"TAB":{"albums":{"total":"4","data":[{"ALB_ID":"11","ALB_TITLE":"Saved","ART_ID":90,"ART_NAME":"Main","ALB_PICTURE":"fixture","future":42},null]}}}}`), nil
			case 2:
				return []byte(`{"error":[],"results":{"TAB":{"albums":{"total":4,"data":[{"ALB_ID":"11"},{"ALB_ID":12,"ALB_TITLE":"Next"}]}}}}`), nil
			}
		case "artists":
			return []byte(`{"error":[],"results":{"TAB":{"artists":{"data":[{"ART_ID":90,"ART_NAME":"Main","NB_FAN":"88","ART_PICTURE":"fixture"},{"ART_ID":{}},{"ART_ID":"0"}]}}}}`), nil
		}
		t.Fatal("wrong tab or paging offset")
		return nil, nil
	})
	albums, err := c.FavoriteAlbums()
	if err != nil || len(albums) != 2 || albums[0].ID != "11" || albums[0].Name != "Saved" || albums[1].ID != "12" || len(albums[0].Artists) != 1 || albums[0].Artists[0].ID != "90" {
		t.Fatalf("wrong albums: %+v %v", albums, err)
	}
	artists, err := c.FavoriteArtists()
	if err != nil || len(artists) != 1 || artists[0].NbFans != 88 || !strings.Contains(artists[0].ArtworkURL, "/artist/fixture/") || len(*calls) != 3 {
		t.Fatalf("wrong artists: %+v %v", artists, err)
	}
}

func TestAlbumFavoriteRequiresPositiveGatewayResult(t *testing.T) {
	for _, on := range []bool{false, true} {
		method := "album.deleteFavorite"
		if on {
			method = "album.addFavorite"
		}
		for _, reply := range []string{`{"error":[],"results":true}`, `{"error":[],"results":false}`, `{"error":{"PERMISSION":"denied"},"results":true}`, `{"error":[],"results":null}`} {
			c, calls := collabClient(t, "203", func(name, body string) ([]byte, error) {
				if name != method || body != `{"ALB_ID":"237","CTXT":{"id":"237","t":"album_page"}}` {
					t.Fatal("wrong album operation", name, body)
				}
				return []byte(reply), nil
			})
			if err := c.SetFavoriteAlbum("237", on); (err == nil) != (reply == `{"error":[],"results":true}`) {
				t.Fatalf("unexpected acknowledgment: %v", err)
			}
			if c.SetFavoriteAlbum("237/1", on) == nil || len(*calls) != 1 {
				t.Fatal("malformed id went to gateway")
			}
		}
	}
}

func TestFollowOperationsAndAcknowledgements(t *testing.T) {
	_, c := newFakeListeners(t, "2")
	var authCalls, writes int
	var operation, key, field, kind string
	var value bool
	c.SetTransport(rtFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "auth.deezer.com":
			authCalls++
			if r.URL.Path != "/login/renew" || r.Header.Get("Authorization") != "" || !strings.Contains(r.Header.Get("Cookie"), "sid=1") {
				t.Fatal("wrong renew endpoint or missing Family cookie")
			}
			return jsonResponse([]byte(`{"jwt":"test-only","unknown":true}`)), nil
		case "pipe.deezer.com":
			writes++
			if r.URL.Path != "/api" || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "Bearer test-only" {
				t.Fatal("incorrect token scope")
			}
			var op pipe.Request
			if err := json.NewDecoder(r.Body).Decode(&op); err != nil || op.OperationName != operation || op.Variables[key] != "507" || !strings.Contains(op.Query, "mutation "+operation+"(") || !strings.Contains(op.Query, field+"(") || strings.Contains(op.Query, "507") {
				t.Fatal("unexpected mutation document or variables")
			}
			return jsonResponse([]byte(fmt.Sprintf(`{"data":{"%s":{"%s":{"id":"507","isFavorite":%t,"futureValue":null}}}}`, field, kind, value))), nil
		default:
			t.Fatal("unexpected destination")
		}
		return nil, nil
	}))
	for _, tc := range []struct {
		name, root, object string
		on                 bool
	}{
		{"AddArtistFavorite", "addArtistToFavorite", "artist", true},
		{"RemoveArtistFromFavorite", "removeArtistFromFavorite", "artist", false},
		{"AddPlaylistToFavorite", "addPlaylistToFavorite", "playlist", true},
		{"RemovePlaylistFromFavorite", "removePlaylistFromFavorite", "playlist", false},
	} {
		operation, field, kind, value = tc.name, tc.root, tc.object, tc.on
		key = kind + "Id"
		set := c.SetFavoriteArtist
		if kind == "playlist" {
			set = c.SetFavoritePlaylist
		}
		if err := set("507", value); err != nil {
			t.Fatal(err)
		}
		if err := set("0", value); err == nil {
			t.Fatal("accepted zero id")
		}
	}
	if authCalls != 1 || writes != 4 {
		t.Fatalf("renew %d, operations %d", authCalls, writes)
	}
	for _, answer := range []string{`null`, `{}`, `{"id":"507"}`, `{"id":508,"isFavorite":false}`, `{"id":507,"isFavorite":true}`, `{"__typename":"NewError"}`} {
		c.SetTransport(rtFunc(func(r *http.Request) (*http.Response, error) {
			return jsonResponse([]byte(`{"data":{"removePlaylistFromFavorite":{"playlist":` + answer + `}}}`)), nil
		}))
		if err := c.SetFavoritePlaylist("507", false); !errors.Is(err, errUnknownFavorite) {
			t.Fatalf("unconfirmed result %s: %v", answer, err)
		}
	}
}

func TestPipeDoesNotReplayAmbiguousMutations(t *testing.T) {
	for _, status := range []int{200, 307, 429, 500, 0} {
		_, c := newFakeListeners(t, "2")
		n := 0
		c.SetTransport(rtFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host == "auth.deezer.com" {
				return jsonResponse([]byte(`{"jwt":"synthetic"}`)), nil
			}
			n++
			if n > 1 || r.URL.Host != "pipe.deezer.com" {
				t.Fatal("replayed a mutation or followed redirect")
			}
			if status == 0 {
				return nil, errors.New("sensitive-provider-detail")
			}
			resp := jsonResponse([]byte(`{"data":{"addArtistToFavorite":{"artist":{"id":21,"isFavorite":true}}},"errors":[{"message":"sensitive-provider-detail"}]}`))
			resp.StatusCode = status
			resp.Header.Set("Location", "https://elsewhere.invalid/take")
			return resp, nil
		}))
		if err := c.SetFavoriteArtist("21", true); err == nil || strings.Contains(err.Error(), "sensitive-provider-detail") || n != 1 {
			t.Fatalf("unexpected outcome %d: %v", status, err)
		}
	}
}

func TestMissingJWTStopsBeforePipe(t *testing.T) {
	_, c := newFakeListeners(t, "2")
	c.SetTransport(rtFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "auth.deezer.com" {
			t.Fatal("query without a JWT")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"unexpected":"field"}`))}, nil
	}))
	if err := c.SetFavoriteArtist("21", true); !errors.Is(err, pipe.ErrInvalid) {
		t.Fatal(err)
	}
}

func TestProfilePagingStopsAtFamilyChange(t *testing.T) {
	f, c := newFakeListeners(t, "2")
	pages := 0
	c.SetTransport(rtFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Get("method") != "deezer.pageProfile" {
			return f.RoundTrip(r)
		}
		pages++
		if err := c.SwitchProfile("3"); err != nil {
			t.Fatal(err)
		}
		return jsonResponse([]byte(`{"error":[],"results":{"TAB":{"artists":{"total":2,"data":[{"ART_ID":"1"}]}}}}`)), nil
	}))
	if shelf, err := c.FavoriteArtists(); shelf != nil || !errors.Is(err, errListenerChanged) || pages != 1 {
		t.Fatalf("returned stale library or requested another page: %d %v", pages, err)
	}
}

func TestPipeRefusesIssuerRedirect(t *testing.T) {
	_, c := newFakeListeners(t, "2")
	n := 0
	c.SetTransport(rtFunc(func(r *http.Request) (*http.Response, error) {
		n++
		if n != 1 || r.URL.Host != "auth.deezer.com" {
			t.Fatal("renewal followed a redirect")
		}
		resp := jsonResponse(nil)
		resp.Header.Set("Location", "https://other.invalid/")
		resp.StatusCode = http.StatusTemporaryRedirect
		return resp, nil
	}))
	if err := c.SetFavoritePlaylist("93", true); !errors.Is(err, pipe.ErrUnavailable) || n != 1 {
		t.Fatalf("redirect: %v", err)
	}
}

func TestProfileRowsKeepPagingPastUnavailableAndRejectIncompleteTabs(t *testing.T) {
	emptyRows := strings.Repeat("null,", 99) + "null"
	first := `{"error":[],"results":{"TAB":{"artists":{"total":101,"data":[` + emptyRows + `]}}}}`
	for _, tc := range []struct {
		name, reply string
		want        bool
	}{
		{"missing tab", `{"error":[],"results":{"TAB":{}}}`, false},
		{"premature empty page", `{"error":[],"results":{"TAB":{"artists":{"total":101,"data":[]}}}}`, false},
		{"unknown page", `{"error":[],"results":{"TAB":{"artists":{"data":null}}}}`, false},
		{"unchanged page", first, false},
		{"one available entry", `{"error":[],"results":{"TAB":{"artists":{"total":101,"data":[{"ART_ID":"10"}]}}}}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			i := 0
			c, _ := collabClient(t, "55", func(_, body string) ([]byte, error) {
				i++
				if i == 1 {
					return []byte(first), nil
				}
				if i > 2 || !strings.Contains(body, `"index":100`) {
					t.Fatal("unexpected paging request")
				}
				return []byte(tc.reply), nil
			})
			artists, err := c.FavoriteArtists()
			if i != 2 || tc.want != (err == nil) || tc.want && len(artists) != 1 || !tc.want && artists != nil {
				t.Fatalf("incomplete page %v, %v", artists, err)
			}
		})
	}
}

func TestNativeLibrarySelectionCannotCrossProfiles(t *testing.T) {
	c, calls := collabClient(t, "203", func(method, body string) ([]byte, error) {
		return []byte(`{"error":[],"results":true}`), nil
	})
	c.rootID = "101"
	root, profile := c.Identity()
	for _, kind := range []string{"track", "album", "artist", "playlist"} {
		for _, wrong := range [][2]string{{root, "204"}, {"different", profile}} {
			if err := c.SetLibraryFavorite(wrong[0], wrong[1], kind, "31", true); !errors.Is(err, errListenerChanged) {
				t.Fatalf("%s stale selection: %v", kind, err)
			}
		}
	}
	if len(*calls) != 0 {
		t.Fatal("sent stale write")
	}
}

func TestLibraryShelvesDistinguishMissingEmptyAndUnknownOwner(t *testing.T) {
	c, _ := collabClient(t, "203", func(method, body string) ([]byte, error) {
		switch {
		case strings.Contains(body, `"tab":"albums"`):
			return []byte(`{"error":[],"results":{"TAB":{"albums":{"data":[]}}}}`), nil
		case strings.Contains(body, `"tab":"artists"`):
			return []byte(`{"error":[],"results":{"TAB":{}}}`), nil
		default:
			return []byte(`{"error":[],"results":{"TAB":{"playlists":{"data":[{"PLAYLIST_ID":"9","TITLE":"Unknown"},{"PLAYLIST_ID":"10","PARENT_USER_ID":"203"},{"PLAYLIST_ID":"11","PARENT_USER_ID":"7","STATUS":2}]}}}}`), nil
		}
	})
	c.rootID = "101"
	r, err := c.LibraryShelves("101", "203")
	if err != nil || r.Albums == nil || r.Artists != nil || len(r.Playlists) != 3 || r.Playlists[0].OwnerID != "" || r.Playlists[1].OwnerID != "203" || !r.Playlists[2].Collaborative {
		t.Fatalf("bad shelves %+v %v", r, err)
	}
}

func TestLibraryShelvesDiscardAllTabsAfterProfileChange(t *testing.T) {
	f, c := newFakeListeners(t, "2")
	root, profile := c.Identity()
	pages := 0
	c.SetTransport(rtFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Get("method") != "deezer.pageProfile" {
			return f.RoundTrip(r)
		}
		pages++
		if err := c.SwitchProfile("3"); err != nil {
			t.Fatal(err)
		}
		return jsonResponse([]byte(`{"error":[],"results":{"TAB":{"albums":{"data":[{"ALB_ID":"9"}]}}}}`)), nil
	}))
	got, err := c.LibraryShelves(root, profile)
	if !errors.Is(err, errListenerChanged) || pages != 1 || got.Albums != nil || got.Artists != nil || got.Playlists != nil {
		t.Fatalf("cross-profile response %+v, %d pages: %v", got, pages, err)
	}
}

func TestDelayedPlaylistEdit(t *testing.T) {
	c, calls := collabClient(t, "203", func(method, body string) ([]byte, error) {
		if method == "playlist.create" && !strings.Contains(body, `"songs":[["42",0]]`) {
			t.Fatalf("missing seed track: %s", body)
		}
		return []byte(`{"error":[],"results":99}`), nil
	})
	c.rootID = "100"
	for action, method := range map[string]string{"add": "playlist.addSongs", "remove": "playlist.deleteSongs", "create": "playlist.create", "rename": "playlist.update", "delete": "playlist.delete"} {
		for _, ids := range [][2]string{{"100", "204"}, {"101", "203"}, {"", ""}} {
			if !errors.Is(c.EditPlaylistFor(ids[0], ids[1], action, "55", "42"), errListenerChanged) {
				t.Fatal(action, ids)
			}
		}
		before := len(*calls)
		if err := c.EditPlaylistFor("100", "203", action, "55", "42"); err != nil || len(*calls) != before+1 || (*calls)[before].method != method {
			t.Fatal(action, err, *calls)
		}
	}
	if len(*calls) != 5 {
		t.Fatal(*calls)
	}
}

func TestLibraryReaderRefusesReboundSessionBeforeAnyPage(t *testing.T) {
	f, c := newFakeListeners(t, "2")
	reader := c.LibraryReader()
	if err := c.SwitchProfile("3"); err != nil {
		t.Fatal(err)
	}
	if reader.Current() {
		t.Fatal("old listener still selected")
	}
	calls := 0
	c.SetTransport(rtFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		return f.RoundTrip(r)
	}))
	_, a := reader.Albums()
	_, b := reader.Artists()
	_, d := reader.Playlists()
	_, e := reader.Tracks()
	for _, err := range []error{a, b, d, e} {
		if !errors.Is(err, errListenerChanged) {
			t.Fatalf("unbound read: %v", err)
		}
	}
	if calls != 0 {
		t.Fatalf("sent %d requests for a stale selection", calls)
	}
}

func TestStrictLikesNeverReturnAPartialOrReboundList(t *testing.T) {
	for _, change := range []bool{false, true} {
		f, c := newFakeListeners(t, "2")
		calls := 0
		c.SetTransport(rtFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Query().Get("method") != "favorite_song.getList" {
				return f.RoundTrip(r)
			}
			q, err := io.ReadAll(r.Body)
			if err != nil || !strings.Contains(string(q), `"user_id":"2"`) {
				t.Fatalf("wrong listener: %s %v", q, err)
			}
			calls++
			if calls > 1 {
				return jsonResponse([]byte(`{"error":[],"results":{}}`)), nil
			}
			if change {
				if err := c.SwitchProfile("3"); err != nil {
					t.Fatal(err)
				}
			}
			rows := strings.Repeat(`{"SNG_ID":"7"},`, pageSize-1) + `{"SNG_ID":"8"}`
			return jsonResponse([]byte(`{"error":[],"results":{"data":[` + rows + `]}}`)), nil
		}))
		rows, err := c.LibraryReader().Tracks()
		if err == nil || rows != nil || change && calls != 1 || !change && calls != 2 {
			t.Fatalf("changed %v, %d pages, %d rows: %v", change, calls, len(rows), err)
		}
	}
}

func TestLibraryTrackActionUsesCheckedListener(t *testing.T) {
	f, c := newFakeListeners(t, "2")
	root, profile := c.Identity()
	for _, id := range []string{"71", "-72"} { // the second one is an upload
		if err := c.SetLibraryFavorite(root, profile, "track", id, true); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"", "-", "--72", "a"} {
		if err := c.SetLibraryFavorite(root, profile, "track", id, true); err == nil {
			t.Fatalf("track %q accepted", id)
		}
	}
	f.want(t, "2:71", "2:-72")
	if err := c.SwitchProfile("3"); err != nil {
		t.Fatal(err)
	}
	for _, on := range []bool{false, true} {
		if err := c.SetLibraryFavorite(root, profile, "track", "72", on); !errors.Is(err, errListenerChanged) {
			t.Fatalf("queued track favorite: %v", err)
		}
	}
	f.want(t, "2:71", "2:-72")
}
