// Package fetch holds the HTTP guards shared by everything that downloads data
// on behalf of a frontend: bounded bodies, http(s)-only URLs, and a redirect
// policy that never leaves the public internet.
package fetch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// MaxImage bounds a cover-art download. Deezer's largest covers are well under
// 2 MiB, so this only ever stops a runaway or hostile response.
const MaxImage = 8 << 20

const (
	maxRedirects = 10
	userAgent    = "Mozilla/5.0 OpenDeezer"
)

// ErrTooLarge is returned when a body exceeds the caller's limit. The data is
// rejected rather than truncated: half an image or JSON document is never useful.
var ErrTooLarge = errors.New("response too large")

// ReadAll reads r to the end, failing with ErrTooLarge past limit bytes.
func ReadAll(r io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, ErrTooLarge
	}
	return b, nil
}

// CheckURL accepts absolute http and https URLs only.
func CheckURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("unsupported URL %q: only http and https are allowed", u.Redacted())
	}
	return nil
}

// IsLocalHost reports whether host names this machine or a non-public network:
// localhost, or a loopback, private, link-local, multicast or unspecified IP
// literal. DNS names are not resolved.
func IsLocalHost(host string) bool {
	host = strings.TrimPrefix(strings.TrimSuffix(strings.TrimSpace(host), "]"), "[")
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	// An IPv6 zone ("fe80::1%eth0") is not part of what net.ParseIP accepts.
	if i := strings.IndexByte(host, '%'); i >= 0 {
		host = host[:i]
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsMulticast() || ip.IsUnspecified()
}

// PublicRedirect is an http.Client CheckRedirect for untrusted URLs: it caps the
// chain, keeps it on http(s), and refuses a hop to a local address.
func PublicRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= maxRedirects {
		return errors.New("too many redirects")
	}
	if err := CheckURL(req.URL.String()); err != nil {
		return err
	}
	if IsLocalHost(req.URL.Hostname()) {
		return fmt.Errorf("redirect to local address %s refused", req.URL.Host)
	}
	return nil
}

// HTTPSRedirect is PublicRedirect for requests that carry credentials: every hop
// must also stay on https.
func HTTPSRedirect(req *http.Request, via []*http.Request) error {
	if req.URL.Scheme != "https" {
		return fmt.Errorf("redirect to insecure URL on %s refused", req.URL.Host)
	}
	return PublicRedirect(req, via)
}

var client = Client(15 * time.Second)

// Client returns an HTTP client for untrusted URLs (see PublicRedirect).
func Client(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, CheckRedirect: PublicRedirect}
}

// Bytes downloads rawURL, returning at most limit bytes. Anything but a 200
// with a non-empty body is an error.
func Bytes(ctx context.Context, rawURL string, limit int64) ([]byte, error) {
	if err := CheckURL(rawURL); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("server returned %s", resp.Status)
	}
	b, err := ReadAll(resp.Body, limit)
	if err != nil {
		return nil, err
	}
	if len(b) == 0 {
		return nil, errors.New("empty response")
	}
	return b, nil
}
