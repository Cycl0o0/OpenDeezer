package deezer

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/fetch"
)

// Link is one Deezer item named by a share URL or a deezer: URI.
type Link struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

// LinkError is a stable code a screen can show without the raw failure.
// Code is bad_host, not_found, or unsupported.
type LinkError struct{ Code string }

func (e *LinkError) Error() string {
	if e == nil || e.Code == "" {
		return "unsupported"
	}
	return e.Code
}

// Sentinel link failures. Error() is the code the UI is allowed to branch on.
var (
	ErrLinkBadHost     = &LinkError{Code: "bad_host"}
	ErrLinkNotFound    = &LinkError{Code: "not_found"}
	ErrLinkUnsupported = &LinkError{Code: "unsupported"}
)

// LinkCode returns the stable code for err, or "" when err is nil.
// Anything that is not a LinkError is not_found, so a transport failure
// never becomes a sentence that contains a URL.
func LinkCode(err error) string {
	if err == nil {
		return ""
	}
	var le *LinkError
	if errors.As(err, &le) && le.Code != "" {
		return le.Code
	}
	return ErrLinkNotFound.Code
}

// knownKinds are the items a share URL can name. "podcast" is accepted on
// input and stored as "show", which is the path Deezer publishes.
var knownKinds = map[string]string{
	"track":    "track",
	"album":    "album",
	"playlist": "playlist",
	"artist":   "artist",
	"show":     "show",
	"podcast":  "show",
	"episode":  "episode",
}

// LooksLikeLink reports whether raw is one Deezer link rather than a search.
// A sentence, a foreign host, or a title that only contains those letters is
// not a link, so the search box can keep searching.
func LooksLikeLink(raw string) bool {
	if strings.ContainsAny(strings.TrimSpace(raw), " \t\n") {
		return false
	}
	_, err := classify(raw)
	return err == nil
}

// ShareURL is the public page for kind and id. An unknown kind or a bad id
// returns an empty string.
func ShareURL(kind, id string) string {
	canon, ok := knownKinds[strings.ToLower(strings.TrimSpace(kind))]
	if !ok || !validID(id) {
		return ""
	}
	return "https://www.deezer.com/" + canon + "/" + id
}

// ParseLink reads a content link without using the network. A short
// link.deezer.com/s/… URL is not_found here; ResolveLink follows it.
func ParseLink(raw string) (Link, error) {
	p, err := classify(raw)
	if err != nil {
		return Link{}, err
	}
	if p.short {
		return Link{}, ErrLinkNotFound
	}
	return p.link, nil
}

// ResolveLink parses raw, following a Deezer short link when that is what
// was pasted. Redirects that leave a Deezer host are refused.
func ResolveLink(ctx context.Context, raw string) (Link, error) {
	return resolveLink(ctx, raw, getDeezer)
}

type classified struct {
	link  Link
	short bool
	page  string // absolute URL to fetch when short
}

func classify(raw string) (classified, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return classified{}, ErrLinkNotFound
	}
	low := strings.ToLower(s)
	if strings.HasPrefix(low, "deezer:") && !strings.HasPrefix(low, "deezer://") {
		return classifyDeezerColon(s)
	}
	if strings.HasPrefix(low, "deezer://") {
		return classifyPath(s[len("deezer://"):])
	}
	if !strings.Contains(s, "://") {
		if strings.Contains(strings.ToLower(s), "deezer.com") {
			s = "https://" + s
		} else {
			return classified{}, ErrLinkUnsupported
		}
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return classified{}, ErrLinkUnsupported
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return classified{}, ErrLinkUnsupported
	}
	u.User = nil
	if !DeezerHost(u.Hostname()) {
		return classified{}, ErrLinkBadHost
	}
	u.RawQuery = ""
	u.Fragment = ""
	segs := pathSegs(u.Path)
	if len(segs) >= 2 && segs[0] == "s" {
		u.Path = "/" + strings.Join(segs, "/")
		return classified{short: true, page: u.String()}, nil
	}
	link, err := linkFromSegs(segs)
	if err != nil {
		return classified{}, err
	}
	return classified{link: link}, nil
}

func classifyDeezerColon(s string) (classified, error) {
	rest := s[len("deezer:"):]
	parts := strings.Split(rest, ":")
	if len(parts) < 2 {
		return classified{}, ErrLinkUnsupported
	}
	link, err := finish(parts[0], parts[len(parts)-1])
	if err != nil {
		return classified{}, err
	}
	return classified{link: link}, nil
}

func classifyPath(path string) (classified, error) {
	path = strings.TrimSpace(path)
	if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	return finishSegs(pathSegs(path))
}

func finishSegs(segs []string) (classified, error) {
	link, err := linkFromSegs(segs)
	if err != nil {
		return classified{}, err
	}
	return classified{link: link}, nil
}

func linkFromSegs(segs []string) (Link, error) {
	if len(segs) == 0 {
		return Link{}, ErrLinkNotFound
	}
	if len(segs) >= 2 && isLocale(segs[0]) {
		segs = segs[1:]
	}
	if len(segs) < 2 {
		return Link{}, ErrLinkNotFound
	}
	return finish(segs[0], segs[1])
}

func finish(kind, id string) (Link, error) {
	canon, ok := knownKinds[strings.ToLower(strings.TrimSpace(kind))]
	if !ok {
		return Link{}, ErrLinkUnsupported
	}
	id = strings.TrimSpace(id)
	if !validID(id) {
		return Link{}, ErrLinkNotFound
	}
	return Link{Kind: canon, ID: id}, nil
}

func pathSegs(path string) []string {
	var out []string
	for _, s := range strings.Split(path, "/") {
		s = strings.TrimSpace(s)
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func isLocale(s string) bool {
	if len(s) != 2 {
		return false
	}
	for _, r := range s {
		if !unicode.IsLetter(r) {
			return false
		}
	}
	return true
}

func validID(id string) bool {
	id = strings.TrimSpace(id)
	if id == "" || len(id) > 32 {
		return false
	}
	digits := strings.TrimPrefix(id, "-")
	if digits == "" {
		return false
	}
	for _, r := range digits {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// DeezerHost reports whether host is deezer.com or a single-dot subdomain.
// A host that contains ".." is refused.
func DeezerHost(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if host == "" || strings.Contains(host, "..") {
		return false
	}
	if host == "deezer.com" {
		return true
	}
	return strings.HasSuffix(host, ".deezer.com")
}

func deezerRedirect(req *http.Request, via []*http.Request) error {
	if err := fetch.PublicRedirect(req, via); err != nil {
		return err
	}
	if !DeezerHost(req.URL.Hostname()) {
		return ErrLinkBadHost
	}
	// The content URL is the answer. Do not download the page behind it.
	if _, err := linkFromSegs(pathSegs(req.URL.Path)); err == nil {
		return http.ErrUseLastResponse
	}
	return nil
}

func getDeezer(ctx context.Context, raw string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "OpenDeezer")
	c := &http.Client{Timeout: 15 * time.Second, CheckRedirect: deezerRedirect}
	return c.Do(req)
}

func resolveLink(ctx context.Context, raw string, get func(context.Context, string) (*http.Response, error)) (Link, error) {
	p, err := classify(raw)
	if err != nil {
		return Link{}, err
	}
	if !p.short {
		return p.link, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	resp, err := get(ctx, p.page)
	if err != nil {
		if LinkCode(err) == ErrLinkBadHost.Code {
			return Link{}, ErrLinkBadHost
		}
		return Link{}, ErrLinkNotFound
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 512))
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		loc, lerr := resp.Location()
		if lerr != nil || loc == nil {
			return Link{}, ErrLinkNotFound
		}
		if !DeezerHost(loc.Hostname()) {
			return Link{}, ErrLinkBadHost
		}
		return linkFromSegs(pathSegs(loc.Path))
	}
	if resp.Request != nil && resp.Request.URL != nil && DeezerHost(resp.Request.URL.Hostname()) {
		if link, lerr := linkFromSegs(pathSegs(resp.Request.URL.Path)); lerr == nil {
			return link, nil
		}
	}
	return Link{}, ErrLinkNotFound
}
