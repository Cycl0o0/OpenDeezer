package odmobile

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
)

// TestSwitchProfileStopsARestore: the profile changes while a backup is written
// back. What is left of it must not land in the new listener's library.
func TestSwitchProfileStopsARestore(t *testing.T) {
	config.SetBaseDir(filepath.Join(t.TempDir(), "opendeezer"))
	t.Cleanup(func() { config.SetBaseDir("") })
	c := fakeMobileClient(t, "702")
	old := curClient()
	setClient(c)
	t.Cleanup(func() { setClient(old) })

	var added []string
	user := "702"
	c.SetTransport(mobileRTFunc(func(r *http.Request) (*http.Response, error) {
		var body []byte
		if r.Body != nil {
			body, _ = io.ReadAll(r.Body)
		}
		h := http.Header{"Content-Type": {"application/json"}}
		reply := `{"error":[],"results":true}`
		switch r.URL.Query().Get("method") {
		case "deezer.getUserData":
			h.Set("Set-Cookie", "sid=next; Path=/")
			reply = `{"error":{},"results":{"checkForm":"tok","USER":{"USER_ID":"` + user + `","OPTIONS":{"license_token":"lic"}}}}`
		case "user.loginMulti":
			user = "7021"
		case "favorite_song.add", "playlist.create":
			added = append(added, string(body))
			if len(added) == 1 && SwitchProfile("7021") != 1 {
				t.Error("the profile did not change")
			}
		}
		return &http.Response{StatusCode: 200, Status: "200 OK", Header: h, Body: io.NopCloser(strings.NewReader(reply))}, nil
	}))

	path := filepath.Join(t.TempDir(), "backup.json")
	if err := os.WriteFile(path, []byte(`{"format":"opendeezer-backup","version":1,
		"likes":[{"id":"1","title":"One"},{"id":"2","title":"Two"}],
		"playlists":[{"name":"Mix","tracks":[{"id":"3","title":"Three"}]}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := RestorePreview(path); strings.Contains(got, "error") {
		t.Fatal(got)
	}
	got := RestoreCommit(restoreJob.Status().Gen)
	if c.UserID() != "7021" || len(added) != 1 || !strings.Contains(added[0], `"1"`) {
		t.Fatalf("listener %s, written %v, reply %s", c.UserID(), added, got)
	}
	if !strings.Contains(got, `"phase":"error"`) {
		t.Fatalf("the restore reads as finished: %s", got)
	}
}
