package deezer

import (
	"encoding/json"
	"fmt"
	"sync"
)

// A FlowSession belongs to one listener and one playback queue. Keep IDs
// rather than Track values so removing old rows does not forget earlier songs.
type FlowSession struct {
	client        *Client
	root, profile string
	mu            sync.Mutex
	seen          map[string]struct{}
	tuner         string // explicit choice, empty for an ordinary mix
	reported      string // first radio reply, protected by mu
}

// NewFlowSession starts an independent mix without fetching its first batch.
func (c *Client) NewFlowSession() *FlowSession {
	root, profile := c.Identity()
	return newFlowSession(c, root, profile)
}

func newFlowSession(c *Client, root, profile string) *FlowSession {
	return &FlowSession{client: c, root: root, profile: profile, seen: make(map[string]struct{})}
}

// Identity returns the account and Family profile captured at mix creation.
// Compare this snapshot with the listener that opened a native view.
func (f *FlowSession) Identity() (root, profile string) {
	return f.root, f.profile
}

// Current reports whether this mix still belongs to the active listener.
func (f *FlowSession) Current() bool {
	if f == nil || f.client == nil || f.root == "" || !libraryID(f.profile) {
		return false
	}
	root, profile := f.client.Identity()
	return root == f.root && profile == f.profile
}

// Flow starts a new mix. FlowMore continues the most recently started mix on
// this client. Callers with multiple queues should use NewFlowSession instead.
func (c *Client) Flow() ([]Track, error) {
	return c.defaultFlow(true).Next()
}

// FlowMore starts a mix if called before Flow.
func (c *Client) FlowMore() ([]Track, error) {
	return c.defaultFlow(false).Next()
}

func (c *Client) defaultFlow(start bool) *FlowSession {
	c.mu.Lock()
	defer c.mu.Unlock()
	if start || c.flow == nil || c.flow.profile == "" {
		c.flow = newFlowSession(c, c.rootID, c.userID)
	}
	return c.flow
}

// Next returns unseen tracks in service order. Try at most three consecutive
// batches of repeats. An empty response or a transport error ends this call.
func (f *FlowSession) Next() ([]Track, error) {
	if f == nil || f.client == nil {
		return nil, fmt.Errorf("uninitialized Flow session")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for attempt := 0; attempt < 3; attempt++ {
		s := f.client.current()
		if s.apiToken == "" {
			return nil, fmt.Errorf("not logged in")
		}
		if f.root == "" || !libraryID(f.profile) || s.rootID != f.root || s.userID != f.profile {
			return nil, fmt.Errorf("Flow listener changed")
		}
		batch, err := f.flowBatch(s)
		if err != nil {
			return nil, err
		}
		if !f.Current() {
			return nil, fmt.Errorf("Flow listener changed")
		}
		if len(batch) == 0 {
			return nil, nil
		}
		fresh := batch[:0]
		for _, t := range batch {
			if !libraryID(t.ID) {
				continue
			}
			if _, found := f.seen[t.ID]; found {
				continue
			}
			f.seen[t.ID] = struct{}{}
			fresh = append(fresh, t)
		}
		if len(fresh) > 0 {
			return fresh, nil
		}
	}
	return nil, nil
}

func (f *FlowSession) flowBatch(s session) ([]Track, error) {
	request := struct {
		User  string `json:"user_id"`
		Tuner string `json:"tuner,omitempty"`
	}{s.userID, f.tuner}
	body, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	b, err := f.client.gwFor(s, "radio.getUserRadio", string(body))
	if err != nil {
		return nil, err
	}
	// results is usually {data:[...]}; some variants return a bare array.
	var obj struct {
		Results struct {
			Tuner json.RawMessage `json:"tuner"`
			Data  []gwTrackDTO    `json:"data"`
		} `json:"results"`
	}
	if err := json.Unmarshal(b, &obj); err == nil && len(obj.Results.Data) > 0 {
		if f.reported == "" {
			var value string
			if json.Unmarshal(obj.Results.Tuner, &value) == nil {
				f.reported = flowID(value)
			}
		}
		return gwTracksToTracks(obj.Results.Data), nil
	}
	var arr struct {
		Results []gwTrackDTO `json:"results"`
	}
	if err := json.Unmarshal(b, &arr); err == nil && len(arr.Results) > 0 {
		return gwTracksToTracks(arr.Results), nil
	}
	return nil, nil
}

// gwTracksToTracks maps gw DTOs to Tracks.
func gwTracksToTracks(in []gwTrackDTO) []Track {
	out := make([]Track, 0, len(in))
	for _, t := range in {
		out = append(out, t.toTrack())
	}
	return out
}
