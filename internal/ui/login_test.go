package ui

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/audio"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	tea "github.com/charmbracelet/bubbletea"
)

// loginModel is on the menu with an ARL that Deezer refuses. users maps the ones it
// accepts to their listener.
func loginModel(t *testing.T, users map[string]string) *Model {
	t.Helper()
	t.Setenv("DEEZER_ARL", "")
	_ = config.ForgetARL()
	c := deezer.New("expired")
	c.SetTransport(uiRTFunc(func(r *http.Request) (*http.Response, error) {
		if r.Body != nil {
			_, _ = io.ReadAll(r.Body)
		}
		arl, _, _ := strings.Cut(strings.TrimPrefix(r.Header.Get("Cookie"), "arl="), ";")
		if arl == "offline" {
			return nil, io.ErrUnexpectedEOF
		}
		if id := users[arl]; id != "" {
			return fakeJSONResp(`{"error":{},"results":{"checkForm":"tok","USER":{"USER_ID":"` + id +
				`","BLOG_NAME":"User ` + id + `","OPTIONS":{"license_token":"lic"}}}}`), nil
		}
		return fakeJSONResp(`{"error":{},"results":{"checkForm":"","USER":{"USER_ID":"0"}}}`), nil
	}))
	m := interactionModel(screenMenu)
	m.client, m.player, m.ready = c, new(audio.Player), true
	return m
}

func typeLogin(m *Model, arl string) {
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(arl), Paste: true})
	if _, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter}); cmd != nil {
		_, _ = m.Update(cmd())
	}
}

func TestTypeANewLogin(t *testing.T) {
	long := strings.Repeat("a1", 96) // as long as a real one, and longer than a search
	m := loginModel(t, map[string]string{long: "7"})
	_, _ = m.Update(m.loginCmd("")())
	if m.screen != screenLogin || m.status != "Your login has expired." {
		t.Fatalf("screen = %v, status = %q after an expired login", m.screen, m.status)
	}

	typeLogin(m, "wrong")
	if m.screen != screenLogin || m.status != "Deezer refused this login." || m.arl.Value() != "" {
		t.Fatalf("screen = %v, status = %q, field = %q", m.screen, m.status, m.arl.Value())
	}
	if got := config.LoadARL(); got != "" {
		t.Fatalf("%q was saved, which Deezer refused", got)
	}

	typeLogin(m, "offline")
	if m.screen != screenLogin || m.status != "No internet connection" || m.arl.Value() != "offline" {
		t.Fatalf("screen = %v, status = %q, field = %q", m.screen, m.status, m.arl.Value())
	}
	m.arl.SetValue("")

	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(long)})
	if v := m.View(); strings.Contains(v, "a1a1") || !strings.Contains(v, "***") {
		t.Fatalf("the login can be read on the screen:\n%s", v)
	}
	m.width = 40
	if v := m.View(); !strings.Contains(v, "here:") {
		t.Fatalf("the instruction is cut off in a narrow window:\n%s", v)
	}
	typeLogin(m, "")
	if m.screen != screenMenu || m.client.UserID() != "7" || m.acct.UserID != "7" {
		t.Fatalf("screen = %v, listener = %q", m.screen, m.client.UserID())
	}
	if got := config.LoadARL(); got != long {
		t.Fatalf("saved login = %q", got)
	}
}

// It can also expire while the app runs.
func TestLoginExpiresLater(t *testing.T) {
	m := loginModel(t, map[string]string{"one": "1", "two": "2", "one again": "1"})
	_, _ = m.Update(m.loginCmd("one")())
	m.q.Set(testTracks(3), 0)

	expired := errMsg{deezer.ErrARLExpired}
	_, _ = m.Update(expired)
	if m.screen != screenLogin {
		t.Fatalf("screen = %v", m.screen)
	}
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.screen != screenMenu || m.status == "" {
		t.Fatalf("Esc: screen = %v, status = %q", m.screen, m.status)
	}
	_, _ = m.Update(errMsg{io.ErrUnexpectedEOF}) // whatever needs the login asks again
	if m.screen != screenLogin {
		t.Fatalf("screen = %v", m.screen)
	}

	typeLogin(m, "one again")
	if m.screen != screenMenu || m.q.Len() != 3 {
		t.Fatalf("screen = %v, and the queue has %d songs", m.screen, m.q.Len())
	}
	_, _ = m.Update(errMsg{io.ErrUnexpectedEOF})
	if m.screen != screenMenu {
		t.Fatalf("screen = %v after an error that is not about the login", m.screen)
	}

	_, _ = m.Update(expired)
	typeLogin(m, "two")
	if m.acct.UserID != "2" || m.q.Len() != 0 || !strings.Contains(m.status, "User 2") {
		t.Fatalf("listener = %q, status = %q, and the queue has %d songs of the one before", m.acct.UserID, m.status, m.q.Len())
	}
}

// The next launch would take the old login from $DEEZER_ARL again.
func TestLoginFromTheEnvironment(t *testing.T) {
	m := loginModel(t, map[string]string{"new": "1"})
	t.Setenv("DEEZER_ARL", "expired")
	m.AskLogin("")
	typeLogin(m, "new")
	if m.screen != screenMenu || !strings.Contains(m.status, "$DEEZER_ARL") {
		t.Fatalf("screen = %v, status = %q", m.screen, m.status)
	}
	t.Setenv("DEEZER_ARL", "")
	if got := config.LoadARL(); got != "" {
		t.Fatalf("%q was saved", got)
	}
}

// Without a login the app asks for it at once, and does not ask Deezer first.
func TestFirstLogin(t *testing.T) {
	m := loginModel(t, map[string]string{"first": "1"})
	m.AskLogin("")
	if m.screen != screenLogin || m.status != "" {
		t.Fatalf("screen = %v, status = %q", m.screen, m.status)
	}
	if n, before := len(m.Init()().(tea.BatchMsg)), len(loginModel(t, nil).Init()().(tea.BatchMsg)); n != before-1 {
		t.Fatalf("the app starts with %d commands, want the %d of others without the login", n, before-1)
	}
	typeLogin(m, "first")
	if m.screen != screenMenu || config.LoadARL() != "first" {
		t.Fatalf("screen = %v, saved login = %q", m.screen, config.LoadARL())
	}
}

// Esc is an answer too: nothing has expired, and what needs the login asks again.
func TestWithoutALogin(t *testing.T) {
	m := loginModel(t, nil)
	m.AskLogin("")
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.screen != screenMenu || !strings.HasPrefix(m.status, "Not logged in.") {
		t.Fatalf("Esc: screen = %v, status = %q", m.screen, m.status)
	}
	_, _ = m.Update(m.profilesCmd()())
	if m.screen != screenLogin {
		t.Fatalf("screen = %v after opening the profiles, status = %q", m.screen, m.status)
	}

	m.arl.SetValue("wrong")
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc}) // before Deezer answers
	_, _ = m.Update(cmd())
	if m.screen != screenLogin || m.status != "Deezer refused this login." {
		t.Fatalf("screen = %v, status = %q", m.screen, m.status)
	}
}
