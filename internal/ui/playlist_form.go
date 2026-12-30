package ui

import (
	"errors"
	"strings"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/i18n"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type playlistField int

const (
	playlistTitle playlistField = iota
	playlistDescription
	playlistVisibility
)

type playlistForm struct {
	editor                         deezer.PlaylistEditor
	back                           screen
	id                             string
	seed                           []string
	confirmRepeats                 bool
	repeats                        int
	before                         deezer.PlaylistDetails
	loadedTitle, loadedDescription string
	title                          textinput.Model
	description                    textarea.Model
	visibility                     deezer.PlaylistVisibility
	field                          playlistField
	reading, saving, conflict      bool
	notice                         string
}

// A later draft for the same playlist gets a distinct pointer, so a delayed
// reply cannot replace it. Commands capture the values they submit.
type playlistFormMsg struct {
	form              *playlistForm
	details           deezer.PlaylistDetails
	err               error
	write, seedFailed bool
}

func (m *Model) openPlaylistForm(p deezer.Playlist, seed []string, back screen) tea.Cmd {
	if m.client == nil || m.form != nil {
		return nil
	}
	editor := m.client.PlaylistEditor()
	if !m.activeEditor(editor) || (p.ID != "" && p.OwnerID != m.acct.UserID) {
		return nil
	}
	f := &playlistForm{
		editor: editor, id: p.ID, seed: seed, back: back,
		visibility: deezer.PlaylistPrivate,
		title:      textinput.New(), description: textarea.New(),
	}
	if len(seed) > 0 {
		var err error
		f.repeats, err = deezer.InspectTracks(seed)
		if err != nil {
			m.status = i18n.T("This selection cannot be saved as a playlist.")
			return nil
		}
	}
	f.title.Prompt = ""
	f.title.Placeholder = i18n.T("New playlist")
	f.title.SetValue(p.Name)
	f.description.ShowLineNumbers = false
	f.description.Prompt = ""
	f.description.MaxHeight = 0
	f.description.EndOfBufferCharacter = ' '
	f.resize(m.width, m.height)
	m.screen, m.form, m.status = screenPlaylistPrompt, f, ""
	if p.ID != "" {
		return f.load()
	}
	return f.title.Focus()
}

func (f *playlistForm) resize(width, height int) {
	f.title.Width = max(1, min(72, width-5))
	f.title.SetCursor(f.title.Position())
	f.description.SetWidth(max(3, min(72, width-4)))
	f.description.SetHeight(max(1, min(6, height-10)))
}

func (f *playlistForm) load() tea.Cmd {
	f.reading = true
	f.title.Blur()
	f.description.Blur()
	f.notice = i18n.T("Loading…")
	editor, id := f.editor, f.id
	return func() tea.Msg {
		details, err := editor.Details(id)
		return playlistFormMsg{form: f, details: details, err: err}
	}
}

func (f *playlistForm) focus(field playlistField) tea.Cmd {
	f.field = field
	f.title.Blur()
	f.description.Blur()
	switch field {
	case playlistTitle:
		return f.title.Focus()
	case playlistDescription:
		return f.description.Focus()
	}
	return nil
}

func (f *playlistForm) input(msg tea.Msg) tea.Cmd {
	if f == nil || f.reading || f.saving {
		return nil
	}
	if f.conflict {
		if _, key := msg.(tea.KeyMsg); !key {
			return nil
		}
	}
	var cmd tea.Cmd
	switch f.field {
	case playlistTitle:
		f.title, cmd = f.title.Update(msg)
	case playlistDescription:
		f.description, cmd = f.description.Update(msg)
	}
	return cmd
}

func (m *Model) currentPlaylistForm() bool {
	return m.form != nil && m.activeEditor(m.form.editor)
}

func (m *Model) leavePlaylistForm(status string) {
	m.screen, m.status = m.form.back, status
	m.form = nil
}

func (m *Model) playlistKey(key tea.KeyMsg) tea.Cmd {
	f := m.form
	if f == nil || f.saving {
		return nil
	}
	if f.confirmRepeats {
		switch key.String() {
		case "y", "Y":
			if m.repeatWarningFits() {
				return m.savePlaylistForm()
			}
		case "n", "N", "esc":
			f.confirmRepeats = false
			f.notice = ""
		}
		return nil
	}
	switch key.String() {
	case "esc":
		m.leavePlaylistForm("")
		return nil
	case "ctrl+r":
		if f.conflict && !f.reading {
			return f.load()
		}
	}
	if f.reading {
		return nil
	}
	if f.conflict {
		// Keep the draft navigable without overwriting local or remote edits.
		switch key.String() {
		case "tab", "shift+tab", "left", "right", "up", "down", "pgup", "pgdown", "home", "end":
		default:
			return nil
		}
	}
	switch key.String() {
	case "tab":
		return f.focus((f.field + 1) % 3)
	case "shift+tab":
		return f.focus((f.field + 2) % 3)
	case "left", "right", " ":
		if f.field == playlistVisibility && !f.conflict {
			modes := [...]deezer.PlaylistVisibility{deezer.PlaylistPrivate, deezer.PlaylistPublic, deezer.PlaylistCollaborative}
			direction := 1
			if key.String() == "left" {
				direction = -1
			}
			for i, mode := range modes {
				if mode == f.visibility {
					f.visibility = modes[(i+direction+len(modes))%len(modes)]
					break
				}
			}
			return nil
		}
	case "enter":
		if f.field == playlistDescription {
			return f.input(key)
		}
		return m.savePlaylistForm()
	case "ctrl+s":
		return m.savePlaylistForm()
	}
	return f.input(key)
}

func (m *Model) savePlaylistForm() tea.Cmd {
	f := m.form
	if f == nil || f.saving || f.reading || f.conflict {
		return nil
	}
	if !m.currentPlaylistForm() {
		m.leavePlaylistForm("")
		return nil
	}
	settings := deezer.PlaylistSettings{Title: f.title.Value(), Description: f.description.Value(), Visibility: f.visibility}
	if strings.TrimSpace(settings.Title) == "" {
		f.notice = i18n.T("Enter a playlist name.")
		return f.focus(playlistTitle)
	}
	editor, before, seed := f.editor, f.before, f.seed
	if !f.confirmRepeats && f.repeats > 0 {
		f.confirmRepeats = true
		f.notice = i18n.T("The selection repeats tracks. Keep every occurrence? (y/n)")
		return nil
	}
	confirmed := f.confirmRepeats
	if f.id != "" {
		// Bubble inputs normalize tabs and control characters for display.
		// Preserve the wire value when the listener leaves that field alone.
		if settings.Title == f.loadedTitle {
			settings.Title = before.Settings.Title
		}
		if settings.Description == f.loadedDescription {
			settings.Description = before.Settings.Description
		}
		if before.ID != f.id || before.OwnerID != m.acct.UserID {
			return nil
		}
		if settings == before.Settings {
			m.leavePlaylistForm("")
			return nil
		}
	}
	f.saving = true
	f.notice = i18n.T("Saving…")
	f.title.Blur()
	f.description.Blur()
	return func() tea.Msg {
		result := playlistFormMsg{form: f, write: true}
		if before.ID != "" {
			result.err = editor.Update(before, settings)
		} else if len(seed) == 0 {
			_, result.err = editor.Create(settings)
		} else {
			id, err := editor.CreateWithTracks(settings, seed, confirmed)
			result.seedFailed = id != "" && err != nil
			if !result.seedFailed {
				result.err = err
			}
		}
		return result
	}
}

func (m *Model) finishPlaylistForm(msg playlistFormMsg) tea.Cmd {
	f := m.form
	if f == nil || f != msg.form || m.screen != screenPlaylistPrompt {
		return nil
	}
	if !m.currentPlaylistForm() {
		m.leavePlaylistForm("")
		return nil
	}
	f.reading, f.saving = false, false
	if errors.Is(msg.err, deezer.ErrPlaylistReadOnly) || (!msg.write && msg.err == nil && msg.details.OwnerID != m.acct.UserID) {
		m.leavePlaylistForm(i18n.T("Only the owner can edit this playlist."))
		return nil
	}
	if !msg.write {
		if msg.err != nil || msg.details.ID != f.id {
			f.conflict = true
			f.notice = i18n.T("Could not load playlist settings.")
			return nil
		}
		f.before = msg.details
		f.title.SetValue(msg.details.Settings.Title)
		f.description.SetValue(msg.details.Settings.Description)
		f.loadedTitle, f.loadedDescription = f.title.Value(), f.description.Value()
		f.visibility = msg.details.Settings.Visibility
		f.conflict, f.notice = false, ""
		return f.focus(playlistTitle)
	}
	if errors.Is(msg.err, deezer.ErrPlaylistChanged) {
		f.conflict = true
		f.notice = i18n.T("Playlist changed. Reload replaces your draft.")
		f.focus(f.field) // a static cursor marks the position in the frozen draft
		return nil
	}
	status := i18n.T("Playlist saved")
	switch {
	case msg.err != nil:
		status = i18n.T("Save unconfirmed. Check My Playlists before retrying.")
	case msg.seedFailed:
		if len(f.seed) > 1 {
			status = i18n.T("Playlist created. Check its tracks before adding them again.")
		} else {
			status = i18n.T("Playlist created. Check the track before adding it again.")
		}
	case f.id == "":
		status = i18n.Tf("Created playlist %s", f.title.Value())
	}
	m.playlistsStale = true // for the list under this page
	m.leavePlaylistForm(status)
	if m.screen == screenList && m.ownPlaylists {
		return m.refreshPlaylists(status)
	}
	return nil
}

func (m *Model) repeatWarningFits() bool {
	return lipgloss.Height(statusSty.Width(max(1, m.width)).Render(m.form.notice)) <= m.height
}

func (m *Model) playlistPromptView() string {
	f := m.form
	if !m.currentPlaylistForm() {
		return ""
	}
	title := i18n.T("New playlist")
	if len(f.seed) > 1 {
		title += " · " + i18n.Tf("Tracks: %d", len(f.seed))
	}
	if f.id != "" {
		title = i18n.T("Edit playlist")
	}
	label := func(field playlistField, text string) string {
		if f.field == field {
			return accent.Render("› " + text)
		}
		return dim.Render("  " + text)
	}
	visibility := i18n.T("Private")
	switch f.visibility {
	case deezer.PlaylistPublic:
		visibility = i18n.T("Public")
	case deezer.PlaylistCollaborative:
		visibility = i18n.T("Collaborative")
	}
	hint := i18n.T("enter save")
	if f.field == playlistDescription {
		hint = i18n.T("enter new line")
	}
	if f.field == playlistVisibility {
		hint = i18n.T("←/→ change")
	}
	help := i18n.T("tab field · ctrl+s save · esc cancel")
	if f.conflict {
		help = i18n.T("ctrl+r reload · esc cancel")
		hint = ""
	}
	if f.reading {
		help = i18n.T("esc cancel")
		hint = ""
	}
	if f.saving || f.confirmRepeats {
		help = ""
		hint = ""
	}
	width := max(1, m.width)
	style := lipgloss.NewStyle().MaxWidth(width).MaxHeight(max(1, m.height))
	if f.confirmRepeats && !f.saving && !m.repeatWarningFits() {
		return style.Render(i18n.T("esc cancel"))
	}
	lines := []string{accent.Render(title)}
	var footer []string
	if f.notice != "" {
		footer = append(footer, strings.Split(statusSty.Width(width).Render(f.notice), "\n")...)
	}
	if hint != "" {
		footer = append(footer, dim.Render(hint))
	}
	if help != "" {
		footer = append(footer, dim.Render(help))
	}
	if f.id == "" || f.before.ID != "" {
		fields := [][]string{
			{label(playlistTitle, i18n.T("Playlist title:")), "  " + f.title.View()},
			{label(playlistDescription, i18n.T("Description:"))},
			{label(playlistVisibility, i18n.T("Visibility:")) + "  " + visibility},
		}
		for _, line := range strings.Split(f.description.View(), "\n") {
			fields[playlistDescription] = append(fields[playlistDescription], "  "+line)
		}
		if m.height >= 11 {
			lines = append(lines, "")
		}
		if len(lines)+len(fields[0])+len(fields[1])+len(fields[2])+len(footer) > m.height {
			lines = fields[f.field]
			if f.field != playlistVisibility && len(lines)+len(footer) < m.height {
				lines = append(lines, fields[playlistVisibility]...)
			}
		} else {
			for _, block := range fields {
				lines = append(lines, block...)
			}
		}
	}
	// Keep recovery keys on screen even when a translated warning wraps.
	if len(lines)+len(footer) > m.height {
		lines = lines[:min(len(lines), max(0, m.height-len(footer)))]
		if f.conflict && len(footer) > m.height && m.height > 0 {
			footer = append(footer[:m.height-1], dim.Render(help))
		}
	}
	lines = append(lines, footer...)
	return style.Render(padTo(lines, m.height))
}
