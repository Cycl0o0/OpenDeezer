package ui

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/audio"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/podcasts"
	tea "github.com/charmbracelet/bubbletea"
)

func TestMyPodcastsAndEpisodeResume(t *testing.T) {
	config.SetBaseDir(t.TempDir())
	t.Cleanup(func() { config.SetBaseDir("") })
	m := interactionModel(screenList)
	m.client = loggedInFakeClient(t, "140", nil)
	owner := podcasts.For(m.client)
	p := deezer.Podcast{ID: "88", Name: "Science"}
	m.Update(podcastsMsg{owner: owner, podcasts: []deezer.Podcast{p}})
	m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'F'}})
	lib, err := owner.Read()
	if err != nil || !lib.Follows(p.ID) {
		t.Fatal(lib, err)
	}
	m.Update(m.myPodcasts()())
	if len(m.list.Items()) != 3 || m.list.Items()[2].(row).podcast.ID != p.ID {
		t.Fatal("missing followed show")
	}
	m.client.SetTransport(uiRTFunc(func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.URL.Path, "/podcast/88/episodes") {
			return fakeJSONResp(`{"data":[{"id":91,"title":"New","duration":3600,"release_date":"2026-05-01"},{"id":90,"title":"Earlier","duration":3600,"release_date":"2026-04-01"}]}`), nil
		}
		if req.URL.Query().Get("method") == "episode.getData" {
			return fakeJSONResp(`{"error":[],"results":{"EPISODE_DIRECT_STREAM_URL":"https://example.invalid/91.mp3"}}`), nil
		}
		t.Errorf("unexpected provider request %s", req.URL.Path)
		return fakeJSONResp(`{}`), nil
	}))
	m.episodeMode = true
	m.histStartSession(deezer.Track{ID: "91", DurationMS: 3600000})
	m.histPosMS = 75000
	m.historyFlushNow()
	m.Update(m.podcastFeed()())
	if len(m.browse) != 2 || m.browse[0].ID != "91" || m.browse[0].AlbumName != "Science" || !strings.Contains(m.list.Items()[0].(row).desc, "1:15") {
		t.Fatal("missing episode or resume label", m.list.Items())
	}
	_, play := m.activate()
	if play == nil {
		t.Fatal("missing playback command")
	}
	reply, _ := play().(listenerMsg)
	ready, ok := reply.msg.(streamReadyMsg)
	if !ok || ready.seekMS != 75000 {
		t.Fatalf("resume offset %d", ready.seekMS)
	}
	m.histStartSession(ready.track)
	m.histMarkFull()
	if !strings.Contains(m.list.Items()[0].(row).desc, "✓") {
		t.Fatal("completion did not refresh the visible episode")
	}
	m.historyFlushNow()
	lib, err = owner.Read()
	if err != nil || !lib.Episodes["91"].Played {
		t.Fatal("natural end lost", lib, err)
	}
	m.Update(m.podcastFeed()())
	if m.browse[0].ID != "90" {
		t.Fatal("played still first")
	}
	m.list.Select(1)
	m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'P'}})
	lib, err = owner.Read()
	if err != nil || lib.Episodes["91"].Played {
		t.Fatal("manual reset failed")
	}
}

func TestPodcastProfileHandoff(t *testing.T) {
	config.SetBaseDir(t.TempDir())
	t.Cleanup(func() { config.SetBaseDir("") })
	m := interactionModel(screenList)
	m.client = loggedInFakeClient(t, "141", nil)
	original := podcasts.For(m.client)
	if err := original.Follow(podcasts.Show{ID: "88", Name: "Private"}, true); err != nil {
		t.Fatal(err)
	}
	m.episodeMode = true
	m.histStartSession(deezer.Track{ID: "55", DurationMS: 999999})
	m.histPosMS = 22000
	m.Update(m.myPodcasts()())
	late := m.myPodcasts()()
	m.client = loggedInFakeClient(t, "142", nil)
	m.historyFlushNow()
	m.podcastKey(m.list.Items()[2].(row))
	m.screen = screenMenu
	m.Update(late)
	if m.screen != screenMenu {
		t.Fatal("stale list opened on replacement profile")
	}
	lib, err := podcasts.For(m.client).Read()
	if err != nil || len(lib.Shows) != 0 || len(lib.Episodes) != 0 {
		t.Fatal("listener state leaked", lib, err)
	}
	lib, err = original.Read()
	if err != nil || !lib.Follows("88") || lib.Episodes["55"].PositionMS != 22000 {
		t.Fatal("wrong owner on final flush", lib, err)
	}
}

func TestInterruptedEpisodeKeepsResumePoint(t *testing.T) {
	config.SetBaseDir(t.TempDir())
	t.Cleanup(func() { config.SetBaseDir("") })
	m := interactionModel(screenList)
	m.client = loggedInFakeClient(t, "149", nil)
	m.player = &audio.Player{}
	m.episodeMode = true
	m.histStartSession(deezer.Track{ID: "81", DurationMS: 540000})
	m.histPosMS = 75000
	m.histMarkFull()
	m.historyFlushNow()
	lib, err := podcasts.For(m.client).Read()
	if err != nil || lib.Episodes["81"].Played || lib.Episodes["81"].PositionMS != 75000 {
		t.Fatal("unexpected end replaced resume point", err, lib)
	}
}
