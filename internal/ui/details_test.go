package ui

import (
	"strings"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	tea "github.com/charmbracelet/bubbletea"
)

func rowTexts(m *Model) string {
	var s []string
	for _, it := range m.list.Items() {
		r := it.(row)
		s = append(s, strings.Trim(r.title+"/"+r.desc, "/"))
	}
	return strings.Join(s, "\n")
}

func TestSongPageLeadsToItsAlbumAndArtists(t *testing.T) {
	m := pagesModel()
	ts := testTracks(3)
	_, _ = m.Update(tracksMsg{title: "Liked", tracks: ts})
	selectRow(t, m, func(r row) bool { return r.track.ID == ts[1].ID })
	if _, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("o")}); cmd == nil {
		t.Fatal("o on a song asks for nothing")
	}
	song := deezer.Track{ID: ts[1].ID, Name: "Song", AlbumName: "Discovery", TrackNumber: 4,
		Artists: []deezer.Artist{{ID: "27", Name: "Daft Punk"}, {ID: "", Name: "Nobody"}, {ID: "28", Name: "Romanthony"}}}
	_, _ = m.Update(trackDetailsMsg{details: &deezer.TrackDetails{Track: song, AlbumID: "9", DiscNumber: 2, ReleaseDate: "2001-03-07",
		Credits: []deezer.Credit{{Role: "composer", Names: []string{"A", "B"}}}}})
	want := `Song/Daft Punk, Nobody, Romanthony · Discovery
── Album ──
Discovery/album · Daft Punk
── Artists ──
Daft Punk/artist
Romanthony/artist
── Details ──
2001-03-07/Release date
2-4/Track number
A, B/Composer`
	if got := rowTexts(m); got != want {
		t.Errorf("song page:\n%s\nwant:\n%s", got, want)
	}
	selectRow(t, m, func(r row) bool { return r.album.ID == "9" })
	if press(m, tea.KeyEnter) == nil {
		t.Error("the album of the song does not open")
	}
	press(m, tea.KeyEsc)
	if m.list.Title != "Liked" || selected(t, m).track.ID != ts[1].ID {
		t.Errorf("back shows %q on %q", m.list.Title, selected(t, m).title)
	}

	// A song without an album or details still has a page.
	_, _ = m.Update(trackDetailsMsg{details: &deezer.TrackDetails{Track: deezer.Track{ID: "x", Name: "Mine"}}})
	if n := len(m.list.Items()); n != 1 {
		t.Errorf("a song with nothing known has %d rows, want itself only", n)
	}
	// Not a song: nothing to open.
	_, _ = m.Update(artistPageMsg{page: &deezer.ArtistPage{Artist: deezer.ArtistInfo{ID: "7", Name: "Air"}, Albums: []deezer.Album{{ID: "1", Name: "Moon Safari"}}}})
	if _, cmd := m.openTrackDetails(); cmd != nil {
		t.Error("o on an album asks for a song")
	}
}

func TestAlbumLineAboveItsTracks(t *testing.T) {
	m := pagesModel()
	ts := testTracks(4)
	details := albumDetailsMsg{id: "9", details: &deezer.AlbumDetails{
		Release: deezer.Release{Type: deezer.ReleaseEP, ReleaseDate: "2001-03-07"}, Label: "Virgin", TrackCount: 1, DurationMS: 1265000}}

	_, cmd := m.Update(tracksMsg{title: "Discovery", key: albumKey + "9", tracks: ts})
	if cmd == nil {
		t.Fatal("an album does not ask for its details")
	}
	if _, cmd := m.Update(tracksMsg{title: "Mix", tracks: ts}); cmd != nil {
		t.Error("a list that is no album asks for details")
	}
	press(m, tea.KeyEsc)

	selectRow(t, m, func(r row) bool { return r.track.ID == ts[2].ID })
	_, _ = m.Update(albumDetailsMsg{id: "8", details: details.details}) // of another album
	if n := len(m.list.Items()); n != 4 {
		t.Fatalf("the details of another album were added: %d rows", n)
	}
	_, _ = m.Update(details)
	_, _ = m.Update(details)
	if n, first := len(m.list.Items()), m.list.Items()[0].(row); n != 5 || first.title != "EP · 2001 · 1 track · 21 min" || first.desc != "Virgin" {
		t.Errorf("%d rows, the first is %q, %q", n, first.title, first.desc)
	}
	if got := selected(t, m).track.ID; got != ts[2].ID {
		t.Errorf("the cursor moved to %q", got)
	}
	press(m, tea.KeyEnter)
	if cur, _ := m.q.Current(); cur.ID != ts[2].ID || m.q.Len() != 4 {
		t.Errorf("enter plays %q of %d songs, want %q of 4", cur.ID, m.q.Len(), ts[2].ID)
	}
}

func TestAlbumLineArrivesUnderAnotherPage(t *testing.T) {
	m := pagesModel()
	ts := testTracks(3)
	_, _ = m.Update(tracksMsg{title: "Discovery", key: albumKey + "9", tracks: ts})
	selectRow(t, m, func(r row) bool { return r.track.ID == ts[1].ID })
	_, _ = m.Update(tracksMsg{title: "Mix", tracks: ts[:1]})
	_, _ = m.Update(albumDetailsMsg{id: "9", details: &deezer.AlbumDetails{}})
	if n := len(m.list.Items()); n != 1 {
		t.Fatalf("the page on top has %d rows, want 1", n)
	}
	press(m, tea.KeyEsc)
	if n := len(m.list.Items()); n != 4 || selected(t, m).track.ID != ts[1].ID {
		t.Errorf("back on the album: %d rows, on %q", n, selected(t, m).title)
	}
}

func TestReleasesByType(t *testing.T) {
	m := pagesModel()
	release := func(id, kind, date string) deezer.Release {
		return deezer.Release{Album: deezer.Album{ID: id, Name: id}, Type: kind, ReleaseDate: date}
	}
	_, _ = m.Update(artistPageMsg{
		page: &deezer.ArtistPage{Artist: deezer.ArtistInfo{ID: "7", Name: "Air"}, Albums: []deezer.Album{{ID: "old", Name: "old"}}},
		releases: []deezer.Release{release("b", "single", "2020-01-01"), release("a", "album", "2019-01-01"),
			release("c", "album", ""), release("d", "compile", "2000-01-01")},
	})
	want := "── Albums ──\na/album · 2019\nc/album\n── Singles ──\nb/single · 2020\n── Compilations ──\nd/compilation · 2000"
	if got := rowTexts(m); got != want {
		t.Errorf("artist page:\n%s\nwant:\n%s", got, want)
	}
}
