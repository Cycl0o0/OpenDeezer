package ui

import (
	"context"
	"fmt"
	"strings"
	"unicode"

	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/i18n"
)

// Keep the source list intact while the listener chooses export settings.
// The engine owns the transfers, so leaving this panel never cancels a job.
type exportPanel struct {
	queue                              *deezer.DownloadQueue
	previous                           screen
	browse                             list.Model
	kind, id, name, dir                string
	quality                            int
	folders, metadata, lyrics, replace bool
	job                                uint64
	state                              string
	changed                            <-chan struct{}
}

func (m *Model) exportsCurrent() bool {
	return m.exports != nil && m.client != nil && m.exports.queue == m.client.Downloads() && !m.filterJobs.switching
}

func (m *Model) closeExports() {
	if m.exports == nil {
		return
	}
	if m.screen == screenDownloads {
		if m.exportsCurrent() {
			m.screen, m.list = m.exports.previous, m.exports.browse
			m.list.SetSize(max(1, m.width), max(1, m.height))
		} else {
			m.list = newBrowseList()
			m.list.SetSize(max(1, m.width), max(1, m.height))
			m.applyTheme(themeIndex)
			m.returnToMenu()
		}
		m.status = ""
	}
	m.exports = nil
}

func (m *Model) openExports(draft bool) {
	if m.screen != screenList && m.screen != screenMenu && m.screen != screenNowPlaying {
		return
	}
	if m.client == nil || m.offline || m.loading || m.filterJobs.switching || m.exports != nil {
		return
	}
	p := &exportPanel{queue: m.client.Downloads(), previous: m.screen, browse: m.list}
	if draft {
		it, _ := m.list.SelectedItem().(row)
		switch {
		case m.screen == screenList && it.kind == rowAlbum:
			p.kind, p.id, p.name = "album", it.album.ID, it.album.Name
		case m.screen == screenList && it.kind == rowPlaylist:
			p.kind, p.id, p.name = "playlist", it.playlist.ID, it.playlist.Name
		case m.screen == screenList && (it.kind == rowTrack || it.kind == rowCached):
			p.kind, p.id, p.name = "track", it.track.ID, it.track.Name
		default:
			if m.screen == screenList || m.q == nil || m.episodeMode {
				return
			}
			tr, ok := m.q.Current()
			if !ok {
				return
			}
			p.kind, p.id, p.name = "track", tr.ID, tr.Name
		}
		if p.id == "" {
			return
		}
		if !m.client.Account().Premium {
			m.status = i18n.T("Downloads need a paid Deezer plan")
			return
		}
		p.dir = config.LoadDownloadDir()
		p.quality = m.client.Quality()
	}
	m.exports = p
	m.screen = screenDownloads
	m.list = newBrowseList()
	m.list.SetSize(max(1, m.width), max(1, m.height))
	m.list.SetFilteringEnabled(false)
	m.list.SetShowHelp(false)
	m.list.SetShowStatusBar(false)
	m.applyTheme(themeIndex)
	m.status = ""
	m.drawExports()
}

var exportFormats = []string{"MP3 128", "MP3 320", "FLAC"}

func (p *exportPanel) options() deezer.DownloadOptions {
	opts := deezer.DownloadOptions{Quality: &p.quality, FetchMetadata: p.metadata, IncludeLyrics: p.lyrics, SkipExisting: !p.replace}
	if p.folders {
		opts.Pattern = "{artist}/{album}/{number} {title}"
	}
	return opts
}

func exportText(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

func (p *exportPanel) settings() []list.Item {
	toggle := func(on bool) string {
		if on {
			return i18n.T("Yes")
		}
		return i18n.T("No")
	}
	pattern := "{title}"
	if p.folders {
		pattern = p.options().Pattern
	}
	return []list.Item{
		row{kind: rowInfo, title: i18n.T("Add to downloads"), desc: exportText(p.dir)},
		row{kind: rowInfo, title: i18n.T("Download quality"), desc: exportFormats[p.quality]},
		row{kind: rowInfo, title: i18n.T("File name"), desc: pattern},
		row{kind: rowInfo, title: i18n.T("Fetch extra tags"), desc: toggle(p.metadata)},
		row{kind: rowInfo, title: i18n.T("Embed lyrics"), desc: toggle(p.lyrics)},
		row{kind: rowInfo, title: i18n.T("Replace existing files"), desc: toggle(p.replace)},
	}
}

func exportState(state string) string {
	switch state {
	case "queued":
		return i18n.T("Waiting")
	case "running":
		return i18n.T("Downloading…")
	case "failed":
		return i18n.T("Failed")
	case "completed":
		return i18n.T("Download finished")
	case "canceled":
		return i18n.T("Download cancelled")
	}
	return i18n.T("Unknown")
}

func exportSummary(j deezer.DownloadJob) string {
	done, failed := 0, 0
	for _, r := range j.Rows {
		switch r.State {
		case "completed":
			done++
		case "failed":
			failed++
		}
	}
	s := exportState(j.State)
	if len(j.Rows) > 0 {
		s += fmt.Sprintf(" · %d/%d", done, len(j.Rows))
	}
	if failed > 0 {
		s += " · " + i18n.Tf("Failed: %d", failed)
	}
	return s
}

func exportProgress(r deezer.DownloadRow) string {
	switch {
	case r.State == "completed":
		return exportText(r.Path)
	case r.State == "failed" && deezer.IsPremiumRequired(r.Err):
		return i18n.T("Downloads need a paid Deezer plan")
	case r.State == "failed" && deezer.IsPreviewOnly(r.Err):
		return i18n.T("Preview only")
	case r.State != "running" || r.Bytes == 0:
		return exportState(r.State)
	case r.Total <= 0:
		return fmtBytes(r.Bytes)
	default:
		return fmt.Sprintf("%.0f%% · %s / %s", 100*float64(r.Bytes)/float64(r.Total), fmtBytes(r.Bytes), fmtBytes(r.Total))
	}
}

func (m *Model) refreshExports() {
	p := m.exports
	if p == nil || p.kind != "" || p.changed == nil {
		return
	}
	select {
	case <-p.changed:
		m.drawExports()
	default:
	}
}

func (m *Model) drawExports() {
	p := m.exports
	if p.kind != "" {
		m.list.Title = i18n.T("Downloads") + " · " + exportText(p.name)
		m.list.SetItems(p.settings())
		return
	}
	idx := m.list.Index()
	jobs, changed := p.queue.Snapshot()
	p.changed = changed
	if changed == nil {
		m.closeExports()
		return
	}
	var items []list.Item
	m.list.Title = i18n.T("Downloads")
	p.state = ""
	for _, j := range jobs {
		kind := i18n.T("Track")
		switch j.Kind {
		case "album":
			kind = i18n.T("Album")
		case "playlist":
			kind = i18n.T("Playlist")
		}
		name := kind + " " + j.SourceID
		if j.Kind == "track" && len(j.Rows) > 0 {
			name = exportText(j.Rows[0].Title)
		}
		if p.job == 0 {
			items = append(items, row{kind: rowInfo, exportID: j.ID, title: name, desc: exportSummary(j) + " · " + exportFormats[j.Quality]})
		} else if j.ID == p.job {
			p.state = j.State
			m.list.Title = exportSummary(j) + " · " + name + " · " + exportFormats[j.Quality]
			for i, r := range j.Rows {
				items = append(items, row{kind: rowInfo, title: fmt.Sprintf("%d. %s", i+1, exportText(r.Title)), desc: exportProgress(r)})
			}
			if len(items) == 0 {
				items = append(items, row{kind: rowInfo, title: exportState(j.State), desc: exportText(j.Directory)})
			}
		}
	}
	if len(items) == 0 {
		items = append(items, row{kind: rowInfo, title: i18n.T("D on a track, album or playlist")})
	}
	m.list.SetItems(items)
	m.list.Select(min(max(0, idx), len(items)-1))
}

func (m *Model) exportKey(msg tea.KeyMsg) tea.Cmd {
	if !m.exportsCurrent() {
		m.closeExports()
		return nil
	}
	p := m.exports
	m.status = ""
	switch msg.String() {
	case "esc", "backspace":
		if p.job == 0 {
			m.closeExports()
			return nil
		}
		id := p.job
		p.job = 0
		m.drawExports()
		for i, it := range m.list.Items() {
			if r, ok := it.(row); ok && r.exportID == id {
				m.list.Select(i)
				break
			}
		}
		return nil
	case "enter":
		if p.kind != "" {
			switch m.list.Index() {
			case 0:
				id, err := p.queue.Enqueue(context.Background(), p.kind, p.id, p.dir, p.options())
				if err != nil {
					m.status = i18n.T("Could not queue download. Check options or clear finished jobs.")
					return nil
				}
				p.kind, p.job = "", id
				m.list.ResetSelected()
			case 1:
				p.quality = (p.quality + 1) % len(exportFormats)
			case 2:
				p.folders = !p.folders
			case 3:
				p.metadata = !p.metadata
			case 4:
				p.lyrics = !p.lyrics
			case 5:
				p.replace = !p.replace
			}
		} else if p.job == 0 {
			it, ok := m.list.SelectedItem().(row)
			if !ok || it.exportID == 0 {
				return nil
			}
			p.job = it.exportID
			m.list.ResetSelected()
		}
	case "c":
		if p.state == "running" || p.state == "queued" {
			p.queue.Cancel(p.job)
		}
	case "r":
		if p.state == "failed" || p.state == "canceled" {
			if p.queue.Retry(context.Background(), p.job) != nil {
				m.status = i18n.T("Could not retry download.")
			}
		}
	case "x":
		if p.job != 0 && p.state != "" && p.state != "running" && p.state != "queued" && p.queue.Remove(p.job) {
			p.job = 0
			m.list.ResetSelected()
		}
	default:
		var cmd tea.Cmd
		m.list, cmd = m.list.Update(msg)
		return cmd
	}
	m.drawExports()
	return nil
}

func (m *Model) exportHelp() string {
	p := m.exports
	if p == nil {
		return ""
	}
	if p.kind != "" {
		return i18n.T("enter select · esc cancel")
	}
	if p.job == 0 {
		return i18n.T("enter open · esc back")
	}
	switch p.state {
	case "queued", "running":
		return i18n.T("c cancel · esc back")
	case "failed", "canceled":
		return i18n.T("r retry · x dismiss · esc back")
	default:
		return i18n.T("x dismiss · esc back")
	}
}
