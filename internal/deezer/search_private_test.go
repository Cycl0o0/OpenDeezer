package deezer

import (
	"errors"
	"net"
	"net/http"
	"strings"
	"testing"
)

// Neither the network's error, which names the address, nor Deezer's own words bring
// what somebody searched for into an error. The reason stays.
func TestSearchKeepsTransportAndProviderTextPrivate(t *testing.T) {
	const words = "personal-search-words"
	var answer func() (*http.Response, error)
	c := New("dummy")
	c.SetTransport(rtFunc(func(*http.Request) (*http.Response, error) { return answer() }))
	reply := func(status int, body string) func() (*http.Response, error) {
		return func() (*http.Response, error) {
			resp := jsonResponse([]byte(body))
			resp.StatusCode = status
			return resp, nil
		}
	}
	for _, tc := range []struct {
		name   string
		answer func() (*http.Response, error)
		is     error
	}{
		{"no network", func() (*http.Response, error) { return nil, &net.DNSError{Name: words, Err: "no such host"} }, ErrNoNetwork},
		{"broken transport", func() (*http.Response, error) { return nil, errors.New("bad " + words) }, nil},
		{"HTTP status", reply(http.StatusBadGateway, words), nil},
		{"quota", reply(http.StatusOK, `{"error":{"message":"Quota limit exceeded for `+words+`","code":4}}`), errQuota},
		{"refusal", reply(http.StatusOK, `{"error":{"message":"no results for `+words+`","code":600}}`), nil},
	} {
		answer = tc.answer
		_, page := c.restGet("/search/artist?q=" + words)
		_, all := c.Search(words)
		_, podcasts := c.SearchPodcasts(words)
		for call, err := range map[string]error{"a page": page, "all": all, "podcasts": podcasts} {
			if err == nil || strings.Contains(err.Error(), words) || !strings.Contains(err.Error(), "/search") {
				t.Errorf("%s, %s: %v", tc.name, call, err)
			}
			if tc.is != nil && !errors.Is(err, tc.is) {
				t.Errorf("%s, %s: %v is not %v", tc.name, call, err, tc.is)
			}
		}
	}
	// Other errors keep their text, which says what went wrong.
	answer = reply(http.StatusOK, `{"error":{"message":"no data","code":800}}`)
	if _, err := c.restGet("/album/1"); err == nil || !strings.Contains(err.Error(), "no data") {
		t.Errorf("an album: %v", err)
	}
}
