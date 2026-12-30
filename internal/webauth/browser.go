package webauth

import (
	"net/http"
	"time"
)

const PlayerCookie = "__Host-od_player"

// SetPlayerCookie never returns the bearer value to the page's JavaScript.
func SetPlayerCookie(w http.ResponseWriter, token string, expiry time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name: PlayerCookie, Value: token, Path: "/", Secure: true, HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Expires: expiry.UTC().Truncate(time.Second),
	})
}

// CheckBrowser enforces an exact HTTPS origin on browser mutations. A custom
// header forces a preflight for cross-origin scripts. The server grants no CORS.
func CheckBrowser(r *http.Request, origin string) bool {
	origins := r.Header.Values("Origin")
	safe := r.Method == http.MethodGet || r.Method == http.MethodHead
	if len(origins) == 0 {
		return safe
	}
	if len(origins) != 1 || origins[0] != origin {
		return false
	}
	headers := r.Header.Values("X-OpenDeezer-Remote")
	return safe || len(headers) == 1 && headers[0] == "1"
}
