package ui

import (
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	tea "github.com/charmbracelet/bubbletea"
)

func TestExplorePage(t *testing.T) {
	m := pagesModel()
	selectRow(t, m, func(r row) bool { return r.action == actExplore })
	if press(m, tea.KeyEnter) == nil {
		t.Fatal("Explore asks for nothing")
	}
	_, _ = m.Update(exploreMsg{page: &deezer.ExplorePage{
		Genres:   []deezer.Genre{{ID: "132", Name: "Pop"}},
		Stations: []deezer.Station{{ID: "5", Name: "Hits"}},
		Albums:   []deezer.Album{{ID: "7", Name: "South"}},
	}})
	want := "── Picked by Deezer ──\nSouth/album\n── Genres ──\nPop/genre\n── Radios ──\nHits/radio"
	if got := rowTexts(m); got != want {
		t.Errorf("explore:\n%s\nwant:\n%s", got, want)
	}

	selectRow(t, m, func(r row) bool { return r.action == actGenre })
	if press(m, tea.KeyEnter) == nil {
		t.Error("a genre does not open")
	}
	_, _ = m.Update(searchMsg{title: "Pop", results: &deezer.SearchResults{Tracks: testTracks(2)}})
	press(m, tea.KeyEsc)
	if m.list.Title != "Explore" || selected(t, m).key != "132" {
		t.Errorf("back from a genre: %q on %q", m.list.Title, selected(t, m).title)
	}
	selectRow(t, m, func(r row) bool { return r.action == actStation })
	if press(m, tea.KeyEnter) == nil {
		t.Error("a radio does not start")
	}
	press(m, tea.KeyEsc)
	if m.screen != screenMenu || selected(t, m).action != actExplore {
		t.Errorf("back from Explore: screen %v on %q", m.screen, selected(t, m).title)
	}

	_, _ = m.Update(exploreMsg{page: &deezer.ExplorePage{}})
	if n := len(m.list.Items()); n != 1 {
		t.Errorf("an empty page has %d rows, want one that says so", n)
	}
}
