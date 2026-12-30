package ui

import (
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
)

func exportFixture(t *testing.T) *Model {
	t.Helper()
	m := interactionModel(screenList)
	m.client = deezer.New("dummy")
	m.client.SetTransport(uiRTFunc(func(r *http.Request) (*http.Response, error) {
		return fakeJSONResp(`{"error":{},"results":{"checkForm":"test","USER":{"USER_ID":"42","OPTIONS":{"license_token":"test","web_hq":true}}}}`, "sid=fake; Path=/"), nil
	}))
	if err := m.client.Login(); err != nil || !m.client.Account().Premium {
		t.Fatal(err, m.client.Account())
	}
	m.client.SetTransport(uiRTFunc(func(*http.Request) (*http.Response, error) { return nil, io.ErrUnexpectedEOF }))
	m.list.SetItems([]list.Item{
		row{kind: rowTrack, track: deezer.Track{ID: "10", Name: "Song"}},
		row{kind: rowAlbum, album: deezer.Album{ID: "11", Name: "Record"}},
		row{kind: rowPlaylist, playlist: deezer.Playlist{ID: "12", Name: "Mix"}},
	})
	t.Cleanup(func() { m.client.Downloads().Close() })
	return m
}

func exportPress(m *Model, k tea.KeyType) { m.handleKey(tea.KeyMsg{Type: k}) }

func TestTerminalExportOptionsAndFailedJob(t *testing.T) {
	m := exportFixture(t)
	for n, kind := range []string{"track", "album", "playlist"} {
		m.list.Select(n)
		keyRunes(m, 'D')
		if m.screen != screenDownloads || m.exports.kind != kind {
			t.Fatal(m.status, n)
		}
		exportPress(m, tea.KeyEsc)
		if m.screen != screenList || m.list.Index() != n {
			t.Fatal("lost selection")
		}
	}
	m.list.Select(1)
	keyRunes(m, 'D')
	p := m.exports
	p.dir = t.TempDir()
	quality := m.client.Quality()
	if !p.options().SkipExisting || p.options().FetchMetadata || p.options().IncludeLyrics {
		t.Fatal("default overwrite or lookup")
	}
	for i := 1; i <= 5; i++ {
		m.list.Select(i)
		exportPress(m, tea.KeyEnter)
	}
	opts := p.options()
	if opts.SkipExisting || !opts.FetchMetadata || !opts.IncludeLyrics || opts.Pattern == "" || *opts.Quality == quality || m.client.Quality() != quality {
		t.Fatal(opts)
	}
	if jobs, _ := p.queue.Snapshot(); len(jobs) != 0 {
		t.Fatal("settings started a download")
	}
	m.list.Select(0)
	exportPress(m, tea.KeyEnter)
	exportPress(m, tea.KeyEnter)
	waitFailed := func() {
		t.Helper()
		timer := time.NewTimer(4 * time.Second)
		defer timer.Stop()
		for {
			jobs, changed := p.queue.Snapshot()
			if len(jobs) != 1 || jobs[0].ID != p.job || jobs[0].SourceID != "11" || jobs[0].Quality != *opts.Quality {
				t.Fatal(jobs, m.status)
			}
			if jobs[0].State == "failed" {
				m.refreshExports()
				if p.state != "failed" {
					t.Fatal(p.state)
				}
				return
			}
			select {
			case <-changed:
			case <-timer.C:
				t.Fatal(jobs)
			}
		}
	}
	waitFailed()
	keyRunes(m, 'r')
	waitFailed()
	exportPress(m, tea.KeyEsc)
	exportPress(m, tea.KeyEsc)
	m.openExports(false)
	exportPress(m, tea.KeyEnter)
	keyRunes(m, 'x')
	if jobs, _ := p.queue.Snapshot(); len(jobs) != 0 {
		t.Fatal(jobs)
	}
}

func TestTerminalExportCancelAndStaleDraft(t *testing.T) {
	m := exportFixture(t)
	started, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	m.client.SetTransport(uiRTFunc(func(*http.Request) (*http.Response, error) {
		close(started)
		<-release
		return fakeJSONResp(`{"data":[]}`), nil
	}))
	m.list.Select(1)
	keyRunes(m, 'D')
	m.exports.dir = t.TempDir()
	exportPress(m, tea.KeyEnter)
	select {
	case <-started:
	case <-time.After(4 * time.Second):
		t.Fatal("missing listing")
	}
	keyRunes(m, 'c')
	if m.exports.queue.Cancel(m.exports.job) {
		t.Fatal("cancel did not reach active job")
	}
	exportPress(m, tea.KeyEsc)
	exportPress(m, tea.KeyEsc)
	keyRunes(m, 'D')
	m.client.Downloads().Close()
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd != nil || m.loading {
		t.Fatal("retired key activated the home menu")
	}
	if m.exports != nil || m.screen != screenMenu {
		t.Fatal("old listener still visible")
	}
	if jobs, _ := m.client.Downloads().Snapshot(); len(jobs) != 0 {
		t.Fatal(jobs)
	}
}

func TestTerminalDownloadProgress(t *testing.T) {
	r := deezer.DownloadRow{Bytes: 10, Total: 40, State: "running"}
	if exportProgress(r) != "25% · 10 B / 40 B" {
		t.Fatal(exportProgress(r))
	}
	r.Total = 0
	if exportProgress(r) != fmtBytes(10) {
		t.Fatal(exportProgress(r))
	}
	if exportText("a\x1b\nb") != "a  b" {
		t.Fatal("unsafe title")
	}
}
