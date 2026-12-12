package deezer

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// fakeCatalog answers song.getData / media get_url / REST /track/<id> for a
// small in-memory catalogue, so PrepareStream can be driven end to end.
type fakeCatalog struct {
	mu       sync.Mutex
	songs    map[string]string // id -> song.getData "results" JSON ("" = gw DATA_ERROR)
	playable map[string]bool   // track token -> get_url serves it
	previews map[string]string // id -> REST preview URL
	lookups  []string          // song.getData ids, in order
	gwDown   bool              // every gw call fails at the transport
}

func (f *fakeCatalog) client(t *testing.T) *Client {
	t.Helper()
	c := New("dummy")
	loggedInPremium(c)
	c.mu.Lock()
	c.licenseToken = "lic-1"
	c.userID = "1"
	c.mu.Unlock()
	c.restURLOverride = "http://rest.test"
	c.http = &http.Client{Transport: rtFunc(f.roundTrip)}
	return c
}

func (f *fakeCatalog) roundTrip(r *http.Request) (*http.Response, error) {
	var body []byte
	if r.Body != nil {
		body, _ = io.ReadAll(r.Body)
		r.Body.Close()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	q := r.URL.RawQuery
	switch {
	case strings.Contains(q, "method=") && f.gwDown:
		return nil, fmt.Errorf("dial tcp: connection refused")
	case strings.Contains(q, "method=deezer.getUserData"):
		return loginResponseForTest(), nil
	case strings.Contains(q, "method=song.getData"):
		var in struct {
			SngID json.Number `json:"sng_id"`
		}
		_ = json.Unmarshal(body, &in)
		id := in.SngID.String()
		f.lookups = append(f.lookups, id)
		res, ok := f.songs[id]
		if !ok || res == "" {
			return jsonResponse([]byte(`{"error":{"DATA_ERROR":"song_does_not_exist"},"results":{}}`)), nil
		}
		return jsonResponse([]byte(`{"error":{},"results":` + res + `}`)), nil
	case r.URL.Host == "media.deezer.com":
		var in struct {
			TrackTokens []string `json:"track_tokens"`
		}
		_ = json.Unmarshal(body, &in)
		if len(in.TrackTokens) == 1 && f.playable[in.TrackTokens[0]] {
			return jsonResponse([]byte(`{"data":[{"media":[{"format":"MP3_320","sources":[{"url":"https://cdn/` +
				in.TrackTokens[0] + `"}]}]}]}`)), nil
		}
		return jsonResponse([]byte(`{"data":[{"errors":[{"code":2002,"message":"Track token has no sufficient rights on requested media"}]}]}`)), nil
	case strings.HasPrefix(r.URL.Path, "/track/"):
		id := strings.TrimPrefix(r.URL.Path, "/track/")
		return jsonResponse([]byte(fmt.Sprintf(`{"id":%s,"preview":%q}`, id, f.previews[id]))), nil
	}
	return nil, fmt.Errorf("unexpected test request: %s %s", r.Method, r.URL)
}

// An old favourite whose id Deezer no longer serves plays through the
// replacement song.getData names in FALLBACK: the plan carries the
// replacement's id (stripe decryption key) and ReplayGain, and refreshing it
// resolves the same replacement again.
func TestPrepareStreamFollowsFallback(t *testing.T) {
	f := &fakeCatalog{
		songs: map[string]string{
			"510168732":  `{"SNG_ID":"510168732","TRACK_TOKEN":"tok-old","GAIN":"-7.1","FALLBACK":{"SNG_ID":"2629694222","SNG_TITLE":"Isobel"}}`,
			"2629694222": `{"SNG_ID":"2629694222","TRACK_TOKEN":"tok-new","GAIN":"-8.5"}`,
		},
		playable: map[string]bool{"tok-new": true},
	}
	c := f.client(t)
	plan, err := c.PrepareStream("510168732")
	if err != nil {
		t.Fatalf("PrepareStream: %v", err)
	}
	if plan.Preview || !plan.Encrypted || plan.CDNURL != "https://cdn/tok-new" {
		t.Fatalf("plan = %+v, want the replacement's full encrypted stream", plan)
	}
	if plan.TrackID != "2629694222" {
		t.Errorf("plan.TrackID = %q, want the replacement id (it keys stripe decryption)", plan.TrackID)
	}
	if plan.GainDB != -8.5 {
		t.Errorf("plan.GainDB = %v, want the replacement's -8.5", plan.GainDB)
	}
	if plan.Refresh == nil {
		t.Fatal("plan.Refresh is nil")
	}
	again, err := plan.Refresh()
	if err != nil || again.TrackID != plan.TrackID || again.Format != plan.Format {
		t.Fatalf("Refresh = (%+v, %v), want the same replacement stream", again, err)
	}
}

// A track that plays is never redirected, even when it names a replacement.
func TestPrepareStreamPrefersPlayableOriginal(t *testing.T) {
	f := &fakeCatalog{
		songs: map[string]string{
			"1": `{"TRACK_TOKEN":"tok-1","GAIN":"0","FALLBACK":{"SNG_ID":"2"}}`,
			"2": `{"TRACK_TOKEN":"tok-2","GAIN":"0"}`,
		},
		playable: map[string]bool{"tok-1": true, "tok-2": true},
	}
	plan, err := f.client(t).PrepareStream("1")
	if err != nil || plan.TrackID != "1" {
		t.Fatalf("PrepareStream = (%+v, %v), want track 1 itself", plan, err)
	}
	if len(f.lookups) != 1 {
		t.Errorf("song.getData lookups = %v, want only the requested track", f.lookups)
	}
}

// A FALLBACK cycle is followed at most once around and ends in a clean
// ErrUnavailable; gw's empty-array FALLBACK means "none".
func TestPrepareStreamFallbackCycleAndShapes(t *testing.T) {
	f := &fakeCatalog{
		songs: map[string]string{
			"1": `{"TRACK_TOKEN":"tok-1","GAIN":"0","FALLBACK":{"SNG_ID":"2"}}`,
			"2": `{"TRACK_TOKEN":"tok-2","GAIN":"0","FALLBACK":{"SNG_ID":1}}`,
			"3": `{"TRACK_TOKEN":"tok-3","GAIN":"0","FALLBACK":[]}`,
		},
	}
	c := f.client(t)
	_, err := c.PrepareStream("1")
	if !IsUnavailable(err) || !IsNoFullMedia(err) {
		t.Fatalf("cycle: err = %v, want ErrUnavailable wrapping ErrNoFullMedia", err)
	}
	if got := strings.Join(f.lookups, ","); got != "1,2" {
		t.Errorf("cycle: song.getData lookups = %s, want 1,2", got)
	}

	f.lookups = nil
	if _, err := c.PrepareStream("3"); !IsUnavailable(err) {
		t.Fatalf("FALLBACK []: err = %v, want ErrUnavailable", err)
	}
	if got := strings.Join(f.lookups, ","); got != "3" {
		t.Errorf("FALLBACK []: lookups = %s, want only 3", got)
	}
}

// When nothing full-length plays, the preview of the requested track is used,
// else the replacement's.
func TestPrepareStreamPreviewAfterFallback(t *testing.T) {
	f := &fakeCatalog{
		songs: map[string]string{
			"1": `{"TRACK_TOKEN":"tok-1","GAIN":"-3","FALLBACK":{"SNG_ID":"2"}}`,
			"2": `{"TRACK_TOKEN":"tok-2","GAIN":"0"}`,
		},
		previews: map[string]string{"2": "https://cdn/preview-2.mp3"},
	}
	plan, err := f.client(t).PrepareStream("1")
	if err != nil {
		t.Fatalf("PrepareStream: %v", err)
	}
	if !plan.Preview || plan.CDNURL != "https://cdn/preview-2.mp3" || plan.Encrypted {
		t.Fatalf("plan = %+v, want the replacement's plain preview", plan)
	}
}

// ErrUnavailable marks only failures about the track itself, which a queue
// can skip; a network outage must not look like one (every track would be
// skipped in turn).
func TestPrepareStreamUnavailableClassification(t *testing.T) {
	f := &fakeCatalog{songs: map[string]string{}} // every lookup: DATA_ERROR
	_, err := f.client(t).PrepareStream("42")
	if !IsUnavailable(err) {
		t.Fatalf("unknown song: err = %v, want ErrUnavailable", err)
	}
	var apiErr *gwAPIError
	if !errors.As(err, &apiErr) || !strings.Contains(err.Error(), "deezer gw song.getData") {
		t.Errorf("unknown song: err = %v, want the gw error kept in the chain", err)
	}

	f = &fakeCatalog{gwDown: true}
	_, err = f.client(t).PrepareStream("42")
	if err == nil || IsUnavailable(err) {
		t.Fatalf("network down: err = %v, want a non-ErrUnavailable failure", err)
	}
	if !IsNoNetwork(err) {
		t.Errorf("network down: err = %v, want ErrNoNetwork", err)
	}

	// Only known track-level gw answers count: a token, quota or maintenance
	// error would fail every track, so the queue must stop on it, not skip.
	for _, detail := range []string{`{"VALID_TOKEN_REQUIRED":"x"}`, `{"QUOTA_ERROR":"x"}`, `{"GATEWAY_ERROR":"x"}`} {
		if got := unavailableErr(&gwAPIError{method: "song.getData", detail: detail}); IsUnavailable(got) {
			t.Errorf("gw error %s classified as unavailable: %v", detail, got)
		}
	}
}
