package deezer

import (
	"context"
	"strings"
	"unicode"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer/pipe"
)

// Tuner reports a setting, not a catalog. Combine it with the radio
// response, then ask for each title under the same Family listener.
const tunerQuery = `query Tuner { me { id flowTuner { discoveryTuner __typename } __typename } }`
const flowHeaderQuery = `query FlowTunerHeader($flowConfigId: String!) {
 flowConfig(flowConfigId: $flowConfigId) {
  id title
  visuals { dynamicPageIcon { id urls(uiAssetRequest: {height: 100, width: 100}) __typename } __typename }
  __typename
 }
}`

// FlowTuner is a server-provided choice scoped to its originating listener.
type FlowTuner struct {
	ID, Title string
	source    *FlowSession
	id        string
}

// NewSession starts fresh playback history using the discovered ID. Editing
// the display fields cannot redirect a request or change its listener.
func (t FlowTuner) NewSession() (*FlowSession, error) {
	if !t.source.Current() || t.id == "" {
		return nil, errListenerChanged
	}
	f := newFlowSession(t.source.client, t.source.root, t.source.profile)
	f.tuner = t.id
	return f, nil
}

func flowID(s string) string {
	if len(s) > 128 {
		return ""
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '-' && r != '_' {
			return ""
		}
	}
	return strings.ToLower(s)
}

// Tuners resolves the radio's reported tuner and the listener's discovery
// setting. Missing settings are optional. A failed lookup can return partial
// results with an error and does not invalidate the original radio session.
func (f *FlowSession) Tuners(ctx context.Context) ([]FlowTuner, error) {
	if !f.Current() {
		return nil, errListenerChanged
	}
	f.mu.Lock()
	first := f.reported
	f.mu.Unlock()
	c := f.client
	s := c.current()
	if s.rootID != f.root || s.userID != f.profile {
		return nil, errListenerChanged
	}
	var data struct {
		Me struct {
			ID        string
			FlowTuner struct{ DiscoveryTuner string }
		}
	}
	op := pipe.Request{OperationName: "Tuner", Query: tunerQuery, Variables: map[string]any{}}
	issue := c.graphFor(ctx, s, op, &data)
	if !f.Current() || (issue == nil && data.Me.ID != "" && data.Me.ID != s.userID) {
		return nil, errListenerChanged
	}
	ids := []string{first}
	if id := flowID(data.Me.FlowTuner.DiscoveryTuner); issue == nil && data.Me.ID == s.userID && id != "" && id != first {
		ids = append(ids, id)
	}
	var out []FlowTuner
	for _, id := range ids {
		if id == "" {
			continue
		}
		var header struct{ FlowConfig struct{ ID, Title string } }
		req := pipe.Request{OperationName: "FlowTunerHeader", Query: flowHeaderQuery, Variables: map[string]any{"flowConfigId": id}}
		if err := c.graphFor(ctx, s, req, &header); err != nil {
			issue = err
			continue
		}
		cfg := header.FlowConfig
		title := strings.TrimSpace(cfg.Title)
		if cfg.ID != id || title == "" || strings.IndexFunc(title, unicode.IsControl) >= 0 {
			continue
		}
		out = append(out, FlowTuner{ID: id, Title: title, source: f, id: id})
	}
	if !f.Current() {
		return nil, errListenerChanged
	}
	return out, issue
}
