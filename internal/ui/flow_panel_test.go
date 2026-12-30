package ui

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/i18n"
	tea "github.com/charmbracelet/bubbletea"
)

func TestFlowTrackApproval(t *testing.T) {
	m := flowModel(t)
	m.loading = false
	m.list.Select(0)
	m.width, m.height = 78, 20

	calls := 0
	m.client.SetTransport(uiRTFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "auth.deezer.com" {
			return fakeJSONResp(`{"jwt":"fixture"}`), nil
		}
		var op struct {
			OperationName string
			Variables     map[string]string
		}
		if err := json.NewDecoder(req.Body).Decode(&op); err != nil {
			t.Fatal(err)
		}
		calls++
		if op.Variables["trackId"] != "11" {
			t.Fatal(op)
		}
		switch op.OperationName {
		case "BanTrackFromRecommendation":
			return fakeJSONResp(`{"data":{"banTrackFromRecommendation":{"track":{"id":"11","isBannedFromRecommendation":true}}}}`), nil
		case "UnbanTrackFromRecommendation":
			return fakeJSONResp(`{"data":{"unbanTrackFromRecommendation":{"track":{"id":"11","isBannedFromRecommendation":false}}}}`), nil
		}
		t.Fatal("unexpected operation", op)
		return nil, nil
	}))
	for _, key := range []string{"b", "B"} {
		_, start := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)})
		if start != nil || m.flowPanel == nil || !m.flowPanel.asking || m.flowPanel.ban != (key == "b") {
			t.Fatal("missing confirmation")
		}
		m.height = 2
		if m.flowPanelKey("y") != nil {
			t.Fatal("hidden prompt approved a write")
		}
		m.height = 20
		if !strings.Contains(m.flowPanelView(5), "y / n") {
			t.Fatal("hidden confirmation")
		}
		m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("n")})
		if m.flowPanel != nil {
			t.Fatal("did not close")
		}
		m.openFlowPanel(key)
		_, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
		if cmd == nil || m.flowPanelKey("y") != nil {
			t.Fatal("double submit")
		}
		m.Update(cmd())
		if !m.flowPanel.done || m.flowPanel.lines[0] != i18n.T("Flow preferences saved.") {
			t.Fatal(m.flowPanel.lines)
		}
		m.flowPanelKey("esc")
	}
	if calls != 2 || m.q.Len() != 2 || len(m.likedIDs) != 0 {
		t.Fatal("unrelated change", calls)
	}
	m.openFlowPanel("b")
	m.list.Select(1)
	if _, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")}); cmd != nil || m.flowPanel != nil {
		t.Fatal("approved different selection")
	}
	m.openFlowPanel("b")
	m.browseFlow = m.client.NewFlowSession()
	if _, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")}); cmd != nil || m.flowPanel != nil {
		t.Fatal("approved in another list")
	}
}

func TestFlowSettingsPanel(t *testing.T) {
	m := flowModel(t)
	m.width = 80
	m.loading = false
	source := m.browseFlow
	p := &flowPanel{source: source, busy: true, tuner: &deezer.FlowTuner{}}
	m.flowPanel = p
	groups := deezer.FlowSettings{Customizable: true, Considered: []deezer.FlowCluster{
		{ID: "3", Title: "First", Enabled: true}, {ID: "4", Title: "Last", Edited: true},
	}}
	m.Update(flowPanelMsg{panel: p, settings: groups})
	if !p.resettable || p.busy || !strings.Contains(m.flowPanelView(5), "First") {
		t.Fatal(p)
	}
	m.flowPanel = nil
	replacement := &flowPanel{source: source, busy: true}
	m.flowPanel = replacement
	m.Update(flowPanelMsg{panel: p, settings: groups})
	if !replacement.busy || replacement.resettable {
		t.Fatal("late read populated another dialog")
	}
	m.Update(flowPanelMsg{panel: replacement, err: errors.New("mock")})
	if replacement.resettable || replacement.busy {
		t.Fatal("reset after an incomplete page")
	}
}
