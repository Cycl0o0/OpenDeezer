package ui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/audio"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/i18n"
	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"
)

// The transport supplies the captured response shapes only. The real client
// still checks the listener, operation name and typed mutation result.
func contentFilterModel(t *testing.T, answer func(string) string) *Model {
	t.Helper()
	m := interactionModel(screenMenu)
	m.player = &audio.Player{}
	m.client = loggedInFakeClient(t, "140", nil)
	m.client.SetTransport(uiRTFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "auth.deezer.com" {
			return fakeJSONResp(`{"jwt":"fixture"}`), nil
		}
		var op struct{ OperationName string }
		if err := json.NewDecoder(req.Body).Decode(&op); err != nil {
			return nil, err
		}
		return fakeJSONResp(answer(op.OperationName)), nil
	}))
	return m
}

const filterOffReply = `{"data":{"me":{"id":"140","settings":{"id":"9","isFilterAIContentEnabled":false}}}}`
const filterOnReply = `{"data":{"me":{"id":"140","settings":{"id":"9","isFilterAIContentEnabled":true}}}}`
const filterEnabledReply = `{"data":{"enableFilterAIContent":{"__typename":"EnableFilterAIContentOutput","settings":{"id":"9","isFilterAIContentEnabled":true}}}}`

func TestContentFilterMenuAndConfirmation(t *testing.T) {
	var calls []string
	m := contentFilterModel(t, func(op string) string {
		calls = append(calls, op)
		switch op {
		case "IsFilterAIContentEnabled":
			return filterOffReply
		case "EnableFilterAIContent":
			return filterEnabledReply
		case "DisableFilterAIContent":
			return `{"data":{"disableFilterAIContent":{"__typename":"DisableFilterAIContentOutput","settings":{"id":"9","isFilterAIContentEnabled":true}}}}`
		}
		return "{}"
	})
	m.list.SetItems(m.menuRows())
	for i, v := range m.list.Items() {
		if item, ok := v.(row); ok && item.action == actContentFilter {
			m.list.Select(i)
			break
		}
	}
	_, load := m.activate()
	if load == nil || m.contentFilter == nil {
		t.Fatal("missing account control")
	}
	key := func(k string) tea.Cmd { return m.contentFilterKey(k) }
	if key("enter") != nil || key("y") != nil || key("r") != nil {
		t.Fatal("loading accepted input")
	}
	m.Update(load())
	if !m.contentFilter.known || m.contentFilter.enabled {
		t.Fatal("false was lost")
	}
	if key("enter") != nil || !strings.Contains(m.contentFilterView(18), i18n.T("Turn on the filter for AI-generated content?")) {
		t.Fatal("no question")
	}
	if key("enter") != nil {
		t.Fatal("enter repeated")
	}
	m.height = 2
	if key("y") != nil {
		t.Fatal("clipped approval")
	}
	m.height = 24
	key("n")
	if key("y") != nil || len(calls) != 1 {
		t.Fatal("cancel")
	}
	key("enter")
	save := key("y")
	if save == nil || key("y") != nil || key("r") != nil {
		t.Fatal("double approval")
	}
	m.Update(save())
	if !m.contentFilter.known || !m.contentFilter.enabled {
		t.Fatal("no acknowledgement")
	}
	key("enter")
	if !strings.Contains(m.contentFilterView(18), i18n.T("Turn off the filter for AI-generated content?")) {
		t.Fatal("wrong direction")
	}
	m.Update(key("Y")())
	if !m.contentFilter.enabled || !strings.Contains(m.contentFilterView(18), i18n.T("Deezer returned a different setting.")) {
		t.Fatal(m.contentFilterView(18))
	}
	if got := strings.Join(calls, " "); got != "IsFilterAIContentEnabled EnableFilterAIContent DisableFilterAIContent" {
		t.Fatal(got)
	}
	key("esc")
	if m.contentFilter != nil || m.screen != screenMenu {
		t.Fatal("close")
	}
	m.offline = true
	if m.openContentFilter() != nil {
		t.Fatal("offline read")
	}
}

func TestContentFilterRefreshNeverReplays(t *testing.T) {
	for _, tc := range []struct {
		body     string
		rejected bool
	}{
		{`{"data":{"enableFilterAIContent":{"__typename":"EnableFilterAIContentError","isEnableFilterAIContentFailed":true}}}`, true},
		{`{"data":{"enableFilterAIContent":{"__typename":"FutureOutput"}}}`, false},
		{`{"errors":[{"message":"sensitive test detail"}]}`, false},
		{"", false},
	} {
		var ops []string
		m := contentFilterModel(t, func(op string) string {
			ops = append(ops, op)
			switch len(ops) {
			case 1:
				return filterOffReply
			case 2:
				return tc.body
			default:
				return filterOnReply
			}
		})
		m.Update(m.openContentFilter()())
		m.contentFilterKey("enter")
		m.Update(m.contentFilterKey("y")())
		label := i18n.T("The change may have gone through. Refresh to check the setting.")
		if tc.rejected {
			label = i18n.T("Deezer rejected this change. Refresh to check the setting.")
		}
		body := m.contentFilterView(18)
		if m.contentFilter.known || !strings.Contains(body, label) || strings.Contains(body, "sensitive test detail") || m.contentFilterKey("enter") != nil || m.contentFilterKey("y") != nil {
			t.Fatal(body)
		}
		m.Update(m.contentFilterKey("r")())
		if !m.contentFilter.enabled || !m.contentFilter.known || strings.Join(ops, " ") != "IsFilterAIContentEnabled EnableFilterAIContent IsFilterAIContentEnabled" {
			t.Fatal(ops)
		}
	}
}

func TestContentFilterUnknownAndDismissed(t *testing.T) {
	n := 0
	m := contentFilterModel(t, func(op string) string {
		n++
		if n == 1 {
			return `{"data":{"me":{"id":"140","settings":{"id":"9"}}}}`
		}
		return filterOnReply
	})
	m.Update(m.openContentFilter()())
	if m.contentFilter.known || m.contentFilterKey("enter") != nil || m.contentFilterKey("y") != nil {
		t.Fatal("unknown exposed an edit")
	}
	late := m.contentFilterKey("r")()
	m.contentFilterKey("esc")
	fresh := m.openContentFilter()
	m.Update(late)
	if m.contentFilter.known || !m.contentFilter.busy {
		t.Fatal("late read")
	}
	m.Update(fresh())
	m.contentFilterKey("enter")
	queued := m.contentFilterKey("y")
	m.contentFilterKey("esc")
	m.Update(queued())
	if n != 3 || m.contentFilter != nil {
		t.Fatal("dismissed job sent or reopened", n)
	}
}

func TestContentFilterRevokedOnAttempt(t *testing.T) {
	calls := 0
	m := contentFilterModel(t, func(op string) string { calls++; return filterOffReply })
	m.Update(m.openContentFilter()())
	m.contentFilterKey("enter")
	queued := m.contentFilterKey("y")
	_ = m.switchProfileCmd(deezer.Profile{UserID: "1001"})
	if m.contentFilter != nil || m.openContentFilter() != nil {
		t.Fatal("switch still authorizes edits")
	}
	m.Update(profileSwitchedMsg{err: errors.New("fixture failure")})
	fresh := m.openContentFilter()
	if fresh == nil {
		t.Fatal("same listener cannot read again")
	}
	m.Update(queued())
	m.Update(fresh())
	if calls != 2 || !m.contentFilter.known {
		t.Fatal("old edit crossed a failed switch", calls)
	}
	m.contentFilterKey("enter")
	m.client = loggedInFakeClient(t, "140", nil)
	if m.contentFilterView(15) != "" || m.contentFilterKey("y") != nil || m.contentFilter != nil {
		t.Fatal("replacement inherited approval")
	}
}

func TestContentFilterReopenWaitsForWrite(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	calls := make(chan string, 4)
	m := contentFilterModel(t, func(op string) string {
		calls <- op
		if op == "EnableFilterAIContent" {
			close(entered)
			<-release
			return filterEnabledReply
		}
		return filterOffReply
	})
	m.Update(m.openContentFilter()())
	<-calls
	m.contentFilterKey("enter")
	save := m.contentFilterKey("y")
	old, latest := make(chan tea.Msg, 1), make(chan tea.Msg, 1)
	go func() { old <- save() }()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("write did not start")
	}
	<-calls
	m.contentFilterKey("esc")
	read := m.openContentFilter()
	go func() { latest <- read() }()
	select {
	case op := <-calls:
		close(release)
		t.Fatal("read overtook write", op)
	case <-time.After(40 * time.Millisecond):
	}
	close(release)
	m.Update(<-latest)
	m.Update(<-old)
	if m.contentFilter.enabled || !m.contentFilter.known || <-calls != "IsFilterAIContentEnabled" {
		t.Fatal("an old reply replaced the new read")
	}
}

// A command may have left the UI queue, but still be waiting for the
// engine's login lock. A failed switch keeps the same listener identity.
func TestContentFilterRevokedBehindEngineRead(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	m := contentFilterModel(t, func(string) string {
		if calls.Add(1) == 2 {
			close(entered)
			<-release
		}
		return filterOffReply
	})
	m.Update(m.openContentFilter()())
	m.contentFilterKey("enter")
	change := m.contentFilterKey("y")
	source := m.client.AIContentFilter()
	done := make(chan error, 1)
	go func() {
		_, err := source.Read(t.Context())
		done <- err
	}()
	select {
	case <-entered:
	case <-time.After(4 * time.Second):
		close(release)
		t.Fatal("blocking read never started")
	}
	msg := make(chan tea.Msg, 1)
	go func() { msg <- change() }()
	until := time.Now().Add(4 * time.Second)
	for m.filterJobs.serial.TryLock() {
		m.filterJobs.serial.Unlock()
		if time.Now().After(until) {
			close(release)
			t.Fatal("worker never started")
		}
		runtime.Gosched()
	}
	m.contentFilterKey("esc")
	_ = m.switchProfileCmd(deezer.Profile{UserID: "1001"})
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	reply := (<-msg).(contentFilterMsg)
	if !errors.Is(reply.err, context.Canceled) || calls.Load() != 2 {
		t.Fatal("approval survived revocation", calls.Load(), reply.err)
	}
	m.Update(reply)
	if m.contentFilter != nil {
		t.Fatal("late write returned")
	}
}

func TestContentFilterTerminalKeysAndNavigation(t *testing.T) {
	m := contentFilterModel(t, func(op string) string {
		if op != "IsFilterAIContentEnabled" {
			t.Fatal("unexpected write", op)
		}
		return filterOffReply
	})
	m.ready = true
	m.Update(m.openContentFilter()())
	key := func(k tea.KeyMsg) tea.Cmd { _, cmd := m.Update(k); return cmd }
	key(tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(m.View(), "y / n") {
		t.Fatal(m.View())
	}
	if key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y"), Paste: true}) != nil {
		t.Fatal("paste confirmed")
	}
	if key(tea.KeyMsg{Type: tea.KeyEsc}) != nil || m.contentFilter == nil || m.contentFilter.asking {
		t.Fatal("esc should cancel")
	}
	key(tea.KeyMsg{Type: tea.KeyEnter})
	m.screen = screenList
	m.Update(tea.MouseMsg{})
	if m.contentFilter != nil {
		t.Fatal("stale modal")
	}
	m.screen = screenMenu
	m.Update(m.openContentFilter()())
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.contentFilter != nil {
		t.Fatal("esc should dismiss")
	}
}

func TestContentFilterProfilePickerSingleFlight(t *testing.T) {
	m := contentFilterModel(t, func(string) string { t.Fatal("unexpected read or write"); return "{}" })
	m.screen = screenProfiles
	m.list.SetItems([]list.Item{row{kind: rowProfile, profile: deezer.Profile{UserID: "1001"}}})
	m.filterJobs.switching = true
	if _, second := m.activate(); second != nil {
		t.Fatal("duplicate profile switch")
	}
}
