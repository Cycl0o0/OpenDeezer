// Package deezer is a Deezer client: ARL login, gw-light + public REST browse,
// and track -> CDN-url resolution. The ARL never leaves the machine beyond the
// requests it makes to Deezer.
package deezer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/fetch"
	odlog "github.com/Cycl0o0/OpenDeezer/v4/internal/log"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/mediacache"
)

// ErrARLExpired is returned by Login when the ARL cookie is missing/expired or
// otherwise rejected, so callers can distinguish "re-auth needed" from a
// transient network failure and prompt the user accordingly.
var ErrARLExpired = errors.New("ARL expired or invalid — re-login required")

// ErrNoNetwork wraps any transport-level failure reaching Deezer (DNS failure,
// connection refused, host/network unreachable, TLS/dial timeout, context
// deadline). Callers use errors.Is(err, ErrNoNetwork) to show a "No Internet"
// screen and offer a retry, instead of mistaking an outage for an expired ARL
// (ErrARLExpired) and forcing the user to re-authenticate. The two are mutually
// exclusive: a reachable Deezer that rejects the ARL yields ErrARLExpired; an
// unreachable Deezer yields ErrNoNetwork.
var ErrNoNetwork = errors.New("no internet connection")

// ErrNoFullMedia signals that resolveMediaURL obtained no full-length source
// because the account is not entitled (Free tier, geo, licensing, etc.). It is
// distinct from transient transport, 5xx, or rate-limit errors. PrepareStream
// falls back to the 30 s preview ONLY on ErrNoFullMedia (wrapped); any other
// error from resolve (after retries) is returned as-is so callers see the real
// failure instead of a silent clip downgrade.
var ErrNoFullMedia = errors.New("no full-length media available for this account")

// ErrUnavailable is returned (wrapped) by PrepareStream when the track itself
// can't be played for this account: Deezer serves no full stream for it, the
// replacement it names (if any) can't be played either, and there is no
// preview. Unlike a network, login or server failure, it says nothing about the
// next track, so a queue skips past it the way the web player does. Test with
// IsUnavailable.
var ErrUnavailable = errors.New("track unavailable")

// IsUnavailable reports whether err (or anything it wraps) is ErrUnavailable.
func IsUnavailable(err error) bool { return errors.Is(err, ErrUnavailable) }

// gwAPIError is a gw-light answer whose "error" envelope is populated: Deezer
// was reached and refused the call (e.g. a song id it no longer knows).
type gwAPIError struct {
	method string
	detail string // the raw error envelope, e.g. {"DATA_ERROR":"..."}
}

func (e *gwAPIError) Error() string { return fmt.Sprintf("deezer gw %s: %s", e.method, e.detail) }

// ErrProfileUnavailable is returned when a Family profile could not be entered.
// From Login it may be treated as a warning: the session is logged in as the
// account's default profile and the selection is cleared. From anything else it is
// a failure, and the session is still the one it was.
var ErrProfileUnavailable = errors.New("family profile unavailable")

// errListenerChanged is returned for a request whose token was refused and whose
// listener has been replaced since: sending it again would act on the library of
// somebody else.
var errListenerChanged = errors.New("another profile took over the session")

// classifyNet wraps err with ErrNoNetwork when it is a transport/reachability
// failure (so errors.Is(err, ErrNoNetwork) holds), and returns err unchanged
// otherwise. Every c.http.Do call site pipes its transport error through this so
// the online/offline distinction is made in exactly one place. HTTP-level
// rejections (non-2xx, Deezer error envelopes) are NOT network errors and are
// left to the existing per-call handling.
func classifyNet(err error) error {
	if err == nil {
		return nil
	}
	if isNetworkErr(err) {
		return fmt.Errorf("%w: %v", ErrNoNetwork, err)
	}
	return err
}

// isNetworkErr reports whether err is a transport-level connectivity failure.
// net/http wraps transport errors in *url.Error, whose Unwrap chain reaches the
// underlying *net.OpError / *net.DNSError / syscall.Errno / context deadline, so
// errors.As/Is see through it.
func isNetworkErr(err error) bool {
	if err == nil {
		return false
	}
	// Dial/read/write timeouts and the request context deadline (30s client
	// timeout fires as context.DeadlineExceeded).
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	// DNS resolution failure (host not found / no route to resolver).
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return true
	}
	// Refused / unreachable / network-down at the syscall layer.
	for _, se := range []syscall.Errno{
		syscall.ECONNREFUSED, syscall.ECONNRESET, syscall.EHOSTUNREACH,
		syscall.ENETUNREACH, syscall.ENETDOWN, syscall.ETIMEDOUT,
	} {
		if errors.Is(err, se) {
			return true
		}
	}
	// Any remaining net.Error that reports itself as a timeout, plus the generic
	// dial/OpError case (covers platforms/TLS handshakes not caught above).
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	var opErr *net.OpError
	return errors.As(err, &opErr)
}

// IsNoNetwork reports whether err (or anything it wraps) is a transport-level
// connectivity failure. Exported for callers outside this package (the FFI
// bindings, the TUI) that classify a login/browse failure.
func IsNoNetwork(err error) bool { return errors.Is(err, ErrNoNetwork) }

// IsARLExpired reports whether err is an expired/invalid-ARL auth failure.
func IsARLExpired(err error) bool { return errors.Is(err, ErrARLExpired) }

// IsNoFullMedia reports whether err indicates an entitlement rejection
// (no full track source) rather than a transient problem.
func IsNoFullMedia(err error) bool { return errors.Is(err, ErrNoFullMedia) }

// isTransientMediaProblem reports true for transport, timeout, 5xx and rate
// limit cases that must be retried (inside resolve) and must NOT trigger a
// preview fallback in PrepareStream. We treat HTTP 5xx and 429 as transient;
// other HTTP 4xx and Deezer error payloads without those signals are treated
// as entitlement rejections (so preview is appropriate for free/geo cases).
func isTransientMediaProblem(err error, apiErr string) bool {
	if err != nil {
		if IsNoNetwork(err) || isNetworkErr(err) || errors.Is(err, context.DeadlineExceeded) {
			return true
		}
		low := strings.ToLower(err.Error())
		if strings.Contains(low, "timeout") || strings.Contains(low, "5") && strings.Contains(low, "http") {
			return true
		}
	}
	if apiErr != "" {
		if strings.HasPrefix(apiErr, "HTTP 5") {
			return true
		}
		low := strings.ToLower(apiErr)
		if strings.Contains(low, "429") || strings.Contains(low, "rate") || strings.Contains(low, "too many requests") {
			return true
		}
	}
	return false
}

const (
	gwURL    = "https://www.deezer.com/ajax/gw-light.php"
	mediaURL = "https://media.deezer.com/v1/get_url"
	restURL  = "https://api.deezer.com"

	userAgent = "Mozilla/5.0 OpenDeezer/0.1"

	// maxResponseBytes bounds one API answer. The largest legitimate ones (a
	// 200-track page) are a few hundred kilobytes.
	maxResponseBytes = 32 << 20
)

// Client holds an authenticated Deezer session.
type Client struct {
	downloads          *DownloadQueue // guarded by mu, retired before changing listeners
	switchingDownloads bool
	flow               *FlowSession // default FlowMore cursor, guarded by mu
	quality            int32        // 0=MP3_128, 1=MP3_320, 2=FLAC (lossless) — set atomically
	http               *http.Client
	restURLOverride    string // override for testing REST API base URL

	// loginMu serializes whole logins (a Family switch is several requests).
	loginMu     sync.Mutex
	filterEpoch atomic.Uint64 // explicit login attempts revoke filter approvals, including on failure
	pipeToken   string        // held under loginMu, cleared on every published session

	// mu guards every session/identity field below: they are (re)written by a
	// login, which can run concurrently with reads from the control-API HTTP
	// goroutine (browse) and Bubble Tea command goroutines. All writes happen in
	// one locked block at the end of a login. A request reads what it needs in one
	// step (current), so that its token and its cookie belong to one listener.
	mu           sync.RWMutex
	arl          string
	apiToken     string
	licenseToken string
	sid          string
	userID       string
	rootID       string // account the ARL belongs to; userID is the profile in use
	userName     string
	offerName    string // e.g. "Deezer Premium", "Deezer Free"
	canHiFi      bool   // account entitled to lossless
	canHQ        bool   // account entitled to MP3_320
	profileID    string // Family profile to switch to after login ("" = default)

	// Free-tier ads / listen logging (see ads.go). adMu guards the cadence state.
	adMu        sync.Mutex
	adOnce      sync.Once   // lazy one-shot deezer.adConfig fetch
	adCad       AdCadence   // audio-ad schedule (Enabled=false on paid accounts)
	adPlays     int         // tracks reported this session (drives the cadence)
	adsDisabled atomic.Bool // user opted out of play-reporting/ads (free, at own risk)
}

// Account summarizes the logged-in user's plan and entitlements.
type Account struct {
	UserID   string `json:"userId"`
	Name     string `json:"name"`
	Offer    string `json:"offer"`
	CanHQ    bool   `json:"canHq"`   // entitled to MP3 320
	CanHiFi  bool   `json:"canHifi"` // entitled to lossless FLAC
	Premium  bool   `json:"premium"` // a paid plan that can stream on-demand
	LoggedIn bool   `json:"loggedIn"`
}

// Quality levels.
const (
	QualityNormal   = 0 // MP3 128
	QualityHigh     = 1 // MP3 320
	QualityLossless = 2 // FLAC (HiFi) — falls back to MP3 if unavailable
)

// SetQuality selects the preferred stream quality (0..2). Deezer returns the
// first format the account+track is entitled to, so an unentitled FLAC/320
// automatically falls back to a lower MP3 format.
func (c *Client) SetQuality(q int) {
	if q < 0 {
		q = 0
	} else if q > 2 {
		q = 2
	}
	atomic.StoreInt32(&c.quality, int32(q))
}

// Quality returns the current preference (0..2).
func (c *Client) Quality() int { return int(atomic.LoadInt32(&c.quality)) }

// SetHighQuality keeps the old bool API: true => MP3_320, false => MP3_128.
func (c *Client) SetHighQuality(high bool) {
	if high {
		c.SetQuality(QualityHigh)
	} else {
		c.SetQuality(QualityNormal)
	}
}

// HighQuality reports whether the preference is at least MP3_320.
func (c *Client) HighQuality() bool { return c.Quality() >= QualityHigh }

// New builds a client for the given ARL (not yet logged in).
func New(arl string) *Client {
	return &Client{
		arl: strings.TrimSpace(arl),
		http: &http.Client{
			Timeout: 30 * time.Second,
			// Requests carry the ARL cookie, so a redirect must stay on https and on
			// the public internet (and within a hop cap).
			CheckRedirect: fetch.HTTPSRedirect,
		},
	}
}

// SetTransport replaces the underlying HTTP transport. Intended for offline
// tests in other internal packages; call it before Login.
func (c *Client) SetTransport(rt http.RoundTripper) {
	c.http.Transport = rt
}

// LoggedIn reports whether Login succeeded.
func (c *Client) LoggedIn() bool { return c.apiTok() != "" }

// UserID returns the numeric Deezer user id (after Login).
func (c *Client) UserID() string { return c.uid() }

// Identity returns the id of the account the ARL belongs to and the id of the
// Family profile in use. They are equal outside a Family plan, and "" before Login.
func (c *Client) Identity() (root, profile string) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.rootID, c.userID
}

// Locked accessors for the session fields (safe under concurrent Login).
func (c *Client) apiTok() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.apiToken
}
func (c *Client) uid() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.userID
}

// current returns the session in use.
func (c *Client) current() session {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return session{
		arl: c.arl, sid: c.sid, apiToken: c.apiToken, userID: c.userID, rootID: c.rootID,
		licenseToken: c.licenseToken, userName: c.userName, offerName: c.offerName,
		canHQ: c.canHQ, canHiFi: c.canHiFi,
	}
}

// session is one getUserData result, staged before it is published to the
// Client so a multi-step login never exposes an intermediate identity.
type session struct {
	sid, apiToken, userID, licenseToken, userName, offerName string
	arl                                                      string // what it was opened with
	rootID                                                   string // account the ARL belongs to
	canHQ, canHiFi                                           bool
}

func (s session) sameListener(other session) bool {
	return s.rootID == other.rootID && s.userID == other.userID
}

// Invalidate existing filter controls before waiting for loginMu, and any
// opened during the transition before releasing it. Automatic renewals keep
// the same listener and do not enter this path.
func (c *Client) beginListenerChange() {
	c.filterEpoch.Add(1)
	c.loginMu.Lock()
	c.mu.Lock()
	q := c.downloads
	c.downloads = nil
	c.switchingDownloads = true
	c.mu.Unlock()
	if q != nil {
		q.Close()
	}
}

func (c *Client) endListenerChange() {
	c.mu.Lock()
	c.switchingDownloads = false
	c.mu.Unlock()
	c.filterEpoch.Add(1)
	c.loginMu.Unlock()
}

// Login authenticates and fetches api_token + license_token + sid + user id.
// When a Family profile is selected (SetProfileID), the session is then switched
// to it. If that profile can't be entered (another account, member removed from the
// plan…), Login keeps the default profile's session rather than locking the user
// out, forgets the selection and returns ErrProfileUnavailable.
//
// Falling back like this changes who is listening, so it is only for a login the
// user is waiting for. A request that finds its token expired uses renew.
func (c *Client) Login() error { return c.LoginWith("") }

// LoginWith is Login with another ARL, which replaces the one in use once Deezer
// has accepted it. "" keeps the one in use.
func (c *Client) LoginWith(arl string) error {
	c.beginListenerChange() // holds loginMu
	defer c.endListenerChange()

	if arl == "" {
		arl = c.current().arl
	}
	want := c.ProfileID()
	s, err := c.openSession(arl, want)
	if err != nil && !errors.Is(err, ErrProfileUnavailable) {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.setSession(s)
	if err != nil && c.profileID == want {
		c.profileID = ""
	}
	return err
}

// renew replaces the session stale, whose token Deezer refused, with a fresh one
// for the same listener, and returns it. When another request has done so already,
// that session is returned instead of logging in again.
//
// It never changes who is listening. If Deezer won't let the listener back in, the
// session stays as it is and the error is ErrProfileUnavailable: the front ends go
// on showing that listener, whose likes and playlist edits must not end up in the
// default profile's library.
func (c *Client) renew(stale session) (session, error) {
	c.loginMu.Lock()
	defer c.loginMu.Unlock()

	now := c.current()
	if !now.sameListener(stale) {
		return session{}, errListenerChanged
	}
	if now != stale {
		return now, nil
	}
	want := now.userID
	if want == "" {
		want = c.ProfileID()
	}
	s, err := c.openSession(now.arl, want)
	if err != nil {
		return session{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.setSession(s)
	return s, nil
}

// openSession logs in with arl and enters the profile want ("" = the account's
// default one) with user.loginMulti, exactly like deezer.com's profile picker, then
// loads the user data again on that same sid.
//
// It publishes nothing, so concurrent readers never see the default profile's
// identity in the middle of a switch. When want can't be entered, the error is
// ErrProfileUnavailable and the session returned is the default profile's. Call it
// with loginMu held.
func (c *Client) openSession(arl, want string) (session, error) {
	s, err := c.fetchSession(sessionCookie(arl, ""), "")
	if err != nil {
		return session{}, err
	}
	s.arl = arl
	s.rootID = s.userID // before any profile switch
	if want == "" || want == s.userID {
		return s, nil
	}
	_, gwErr, err := c.gwRaw(s, "user.loginMulti", fmt.Sprintf(`{"account_id":%s}`, want))
	if err != nil {
		return session{}, err
	}
	if gwErr != "" {
		return s, fmt.Errorf("%w: deezer gw user.loginMulti: %s", ErrProfileUnavailable, gwErr)
	}
	// Same sid, now bound to the chosen profile: reload its identity + tokens.
	s2, err := c.fetchSession(sessionCookie(arl, s.sid), s.sid)
	if err != nil {
		return session{}, err
	}
	s2.arl, s2.rootID = arl, s.rootID
	if s2.userID != want {
		return s2, fmt.Errorf("%w: session still on user %s", ErrProfileUnavailable, s2.userID)
	}
	return s2, nil
}

// sessionCookie is the Cookie header for an ARL session bound to sid.
func sessionCookie(arl, sid string) string {
	ck := "arl=" + arl
	if sid != "" {
		ck += "; sid=" + sid
	}
	return ck
}

// setSession publishes a staged session. Call it with mu held for writing: all
// fields change in one step, so readers never observe a half-updated session.
func (c *Client) setSession(s session) {
	c.pipeToken = ""
	c.arl = s.arl
	c.sid = s.sid
	c.apiToken = s.apiToken
	c.userID = s.userID
	c.rootID = s.rootID
	c.licenseToken = s.licenseToken
	c.userName = s.userName
	c.canHQ = s.canHQ
	c.canHiFi = s.canHiFi
	c.offerName = s.offerName
}

// fetchSession runs deezer.getUserData with the given Cookie header and returns
// the session it describes, without publishing it. prevSid is kept when Deezer
// doesn't resend a sid (it may not when the request already carried one).
func (c *Client) fetchSession(cookie, prevSid string) (session, error) {
	u := gwURL + "?method=deezer.getUserData&input=3&api_version=1.0&api_token="
	req, err := http.NewRequest(http.MethodPost, u, strings.NewReader("{}"))
	if err != nil {
		return session{}, err
	}
	req.Header.Set("Cookie", cookie)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", userAgent)

	resp, err := c.http.Do(req)
	if err != nil {
		return session{}, classifyNet(err)
	}
	defer resp.Body.Close()

	// Pull sid from Set-Cookie.
	sid := prevSid
	for _, ck := range resp.Cookies() {
		if strings.EqualFold(ck.Name, "sid") {
			sid = ck.Value
		}
	}

	body, err := fetch.ReadAll(resp.Body, maxResponseBytes)
	if err != nil {
		return session{}, err
	}
	var parsed struct {
		Results struct {
			CheckForm string `json:"checkForm"`
			User      struct {
				UserID    json.Number `json:"USER_ID"`
				BlogName  string      `json:"BLOG_NAME"`
				Firstname string      `json:"FIRSTNAME"`
				Options   struct {
					LicenseToken   string `json:"license_token"`
					WebHQ          bool   `json:"web_hq"`
					WebLossless    bool   `json:"web_lossless"`
					MobileHQ       bool   `json:"mobile_hq"`
					MobileLossless bool   `json:"mobile_lossless"`
				} `json:"OPTIONS"`
			} `json:"USER"`
			Offers []struct {
				Title string `json:"title"`
			} `json:"OFFERS"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return session{}, fmt.Errorf("parse getUserData: %w", err)
	}
	// A populated error envelope with empty results is a gateway/quota failure,
	// not an auth one — don't misreport it as an expired ARL (unless it actually
	// asks for auth).
	gwErr, err := gwError(body)
	if err != nil {
		return session{}, err
	}
	if gwErr != "" && !strings.Contains(gwErr, "AUTH") {
		return session{}, fmt.Errorf("deezer gw deezer.getUserData: %s", gwErr)
	}
	apiToken := parsed.Results.CheckForm
	userID := parsed.Results.User.UserID.String()
	licenseToken := parsed.Results.User.Options.LicenseToken
	if apiToken == "" || userID == "" || userID == "0" {
		// A blank checkForm / user 0 is exactly what Deezer returns for an
		// anonymous (= expired/invalid ARL) session.
		return session{}, ErrARLExpired
	}
	userName := parsed.Results.User.BlogName
	if userName == "" {
		userName = parsed.Results.User.Firstname
	}
	opt := parsed.Results.User.Options
	canHQ := opt.WebHQ || opt.MobileHQ
	canHiFi := opt.WebLossless || opt.MobileLossless
	offerName := ""
	if len(parsed.Results.Offers) > 0 {
		offerName = parsed.Results.Offers[0].Title
	}
	if offerName == "" {
		switch {
		case canHiFi:
			offerName = "Deezer (HiFi)"
		case canHQ:
			offerName = "Deezer Premium"
		default:
			offerName = "Deezer Free"
		}
	}

	return session{
		sid:          sid,
		apiToken:     apiToken,
		userID:       userID,
		licenseToken: licenseToken,
		userName:     userName,
		canHQ:        canHQ,
		canHiFi:      canHiFi,
		offerName:    offerName,
	}, nil
}

// Account returns the logged-in user's plan + entitlement summary.
func (c *Client) Account() Account {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return Account{
		UserID:  c.userID,
		Name:    c.userName,
		Offer:   c.offerName,
		CanHQ:   c.canHQ,
		CanHiFi: c.canHiFi,
		// Premium = entitled to on-demand HQ/lossless streaming. Deezer Free has
		// neither, so it can't actually stream tracks in this client.
		Premium:  c.canHQ || c.canHiFi,
		LoggedIn: c.apiToken != "",
	}
}

// gwRaw performs one gw-light call on the session s (openSession uses one that is
// not published yet) and returns the body and any structured API error.
func (c *Client) gwRaw(s session, method, jsonBody string) ([]byte, string, error) {
	return c.gwRawContext(context.Background(), s, method, jsonBody)
}

func (c *Client) gwRawContext(ctx context.Context, s session, method, jsonBody string) ([]byte, string, error) {
	if s.apiToken == "" {
		return nil, "", fmt.Errorf("not logged in")
	}
	u := gwURL + "?method=" + method + "&input=3&api_version=1.0&api_token=" + url.QueryEscape(s.apiToken)
	verb := http.MethodPost
	if method == pageMethod { // a page is read, with its input in the address
		verb, u, jsonBody = http.MethodGet, u+"&gateway_input="+url.QueryEscape(jsonBody), ""
	}
	req, err := http.NewRequestWithContext(ctx, verb, u, strings.NewReader(jsonBody))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Cookie", sessionCookie(s.arl, s.sid))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", userAgent)
	client := c.http
	if method == "playlist.updateOrder" {
		// A 307/308 can replay the entire order before MoveTrack sees
		// the first reply. Only the editor may authorize another POST.
		once := *client
		once.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		client = &once
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", classifyNet(err)
	}
	defer resp.Body.Close()
	body, err := fetch.ReadAll(resp.Body, maxResponseBytes)
	if err != nil {
		return nil, "", err
	}
	if method == "playlist.updateOrder" && resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return nil, "", fmt.Errorf("deezer gw %s: HTTP %d", method, resp.StatusCode)
	}
	detail, err := gwError(body)
	// A failed status whose body still names the gateway error is handed on as
	// that error, never as a result: gw retries a token rejection, and what the
	// error says (a song Deezer doesn't know, say) decides how a queue takes it.
	if (resp.StatusCode < 200 || resp.StatusCode >= 300) && detail == "" {
		return nil, "", fmt.Errorf("deezer gw %s: HTTP %d", method, resp.StatusCode)
	}
	if err != nil {
		return nil, "", fmt.Errorf("deezer gw %s: %w", method, err)
	}
	return body, detail, nil
}

// gwError extracts a gw error message from the response envelope. gw returns
// "error":{} / "error":[] when OK, and a populated object/array otherwise
// (e.g. {"VALID_TOKEN_REQUIRED":"..."}).
func gwError(body []byte) (string, error) {
	var env struct {
		Error   json.RawMessage `json:"error"`
		Results json.RawMessage `json:"results"`
	}
	if json.Unmarshal(body, &env) != nil || len(env.Error) == 0 {
		return "", errors.New("invalid gateway response")
	}
	s := strings.TrimSpace(string(env.Error))
	if s == "[]" || s == "{}" || s == "null" {
		if len(env.Results) == 0 {
			return "", errors.New("missing gateway results")
		}
		return "", nil
	}
	return s, nil
}

// staleToken tells whether the gateway refused the API token, so that nothing was done
// and the call can be repeated after a new login. It says so in two ways. The second
// has a name that also stands for other errors, so its whole text has to match.
func staleToken(detail string) bool {
	var names map[string]json.RawMessage
	if json.Unmarshal([]byte(detail), &names) != nil {
		return false // a list, or only words
	}
	if names["VALID_TOKEN_REQUIRED"] != nil {
		return true
	}
	var message string
	raw := names["GATEWAY_ERROR"]
	return raw != nil && json.Unmarshal(raw, &message) == nil && strings.EqualFold(message, staleTokenText)
}

const staleTokenText = "invalid api token"

// jsonEsc renders s as a JSON string literal so caller-supplied ids can never
// break out of a gw body built with Sprintf (quotes/backslashes get escaped).
func jsonEsc(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// gw calls a gw method, transparently re-logging in once if the API token has
// expired (Deezer rotates it), and returns an error on a non-empty envelope. Both
// attempts are for the listener of the first one: most library edits name only the
// song, so the session alone decides whose library changes.
func (c *Client) gw(method, jsonBody string) ([]byte, error) {
	return c.gwFor(c.current(), method, jsonBody)
}

// gwFor keeps the initiating listener even for subsequent pages of a shelf.
func (c *Client) gwFor(s session, method, jsonBody string) ([]byte, error) {
	body, gwErr, err := c.gwRaw(s, method, jsonBody)
	if err != nil {
		return nil, err
	}
	if gwErr != "" && staleToken(gwErr) {
		// Stale token: re-login once and retry.
		if s, err = c.renew(s); err != nil {
			return nil, fmt.Errorf("re-login: %w", err)
		}
		body, gwErr, err = c.gwRaw(s, method, jsonBody)
		if err != nil {
			return nil, err
		}
	}
	if gwErr != "" {
		return nil, &gwAPIError{method: method, detail: gwErr}
	}
	return body, nil
}

func (c *Client) getRestURL() string {
	if c.restURLOverride != "" {
		return c.restURLOverride
	}
	return restURL
}

// restGet calls the public REST API (no auth needed). REST reports failures as
// an HTTP-200 body with an "error" envelope ({"error":{"type":...,"code":...}}),
// so that is surfaced as a Go error rather than decoding to empty results.
func (c *Client) restGet(path string) ([]byte, error) {
	return c.restGetContext(context.Background(), path)
}

func (c *Client) restGetContext(ctx context.Context, path string) ([]byte, error) {
	return c.restGetWith(ctx, path, "")
}

// restGetIn is restGet with the names of genres and stations in a language
// ("fr"), or in English where Deezer has no such names. Without a language,
// Deezer picks one by the country of the connection.
func (c *Client) restGetIn(path, lang string) ([]byte, error) {
	return c.restGetWith(context.Background(), path, lang)
}

// searchError is a failed search without the words searched for, which cause has.
type searchError struct {
	text  string
	cause error
}

func (e *searchError) Error() string { return e.text }
func (e *searchError) Unwrap() error { return e.cause }

func (c *Client) restGetWith(ctx context.Context, path, lang string) ([]byte, error) {
	// What somebody searched for stays out of errors, which apps show and logs keep.
	// The network's error names the whole address, and Deezer's can repeat the words.
	route, _, _ := strings.Cut(path, "?")
	search := route == "/search" || strings.HasPrefix(route, "/search/")
	private := func(what string, err error) error {
		if !search {
			return err
		}
		if IsNoNetwork(err) {
			what = ErrNoNetwork.Error()
		}
		return &searchError{"deezer rest " + route + ": " + what, err}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.getRestURL()+path, nil)
	if err != nil {
		return nil, private("invalid request", err)
	}
	req.Header.Set("User-Agent", userAgent)
	if lang != "" {
		req.Header.Set("Accept-Language", lang+", en;q=0.5")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, private("request failed", classifyNet(err))
	}
	defer resp.Body.Close()
	b, err := fetch.ReadAll(resp.Body, maxResponseBytes)
	if err != nil {
		return nil, private("reading the answer failed", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("deezer rest %s: HTTP %d", route, resp.StatusCode)
	}
	var env struct {
		Error *struct {
			Type    string `json:"type"`
			Message string `json:"message"`
			Code    int    `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(b, &env) == nil && env.Error != nil &&
		(env.Error.Type != "" || env.Error.Message != "" || env.Error.Code != 0) {
		msg := env.Error.Message
		if msg == "" {
			msg = env.Error.Type
		}
		if search {
			msg = "refused"
			if env.Error.Code == quotaCode {
				msg = "Quota limit exceeded"
			}
		}
		err := fmt.Errorf("deezer rest %s: %s (code %d)", route, msg, env.Error.Code)
		if env.Error.Code == quotaCode {
			err = fmt.Errorf("%w: %w", errQuota, err)
		}
		return nil, err
	}
	return b, nil
}

// gwCover builds a 250x250 cover URL from an md5 image hash.
func gwCover(md5 string) string {
	if md5 == "" {
		return ""
	}
	return "https://e-cdns-images.dzcdn.net/images/cover/" + md5 + "/250x250-000000-80-0-0.jpg"
}

// ---- REST DTOs ----

// restPlaylistUser is the "user" object of a REST playlist: its creator.
type restPlaylistUser struct {
	ID   json.Number `json:"id"`
	Name string      `json:"name"`
}

type restArtist struct {
	ID   json.Number `json:"id"`
	Name string      `json:"name"`
}
type restTrackDTO struct {
	ID            json.Number `json:"id"`
	Title         string      `json:"title"`
	Duration      json.Number `json:"duration"`
	ExplicitLyric bool        `json:"explicit_lyrics"`
	// TrackPosition is the album track number, present on album-tracks listings.
	TrackPosition json.Number `json:"track_position"`
	// ReleaseDate is an ISO date ("2021-06-15"); present on track/album objects.
	ReleaseDate string     `json:"release_date"`
	Artist      restArtist `json:"artist"`
	Album       struct {
		Title       string `json:"title"`
		CoverMedium string `json:"cover_medium"`
	} `json:"album"`
}

func (r restTrackDTO) toTrack() Track {
	durSec, _ := r.Duration.Int64()
	pos, _ := r.TrackPosition.Int64()
	return Track{
		ID:          r.ID.String(),
		Name:        r.Title,
		DurationMS:  durSec * 1000,
		Artists:     []Artist{{ID: r.Artist.ID.String(), Name: r.Artist.Name}},
		AlbumName:   r.Album.Title,
		ArtworkURL:  r.Album.CoverMedium,
		Explicit:    r.ExplicitLyric,
		TrackNumber: int(pos),
		Year:        yearFromDate(r.ReleaseDate),
	}
}

// yearFromDate extracts a 4-digit release year from a Deezer ISO date
// ("2021-06-15" -> "2021"). It returns "" when the date is absent or does not
// begin with four digits, so the tagger leaves the year field unset.
func yearFromDate(date string) string {
	if len(date) < 4 {
		return ""
	}
	y := date[:4]
	for i := 0; i < 4; i++ {
		if y[i] < '0' || y[i] > '9' {
			return ""
		}
	}
	return y
}

// ---- gw DTOs (mixed string/number ids; ALL-CAPS keys) ----

type gwTrackDTO struct {
	SngID      json.Number `json:"SNG_ID"`
	SngTitle   string      `json:"SNG_TITLE"`
	Duration   json.Number `json:"DURATION"`
	ArtID      json.Number `json:"ART_ID"`
	ArtName    string      `json:"ART_NAME"`
	AlbTitle   string      `json:"ALB_TITLE"`
	AlbPicture string      `json:"ALB_PICTURE"`
	Explicit   json.Number `json:"EXPLICIT_LYRICS"` // "0"/"1" (or absent)
}

func (g gwTrackDTO) toTrack() Track {
	durSec, _ := g.Duration.Int64()
	exp, _ := g.Explicit.Int64()
	return Track{
		ID:         g.SngID.String(),
		Name:       g.SngTitle,
		DurationMS: durSec * 1000,
		Artists:    []Artist{{ID: g.ArtID.String(), Name: g.ArtName}},
		AlbumName:  g.AlbTitle,
		ArtworkURL: gwCover(g.AlbPicture),
		Explicit:   exp != 0,
	}
}

// Search queries tracks, albums, artists, and playlists concurrently. A failing
// sub-search (due to network or JSON parsing issues) is tolerated as long as at
// least one category succeeds. If all four categories fail, the underlying errors
// are joined and returned, so callers can tell "no matches" from "all requests failed".
func (c *Client) Search(query string) (*SearchResults, error) {
	enc := url.QueryEscape(query)

	var (
		wg sync.WaitGroup

		errTracks    error
		tracksResult []Track

		errAlbums    error
		albumsResult []Album

		errArtists    error
		artistsResult []ArtistInfo

		errPlaylists    error
		playlistsResult []Playlist
	)

	wg.Add(4)

	// 1. Tracks sub-search
	go func() {
		defer wg.Done()
		b, err := c.restGet("/search?q=" + enc + "&limit=40")
		if err != nil {
			errTracks = err
			return
		}
		var r struct {
			Data []restTrackDTO `json:"data"`
		}
		if err = json.Unmarshal(b, &r); err != nil {
			errTracks = fmt.Errorf("json unmarshal: %w", err)
			return
		}
		tracksResult = make([]Track, 0, len(r.Data))
		for _, t := range r.Data {
			tracksResult = append(tracksResult, t.toTrack())
		}
	}()

	// 2. Albums sub-search
	go func() {
		defer wg.Done()
		b, err := c.restGet("/search/album?q=" + enc + "&limit=20")
		if err != nil {
			errAlbums = err
			return
		}
		var r struct {
			Data []struct {
				ID          json.Number `json:"id"`
				Title       string      `json:"title"`
				Artist      restArtist  `json:"artist"`
				CoverMedium string      `json:"cover_medium"`
			} `json:"data"`
		}
		if err = json.Unmarshal(b, &r); err != nil {
			errAlbums = fmt.Errorf("json unmarshal: %w", err)
			return
		}
		albumsResult = make([]Album, 0, len(r.Data))
		for _, a := range r.Data {
			albumsResult = append(albumsResult, Album{
				ID:         a.ID.String(),
				Name:       a.Title,
				Artists:    []Artist{{ID: a.Artist.ID.String(), Name: a.Artist.Name}},
				ArtworkURL: a.CoverMedium,
			})
		}
	}()

	// 3. Artists sub-search
	go func() {
		defer wg.Done()
		b, err := c.restGet("/search/artist?q=" + enc + "&limit=20")
		if err != nil {
			errArtists = err
			return
		}
		var r struct {
			Data []struct {
				ID            json.Number `json:"id"`
				Name          string      `json:"name"`
				PictureMedium string      `json:"picture_medium"`
				NbFan         int         `json:"nb_fan"`
			} `json:"data"`
		}
		if err = json.Unmarshal(b, &r); err != nil {
			errArtists = fmt.Errorf("json unmarshal: %w", err)
			return
		}
		artistsResult = make([]ArtistInfo, 0, len(r.Data))
		for _, a := range r.Data {
			artistsResult = append(artistsResult, ArtistInfo{
				ID:         a.ID.String(),
				Name:       a.Name,
				ArtworkURL: a.PictureMedium,
				NbFans:     a.NbFan,
			})
		}
	}()

	// 4. Playlists sub-search
	go func() {
		defer wg.Done()
		b, err := c.restGet("/search/playlist?q=" + enc + "&limit=20")
		if err != nil {
			errPlaylists = err
			return
		}
		var r struct {
			Data []struct {
				ID            json.Number      `json:"id"`
				Title         string           `json:"title"`
				User          restPlaylistUser `json:"user"`
				NbTracks      int              `json:"nb_tracks"`
				PictureMedium string           `json:"picture_medium"`
			} `json:"data"`
		}
		if err = json.Unmarshal(b, &r); err != nil {
			errPlaylists = fmt.Errorf("json unmarshal: %w", err)
			return
		}
		playlistsResult = make([]Playlist, 0, len(r.Data))
		for _, p := range r.Data {
			playlistsResult = append(playlistsResult, Playlist{
				ID:         p.ID.String(),
				Name:       p.Title,
				Owner:      p.User.Name,
				OwnerID:    p.User.ID.String(),
				TrackCount: p.NbTracks,
				ArtworkURL: p.PictureMedium,
			})
		}
	}()

	wg.Wait()

	var errs []error
	if errTracks != nil {
		errs = append(errs, fmt.Errorf("tracks: %w", errTracks))
	}
	if errAlbums != nil {
		errs = append(errs, fmt.Errorf("albums: %w", errAlbums))
	}
	if errArtists != nil {
		errs = append(errs, fmt.Errorf("artists: %w", errArtists))
	}
	if errPlaylists != nil {
		errs = append(errs, fmt.Errorf("playlists: %w", errPlaylists))
	}

	if len(errs) == 4 {
		return nil, errors.Join(errs...)
	}

	sr := &SearchResults{
		Tracks:    tracksResult,
		Albums:    albumsResult,
		Artists:   artistsResult,
		Playlists: playlistsResult,
	}
	return sr, nil
}

// albumPageSize is the per-request page for the REST album tracklist.
const albumPageSize = 100

// AlbumTracks lists an album's tracks via the public REST API, paging until
// the album is exhausted. A single page caps at 100 tracks, and albums
// (compilations, box sets) can exceed that; without pagination they would be
// silently truncated. Any page error fails the whole listing (SaveAlbum
// depends on a complete tracklist). Bounded by maxTracks like gwTrackAll.
func (c *Client) AlbumTracks(id string) ([]Track, error) {
	return c.albumTracks(id, false)
}

func (c *Client) albumTracks(id string, strict bool) ([]Track, error) {
	var out []Track
	var total *int
	for index := 0; index < maxTracks; index += albumPageSize {
		b, err := c.restGet(fmt.Sprintf("/album/%s/tracks?limit=%d&index=%d", url.PathEscape(id), albumPageSize, index))
		if err != nil {
			return nil, err
		}
		var r struct {
			Data  []restTrackDTO  `json:"data"`
			Next  string          `json:"next"`
			Total json.RawMessage `json:"total"`
		}
		if err := json.Unmarshal(b, &r); err != nil {
			return nil, err
		}
		if strict {
			if r.Data == nil || len(r.Data) > albumPageSize || (r.Next != "" && len(r.Data) != albumPageSize) {
				return nil, errors.New("incomplete album page")
			}
			if r.Total != nil {
				var count *int
				if json.Unmarshal(r.Total, &count) != nil || count == nil || *count < 0 || *count > maxTracks {
					return nil, errors.New("invalid album track count")
				}
				if total != nil && *total != *count {
					return nil, ErrPlaylistChanged
				}
				total = count
			}
		}
		for _, t := range r.Data {
			out = append(out, t.toTrack())
		}
		// A short/empty page or a response without a "next" link means we've
		// reached the end.
		if len(r.Data) < albumPageSize || r.Next == "" {
			if strict && (len(out) > maxTracks || total != nil && *total != len(out) ||
				total == nil && len(r.Data) == albumPageSize) {
				return nil, errors.New("incomplete album listing")
			}
			return out, nil
		}
	}
	if strict {
		return nil, errors.New("album exceeds page limit")
	}
	return out, nil
}

// pageSize is the per-request page for paginated gw lists.
const pageSize = 200

// maxTracks caps a paginated fetch so a huge library can't run away.
const maxTracks = 5000

// gwTrackPage fetches one page of gw tracks for a method whose body is
// "<extra>,\"nb\":<n>,\"start\":<s>".
func (c *Client) gwTrackPage(method, extra string, start, nb int) ([]Track, error) {
	return c.trackPageFor(c.current(), method, extra, start, nb)
}

func (c *Client) trackPageFor(listener session, method, extra string, start, nb int) ([]Track, error) {
	return c.readTrackPage(listener, method, extra, start, nb, nil)
}

func (c *Client) readTrackPage(listener session, method, extra string, start, nb int, total *int) ([]Track, error) {
	body := fmt.Sprintf(`{%s,"nb":%d,"start":%d}`, extra, nb, start)
	b, err := c.gwFor(listener, method, body)
	if err != nil {
		return nil, err
	}
	var r struct {
		Results struct {
			Total json.RawMessage `json:"total"`
			Data  []gwTrackDTO    `json:"data"`
		} `json:"results"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	if r.Results.Data == nil {
		return nil, fmt.Errorf("deezer gw %s: missing track data", method)
	}

	if total != nil {
		if len(r.Results.Data) > nb {
			return nil, errors.New("oversized offline page")
		}
		if raw := r.Results.Total; raw != nil {
			var n json.Number
			if json.Unmarshal(raw, &n) != nil {
				return nil, errors.New("invalid track total")
			}
			count, err := n.Int64()
			if err != nil || count < 0 || count > maxTracks || (*total >= 0 && int(count) != *total) {
				return nil, errors.New("inconsistent track total")
			}
			*total = int(count)
		}
	}
	out := make([]Track, 0, len(r.Results.Data))
	for _, t := range r.Results.Data {
		out = append(out, t.toTrack())
	}
	return out, nil
}

// gwTrackAll pages through a gw track list until it's exhausted.
func (c *Client) gwTrackAll(method, extra string) ([]Track, error) {
	var all []Track
	for start := 0; start < maxTracks; start += pageSize {
		page, err := c.gwTrackPage(method, extra, start, pageSize)
		if err != nil {
			if len(all) > 0 {
				return all, nil // keep what we have on a mid-fetch error
			}
			return nil, err
		}
		all = append(all, page...)
		if len(page) < pageSize {
			break
		}
	}
	return all, nil
}

// PlaylistTracks lists a playlist's tracks (gw, works for private playlists).
// A mid-fetch page error is tolerated (partial list, nil error) — acceptable
// for browse/UI. Downloads and exports must use PlaylistTracksStrict.
func (c *Client) PlaylistTracks(id string) ([]Track, error) {
	return c.gwTrackAll("playlist.getSongs", fmt.Sprintf(`"playlist_id":%s`, jsonEsc(id)))
}

// PlaylistTracksStrict is PlaylistTracks without gwTrackAll's mid-fetch
// tolerance. Any page error or truncation fails the whole listing, and so does
// a row that names no track (a null or empty entry): it would count towards the
// page and end up in a backup as a song nothing can identify.
func (c *Client) PlaylistTracksStrict(id string) ([]Track, error) {
	extra := fmt.Sprintf(`"playlist_id":%s`, jsonEsc(id))
	return collectTrackPagesStrict(func(start, nb int) ([]Track, error) {
		page, err := c.gwTrackPage("playlist.getSongs", extra, start, nb)
		if err != nil {
			return nil, err
		}
		for i, t := range page {
			if t.ID == "" || t.ID == "0" {
				return nil, fmt.Errorf("deezer gw playlist.getSongs: row %d has no track id", start+i)
			}
		}
		return page, nil
	})
}

// collectTrackPagesStrict pages through a track list via fetch(start, nb),
// returning nil and the error if ANY page fails (no partial tolerance).
// Bounded by maxTracks like gwTrackAll.
func collectTrackPagesStrict(fetch func(start, nb int) ([]Track, error)) ([]Track, error) {
	var all []Track
	for start := 0; start < maxTracks; start += pageSize {
		page, err := fetch(start, pageSize)
		if err != nil {
			return nil, err
		}
		all = append(all, page...)
		if len(page) < pageSize {
			return all, nil
		}
	}
	// A full final page may end exactly at the limit.
	extra, err := fetch(maxTracks, 1)
	if err != nil {
		return nil, err
	}
	if len(extra) > 0 {
		return nil, fmt.Errorf("playlist exceeds the limit of %d tracks", maxTracks)
	}
	return all, nil
}

// Track fetches a single track's metadata by id (gw song.getData). Used by the
// control API / MCP to "play track <id>".
func (c *Client) Track(id string) (Track, error) {
	b, err := c.gw("song.getData", fmt.Sprintf(`{"sng_id":%s}`, jsonEsc(id)))
	if err != nil {
		return Track{}, err
	}
	var r struct {
		Results gwTrackDTO `json:"results"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return Track{}, err
	}
	t := r.Results.toTrack()
	if t.ID == "" {
		return Track{}, fmt.Errorf("track %s: not found", id)
	}
	return t, nil
}

// Favorites lists the user's liked songs (gw).
func (c *Client) Favorites() ([]Track, error) {
	return c.gwTrackAll("favorite_song.getList", fmt.Sprintf(`"user_id":%s`, jsonEsc(c.uid())))
}

// FavoritesStrict is Favorites without gwTrackAll's mid-fetch tolerance.
// A page error or a list past the cap fails the whole listing. Exports use
// this so a short read cannot replace a complete file.
func (c *Client) FavoritesStrict() ([]Track, error) {
	extra := fmt.Sprintf(`"user_id":%s`, jsonEsc(c.uid()))
	return collectTrackPagesStrict(func(start, nb int) ([]Track, error) {
		return c.gwTrackPage("favorite_song.getList", extra, start, nb)
	})
}

// gwLoose is a gw scalar that arrives as a number, a quoted number or null
// depending on the method (STATUS is a bare int, PARENT_USER_ID a string). It
// never fails to decode, so an unexpected shape costs one field, not the call.
type gwLoose string

func (v *gwLoose) UnmarshalJSON(b []byte) error {
	s := strings.Trim(strings.TrimSpace(string(b)), `"`)
	if s == "null" {
		s = ""
	}
	*v = gwLoose(s)
	return nil
}

// gwPlaylistCollaborative is the gw playlist STATUS of a collaborative
// playlist (0 is public, 1 private). REST reports the same playlists with
// "collaborative": true.
const gwPlaylistCollaborative = "2"

// gwPlaylistDTO is a playlist as gw describes it, both in a profile's
// playlists tab and in a playlist page's DATA.
type gwPlaylistDTO struct {
	PlaylistID      json.Number `json:"PLAYLIST_ID"`
	Title           string      `json:"TITLE"`
	NbSong          json.Number `json:"NB_SONG"`
	PlaylistPicture string      `json:"PLAYLIST_PICTURE"`
	Status          gwLoose     `json:"STATUS"`
	ParentUserID    gwLoose     `json:"PARENT_USER_ID"`
	ParentUsername  string      `json:"PARENT_USERNAME"`
}

func (d gwPlaylistDTO) toPlaylist() Playlist {
	n, _ := d.NbSong.Int64()
	return Playlist{
		ID:            d.PlaylistID.String(),
		Name:          d.Title,
		Owner:         d.ParentUsername,
		OwnerID:       string(d.ParentUserID),
		TrackCount:    int(n),
		ArtworkURL:    gwCover(d.PlaylistPicture),
		Collaborative: d.Status == gwPlaylistCollaborative,
	}
}

// Playlists returns the signed-in listener's saved playlists. Use the same
// profile-bound paging and permission evidence as the native library.
func (c *Client) Playlists() ([]Playlist, error) {
	return c.LibraryPlaylists()
}

// PlaylistInfo fetches one playlist's details (gw deezer.pagePlaylist): title,
// creator, track count and whether it is collaborative. Deezer answers with an
// error for a playlist the session may not see.
func (c *Client) PlaylistInfo(id string) (Playlist, error) {
	return c.playlistInfoFor(c.current(), id, false)
}

func (c *Client) playlistInfoFor(listener session, id string, strict bool) (Playlist, error) {
	body := fmt.Sprintf(`{"playlist_id":%s,"lang":"en","nb":1,"start":0,"tab":0,"tags":true,"header":true}`, jsonEsc(id))
	b, err := c.gwFor(listener, "deezer.pagePlaylist", body)
	if err != nil {
		return Playlist{}, err
	}
	var r struct {
		Results struct {
			Data gwPlaylistDTO `json:"DATA"`
		} `json:"results"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return Playlist{}, err
	}
	p := r.Results.Data.toPlaylist()
	if strict {
		n, err := r.Results.Data.NbSong.Int64()
		if err != nil || n < 0 || n > maxTracks || p.ID != id {
			return Playlist{}, ErrPlaylistUnconfirmed
		}
	}
	if p.ID == "" {
		return Playlist{}, fmt.Errorf("playlist %s: not found", id)
	}
	return p, nil
}

// songMedia is the playback part of a gw song.getData answer.
type songMedia struct {
	token  string  // TRACK_TOKEN, needed for media URL resolution
	gainDB float64 // ReplayGain in dB, so playback can be loudness-normalized
	// fallbackID is FALLBACK.SNG_ID: the track Deezer substitutes when it no
	// longer serves this id (typically an old copy of a re-released song that
	// is still in someone's favourites or playlists). "" when there is none.
	fallbackID string
}

// songData fetches the per-track token, ReplayGain and replacement id in one
// song.getData call.
func (c *Client) songData(trackID string) (songMedia, error) {
	b, err := c.gw("song.getData", fmt.Sprintf(`{"sng_id":%s}`, jsonEsc(trackID)))
	if err != nil {
		return songMedia{}, err
	}
	var r struct {
		Results struct {
			TrackToken string          `json:"TRACK_TOKEN"`
			Gain       json.Number     `json:"GAIN"`
			Fallback   json.RawMessage `json:"FALLBACK"`
		} `json:"results"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return songMedia{}, err
	}
	g, _ := strconv.ParseFloat(r.Results.Gain.String(), 64)
	sm := songMedia{token: r.Results.TrackToken, gainDB: g}
	// FALLBACK is an object when present; gw may also send [] or omit it, so a
	// shape it can't decode just means "no replacement".
	var fb struct {
		SngID json.Number `json:"SNG_ID"`
	}
	if len(r.Results.Fallback) > 0 && json.Unmarshal(r.Results.Fallback, &fb) == nil {
		if id := fb.SngID.String(); id != trackID && TrackIDOf(id) == id {
			sm.fallbackID = id
		}
	}
	return sm, nil
}

// maxReplacementHops bounds how many FALLBACK replacements PrepareStream
// follows from the requested track. Deezer's chains are a single hop in
// practice; the bound plus a seen-set keep a malformed chain or a cycle from
// looping.
const maxReplacementHops = 3

// StreamPlan is the resolved CDN URL + track id for decryption.
type StreamPlan struct {
	CDNURL string
	// TrackID is the id of the track whose media this plan serves: the stripe
	// decryption key and the stream-cache key derive from it. It is the
	// requested id, except when Deezer no longer serves that id and names a
	// replacement (song.getData FALLBACK), which PrepareStream plays instead.
	// Library identity (likes, history, now-playing) stays with the requested
	// track; only the media comes from the replacement.
	TrackID   string
	Format    string
	GainDB    float64 // track ReplayGain in dB (0 if unknown)
	Encrypted bool    // false for plain CDN streams (e.g. podcast episodes)
	Preview   bool    // true when this is Deezer's public 30-second preview
	Episode   bool    // true for a podcast episode: only these have a playback speed

	// Refresh re-resolves this plan's CDN URL when the current one expires
	// mid-stream (the CDN answers 403/410 because the signed media URL's token
	// rotated). Optional; populated by Client.PrepareStream so the audio engine
	// can recover a long download without depending on a *deezer.Client. Returns
	// a fresh plan for the same track. nil when re-resolution isn't wired up
	// (podcasts, SDK callers that build a StreamPlan directly). Excluded from
	// JSON since a func can't be serialized.
	Refresh func() (*StreamPlan, error) `json:"-"`
}

// resolveMediaURL turns a track token into an encrypted CDN URL. Transport,
// 5xx and rate-limit problems are retried a couple of times with short backoff
// before returning the error (no silent preview downgrade). Entitlement
// rejections ("no media", not-entitled payloads, or the explicit no-source
// case) are surfaced as ErrNoFullMedia so PrepareStream can choose the 30 s
// preview fallback only for those. Re-login is attempted only for non-transient
// rejections (license token rotation etc).
func (c *Client) resolveMediaURL(trackToken string, quality int) (urlStr, format string, err error) {
	s := c.current()
	if s.licenseToken == "" || trackToken == "" {
		return "", "", fmt.Errorf("missing license or track token")
	}
	// Format order is preference order — Deezer serves the first format the
	// account+track is entitled to. We never request a tier the account isn't
	// entitled to: Deezer's web player omits 320/FLAC for a Deezer Free account
	// (which streams full tracks at 128 kbps, ad-supported) and requests
	// MP3_128/MP3_64/MP3_MISC. Requesting only entitled formats guarantees a free
	// account still resolves the *full* track (not just a preview).
	const (
		f128  = `{"cipher":"BF_CBC_STRIPE","format":"MP3_128"}`
		f64   = `{"cipher":"BF_CBC_STRIPE","format":"MP3_64"}`
		fmisc = `{"cipher":"BF_CBC_STRIPE","format":"MP3_MISC"}`
		f320  = `{"cipher":"BF_CBC_STRIPE","format":"MP3_320"}`
		fflac = `{"cipher":"BF_CBC_STRIPE","format":"FLAC"}`
	)
	var order []string
	if quality == QualityLossless && s.canHiFi {
		order = append(order, fflac)
	}
	if quality >= QualityHigh && s.canHQ {
		order = append(order, f320)
	}
	// Always-entitled full-track fallbacks (what a free account is served).
	order = append(order, f128, f64, fmisc)
	formats := strings.Join(order, ",")

	const maxAttempts = 3 // initial + a couple of retries for transients
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		var apiErr string
		urlStr, format, apiErr, err = c.getMediaURL(s.licenseToken, trackToken, formats)
		if err != nil {
			lastErr = err
			if attempt < maxAttempts-1 && isTransientMediaProblem(err, "") {
				time.Sleep(time.Duration(50*(attempt+1)) * time.Millisecond)
				continue
			}
			return "", "", err
		}
		if urlStr == "" && apiErr != "" {
			lastErr = fmt.Errorf("get_url: %s", apiErr)
			if isTransientMediaProblem(nil, apiErr) {
				if attempt < maxAttempts-1 {
					time.Sleep(time.Duration(50*(attempt+1)) * time.Millisecond)
					continue
				}
				return "", "", lastErr
			}
			// non-transient rejection: try one re-login (license token rotate case)
			if s, err = c.renew(s); err != nil {
				return "", "", fmt.Errorf("get_url: %s (re-login: %w)", apiErr, err)
			}
			urlStr, format, apiErr, err = c.getMediaURL(s.licenseToken, trackToken, formats)
			if err != nil {
				return "", "", err
			}
			if urlStr == "" && apiErr != "" {
				// after re-login still rejected: surface as entitlement
				return "", "", fmt.Errorf("%s: %w", apiErr, ErrNoFullMedia)
			}
		}
		if urlStr == "" {
			if apiErr != "" {
				if isTransientMediaProblem(nil, apiErr) {
					return "", "", fmt.Errorf("get_url: %s", apiErr)
				}
				return "", "", fmt.Errorf("%s: %w", apiErr, ErrNoFullMedia)
			}
			return "", "", ErrNoFullMedia
		}
		return urlStr, format, nil
	}
	if lastErr != nil {
		return "", "", lastErr
	}
	return "", "", ErrNoFullMedia
}

// getMediaURL performs one media get_url call. apiErr carries Deezer's own
// rejection (data[0].errors or a non-2xx status); err is transport/decode only.
func (c *Client) getMediaURL(licenseToken, trackToken, formats string) (urlStr, format, apiErr string, err error) {
	type media struct {
		Type    string          `json:"type"`
		Formats json.RawMessage `json:"formats"`
	}
	body, err := json.Marshal(struct {
		LicenseToken string   `json:"license_token"`
		Media        []media  `json:"media"`
		TrackTokens  []string `json:"track_tokens"`
	}{
		LicenseToken: licenseToken,
		Media:        []media{{Type: "FULL", Formats: json.RawMessage("[" + formats + "]")}},
		TrackTokens:  []string{trackToken},
	})
	if err != nil {
		return "", "", "", err
	}

	req, err := http.NewRequest(http.MethodPost, mediaURL, bytes.NewReader(body))
	if err != nil {
		return "", "", "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.http.Do(req)
	if err != nil {
		return "", "", "", classifyNet(err)
	}
	defer resp.Body.Close()
	b, err := fetch.ReadAll(resp.Body, maxResponseBytes)
	if err != nil {
		return "", "", "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", "", fmt.Sprintf("HTTP %d", resp.StatusCode), nil
	}
	var r struct {
		Data []struct {
			Errors []struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"errors"`
			Media []struct {
				Format  string `json:"format"`
				Sources []struct {
					URL string `json:"url"`
				} `json:"sources"`
			} `json:"media"`
		} `json:"data"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return "", "", "", err
	}
	if len(r.Data) > 0 && len(r.Data[0].Media) > 0 && len(r.Data[0].Media[0].Sources) > 0 {
		m := r.Data[0].Media[0]
		return m.Sources[0].URL, m.Format, "", nil
	}
	if len(r.Data) > 0 && len(r.Data[0].Errors) > 0 {
		e := r.Data[0].Errors[0]
		return "", "", fmt.Sprintf("%s (code %d)", e.Message, e.Code), nil
	}
	return "", "", "", nil
}

// trackPreview fetches a track's public 30-second preview URL via the REST API.
// The preview is a plain (unencrypted) MP3 on Deezer's CDN, available without a
// subscription — it is the sanctioned free-tier / anonymous audio source.
func (c *Client) trackPreview(trackID string) (string, error) {
	b, err := c.restGet("/track/" + url.PathEscape(trackID))
	if err != nil {
		return "", err
	}
	var r struct {
		Preview string `json:"preview"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return "", err
	}
	return r.Preview, nil
}

// PrepareStream resolves a track id to a playable stream. It first tries the
// full, entitled track (encrypted CDN URL). When Deezer refuses the full track
// (ErrNoFullMedia) or has no token for it, and song.getData names a
// replacement (FALLBACK), the replacement's full track is tried next: the plan
// then carries the replacement's id (decryption) and ReplayGain, while callers
// keep the requested track as the library identity. When nothing full-length
// is left it falls back to Deezer's public 30-second preview (plain MP3,
// .Preview==true) so free accounts can still play. Transient errors (5xx,
// transport, rate limits) from resolveMediaURL are retried inside the resolver
// and, if still failing, returned as-is — a premium user never gets a 30 s
// clip during a CDN hiccup. A track with no source at all fails with an error
// wrapping ErrUnavailable.
func (c *Client) PrepareStream(trackID string) (*StreamPlan, error) {
	return c.prepareStream(trackID, c.Quality())
}

func (c *Client) prepareStream(trackID string, quality int) (*StreamPlan, error) {
	if !c.LoggedIn() {
		return nil, fmt.Errorf("not logged in")
	}
	var (
		err   error   // the requested track's failure, reported if nothing plays
		gain  float64 // the requested track's ReplayGain, for a preview plan
		chain = []string{trackID}
	)
	for id := trackID; ; {
		sm, sErr := c.songData(id)
		if id == trackID {
			gain = sm.gainDB
		}
		if sErr == nil && sm.token != "" {
			u, format, mErr := c.resolveMediaURL(sm.token, quality)
			if mErr == nil {
				// Refresh re-resolves a fresh signed URL when the CDN token
				// expires mid-download. It re-runs the whole resolution from the
				// requested id (PrepareStream already retries the media call and
				// re-logs in on rejection); the player and downloader only accept
				// the refreshed plan if it still serves this same media id.
				return &StreamPlan{
					CDNURL: u, TrackID: id, Format: format, GainDB: sm.gainDB, Encrypted: true,
					Refresh: func() (*StreamPlan, error) { return c.prepareStream(trackID, quality) },
				}, nil
			}
			if !errors.Is(mErr, ErrNoFullMedia) {
				// Transient (post-retry) or other non-entitlement error: surface it
				// instead of falling back to a replacement or a preview clip.
				return nil, mErr
			}
			sErr = mErr // entitlement rejection: try the replacement, then a preview
		}
		if err == nil {
			err = sErr
		}
		next := sm.fallbackID
		if sErr != nil && !errors.Is(sErr, ErrNoFullMedia) {
			next = "" // the lookup itself failed: there is no replacement to follow
		}
		if next == "" || len(chain) > maxReplacementHops || slices.Contains(chain, next) {
			break
		}
		odlog.Debug("track %s: no full media for %s, trying Deezer's replacement %s", trackID, id, next)
		chain = append(chain, next)
		id = next
	}
	// Fallback: the public 30-second preview (unencrypted) of the requested
	// track, else of a replacement. Encrypted == false so the player and
	// downloader stream it straight through, no Blowfish.
	for _, id := range chain {
		if prev, pErr := c.trackPreview(id); pErr == nil && prev != "" {
			return &StreamPlan{CDNURL: prev, TrackID: id, Format: "MP3_128", GainDB: gain, Encrypted: false, Preview: true}, nil
		}
	}
	if err != nil {
		return nil, unavailableErr(err)
	}
	return nil, fmt.Errorf("%w: no media source for this account", ErrUnavailable)
}

// unavailableErr wraps err in ErrUnavailable when it is about the track itself
// (no full-length media, or a DATA_ERROR: Deezer doesn't know the song) rather
// than the network, the login, a quota or a server hiccup that would fail any
// track. Only those known track-level answers qualify: a queue skips
// ErrUnavailable tracks, so an unrecognised gw error must stop it instead.
func unavailableErr(err error) error {
	var apiErr *gwAPIError
	if errors.Is(err, ErrNoFullMedia) ||
		(errors.As(err, &apiErr) && strings.Contains(apiErr.detail, "DATA_ERROR")) {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return err
}

// PrepareStreamCached returns a plan that plays trackID from cache alone when
// its complete body and its stream metadata are both on disk: no token, no
// get_url, no login. That plan has CDNURL=="" (the audio layer reads the body
// from the cache).
//
// Otherwise it resolves the track with Deezer like PrepareStream. A client that
// never logged in (an offline start) can't: it gets ErrNotOffline instead, which
// says the track is simply not kept on this device. A track whose metadata is
// there but whose audio is gone is the same miss: a cache-only plan for it
// could only fail as offline, even with a working connection.
//
// The audio can still vanish between this check and the moment the player
// opens it (an eviction, Clear Cache). The plan's Refresh covers that: it
// resolves the track online, and the player takes the result only when it is
// the very stream the plan describes.
func (c *Client) PrepareStreamCached(trackID string, cache *mediacache.Cache) (*StreamPlan, error) {
	if plan, ok := OfflinePlan(trackID, cache); ok {
		plan.Refresh = func() (*StreamPlan, error) { return c.PrepareStream(trackID) }
		return plan, nil
	}
	if !c.LoggedIn() {
		return nil, fmt.Errorf("%w (track %s)", ErrNotOffline, trackID)
	}
	return c.PrepareStream(trackID)
}

// TrackIDOf extracts a numeric id from "deezer:track:123", a URL, or "123".
// Returns "" when no valid id is present.
func TrackIDOf(uri string) string {
	uri = strings.TrimSpace(uri)
	// Drop query/fragment first: share URLs append params whose digits would
	// otherwise pollute the id (e.g. ?utm_content=track-<id>, ?host=0).
	if i := strings.IndexAny(uri, "?#"); i >= 0 {
		uri = uri[:i]
	}
	uri = strings.TrimSuffix(uri, "/")
	if i := strings.LastIndexAny(uri, ":/"); i >= 0 {
		uri = uri[i+1:]
	}
	// Valid ids are all digits, optionally with a leading '-' (user uploads).
	digits := strings.TrimPrefix(uri, "-")
	if digits == "" {
		return ""
	}
	for _, r := range digits {
		if r < '0' || r > '9' {
			return ""
		}
	}
	return uri
}
