package pipe

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func answer(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
}

// The exchange is the one Deezer accepts from a session cookie alone: checked with a
// real account on 30 December 2026. login/renew, with or without the query, answered
// 400 to the same cookie.
func TestRenewAsksTheWayDeezerAccepts(t *testing.T) {
	var asked int
	hc := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		asked++
		body := ""
		if r.Body != nil {
			b, _ := io.ReadAll(r.Body)
			body = string(b)
		}
		q := r.URL.Query()
		switch {
		case r.Method != http.MethodPost, r.URL.Scheme != "https", r.URL.Host != "auth.deezer.com", r.URL.Path != "/login/arl":
			t.Errorf("asked %s %s", r.Method, r.URL.Redacted())
		case q.Get("jo") != "p" || q.Get("rto") != "c" || q.Get("i") != "c" || len(q) != 3:
			t.Errorf("query %q", r.URL.RawQuery)
		case body != "" || r.Header.Get("Content-Type") != "":
			t.Errorf("body %q, content type %q", body, r.Header.Get("Content-Type"))
		case r.Header.Get("Cookie") != "arl=a; sid=s" || r.Header.Get("Authorization") != "":
			t.Error("the cookie was not sent as given, or a bearer went with it")
		}
		return answer(http.StatusOK, `{"jwt":"h.p.s","refresh_token":""}`), nil
	})}
	jwt, err := Renew(context.Background(), hc, "arl=a; sid=s")
	if err != nil || jwt != "h.p.s" || asked != 1 {
		t.Fatalf("jwt %q, err %v, asked %d times", jwt, err, asked)
	}
}

func TestRenewRefusals(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"no session", http.StatusUnauthorized, ``, ErrUnauthorized},
		{"bad request", http.StatusBadRequest, `{"error":"x"}`, ErrUnavailable},
		{"no bearer in the body", http.StatusOK, `{"refresh_token":""}`, ErrInvalid},
		{"not JSON", http.StatusOK, `<html>`, ErrInvalid},
		{"a redirect is not followed", http.StatusFound, ``, ErrUnavailable},
	} {
		hc := &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
			resp := answer(tc.status, tc.body)
			resp.Header.Set("Location", "https://example.invalid/")
			return resp, nil
		})}
		if jwt, err := Renew(context.Background(), hc, "arl=a"); err != tc.want || jwt != "" {
			t.Errorf("%s: jwt %q, err %v, want %v", tc.name, jwt, err, tc.want)
		}
	}
	if _, err := Renew(context.Background(), http.DefaultClient, ""); err != ErrUnauthorized {
		t.Errorf("without a cookie: %v", err)
	}
}

// A query still carries its JSON body and content type.
func TestDoSendsJSON(t *testing.T) {
	hc := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(r.Body)
		if r.URL.String() != apiURL || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Authorization") != "Bearer j" || r.Header.Get("Cookie") != "" || !strings.Contains(string(b), `"operationName":"Q"`) {
			t.Errorf("asked %s with %q", r.URL.Redacted(), b)
		}
		return answer(http.StatusOK, `{"data":{"ok":true}}`), nil
	})}
	var out struct{ OK bool }
	if err := Do(context.Background(), hc, "j", Request{OperationName: "Q", Query: "query Q { ok }"}, &out); err != nil || !out.OK {
		t.Fatal(out, err)
	}
}
