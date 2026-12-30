// Package scrobble submits local music observations to opt-in listening services.
package scrobble

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/lastfm"
)

const submitURL = "https://api.listenbrainz.org/1/submit-listens"

type metadata struct {
	Artist string `json:"artist_name"`
	Title  string `json:"track_name"`
	Album  string `json:"release_name,omitempty"`
}
type listen struct {
	At    int64    `json:"listened_at,omitempty"`
	Track metadata `json:"track_metadata"`
}
type submission struct {
	Type    string   `json:"listen_type"`
	Payload []listen `json:"payload"`
}

type outcome int

const (
	sent outcome = iota
	retry
	rejected
	invalid
)

// Never follow a redirect with the user token or report daemon/proxy response
// text to the logs. ListenBrainz uses a different payload for current playback.
func submit(ctx context.Context, transport http.RoundTripper, token string, track lastfm.Scrobble, current bool) outcome {
	item := listen{At: track.Timestamp, Track: metadata{track.Artist, track.Track, track.Album}}
	kind := "single"
	if current {
		kind = "playing_now"
		item.At = 0
	}
	b, err := json.Marshal(submission{kind, []listen{item}})
	if err != nil {
		return invalid
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, submitURL, bytes.NewReader(b))
	if err != nil {
		return invalid
	}
	req.Header.Set("Authorization", "Token "+token)
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Transport: transport, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return retry
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		return sent
	case http.StatusUnauthorized, http.StatusForbidden:
		return rejected
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return invalid
	default:
		return retry
	}
}
