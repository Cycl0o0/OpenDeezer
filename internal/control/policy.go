package control

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/peers/endpoint"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/webauth"
)

// HTTPSPolicy is immutable for a listener. Admit must check the actual socket
// peer and return a stable, policy-approved principal. It never grants playback.
// The zero scope set grants paired controllers playback and current state only.
type HTTPSPolicy struct {
	InstanceID  string // opaque 16-byte installation identifier encoded as hex
	Origin      string
	Admit       func(context.Context, string) (string, error)
	BrowserOnly bool
	NativeOnly  bool
	Scopes      Scope
}

type Scope uint32

const (
	QueueRead Scope = 1 << iota
	QueueWrite
	Equalizer
	Library
	History
)

func (p HTTPSPolicy) validate() error {
	u, err := endpoint.Parse(p.Origin)
	if p.NativeOnly && p.BrowserOnly || err != nil || u.Scheme != "https" || p.Origin != strings.TrimSuffix(u.Origin(), ":443") || p.Admit == nil || !validInstance(p.InstanceID) {
		return errors.New("control: HTTPS listener needs an exact external origin, instance id and peer admission")
	}
	return nil
}

// An explicit list keeps new routes closed until they have a scope.
func (p HTTPSPolicy) allows(path string) bool {
	if libraryPath(path) {
		return p.Scopes&Library != 0
	}
	switch path {
	case playerProbe, "/remote", "/pair", "/whoami", "/status", "/events", "/playpause", "/next",
		"/prev", "/stop", "/restart", "/repeat", "/shuffle", "/seek", "/volume", "/sleep":
		return true
	case "/queue/add", "/queue/set", "/queue/jump", "/queue/remove", "/queue/move":
		return p.Scopes&QueueWrite != 0
	case "/eq":
		return p.Scopes&Equalizer != 0
	case "/history/recent":
		return p.Scopes&History != 0
	case "/search", "/play/track", "/play/playlist", "/play/album", "/play/mix/track", "/play/mix/artist":
		return p.Scopes&Library != 0
	default:
		return false
	}
}

func (s *Server) visibleState() State {
	st := s.status()
	if s.secure != nil && s.secure.Scopes&QueueRead == 0 {
		st.Queue = nil
	}
	return st
}

type caller struct {
	peer    string
	browser bool
}
type callerKey struct{}
type sessionKey struct{}

func requestSession(r *http.Request) string {
	if key, ok := r.Context().Value(sessionKey{}).(string); ok {
		return key
	}
	return r.Header.Get("X-OpenDeezer-Session")
}

// A grant cannot cross a listener, verified node, or browser/native boundary.
// The store hashes this unambiguous representation and retains only its digest.
func grantKey(r *http.Request, token string) string {
	if token == "" {
		return ""
	}
	c, ok := r.Context().Value(callerKey{}).(caller)
	if !ok {
		return token
	}
	mode := "native"
	if c.browser {
		mode = "browser"
	}
	return mode + "\x00" + c.peer + "\x00" + token
}

func (s *Server) handler() (http.Handler, error) {
	mux := http.NewServeMux()
	s.routes(mux)
	if s.secure == nil {
		return s.checkHost(mux), nil
	}
	p := *s.secure
	if err := p.validate(); err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		deny := func() { writeJSONError(w, http.StatusForbidden, "forbidden") }
		if r.TLS == nil || "https://"+r.Host != p.Origin || r.URL.IsAbs() || r.URL.RawPath != "" {
			deny()
			return
		}
		q, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			deny()
			return
		}
		for key := range q {
			switch strings.ToLower(key) {
			case "session", "token", "code", "account", "authorization", "access_token":
				deny()
				return
			}
		}
		peer, err := p.Admit(r.Context(), r.RemoteAddr)
		if err != nil || peer == "" || strings.ContainsRune(peer, 0) {
			deny()
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodPost {
			deny()
			return
		}
		if !p.allows(r.URL.Path) {
			deny()
			return
		}
		cookies := r.CookiesNamed(webauth.PlayerCookie)
		headers := r.Header.Values("X-OpenDeezer-Session")
		browser := len(cookies) > 0 || len(r.Header.Values("Origin")) > 0 || r.Header.Get("X-OpenDeezer-Remote") != ""
		if (p.BrowserOnly && !browser && r.URL.Path != playerProbe && r.URL.Path != "/remote") ||
			(p.NativeOnly && (browser || r.URL.Path == "/remote")) || len(headers) > 1 || len(cookies) > 1 || browser && (len(headers) > 0 || !webauth.CheckBrowser(r, p.Origin)) {
			deny()
			return
		}
		r = r.WithContext(context.WithValue(r.Context(), callerKey{}, caller{peer, browser}))
		switch r.URL.Path {
		case playerProbe, "/remote", "/pair":
			// The HTML shell and a single-use code exchange need peer admission.
		default:
			var token string
			if len(cookies) == 1 {
				token = cookies[0].Value
			} else if len(headers) == 1 {
				token = headers[0]
			}
			key := grantKey(r, token)
			if !s.hasValidSession(key) {
				writeJSONError(w, http.StatusUnauthorized, pairingRequiredMessage)
				return
			}
			// The existing authenticated handlers and stream watcher use the
			// same grant. Never forward a browser cookie as a native credential.
			r = r.WithContext(context.WithValue(r.Context(), sessionKey{}, key))
		}
		if r.URL.Path == "/events" {
			// Session expiry and node admission have independent lifetimes.
			ctx, cancel := context.WithCancel(r.Context())
			defer cancel()
			remote := r.RemoteAddr
			go func() {
				ticker := time.NewTicker(2 * time.Second)
				defer ticker.Stop()
				for {
					select {
					case <-ctx.Done():
						return
					case <-ticker.C:
						if current, err := p.Admit(ctx, remote); err != nil || current != peer {
							cancel()
							return
						}
					}
				}
			}()
			r = r.WithContext(ctx)
		}
		mux.ServeHTTP(w, r)
	}), nil
}

// Do not advertise operations this grant cannot invoke, including any newly
// introduced commands which have not yet been classified.
func (p HTTPSPolicy) commands(all []string) []string {
	out := all[:0]
	for _, c := range all {
		switch c {
		case "playPause", "next", "prev", "stop", "restart", "repeat", "shuffle", "seek", "volume", "sleep", "finished":
		case "queueAdd", "queueSet", "queueJump", "queueRemove", "queueMove":
			if p.Scopes&QueueWrite == 0 {
				continue
			}
		case "playTrack", "playPlaylist", "playAlbum", "playMix":
			if p.Scopes&Library == 0 {
				continue
			}
		case "history":
			if p.Scopes&History == 0 {
				continue
			}
		case "eq":
			if p.Scopes&Equalizer == 0 {
				continue
			}
		default:
			continue
		}
		out = append(out, c)
	}
	return out
}
