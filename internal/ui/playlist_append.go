package ui

import (
	"errors"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/i18n"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// Keep the request pointer through preparation, confirmation and submission.
// A result from an earlier picker cannot authorize a different selection.
type playlistAddition struct {
	editor deezer.PlaylistEditor
	target deezer.Playlist
	plan   *deezer.PlaylistAddition
	saving bool
}

type playlistAdditionMsg struct {
	request *playlistAddition
	plan    *deezer.PlaylistAddition
	err     error
}

func (m *Model) activeEditor(editor deezer.PlaylistEditor) bool {
	if m.client == nil || m.filterJobs.switching || m.client.PlaylistEditor() != editor {
		return false
	}
	root, profile := editor.Identity()
	return root != "" && profile != "" && profile != "0" && profile == m.acct.UserID
}

func (m *Model) currentAddition() bool {
	return m.addition != nil && m.screen == screenList && m.activeEditor(m.addition.editor)
}

func (m *Model) startAddition(p deezer.Playlist) tea.Cmd {
	if m.addition != nil || !m.activeEditor(m.pickEditor) || !p.EditableBy(m.acct.UserID) {
		return nil
	}
	a := &playlistAddition{editor: m.pickEditor, target: p}
	ids := m.pickIDs
	m.addition = a
	m.status = ""
	return func() tea.Msg {
		plan, err := a.editor.PrepareAppend(p.ID, ids)
		return playlistAdditionMsg{request: a, plan: plan, err: err}
	}
}

func (m *Model) finishAddition(msg playlistAdditionMsg) tea.Cmd {
	if m.addition != msg.request || !m.currentAddition() {
		return nil
	}
	if msg.plan != nil && msg.err == nil {
		if m.addition.plan != nil {
			return nil
		}
		m.addition.plan = msg.plan
		if msg.plan.Duplicates() == 0 {
			return m.addition.submit(false)
		}
		return nil
	}
	m.addition = nil
	switch {
	case errors.Is(msg.err, deezer.ErrPlaylistReadOnly):
		m.status = i18n.T("You cannot add tracks to this playlist.")
	case errors.Is(msg.err, deezer.ErrPlaylistChanged):
		m.status = i18n.T("Playlist changed. Check its tracks before trying again.")
	case msg.err != nil:
		m.status = i18n.T("Check the playlist before trying again.")
	default:
		m.status = i18n.Tf("Added to %s", msg.request.target.Name)
	}
	return nil
}

func (m *Model) additionKey(key tea.KeyMsg) tea.Cmd {
	a := m.addition
	if !m.currentAddition() || a.saving {
		return nil
	}
	switch key.String() {
	case "n", "N", "esc":
		m.addition = nil
		m.status = ""
	case "y", "Y":
		if a.plan == nil || !m.duplicateWarningFits() {
			return nil
		}
		return a.submit(true)
	}
	return nil
}

func (a *playlistAddition) submit(confirmed bool) tea.Cmd {
	a.saving = true
	plan := a.plan
	return func() tea.Msg {
		return playlistAdditionMsg{request: a, err: plan.Apply(confirmed)}
	}
}

func (m *Model) duplicateQuestion() string {
	return lipgloss.NewStyle().Width(max(1, m.width)).Render(i18n.Tf("Repeated tracks: %d. Add all tracks anyway? (y/n)", m.addition.plan.Duplicates()))
}

func (m *Model) duplicateWarningFits() bool {
	return lipgloss.Height(m.duplicateQuestion())+1 <= m.height
}

func (m *Model) additionView() string {
	a := m.addition
	line := i18n.T("Loading…")
	if a.saving {
		line = i18n.T("Saving…")
	} else if a.plan != nil {
		line = m.duplicateQuestion()
	}
	width := max(1, m.width)
	if a.plan != nil && !a.saving && lipgloss.Height(line)+1 > m.height {
		return dim.MaxWidth(width).MaxHeight(max(1, m.height)).Render(i18n.T("esc cancel"))
	}
	return lipgloss.NewStyle().MaxWidth(width).MaxHeight(max(1, m.height)).Render(line + "\n" + a.target.Name)
}
