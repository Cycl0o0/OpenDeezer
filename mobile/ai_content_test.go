package odmobile

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestAIContentFilterJSON(t *testing.T) {
	c := fakeMobileClient(t, "500")
	replacement := fakeMobileClient(t, "500")
	mu.Lock()
	old := client
	client = c
	mu.Unlock()
	t.Cleanup(func() { mu.Lock(); client = old; mu.Unlock() })
	listener := LibraryListener()
	calls := 0
	replace := false
	c.SetTransport(mobileRTFunc(func(r *http.Request) (*http.Response, error) {
		var body string
		switch r.URL.Host {
		case "auth.deezer.com":
			body = `{"jwt":"synthetic"}`
		case "pipe.deezer.com":
			calls++
			var op struct{ OperationName string }
			if err := json.NewDecoder(r.Body).Decode(&op); err != nil {
				t.Fatal(err)
			}
			switch op.OperationName {
			case "IsFilterAIContentEnabled":
				body = `{"data":{"me":{"id":"500","settings":{"id":"19","isFilterAIContentEnabled":false}}}}`
			case "EnableFilterAIContent":
				body = `{"data":{"enableFilterAIContent":{"__typename":"EnableFilterAIContentOutput","settings":{"id":"19","isFilterAIContentEnabled":false}}}}`
			case "DisableFilterAIContent":
				body = `{"errors":[{"message":"private"}]}`
			default:
				t.Fatal(op.OperationName)
			}
			if replace {
				mu.Lock()
				client = replacement
				mu.Unlock()
			}
		default:
			t.Fatal("unexpected service")
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
	check := func(key, action, want string) {
		t.Helper()
		if got := AIContentFilterJSON(key, action); got != want {
			t.Fatalf("%s: %s", action, got)
		}
	}
	check("old", "disable", `{"status":"listener"}`)
	check(listener, "toggle", `{"status":"invalid"}`)
	check(listener, "read", `{"status":"ok","enabled":false}`)
	check(listener, "enable", `{"status":"different","enabled":false}`)
	check(listener, "disable", `{"status":"unconfirmed"}`)
	replace = true
	check(listener, "read", `{"status":"listener"}`)
	if calls != 4 {
		t.Fatal(calls)
	}
}
