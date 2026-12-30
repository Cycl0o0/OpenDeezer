package ui

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/i18n"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// Dialog cancellation and account revocation have different lifetimes.
// A submitted write may outlive Esc, but a listener transition revokes even
// work inside the engine waiting to acquire the login lock.
type filterRequests struct {
	serial    sync.Mutex
	session   context.Context
	revoke    context.CancelFunc
	switching bool
}

type contentFilterPanel struct {
	source                 deezer.AIContentFilter
	enabled, known, asking bool
	busy, writing          bool
	notice                 string
	cancel                 context.CancelFunc
}

type contentFilterMsg struct {
	panel *contentFilterPanel
	value bool
	err   error
}

func (m *Model) openContentFilter() tea.Cmd {
	if m.screen != screenMenu || m.contentFilter != nil || m.filterJobs.switching || m.offline || m.loading || m.client == nil || !m.client.LibraryReader().Current() {
		return nil
	}
	return m.requestFilter(m.client.AIContentFilter(), false, false)
}

func (m *Model) filterCurrent() bool {
	return m.contentFilter != nil && m.screen == screenMenu && !m.offline && !m.filterJobs.switching &&
		m.client != nil && m.contentFilter.source == m.client.AIContentFilter()
}

func (m *Model) resetFilter(switching bool) {
	m.closeFilter()
	jobs := &m.filterJobs
	if jobs.revoke != nil {
		jobs.revoke()
		jobs.session, jobs.revoke = nil, nil
	}
	jobs.switching = switching
}

func (m *Model) closeFilter() {
	if p := m.contentFilter; p != nil {
		p.cancel()
		m.contentFilter = nil
	}
}

// Each request owns a fresh panel. A late reply cannot confirm a later edit
// after dismissal, refresh or a failed switch back to the same Family member.
func (m *Model) requestFilter(source deezer.AIContentFilter, write, target bool) tea.Cmd {
	jobs := &m.filterJobs
	if jobs.session == nil {
		jobs.session, jobs.revoke = context.WithCancel(context.Background())
	}
	ctx, cancel := context.WithCancel(jobs.session)
	p := &contentFilterPanel{source: source, busy: true, writing: write, cancel: cancel}
	m.contentFilter = p
	parent := ctx
	if write {
		parent = jobs.session
	}
	gate := &jobs.serial
	return func() tea.Msg {
		// Reopening must wait for a submitted mutation. Dismissal cancels a
		// command still in line, while a write already admitted gets one reply.
		gate.Lock()
		defer gate.Unlock()
		if ctx.Err() != nil {
			return contentFilterMsg{panel: p, err: ctx.Err()}
		}
		call, stop := context.WithTimeout(parent, 20*time.Second)
		defer stop()
		var value bool
		var err error
		if write {
			value, err = source.Set(call, target)
		} else {
			value, err = source.Read(call)
		}
		return contentFilterMsg{panel: p, value: value, err: err}
	}
}

func (m *Model) finishContentFilter(msg contentFilterMsg) {
	p := m.contentFilter
	if p == nil || p != msg.panel || !p.busy {
		return
	}
	if !m.filterCurrent() {
		m.closeFilter()
		return
	}
	p.cancel()
	p.busy = false
	switch {
	case msg.err != nil && !p.writing:
		p.notice = i18n.T("Couldn’t load the filter setting.")
	case errors.Is(msg.err, deezer.ErrAIContentRejected):
		p.notice = i18n.T("Deezer rejected this change. Refresh to check the setting.")
	case msg.err != nil:
		p.notice = i18n.T("The change may have gone through. Refresh to check the setting.")
	default:
		p.known = true
		if p.writing && msg.value != p.enabled {
			p.notice = i18n.T("Deezer returned a different setting.")
		}
		p.enabled = msg.value
	}
}

func (m *Model) contentFilterKey(key string) tea.Cmd {
	if !m.filterCurrent() {
		m.closeFilter()
		return nil
	}
	p := m.contentFilter
	if p.asking {
		switch key {
		case "n", "N", "esc", "backspace":
			p.asking = false
		case "y", "Y":
			body := m.contentFilterBody()
			if lipgloss.Width(body) <= m.width && lipgloss.Height(body) <= availableBodyHeight(m.height, m.footer()) {
				return m.requestFilter(p.source, true, !p.enabled)
			}
		}
		return nil
	}
	switch key {
	case "esc", "backspace":
		m.closeFilter()
	case "r":
		if !p.busy {
			return m.requestFilter(p.source, false, false)
		}
	case "enter":
		p.asking = p.known
	}
	return nil
}

func (m *Model) contentFilterHint() string {
	p := m.contentFilter
	if p.asking {
		return "y / n"
	}
	if p.busy {
		return i18n.T("esc back")
	}
	if p.known {
		return i18n.T("enter change · r refresh · esc back")
	}
	return i18n.T("r refresh · esc back")
}

func (m *Model) contentFilterBody() string {
	p := m.contentFilter
	title := i18n.T("Filter AI-generated content")
	if p.known {
		value := i18n.T("off")
		if p.enabled {
			value = i18n.T("on")
		}
		title += " · " + value
	}
	lines := []string{accent.Render(title), i18n.T("This filter applies to your Deezer account."), ""}
	switch {
	case p.asking:
		question := i18n.T("Turn on the filter for AI-generated content?")
		if p.enabled {
			question = i18n.T("Turn off the filter for AI-generated content?")
		}
		lines = append(lines, question+"  y / n")
	case p.busy && p.writing:
		lines = append(lines, i18n.T("Saving…"))
	case p.busy:
		lines = append(lines, i18n.T("Loading filter setting…"))
	case p.notice != "":
		lines = append(lines, p.notice)
	}
	return lipgloss.NewStyle().Width(max(1, m.width)).Render(strings.Join(lines, "\n"))
}

func (m *Model) contentFilterView(rows int) string {
	if !m.filterCurrent() {
		return ""
	}
	return lipgloss.NewStyle().MaxHeight(max(1, rows)).MaxWidth(max(1, m.width)).Render(m.contentFilterBody())
}
