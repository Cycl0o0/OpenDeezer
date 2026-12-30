package fetch

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBytesEnforcesLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", 100)))
	}))
	defer srv.Close()
	if b, err := Bytes(context.Background(), srv.URL, 100); err != nil || len(b) != 100 {
		t.Fatalf("body at the limit: got %d bytes, %v", len(b), err)
	}
	if _, err := Bytes(context.Background(), srv.URL, 99); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("body over the limit: want ErrTooLarge, got %v", err)
	}
}

func TestBytesRejectsNonHTTP(t *testing.T) {
	for _, u := range []string{"", "file:///etc/passwd", "ftp://example.com/x", "/relative", "http://"} {
		if _, err := Bytes(context.Background(), u, 10); err == nil {
			t.Errorf("%q must be refused", u)
		}
	}
}

func TestBytesRefusesRedirectToLocalAddress(t *testing.T) {
	hit := false
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hit = true
		_, _ = w.Write([]byte("secret"))
	}))
	defer target.Close()
	srv := httptest.NewServer(http.RedirectHandler(target.URL, http.StatusFound))
	defer srv.Close()
	if _, err := Bytes(context.Background(), srv.URL, 100); err == nil {
		t.Fatal("a redirect to loopback must be refused")
	}
	if hit {
		t.Fatal("the local target was contacted")
	}
}

func TestRedirectPolicies(t *testing.T) {
	cases := []struct {
		url           string
		public, https bool
	}{
		{"https://cdn.example.com/a", true, true},
		{"http://cdn.example.com/a", true, false},
		{"https://127.0.0.1/a", false, false},
		{"https://192.168.1.4/a", false, false},
		{"https://169.254.169.254/latest", false, false},
		{"https://[::1]/a", false, false},
		{"https://[fe80::1%25eth0]/a", false, false},
		{"https://localhost./a", false, false},
		{"ftp://example.com/a", false, false},
	}
	for _, c := range cases {
		req, err := http.NewRequest(http.MethodGet, c.url, nil)
		if err != nil {
			t.Fatalf("%s: %v", c.url, err)
		}
		if got := PublicRedirect(req, nil) == nil; got != c.public {
			t.Errorf("PublicRedirect(%s) allowed=%v, want %v", c.url, got, c.public)
		}
		if got := HTTPSRedirect(req, nil) == nil; got != c.https {
			t.Errorf("HTTPSRedirect(%s) allowed=%v, want %v", c.url, got, c.https)
		}
	}
	req, _ := http.NewRequest(http.MethodGet, "https://example.com", nil)
	if PublicRedirect(req, make([]*http.Request, maxRedirects)) == nil {
		t.Error("the redirect chain must be capped")
	}
	for _, local := range []string{"[::1]", "[fe80::1%eth0]", "127.0.0.1", "localhost."} {
		if !IsLocalHost(local) {
			t.Errorf("IsLocalHost(%q) = false, want true", local)
		}
	}
}

func TestPublicImageURL(t *testing.T) {
	for _, raw := range []string{
		"https://:443/x", "https://user@cdn.example/x", "https://127.1/x",
		"https://0x7f000001/x", "https://100.64.0.1/x", "https://[::ffff:100.127.255.255]/x",
		"https://[fd7a:115c:a1e0::1]/x", "https://localhost./x",
	} {
		if PublicImageURL(raw) != "" {
			t.Errorf("accepted %q", raw)
		}
	}
	for _, raw := range []string{"https://cdn.example/cover?size=400", "https://100.128.0.1/x"} {
		if PublicImageURL(raw) != raw {
			t.Errorf("rejected %q", raw)
		}
	}
}
