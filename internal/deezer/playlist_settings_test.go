package deezer

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer/pipe"
)

const fixturePlaylist = `{"id":"43","title":"Weekend","description":null,"isPrivate":true,"isCollaborative":false,"owner":{"id":"2"},"future":{}}`

func fakePlaylistEditor(t *testing.T, answer func(pipe.Request) string) (*Client, PlaylistEditor) {
	t.Helper()
	_, c := newFakeListeners(t, "2")
	c.pipeToken = "synthetic"
	c.SetTransport(rtFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "pipe.deezer.com" || req.URL.Path != "/api" || req.Method != "POST" || req.Header.Get("Authorization") != "Bearer synthetic" || req.Header.Get("Cookie") != "" {
			t.Fatal("unexpected request destination or token scope")
		}
		var op pipe.Request
		if err := json.NewDecoder(req.Body).Decode(&op); err != nil {
			t.Fatal(err)
		}
		return jsonResponse([]byte(answer(op))), nil
	}))
	return c, c.PlaylistEditor()
}

func TestPlaylistEditSettings(t *testing.T) {
	for _, tc := range []struct {
		visibility             PlaylistVisibility
		private, collaborative bool
	}{{PlaylistPublic, false, false}, {PlaylistPrivate, true, false}, {PlaylistCollaborative, false, true}} {
		t.Run(string(tc.visibility), func(t *testing.T) {
			next := PlaylistSettings{Title: "New \"title\" ☀", Description: "Line 1\nLine 2", Visibility: tc.visibility}
			calls := 0
			_, editor := fakePlaylistEditor(t, func(op pipe.Request) string {
				calls++
				if strings.Contains(op.Query, "Line 1") || strings.Contains(op.Query, "43") || strings.Contains(op.Query, "☀") {
					t.Fatal("interpolated form value")
				}
				if op.OperationName == "PlaylistById" {
					if ids, _ := json.Marshal(op.Variables["ids"]); string(ids) != `["43"]` || !strings.Contains(op.Query, "playlistsByIds(ids: $ids)") {
						t.Fatal("wrong selection")
					}
					return `{"data":{"playlistsByIds":[` + fixturePlaylist + `]}}`
				}
				input := op.Variables["input"].(map[string]any)
				if input["title"] != next.Title || input["description"] != next.Description || input["isPrivate"] != tc.private || input["isCollaborative"] != tc.collaborative {
					t.Fatal(input)
				}
				field := "createPlaylist"
				switch op.OperationName {
				case "CreatePlaylist":
					if len(input) != 4 || !strings.Contains(op.Query, "PlaylistCreateMutationInput!") {
						t.Fatal(input)
					}
				case "UpdatePlaylist":
					field = "updatePlaylist"
					if input["playlistId"] != "43" || len(input) != 5 || !strings.Contains(op.Query, "PlaylistUpdateMutationInput!") {
						t.Fatal(input)
					}
				default:
					t.Fatal(op.OperationName)
				}
				if !strings.Contains(op.Query, field+"(input: $input)") {
					t.Fatal(op.Query)
				}
				return fmt.Sprintf(`{"data":{"%s":{"playlist":{"id":43,"title":%q,"description":%q,"isPrivate":%t,"isCollaborative":%t}}}}`, field, next.Title, next.Description, tc.private, tc.collaborative)
			})
			before, err := editor.Details("43")
			if err != nil || before.OwnerID != "2" || before.Settings.Visibility != PlaylistPrivate || before.Settings.Description != "" {
				t.Fatal(before, err)
			}
			if err := editor.Update(before, next); err != nil {
				t.Fatal(err)
			}
			if id, err := editor.Create(next); err != nil || id != "43" || calls != 4 {
				t.Fatal(id, err, calls)
			}
		})
	}
}

func TestPlaylistSettingsRejectUncertainWrites(t *testing.T) {
	original := PlaylistDetails{ID: "43", OwnerID: "2", Settings: PlaylistSettings{Title: "Weekend", Visibility: PlaylistPrivate}}
	next := PlaylistSettings{Title: "Updated", Visibility: PlaylistPublic}
	for _, tc := range []struct {
		name, reply string
		want        error
	}{
		{"collaborator", strings.Replace(fixturePlaylist, `"id":"2"`, `"id":"3"`, 1), ErrPlaylistReadOnly},
		{"creator missing", strings.Replace(fixturePlaylist, `"owner":{"id":"2"}`, `"owner":null`, 1), ErrPlaylistReadOnly},
		{"newer title", strings.Replace(fixturePlaylist, "Weekend", "Later", 1), ErrPlaylistChanged},
		{"different id", strings.Replace(fixturePlaylist, "43", "45", 1), ErrPlaylistUnconfirmed},
		{"missing description", strings.Replace(fixturePlaylist, `"description":null,`, "", 1), ErrPlaylistUnconfirmed},
		{"missing privacy", strings.Replace(fixturePlaylist, `"isPrivate":true,`, "", 1), ErrPlaylistUnconfirmed},
		{"unknown flags", strings.Replace(fixturePlaylist, `"isCollaborative":false`, `"isCollaborative":true`, 1), ErrPlaylistUnconfirmed},
		{"null", "null", ErrPlaylistUnconfirmed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, e := fakePlaylistEditor(t, func(op pipe.Request) string {
				if op.OperationName != "PlaylistById" {
					t.Fatal("write without confirmed owner and fresh state")
				}
				return `{"data":{"playlistsByIds":[` + tc.reply + `]}}`
			})
			if err := e.Update(original, next); !errors.Is(err, tc.want) {
				t.Fatal(err)
			}
		})
	}
	for _, raw := range []string{
		`{"data":{"updatePlaylist":{"playlist":null}}}`,
		`{"data":{"updatePlaylist":{"playlist":{"id":"44","title":"Updated","description":"","isPrivate":false,"isCollaborative":false}}}}`,
		`{"data":{"updatePlaylist":{"playlist":{"id":"43","title":"Updated","description":"","isPrivate":true,"isCollaborative":false}}}}`,
		`{"data":{"updatePlaylist":{"playlist":` + fixturePlaylist + `}},"errors":[{"message":"private detail"}]}`,
	} {
		writes := 0
		_, e := fakePlaylistEditor(t, func(op pipe.Request) string {
			if op.OperationName == "PlaylistById" {
				return `{"data":{"playlistsByIds":[` + fixturePlaylist + `]}}`
			}
			writes++
			return raw
		})
		if err := e.Update(original, next); err == nil || strings.Contains(err.Error(), "private detail") || writes != 1 {
			t.Fatal(err, writes)
		}
	}
}

func TestPlaylistEditorFamilySwitchAndValidation(t *testing.T) {
	c, e := fakePlaylistEditor(t, func(op pipe.Request) string { t.Fatal("unexpected dispatch", op.OperationName); return "" })
	for _, bad := range []PlaylistSettings{{Title: "title"}, {Title: "title", Visibility: "unknown"}, {Title: "  ", Visibility: PlaylistPrivate}} {
		if _, err := e.Create(bad); err == nil {
			t.Fatal(bad)
		}
	}
	if _, err := e.Details("invalid"); err == nil {
		t.Fatal("invalid id")
	}
	c.mu.Lock()
	c.userID = "3"
	c.mu.Unlock()
	if _, err := e.Create(PlaylistSettings{Title: "Test", Visibility: PlaylistPrivate}); !errors.Is(err, errListenerChanged) {
		t.Fatal(err)
	}
	if _, err := e.Details("43"); !errors.Is(err, errListenerChanged) {
		t.Fatal(err)
	}
}

func TestPlaylistCreateRequiresConfirmedID(t *testing.T) {
	for _, body := range []string{
		`{"data":{"createPlaylist":{"playlist":{"title":"Private","description":null,"isPrivate":true,"isCollaborative":false}}}}`,
		`{"data":{"createPlaylist":{"playlist":{"id":"0","title":"Private","description":"","isPrivate":true,"isCollaborative":false}}}}`,
		`{"data":{"createPlaylist":{"playlist":{"id":"21","title":"Private","description":null,"isPrivate":false,"isCollaborative":false}}}}`,
		`{"data":{"createPlaylist":{"playlist":{"id":"21","title":"Private","description":null,"isPrivate":true}}}}`,
		`{"data":{"createPlaylist":{"playlist":{"id":"21","title":"Private","description":"other","isPrivate":true,"isCollaborative":false}}}}`,
		`{"data":{"createPlaylist":{"playlist":null}}}`,
	} {
		calls := 0
		_, editor := fakePlaylistEditor(t, func(op pipe.Request) string {
			calls++
			if op.OperationName != "CreatePlaylist" {
				t.Fatal("unexpected fallback")
			}
			return body
		})
		id, err := editor.Create(PlaylistSettings{Title: "Private", Visibility: PlaylistPrivate})
		if !errors.Is(err, ErrPlaylistUnconfirmed) || id != "" || calls != 1 {
			t.Fatalf("unconfirmed creation returned %q, %v after %d calls", id, err, calls)
		}
	}
}

func TestPlaylistUpdateUnchangedIsReadOnly(t *testing.T) {
	_, editor := fakePlaylistEditor(t, func(op pipe.Request) string {
		if op.OperationName != "PlaylistById" {
			t.Fatal("replayed an unchanged form")
		}
		return `{"data":{"playlistsByIds":[` + fixturePlaylist + `]}}`
	})
	before, err := editor.Details("43")
	if err != nil {
		t.Fatal(err)
	}
	if err := editor.Update(before, before.Settings); err != nil {
		t.Fatal(err)
	}
}
