package ui

import (
	"os"
	"strings"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/i18n"
	odlog "github.com/Cycl0o0/OpenDeezer/v4/internal/log"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// AskLogin opens the screen where an ARL is typed. why goes under it: Deezer refuses
// the one in use, or the saved one could not be read. "" when there is none yet.
func (m *Model) AskLogin(why string) {
	m.loggedOut = true
	m.arl = textinput.New()
	m.arl.EchoMode = textinput.EchoPassword
	m.arl.Focus()
	m.screen = screenLogin
	m.status = why
}

func (m *Model) handleLoginKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c":
		m.shutdown()
		return m, tea.Quit
	case "esc":
		// The menu has things that need no login, and what does asks again.
		m.loading = false
		m.returnToMenu()
		m.status = i18n.T("Not logged in. The app asks again when something needs your login.")
		return m, nil
	case "enter":
		arl := strings.TrimSpace(m.arl.Value())
		if arl == "" || m.loading {
			return m, nil
		}
		m.loading = true
		m.status = i18n.T("Connecting…")
		return m, m.loginCmd(arl)
	}
	var cmd tea.Cmd
	m.arl, cmd = m.arl.Update(msg)
	return m, cmd
}

// keepLogin saves an ARL that worked, and returns what the user has to know about it.
// With $DEEZER_ARL set it saves nothing: the next launch reads that one first.
func keepLogin(arl string) (note string) {
	if os.Getenv("DEEZER_ARL") != "" {
		return i18n.T("Change $DEEZER_ARL too: the next launch takes the login from there.")
	}
	if err := config.SaveARL(arl); err != nil {
		odlog.Warn("save login: %v", err)
		return i18n.Tf("Couldn't save: %s", err.Error())
	}
	return ""
}

func (m *Model) loginView(rows int) string {
	m.arl.Width = max(1, m.width-6) // an ARL is longer than most windows are wide
	what := i18n.T("Log in to deezer.com in your browser and paste the value of its 'arl' cookie here:")
	lines := []string{accent.Render(i18n.T("Log in to Deezer")), ""}
	lines = append(lines, strings.Split(lipgloss.NewStyle().Width(max(1, m.width)).Render(what), "\n")...)
	lines = append(lines, "  "+m.arl.View(), "", dim.Render(i18n.T("enter save · esc cancel")))
	return padTo(lines, rows)
}
