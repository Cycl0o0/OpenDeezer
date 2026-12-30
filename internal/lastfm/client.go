// Package lastfm scrobbles played tracks to the user's own Last.fm account.
//
// It is off by default. Nothing is sent unless the user turns scrobbling on,
// supplies their own Last.fm API key and secret, and authorizes OpenDeezer on
// their account. OpenDeezer ships no API key. The only data sent is what
// Last.fm needs to record a listen: artist, track, album, length and the time
// playback started.
package lastfm

import (
	"context"
	"crypto/md5" // the hash Last.fm's request signature is defined with
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/version"
)

const (
	// DefaultBaseURL is the Last.fm API root.
	DefaultBaseURL = "https://ws.audioscrobbler.com/2.0/"
	// authPage is where the user grants access to a request token.
	authPage = "https://www.last.fm/api/auth/"
	// MaxBatch is the most scrobbles Last.fm accepts in one call.
	MaxBatch = 50

	requestTimeout = 15 * time.Second
	maxBody        = 1 << 20
)

// Client talks to the Last.fm API with the user's own API account.
type Client struct {
	APIKey string
	Secret string
	// BaseURL overrides DefaultBaseURL (tests).
	BaseURL string
	// HTTP overrides the default client, which times out after 15 seconds.
	HTTP *http.Client
}

// Scrobble is one listen to submit.
type Scrobble struct {
	Artist string `json:"artist"`
	Track  string `json:"track"`
	Album  string `json:"album,omitempty"`
	// Timestamp is when the track started playing, in Unix seconds (UTC).
	Timestamp   int64 `json:"timestamp"`
	DurationSec int64 `json:"duration,omitempty"`
}

// Session is an authorized Last.fm session. Key does not expire; the user can
// revoke it from their Last.fm settings.
type Session struct {
	Name string `json:"name"`
	Key  string `json:"key"`
}

// Result is how Last.fm answered a batch: Ignored scrobbles were received but
// filtered out by Last.fm (too old, an ignored artist, a daily limit).
type Result struct {
	Accepted int
	Ignored  int
}

// APIError is an error Last.fm returned in its response body.
type APIError struct {
	Code    int
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("last.fm error %d: %s", e.Code, e.Message)
}

// HTTPError is a response that carried no Last.fm error body.
type HTTPError struct{ Status int }

func (e *HTTPError) Error() string { return fmt.Sprintf("last.fm: HTTP %d", e.Status) }

// Last.fm error codes this package acts on.
const (
	codeAuthFailed       = 4
	codeOperationFailed  = 8
	codeInvalidSession   = 9
	codeInvalidAPIKey    = 10
	codeServiceOffline   = 11
	codeInvalidSignature = 13
	codeTokenNotApproved = 14
	codeTemporaryError   = 16
	codeSuspendedAPIKey  = 26
	codeRateLimited      = 29
)

// Retryable reports whether the same request may succeed later: anything but a
// refusal by Last.fm itself.
func Retryable(err error) bool {
	if err == nil {
		return false
	}
	var api *APIError
	if errors.As(err, &api) {
		switch api.Code {
		case codeOperationFailed, codeServiceOffline, codeTemporaryError, codeRateLimited:
			return true
		}
		return false
	}
	// Anything else did not come from Last.fm itself: the network is down, or a
	// proxy or CDN answered in its place, whatever the status. That says nothing
	// about the scrobbles, so they are kept. The queue is bounded and they expire
	// after two weeks, so this cannot go on forever.
	return true
}

// CredentialsRejected reports whether Last.fm refused the session, the API key
// or the secret. Retrying is pointless until the user logs in again or fixes
// the key.
func CredentialsRejected(err error) bool {
	var api *APIError
	if !errors.As(err, &api) {
		return false
	}
	switch api.Code {
	case codeAuthFailed, codeInvalidSession, codeInvalidAPIKey, codeInvalidSignature, codeSuspendedAPIKey:
		return true
	}
	return false
}

// TokenNotApproved reports whether Session failed because the user has not yet
// granted access to the request token.
func TokenNotApproved(err error) bool {
	var api *APIError
	return errors.As(err, &api) && api.Code == codeTokenNotApproved
}

// AuthToken fetches a request token, the first step of the desktop login. It
// is valid for 60 minutes.
func (c *Client) AuthToken(ctx context.Context) (string, error) {
	var out struct {
		Token string `json:"token"`
	}
	if err := c.call(ctx, "auth.getToken", nil, &out); err != nil {
		return "", err
	}
	if out.Token == "" {
		return "", errors.New("last.fm: empty request token")
	}
	return out.Token, nil
}

// AuthURL is the page the user opens to grant access to token.
func (c *Client) AuthURL(token string) string {
	return authPage + "?" + url.Values{"api_key": {c.APIKey}, "token": {token}}.Encode()
}

// Session exchanges an approved request token for a session. TokenNotApproved
// tells the "not granted yet" failure apart.
func (c *Client) Session(ctx context.Context, token string) (Session, error) {
	var out struct {
		Session Session `json:"session"`
	}
	if err := c.call(ctx, "auth.getSession", map[string]string{"token": token}, &out); err != nil {
		return Session{}, err
	}
	if out.Session.Key == "" {
		return Session{}, errors.New("last.fm: empty session key")
	}
	return out.Session, nil
}

// NowPlaying sends one live update. Last.fm expects unindexed parameters
// and no start timestamp for this method. A missed update is never replayed.
func (c *Client) NowPlaying(ctx context.Context, key string, track Scrobble) error {
	params := map[string]string{"sk": key, "artist": track.Artist, "track": track.Track}
	if track.Album != "" {
		params["album"] = track.Album
	}
	if track.DurationSec > 0 {
		params["duration"] = strconv.FormatInt(track.DurationSec, 10)
	}
	var reply struct {
		NowPlaying json.RawMessage `json:"nowplaying"`
	}
	if err := c.call(ctx, "track.updateNowPlaying", params, &reply); err != nil {
		return err
	}
	if len(reply.NowPlaying) == 0 {
		return errors.New("last.fm: missing now playing response")
	}
	return nil
}

// Scrobble submits up to MaxBatch listens for the session.
func (c *Client) Scrobble(ctx context.Context, sessionKey string, batch []Scrobble) (Result, error) {
	if len(batch) == 0 || len(batch) > MaxBatch {
		return Result{}, fmt.Errorf("last.fm: a batch holds 1 to %d scrobbles, got %d", MaxBatch, len(batch))
	}
	params := map[string]string{"sk": sessionKey}
	for i, s := range batch {
		idx := "[" + strconv.Itoa(i) + "]"
		params["artist"+idx] = s.Artist
		params["track"+idx] = s.Track
		params["timestamp"+idx] = strconv.FormatInt(s.Timestamp, 10)
		if s.Album != "" {
			params["album"+idx] = s.Album
		}
		if s.DurationSec > 0 {
			params["duration"+idx] = strconv.FormatInt(s.DurationSec, 10)
		}
	}
	var out struct {
		Scrobbles struct {
			Attr struct {
				Accepted count `json:"accepted"`
				Ignored  count `json:"ignored"`
			} `json:"@attr"`
		} `json:"scrobbles"`
	}
	if err := c.call(ctx, "track.scrobble", params, &out); err != nil {
		return Result{}, err
	}
	attr := out.Scrobbles.Attr
	if attr.Accepted < 0 || attr.Ignored < 0 || int(attr.Accepted) > len(batch) || int(attr.Ignored) != len(batch)-int(attr.Accepted) {
		return Result{}, errors.New("last.fm: incomplete scrobble acknowledgement")
	}
	return Result{Accepted: int(attr.Accepted), Ignored: int(attr.Ignored)}, nil
}

// count is an integer Last.fm writes either as a number or as a string.
type count int

func (n *count) UnmarshalJSON(b []byte) error {
	v, err := strconv.Atoi(strings.Trim(string(b), `"`))
	if err != nil {
		return nil // a count is informational: never fail a call over it
	}
	*n = count(v)
	return nil
}

// call sends one signed POST and decodes the JSON answer into out. Parameters
// travel in the request body, never in the URL, so neither the session key nor
// the signature can end up in an error message or a proxy log.
func (c *Client) call(ctx context.Context, method string, params map[string]string, out any) error {
	if c.APIKey == "" || c.Secret == "" {
		return ErrNoAPIKey
	}
	form := url.Values{}
	for k, v := range params {
		form.Set(k, v)
	}
	form.Set("method", method)
	form.Set("api_key", c.APIKey)
	form.Set("api_sig", sign(form, c.Secret))
	form.Set("format", "json") // not part of the signature

	base := c.BaseURL
	if base == "" {
		base = DefaultBaseURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", "OpenDeezer/"+version.Number)

	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: requestTimeout}
	}
	// A 307/308 would replay the signed form, including the session key.
	client := *hc
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return err
	}

	// Last.fm reports failures in the body, usually alongside a 4xx status.
	var fail struct {
		Error   int    `json:"error"`
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &fail) == nil && fail.Error != 0 {
		return &APIError{Code: fail.Error, Message: fail.Message}
	}
	if resp.StatusCode != http.StatusOK {
		return &HTTPError{Status: resp.StatusCode}
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("last.fm: unreadable %s response: %w", method, err)
	}
	return nil
}

// ErrNoAPIKey is returned when no Last.fm API key and secret are configured.
// OpenDeezer ships none: the user creates their own at
// https://www.last.fm/api/account/create.
var ErrNoAPIKey = errors.New("a Last.fm API key and shared secret are required")

// sign computes api_sig: every parameter as name+value, ordered by name, then
// the shared secret, hashed with MD5. "format" and "callback" are left out.
func sign(form url.Values, secret string) string {
	names := make([]string, 0, len(form))
	for k := range form {
		if k == "format" || k == "callback" {
			continue
		}
		names = append(names, k)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, k := range names {
		b.WriteString(k)
		b.WriteString(form.Get(k))
	}
	b.WriteString(secret)
	sum := md5.Sum([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}
