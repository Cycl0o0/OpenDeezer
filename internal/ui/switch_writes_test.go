package ui

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/i18n"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/impex"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/recent"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
	tea "github.com/charmbracelet/bubbletea"
)

var junior = deezer.Profile{UserID: "1001", Name: "Junior", IsKid: true}

// writesModel has a playlist of the listener 100 open and a song playing. writes lists
// what changed a library, as "profile method"; refuse makes Deezer refuse a switch.
func writesModel(t *testing.T) (m *Model, writes *[]string, refuse *bool) {
	t.Helper()
	i18n.SetLocale("en")
	config.SetBaseDir(filepath.Join(t.TempDir(), "opendeezer"))
	t.Cleanup(func() { config.SetBaseDir("") })
	writes, refuse = new([]string), new(bool)
	m = interactionModel(screenMenu)
	m.client = fakeFamilyClient(t, "100", func(user, method, _ string) string {
		switch method {
		case "favorite_song.add", "favorite_song.remove", "playlist.deleteSongs", "playlist.delete", "playlist.create",
			"playlist.update", "playlist.addSongs", "log.listen":
			*writes = append(*writes, user+" "+method)
			return `{"error":[],"results":true}`
		case "favorite_song.getList":
			return `{"error":[],"results":{"data":[{"SNG_ID":"1","SNG_TITLE":"Song of ` + user + `"}],"total":1}}`
		case "deezer.pageProfile":
			return `{"error":[],"results":{"TAB":{"playlists":{"data":[],"total":0,"nb":0}}}}`
		case "user.loginMulti":
			if *refuse {
				return `{"error":{"REQUEST_ERROR":"no"},"results":false}`
			}
		}
		return ""
	})
	m.acct = m.client.Account()
	m.likedIDs = map[string]bool{"b": true}
	m.q.Set(testTracks(2), 0)
	openOwnPlaylist(m)
	return m, writes, refuse
}

func openOwnPlaylist(m *Model) {
	pl := deezer.Playlist{ID: "777", Name: "Roadtrip", OwnerID: m.acct.UserID}
	_, _ = m.Update(tracksMsg{title: pl.Name, tracks: testTracks(3), playlist: pl})
}

func openOwnPlaylists(m *Model) {
	_, _ = m.Update(playlistsMsg{title: "Playlists", playlists: []deezer.Playlist{{ID: "777", Name: "Roadtrip", OwnerID: m.acct.UserID}}})
}

func keyCmd(m *Model, r rune) tea.Cmd {
	_, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	return cmd
}

// A change is made in the library of the listener who asked for it or, when its
// command runs only after a switch, nowhere.
func TestTUIChangesStayWithWhoAskedForThem(t *testing.T) {
	for _, c := range []struct {
		method string
		ask    func(m *Model) tea.Cmd
	}{
		{"favorite_song.add", func(m *Model) tea.Cmd { return keyCmd(m, 'f') }},
		{"favorite_song.remove", func(m *Model) tea.Cmd { m.list.Select(1); return keyCmd(m, 'f') }},
		{"playlist.deleteSongs", func(m *Model) tea.Cmd { keyCmd(m, 'X'); return keyCmd(m, 'y') }},
		{"playlist.delete", func(m *Model) tea.Cmd { openOwnPlaylists(m); keyCmd(m, 'X'); return keyCmd(m, 'y') }},
		{"log.listen", func(m *Model) tea.Cmd { return m.nowPlayingCmd("1") }},
	} {
		t.Run(c.method, func(t *testing.T) {
			m, writes, _ := writesModel(t)
			cmd := c.ask(m)
			if cmd == nil {
				t.Fatal("no command")
			}
			_ = cmd()
			if want := []string{"100 " + c.method}; !slices.Equal(*writes, want) {
				t.Fatalf("without a switch: %v, want %v", *writes, want)
			}

			m, writes, _ = writesModel(t)
			cmd = c.ask(m)
			switched := m.switchProfileCmd(junior)()
			late := cmd()
			_, _ = m.Update(switched)
			_, _ = m.Update(late)
			if m.client.UserID() != junior.UserID || len(*writes) != 0 {
				t.Fatalf("after a switch to %s: %v", m.client.UserID(), *writes)
			}
		})
	}
}

// pressEdits presses every key that changes a library, runs what it starts and
// reports what got through.
func pressEdits(t *testing.T, m *Model) {
	t.Helper()
	run := func(what string, key rune) {
		status := m.status
		if cmd := keyCmd(m, key); cmd != nil {
			t.Errorf("%s started something", what)
			_ = cmd()
		}
		if m.plConfirm || m.form != nil || m.status != status {
			t.Errorf("%s: confirm %v, form %v, status %q", what, m.plConfirm, m.form != nil, m.status)
			m.plConfirm, m.form, m.status = false, nil, status
		}
	}
	openOwnPlaylist(m)
	m.loading = false
	run("a like", 'f')
	run("adding to a playlist", 'a')
	run("removing from a playlist", 'X')
	m.plConfirm, m.plTarget, m.plRemove = true, m.openPlaylist, &testTracks(1)[0]
	m.status = m.playlistConfirmation()
	if cmd := keyCmd(m, 'y'); cmd != nil {
		t.Error("the answer to an open question removed the song")
		_ = cmd()
	}
	openOwnPlaylists(m)
	run("deleting a playlist", 'X')
	run("renaming a playlist", 'R')
	run("a new playlist", 'N')
	if len(m.likedIDs) != 1 || !m.likedIDs["b"] {
		t.Errorf("the hearts changed: %v", m.likedIDs)
	}
}

// Nothing is changed from the moment a switch is asked for until Update has its
// answer, also when the engine already plays for the next listener. After that, and
// after a refused switch, editing works again.
func TestTUINoChangesDuringASwitch(t *testing.T) {
	for _, refused := range []bool{false, true} {
		m, writes, refuse := writesModel(t)
		*refuse = refused
		kid := session.FromIdentity("100", junior.UserID)
		if err := session.Save(kid, session.Snapshot(testTracks(1), 0, testTracks(1)[0], false, 5000)); err != nil {
			t.Fatal(err)
		}
		cmd := m.switchProfileCmd(junior)
		pressEdits(t, m) // the engine has not begun
		answer := cmd()
		pressEdits(t, m) // it has finished, and Update does not know
		if refused != (m.client.UserID() == "100") {
			t.Fatalf("refused %v, but the engine plays for %s", refused, m.client.UserID())
		}
		if !refused {
			// The local stores, too, and a song whose stream arrives just now.
			m.q.Set(testTracks(3), 2)
			m.played = true // only then is a queue saved
			m.saveResume()
			m.played = false
			m.rememberSearch("abba")
			_, _ = m.Update(streamReadyMsg{seq: m.playSeq, track: testTracks(3)[2]})
			if s := session.Load(kid); s == nil || len(s.Tracks) != 1 {
				t.Errorf("the next listener's saved session is now %+v", s)
			}
			if got := recent.Searches(kid.Key()); len(got) != 0 {
				t.Errorf("the next listener has searched for %v", got)
			}
			if m.playing || m.nowPlayingCmd("1") != nil {
				t.Error("a song of the last listener starts for the next one")
			}
			// Whatever became of the flag, the listener on screen is not the engine's.
			m.filterJobs.switching = false
			if _, ok := m.writer(); ok {
				t.Error("the next listener's library can be changed from the last one's page")
			}
			m.filterJobs.switching = true
		}
		if len(*writes) != 0 {
			t.Fatalf("refused %v, during the switch: %v", refused, *writes)
		}

		_, _ = m.Update(answer)
		m.likedIDs = map[string]bool{"b": true}
		openOwnPlaylist(m)
		user := m.client.UserID()
		for _, cmd := range []tea.Cmd{keyCmd(m, 'f'), func() tea.Cmd { keyCmd(m, 'X'); return keyCmd(m, 'y') }()} {
			if cmd == nil {
				t.Fatalf("refused %v: editing does not work again", refused)
			}
			_ = cmd()
		}
		if want := []string{user + " favorite_song.add", user + " playlist.deleteSongs"}; !slices.Equal(*writes, want) {
			t.Fatalf("refused %v, afterwards: %v, want %v", refused, *writes, want)
		}
	}
}

// A file someone asked for never gets the likes of the listener who comes next.
func TestTUIExportStaysWithWhoAskedForIt(t *testing.T) {
	m, _, _ := writesModel(t)
	dir := t.TempDir()
	cmds := []tea.Cmd{m.libraryExportCmd(filepath.Join(dir, "likes.csv"), "csv", 1), m.libraryBackupCmd(filepath.Join(dir, "library.json"), 1)}
	_ = m.switchProfileCmd(junior)()
	for _, cmd := range cmds {
		if msg := cmd().(libResultMsg); msg.err == nil || impex.CodeOf(msg.err) != "profile" {
			t.Errorf("export after a switch: %v", msg.err)
		}
	}
	if files, _ := filepath.Glob(filepath.Join(dir, "*")); len(files) != 0 {
		t.Errorf("written: %v", files)
	}
}

// "Retry saving profile" stores the listener on screen. Asked for before a switch, a
// login or a logout and run after it, it leaves the choice made there alone.
func TestTUIProfileRetryStaysWithWhoAskedForIt(t *testing.T) {
	parent := deezer.Profile{UserID: "100", Name: "Parent"}
	for _, c := range []struct {
		name   string
		change func(m *Model, refuse *bool) tea.Msg
		want   string // the profile the next launch opens
	}{
		{"nothing happened", func(*Model, *bool) tea.Msg { return nil }, "100"},
		{"a switch", func(m *Model, _ *bool) tea.Msg { return m.switchProfileCmd(junior)() }, junior.UserID},
		{"a refused switch", func(m *Model, refuse *bool) tea.Msg { *refuse = true; return m.switchProfileCmd(junior)() }, "100"},
	} {
		m, _, refuse := writesModel(t)
		m.unsavedProfile = &parent
		retry := m.retrySaveProfileCmd(parent)
		if retry == nil || !m.loading {
			t.Fatalf("%s: no retry", c.name)
		}
		answer := c.change(m, refuse)
		late := retry()
		if got := config.LoadProfileID(); got != c.want {
			t.Errorf("%s: the next launch opens %q, want %q", c.name, got, c.want)
		}
		if answer != nil {
			_, _ = m.Update(answer)
		}
		_, _ = m.Update(late)
		if m.loading && answer == nil {
			t.Errorf("%s: still loading", c.name)
		}
	}

	m, _, refuse := writesModel(t)
	m.unsavedProfile = &parent
	cmd := m.switchProfileCmd(junior)
	if m.retrySaveProfileCmd(parent) != nil {
		t.Error("a retry was accepted while a switch is asked for")
	}
	answer := cmd()
	m.filterJobs.switching = false // the engine alone knows
	if m.retrySaveProfileCmd(parent) != nil {
		t.Error("a retry was accepted for the listener who has left")
	}
	m.filterJobs.switching = true
	_, _ = m.Update(answer)
	if m.retrySaveProfileCmd(parent) != nil {
		t.Error("the last listener is still offered")
	}
	*refuse = true
	_, _ = m.Update(m.switchProfileCmd(deezer.Profile{UserID: "1002"})())
	if err := config.SaveProfileID("stale"); err != nil {
		t.Fatal(err)
	}
	if retry := m.retrySaveProfileCmd(junior); retry == nil {
		t.Error("no retry after a refused switch")
	} else if retry(); config.LoadProfileID() != junior.UserID {
		t.Errorf("after a refused switch the next launch opens %q", config.LoadProfileID())
	}
}
