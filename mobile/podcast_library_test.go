package odmobile

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestPodcastLibraryJSON(t *testing.T) {
	c := fakeMobileClient(t, "91234")
	other := fakeMobileClient(t, "91235")
	mu.Lock()
	previous := client
	client = c
	mu.Unlock()
	t.Cleanup(func() { mu.Lock(); client = previous; mu.Unlock() })
	listener := LibraryListener()
	type shelf struct {
		Listener string
		Error    string
		Shows    []struct{ ID string }
		Episodes map[string]struct{ Played bool }
		Latest   []struct{ ID, PodcastName string }
		Missing  int
	}
	var result shelf
	request := func(body string) {
		result = shelf{}
		raw := PodcastLibraryJSON(listener, body)
		if err := json.Unmarshal([]byte(raw), &result); err != nil || result.Error != "" || result.Listener != listener {
			t.Fatalf("%s returned %s", body, raw)
		}
	}
	request(`{"action":"follow","show":{"id":"91","name":"First"}}`)
	request(`{"action":"follow","show":{"id":"92","name":"Second"}}`)
	request(`{"action":"played","id":"41"}`)
	if len(result.Shows) != 2 || !result.Episodes["41"].Played {
		t.Fatal(result)
	}
	replace := false
	c.SetTransport(mobileRTFunc(func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Path, "/92/") {
			return nil, io.EOF
		}
		if replace {
			mu.Lock()
			client = other
			mu.Unlock()
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"data":[{"id":41,"title":"Old"},{"id":42,"title":"New"}]}`))}, nil
	}))
	request(`{"action":"feed"}`)
	if result.Missing != 1 || len(result.Latest) != 2 || result.Latest[0].ID != "42" || result.Latest[0].PodcastName != "First" {
		t.Fatal(result)
	}
	request(`{"action":"unplayed","id":"41"}`)
	request(`{"action":"unfollow","show":{"id":"92"}}`)
	if len(result.Episodes) != 0 || len(result.Shows) != 1 {
		t.Fatal(result)
	}
	replace = true
	for _, body := range []string{`{"action":"feed"}`, `{"action":"played","id":"41"}`} {
		var failure map[string]any
		if json.Unmarshal([]byte(PodcastLibraryJSON(listener, body)), &failure) != nil || len(failure) != 1 || failure["error"] == nil {
			t.Fatal(failure)
		}
	}
	listener = LibraryListener()
	request(`{"action":"library"}`)
	if len(result.Shows) != 0 || len(result.Episodes) != 0 {
		t.Fatal(result)
	}
}
