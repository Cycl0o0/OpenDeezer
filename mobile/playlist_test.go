package odmobile

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
)

// The phone apps read the same playlist fields as the desktop ones: whose it is,
// whether it is collaborative and whether this profile may change it.
func TestPlaylistsSayWhoMayEdit(t *testing.T) {
	c := deezer.New("arl")
	c.SetTransport(mobileRTFunc(func(r *http.Request) (*http.Response, error) {
		h := http.Header{"Content-Type": {"application/json"}}
		body := `{"error":{},"results":{}}`
		switch q := r.URL.RawQuery; {
		case strings.Contains(q, "method=deezer.getUserData"):
			h.Set("Set-Cookie", "sid=s; Path=/")
			body = `{"error":{},"results":{"checkForm":"tok","USER":{"USER_ID":"7","BLOG_NAME":"M","OPTIONS":{"license_token":"l"}}}}`
		case strings.Contains(q, "method=deezer.pageProfile"):
			body = `{"error":{},"results":{"TAB":{"playlists":{"data":[
				{"PLAYLIST_ID":"1","TITLE":"mine","PARENT_USER_ID":"7","STATUS":0},
				{"PLAYLIST_ID":"2","TITLE":"shared","PARENT_USER_ID":"8","STATUS":2},
				{"PLAYLIST_ID":"3","TITLE":"followed","PARENT_USER_ID":"8","STATUS":0}]}}}}`
		}
		return &http.Response{StatusCode: 200, Status: "200 OK", Header: h, Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
	if err := c.Login(); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	old := client
	client = c
	mu.Unlock()
	t.Cleanup(func() { mu.Lock(); client = old; mu.Unlock() })

	for name, got := range map[string]string{"Playlists": Playlists(), "Home": Home()} {
		var out struct {
			Playlists []struct {
				Name                   string
				Collaborative, CanEdit bool
			}
		}
		if err := json.Unmarshal([]byte(got), &out); err != nil || len(out.Playlists) != 3 {
			t.Fatalf("%s: %v in %s", name, err, got)
		}
		for i, want := range []struct{ collaborative, canEdit bool }{{false, true}, {true, true}, {false, false}} {
			if p := out.Playlists[i]; p.Collaborative != want.collaborative || p.CanEdit != want.canEdit {
				t.Errorf("%s: %q collaborative=%v canEdit=%v, want %+v", name, p.Name, p.Collaborative, p.CanEdit, want)
			}
		}
	}
}
