package ui

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	tea "github.com/charmbracelet/bubbletea"
)

func TestRecommendationPanel(t *testing.T) {
	m := flowModel(t)
	m.screen = screenMenu
	m.loading = false
	m.width, m.height = 80, 18
	writes := 0
	m.client.SetTransport(uiRTFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "auth.deezer.com" {
			return fakeJSONResp(`{"jwt":"fixture"}`), nil
		}
		var op struct{ OperationName string }
		if err := json.NewDecoder(req.Body).Decode(&op); err != nil {
			t.Fatal(err)
		}
		switch op.OperationName {
		case "RecommendationsIncludedArtistsTab":
			return fakeJSONResp(`{"data":{"me":{"id":"140","customizeRecommendations":{"artists":{"edges":[{"node":{"id":"7","name":"Example","isBannedFromRecommendation":false}}],"pageInfo":{"hasNextPage":false}}}}}}`), nil
		case "BanArtistFromRecommendation":
			writes++
			return fakeJSONResp(`{"data":{"banArtistFromRecommendation":{"artist":{"id":"7","isBannedFromRecommendation":true}}}}`), nil
		default:
			t.Fatal(op)
		}
		return nil, nil
	}))
	key := func(k tea.KeyType) tea.Cmd { _, cmd := m.handleKey(tea.KeyMsg{Type: k}); return cmd }
	late := m.openRecommendations()()
	key(tea.KeyEsc)
	m.Update(late)
	if m.recommendations != nil {
		t.Fatal("dismissed view returned")
	}
	m.Update(m.openRecommendations()())
	if !strings.Contains(m.recommendationsView(12), "Example") {
		t.Fatal(m.recommendationsView(12))
	}
	key(tea.KeyEnter)
	if !m.recommendations.asking || key(tea.KeyEnter) != nil {
		t.Fatal("second enter approved")
	}
	_, save := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	if save == nil || m.recommendationKey("y") != nil {
		t.Fatal("approval")
	}
	_, refresh := m.Update(save())
	if writes != 1 || refresh == nil {
		t.Fatal(writes)
	}
	m.Update(refresh())
	m.recommendations.source = (&deezer.FlowSession{})
	if strings.Contains(m.recommendationsView(12), "Example") || key(tea.KeyEnter) != nil || m.recommendations != nil {
		t.Fatal("listener changed")
	}
}

func TestRecommendationConsent(t *testing.T) {
	m := flowModel(t)
	m.screen = screenMenu
	m.width, m.height = 80, 18
	flag := false
	p := &recommendationPanel{source: m.client.NewFlowSession(), tab: deezer.ExcludedTracks}
	p.page.Items = []deezer.RecommendationItem{{Name: "Example", ID: "7", Banned: &flag}}
	m.recommendations = p
	m.recommendationKey("enter")
	if p.asking {
		t.Fatal("contradictory exclusion allowed")
	}
	flag = true
	m.recommendationKey("enter")
	if !p.asking {
		t.Fatal("missing confirmation")
	}
	m.width, m.height = 9, 4
	if m.recommendationKey("y") != nil {
		t.Fatal("clipped approval")
	}
}

func TestRecommendationDuplicateConsent(t *testing.T) {
	m := flowModel(t)
	m.screen = screenMenu
	m.width, m.height = 80, 18
	on, off := true, false
	p := &recommendationPanel{source: m.client.NewFlowSession(), tab: deezer.IncludedArtists}
	p.page.Items = []deezer.RecommendationItem{
		{ID: "7", Name: "First", Banned: &off},
		{ID: "7", Name: "Second", Banned: &on},
	}
	m.recommendations = p
	for _, flag := range []*bool{&on, nil} {
		p.page.Items[1].Banned = flag
		for i := range p.page.Items {
			p.index = i
			m.recommendationKey("enter")
			if p.asking {
				t.Fatalf("ambiguous duplicate %d asked for approval", i)
			}
		}
	}
	p.page.Items[1].Banned = &off
	m.recommendationKey("enter")
	if !p.asking || p.index != 1 || !strings.Contains(m.recommendationQuestion(), "Second") {
		t.Fatal("lost the selected occurrence of agreeing duplicates")
	}
	p.page.Items[0].Banned = &on
	if m.recommendationKey("y") != nil || p.busy {
		t.Fatal("conflicting approval sent")
	}
}
