package ui

import (
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	tea "github.com/charmbracelet/bubbletea"
)

func TestForYouPage(t *testing.T) {
	m := pagesModel()
	selectRow(t, m, func(r row) bool { return r.action == actForYou })
	if press(m, tea.KeyEnter) == nil {
		t.Fatal("For you asks for nothing")
	}
	songs := testTracks(2)
	_, _ = m.Update(forYouMsg{sections: []deezer.HomeSection{
		{Title: "Your evening", Cards: []deezer.HomeCard{
			{Playlist: &deezer.Playlist{ID: "4", Name: "Slow", Owner: "Editor"}},
			{Album: &deezer.Album{ID: "7", Name: "South"}},
			{Artist: &deezer.ArtistInfo{ID: "5", Name: "Nina"}},
			{Podcast: &deezer.Podcast{ID: "6", Name: "Science"}},
		}},
		{Title: "Songs", Cards: []deezer.HomeCard{{Track: &songs[0]}, {Track: &songs[1]}}},
	}})
	want := "── Your evening ──\nSlow/Editor\nSouth/album\nNina/artist\nScience/podcast\n── Songs ──\n" +
		songs[0].Name + "/" + trackRow(songs[0]).desc + "\n" + songs[1].Name + "/" + trackRow(songs[1]).desc
	if got := rowTexts(m); got != want {
		t.Errorf("for you:\n%s\nwant:\n%s", got, want)
	}
	if len(m.browse) != 2 {
		t.Errorf("a song of the page plays among %d songs, want 2", len(m.browse))
	}

	selectRow(t, m, func(r row) bool { return r.kind == rowAlbum })
	if press(m, tea.KeyEnter) == nil {
		t.Error("an album does not open")
	}
	_, _ = m.Update(tracksMsg{title: "South", tracks: testTracks(3)})
	press(m, tea.KeyEsc)
	if m.list.Title != "For you" || selected(t, m).title != "South" {
		t.Errorf("back from an album: %q on %q", m.list.Title, selected(t, m).title)
	}
	press(m, tea.KeyEsc)
	if m.screen != screenMenu || selected(t, m).action != actForYou {
		t.Errorf("back from For you: screen %v on %q", m.screen, selected(t, m).title)
	}

	_, _ = m.Update(forYouMsg{})
	if n := len(m.list.Items()); n != 1 {
		t.Errorf("an empty page has %d rows, want one that says so", n)
	}
}

// A song under "Mixes inspired by…" starts its mix, which is then the whole
// queue, also after Flow. It is not played among the songs of its section.
func TestForYouStartsAMix(t *testing.T) {
	m := flowModel(t)
	songs := testTracks(3)
	for i := range songs {
		songs[i].ID = strconv.Itoa(31 + i)
	}
	_, _ = m.Update(forYouMsg{sections: []deezer.HomeSection{
		{Title: "Mixes", Cards: []deezer.HomeCard{{Track: &songs[0], Mix: true}, {Track: &songs[1], Mix: true}}},
		{Title: "Songs", Cards: []deezer.HomeCard{{Track: &songs[2]}}},
	}})
	if len(m.browse) != 1 || m.browse[0].ID != songs[2].ID {
		t.Errorf("a song of the page plays among %v", m.browse)
	}
	var asked string
	m.client.SetTransport(uiRTFunc(func(r *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(r.Body)
		asked = r.URL.Query().Get("method") + " " + string(b)
		return fakeJSONResp(`{"error":[],"results":{"data":[{"SNG_ID":"` + songs[1].ID + `"},{"SNG_ID":"901"},{"SNG_ID":"902"}]}}`), nil
	}))
	selectRow(t, m, func(r row) bool { return r.track.ID == songs[1].ID })
	cmd := press(m, tea.KeyEnter)
	if cmd == nil {
		t.Fatal("the card does nothing")
	}
	_, _ = m.Update(cmd())
	if !strings.HasPrefix(asked, "song.getSearchTrackMix ") || !strings.Contains(asked, `"sng_id":"`+songs[1].ID+`"`) {
		t.Errorf("asked %q", asked)
	}
	var queue []string
	for _, s := range m.q.Tracks() {
		queue = append(queue, s.ID)
	}
	if got := strings.Join(queue, " "); got != songs[1].ID+" 901 902" || m.q.Index() != 0 || m.flow != nil {
		t.Errorf("queue = %s at %d, flow %v", got, m.q.Index(), m.flow != nil)
	}
	press(m, tea.KeyEsc)
	if m.list.Title != "For you" || selected(t, m).track.ID != songs[1].ID {
		t.Errorf("back from the mix: %q", m.list.Title)
	}
}

// Two mixes asked for in a row, or a song played before the mix is here: what was
// started last goes on, in whatever order Deezer answers.
func TestTheLastThingStartedPlays(t *testing.T) {
	queue := func(m *Model) string {
		var ids []string
		for _, s := range m.q.Tracks() {
			ids = append(ids, s.ID)
		}
		return strings.Join(ids, " ")
	}
	start := func(t *testing.T) (*Model, func(id string) tea.Cmd) {
		m := flowModel(t)
		m.client.SetTransport(uiRTFunc(func(r *http.Request) (*http.Response, error) {
			b, _ := io.ReadAll(r.Body)
			seed := "31"
			if strings.Contains(string(b), `"32"`) {
				seed = "32"
			}
			return fakeJSONResp(`{"error":[],"results":{"data":[{"SNG_ID":"` + seed + `"},{"SNG_ID":"9` + seed + `"}]}}`), nil
		}))
		songs := []deezer.Track{{ID: "31", Name: "A"}, {ID: "32", Name: "B"}, {ID: "33", Name: "C"}}
		_, _ = m.Update(forYouMsg{sections: []deezer.HomeSection{
			{Title: "Mixes", Cards: []deezer.HomeCard{{Track: &songs[0], Mix: true}, {Track: &songs[1], Mix: true}}},
			{Title: "Songs", Cards: []deezer.HomeCard{{Track: &songs[2]}}},
		}})
		return m, func(id string) tea.Cmd {
			selectRow(t, m, func(r row) bool { return r.track.ID == id })
			return press(m, tea.KeyEnter)
		}
	}
	t.Run("two mixes", func(t *testing.T) {
		m, enter := start(t)
		first, last := enter("31"), enter("32")
		_, _ = m.Update(last())
		_, _ = m.Update(first())
		if got := queue(m); got != "32 932" {
			t.Errorf("queue = %s, want the mix asked for last", got)
		}
	})
	t.Run("two mixes, in order", func(t *testing.T) {
		m, enter := start(t)
		first, last := enter("31"), enter("32")
		_, _ = m.Update(first())
		if got := queue(m); got != "11 12" {
			t.Errorf("queue = %s, want the one before: another mix was asked for", got)
		}
		_, _ = m.Update(last())
		if got := queue(m); got != "32 932" {
			t.Errorf("queue = %s, want the mix asked for last", got)
		}
	})
	t.Run("a song meanwhile", func(t *testing.T) {
		m, enter := start(t)
		mix := enter("31")
		enter("33")
		_, _ = m.Update(mix())
		if got := queue(m); got != "33" {
			t.Errorf("queue = %s, want the song played meanwhile", got)
		}
	})
	t.Run("a song of Up Next meanwhile", func(t *testing.T) {
		m, enter := start(t)
		mix := enter("31")
		m.queueJump(1)
		_, _ = m.Update(mix())
		if got := queue(m); got != "11 12" || m.q.Index() != 1 {
			t.Errorf("queue = %s at %d, want the song picked there", got, m.q.Index())
		}
	})
	t.Run("another listener meanwhile", func(t *testing.T) {
		m, enter := start(t)
		mix := enter("31")()
		_, _ = m.Update(profileSwitchedMsg{})
		_, _ = m.Update(mix)
		if got := queue(m); got != "" {
			t.Errorf("queue = %s, want none", got)
		}
	})
}
