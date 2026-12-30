package ui

import (
	"path/filepath"
	"strings"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/i18n"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/impex"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
	tea "github.com/charmbracelet/bubbletea"
)

// libKind is which library-file action the path prompt is for.
type libKind int

const (
	libNone libKind = iota
	libExportLikes
	libBackup
	libImport
	libRestore
)

const libraryPollEvery = 400 * time.Millisecond

// libResultMsg is an export or a backup that finished. It is not a preview.
type libResultMsg struct {
	seq    uint64
	count  int
	backup bool
	err    error
}

// libPreviewMsg is an import or a restore that parsed, or failed to.
// A failure does not replace the preview that is still on screen.
type libPreviewMsg struct {
	seq uint64
	gen int64
	err error
}

// libPollMsg reads one preview generation. A reply for another generation,
// or a status with no phase, does not replace the preview.
type libPollMsg struct{ gen int64 }

// libCommitMsg is a save or a restore. An empty phase did not change the job.
type libCommitMsg struct {
	gen int64
	st  impex.Status
	err error
}

func (m *Model) libraryJob() *impex.Job {
	if m.libJob == nil {
		m.libJob = impex.NewJob()
	}
	return m.libJob
}

func (m *Model) nextLibSeq() uint64 {
	m.libSeq++
	return m.libSeq
}

// openLibraryPath asks for a path and does not read the account. keep is
// set when the listener is choosing another file over a preview that stays
// until the new file parses.
func (m *Model) openLibraryPath(kind libKind, keep bool) {
	if !keep {
		m.libGen = 0
		m.libStatus = impex.Status{}
	}
	m.libKind = kind
	m.search.Placeholder = i18n.T("File path:")
	m.search.CharLimit = 4096
	m.search.SetValue("")
	m.search.Focus()
	m.screen = screenLibraryPath
	m.loading = false
	m.status = ""
}

func (m *Model) closeLibraryField() {
	m.search.Blur()
	m.search.Placeholder = i18n.T("Search Deezer…")
	m.search.CharLimit = 120
	m.search.SetValue("")
}

// likesFormat is the export format implied by the path. It does not read
// the file or the account. An unknown extension is empty.
func likesFormat(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".csv":
		return "csv"
	case ".m3u", ".m3u8":
		return "m3u"
	case ".json":
		return "json"
	default:
		return ""
	}
}

func librarySentence(err error) string {
	switch impex.CodeOf(err) {
	case "bad_file":
		return i18n.T("That file could not be read.")
	case "bad_format":
		return i18n.T("That format is not CSV, M3U, or JSON.")
	case "no_match":
		return i18n.T("Nothing matched.")
	case "not_ready":
		return i18n.T("Not logged in.")
	case "profile":
		return i18n.T("The account changed. Nothing more was written.")
	case "canceled":
		return i18n.T("Canceled.")
	default:
		return i18n.T("That could not be written.")
	}
}

func libraryDoneSentence(kind libKind, st impex.Status) string {
	if kind == libRestore && st.Matched == 0 && len(st.Playlists) == 0 {
		return i18n.T("Nothing to write.")
	}
	if kind == libRestore {
		return i18n.T("Restored liked songs and playlists.")
	}
	return i18n.T("Saved the playlist.")
}

func libraryTitle(kind libKind) string {
	switch kind {
	case libExportLikes:
		return i18n.T("Export liked songs")
	case libBackup:
		return i18n.T("Back up the library")
	case libRestore:
		return i18n.T("Restore a backup")
	default:
		return i18n.T("Import a playlist")
	}
}

// libraryCanWrite is the Save or Restore offer. Zero import matches do not
// offer Save. An empty backup still offers Restore.
func libraryCanWrite(kind libKind, st impex.Status) bool {
	if st.Phase != "ready" {
		return false
	}
	switch kind {
	case libImport:
		return st.Matched > 0
	case libRestore:
		return true
	default:
		return false
	}
}

// libraryCanRetry is a failed write of the same generation.
func libraryCanRetry(st impex.Status) bool {
	return st.Phase == "error" && st.Error == "failed"
}

// takeLibraryStatus copies st onto the preview. A status with no phase is
// not a preview and must not replace the one on screen.
func (m *Model) takeLibraryStatus(st impex.Status) bool {
	if st.Phase == "" {
		return false
	}
	m.libStatus = st
	return true
}

func libraryPlaylistName(name string) string {
	if strings.TrimSpace(name) == "" {
		return i18n.T("Playlist")
	}
	return name
}

func libraryLineLabel(ln impex.Line) string {
	title := strings.TrimSpace(ln.Title)
	if title == "" {
		title = strings.TrimSpace(ln.ID)
	}
	if title == "" {
		title = i18n.T("Unknown")
	}
	if artist := strings.TrimSpace(ln.Artist); artist != "" {
		return title + " — " + artist
	}
	return title
}

func (m *Model) handleLibraryPathKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.libSeq++
		m.loading = false
		m.closeLibraryField()
		if m.libGen != 0 {
			m.screen = screenLibraryPreview
			m.status = ""
			if m.libJob != nil {
				st := m.libJob.Status()
				if st.Gen == m.libGen {
					m.takeLibraryStatus(st)
				}
			}
			return m, nil
		}
		m.returnToMenu()
		m.status = ""
		m.libKind = libNone
		return m, nil
	case "enter":
		path := strings.TrimSpace(m.search.Value())
		if path == "" {
			return m, nil
		}
		switch m.libKind {
		case libExportLikes:
			format := likesFormat(path)
			if format == "" {
				m.status = i18n.T("That format is not CSV, M3U, or JSON.")
				return m, nil
			}
			seq := m.nextLibSeq()
			m.loading = true
			m.status = i18n.T("Writing…")
			m.closeLibraryField()
			m.returnToMenu()
			return m, m.libraryExportCmd(path, format, seq)
		case libBackup:
			seq := m.nextLibSeq()
			m.loading = true
			m.status = i18n.T("Writing…")
			m.closeLibraryField()
			m.returnToMenu()
			return m, m.libraryBackupCmd(path, seq)
		case libImport, libRestore:
			seq := m.nextLibSeq()
			m.loading = true
			m.status = i18n.T("Reading the file.")
			return m, m.libraryOpenCmd(path, seq)
		}
		return m, nil
	}
	var cmd tea.Cmd
	m.search, cmd = m.search.Update(msg)
	return m, cmd
}

func (m *Model) handleLibraryPreviewKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	// A write already started. Closing now would not stop it.
	if m.loading && m.libStatus.Phase != "resolve" && m.status == i18n.T("Writing…") {
		return m, nil
	}
	switch msg.String() {
	case "esc":
		m.libSeq++
		m.libGen = 0
		m.loading = false
		m.status = ""
		m.closeLibraryField()
		m.returnToMenu()
		m.libKind = libNone
		return m, nil
	case "enter":
		m.openLibraryPath(m.libKind, true)
		return m, nil
	case "y", "Y":
		if !libraryCanWrite(m.libKind, m.libStatus) || m.libJob == nil {
			return m, nil
		}
		m.loading = true
		m.status = i18n.T("Writing…")
		return m, m.libraryCommitCmd(m.libGen)
	case "r", "R":
		if !libraryCanRetry(m.libStatus) || m.libJob == nil {
			return m, nil
		}
		m.loading = true
		m.status = i18n.T("Writing…")
		return m, m.libraryCommitCmd(m.libGen)
	}
	return m, nil
}

func (m *Model) libraryExportCmd(path, format string, seq uint64) tea.Cmd {
	client, token := m.client, m.owner().Key()
	return func() tea.Msg {
		n, err := impex.PublishLikes(path, format, "", token, func() ([]deezer.Track, error) {
			if client == nil {
				return nil, &impex.Error{Code: "not_ready"}
			}
			return client.FavoritesStrict()
		}, func() string { return session.OwnerOf(client).Key() })
		return libResultMsg{seq: seq, count: n, err: err}
	}
}

func (m *Model) libraryBackupCmd(path string, seq uint64) tea.Cmd {
	client, token := m.client, m.owner().Key()
	return func() tea.Msg {
		_, err := impex.PublishBackup(path, token, func() (impex.Backup, error) {
			if client == nil {
				return impex.Backup{}, &impex.Error{Code: "not_ready"}
			}
			return impex.CollectBackup(client)
		}, func() string { return session.OwnerOf(client).Key() })
		return libResultMsg{seq: seq, backup: true, err: err}
	}
}

func (m *Model) libraryOpenCmd(path string, seq uint64) tea.Cmd {
	client, token := m.client, m.owner().Key()
	job := m.libraryJob()
	kind := m.libKind
	return func() tea.Msg {
		var (
			gen int64
			err error
		)
		if kind == libRestore {
			gen, err = job.StartRestore(path, token)
		} else {
			gen, err = job.StartImport(path, token, impex.NewClientResolver(client))
		}
		return libPreviewMsg{seq: seq, gen: gen, err: err}
	}
}

func (m *Model) libraryCommitCmd(gen int64) tea.Cmd {
	job := m.libJob
	kind := m.libKind
	title := libraryPlaylistName(m.libStatus.Name)
	// Without a client both stay nil, which the job refuses.
	var creator impex.PlaylistCreator
	var writer impex.LibraryWriter
	if m.client != nil {
		w := m.client.LibraryWriter() // before the token: a switch in between is refused
		creator, writer = w, w
	}
	token := m.owner().Key()
	return func() tea.Msg {
		if job == nil {
			return libCommitMsg{gen: gen, err: &impex.Error{Code: "not_ready"}}
		}
		var (
			st  impex.Status
			err error
		)
		if kind == libImport {
			st, err = job.CommitImport(title, token, gen, creator)
		} else {
			st, err = job.CommitRestore(token, gen, writer)
		}
		return libCommitMsg{gen: gen, st: st, err: err}
	}
}

func libraryPoll(gen int64) tea.Cmd {
	return tea.Tick(libraryPollEvery, func(time.Time) tea.Msg {
		return libPollMsg{gen: gen}
	})
}

func (m *Model) gotLibraryResult(msg libResultMsg) (tea.Model, tea.Cmd) {
	if msg.seq != m.libSeq {
		return m, nil
	}
	m.loading = false
	m.closeLibraryField()
	if m.screen == screenLibraryPath || m.screen == screenLibraryPreview {
		m.returnToMenu()
	}
	if msg.err != nil {
		m.status = librarySentence(msg.err)
		return m, nil
	}
	if msg.backup {
		m.status = i18n.T("Backed up liked songs and playlists.")
		return m, nil
	}
	m.status = i18n.Tf("Exported %d liked songs.", msg.count)
	return m, nil
}

func (m *Model) gotLibraryPreview(msg libPreviewMsg) (tea.Model, tea.Cmd) {
	if msg.seq != m.libSeq {
		return m, nil
	}
	m.loading = false
	if msg.err != nil {
		m.status = librarySentence(msg.err)
		if m.libGen != 0 {
			m.screen = screenLibraryPreview
			m.closeLibraryField()
		}
		return m, nil
	}
	st := impex.Status{}
	if m.libJob != nil {
		st = m.libJob.Status()
	}
	if !m.takeLibraryStatus(st) {
		return m, nil
	}
	m.libGen = msg.gen
	m.screen = screenLibraryPreview
	m.closeLibraryField()
	m.status = ""
	if st.Phase == "resolve" {
		m.loading = true
		m.status = i18n.T("Reading the file.")
		return m, libraryPoll(msg.gen)
	}
	return m, nil
}

func (m *Model) gotLibraryPoll(msg libPollMsg) (tea.Model, tea.Cmd) {
	if msg.gen == 0 || msg.gen != m.libGen || m.libJob == nil || m.screen != screenLibraryPreview {
		return m, nil
	}
	st := m.libJob.Status()
	if st.Phase == "" || st.Gen != msg.gen {
		return m, nil
	}
	m.libStatus = st
	if st.Phase == "resolve" {
		m.loading = true
		m.status = i18n.T("Reading the file.")
		return m, libraryPoll(msg.gen)
	}
	m.loading = false
	switch st.Phase {
	case "done":
		m.status = libraryDoneSentence(m.libKind, st)
	case "error":
		m.status = librarySentence(&impex.Error{Code: st.Error})
	default:
		m.status = ""
	}
	return m, nil
}

func (m *Model) gotLibraryCommit(msg libCommitMsg) (tea.Model, tea.Cmd) {
	if msg.gen != m.libGen || m.screen != screenLibraryPreview {
		return m, nil
	}
	m.loading = false
	if msg.st.Phase == "" {
		if msg.err != nil {
			m.status = librarySentence(msg.err)
		}
		return m, nil
	}
	m.libStatus = msg.st
	if msg.st.Phase == "done" {
		m.status = libraryDoneSentence(m.libKind, msg.st)
		return m, nil
	}
	if msg.err != nil {
		m.status = librarySentence(msg.err)
	}
	return m, nil
}

func (m *Model) libraryPathView(rows int) string {
	lines := []string{
		accent.Render(libraryTitle(m.libKind)),
		"",
		i18n.T("File path:"),
		"  " + m.search.View(),
		"",
		dim.Render(i18n.T("enter save · esc cancel")),
	}
	if m.libKind == libExportLikes {
		lines = append(lines, dim.Render(i18n.T("Save them as CSV, M3U, or JSON")))
	}
	if m.status != "" {
		lines = append(lines, "", statusSty.Render(m.status))
	}
	return libraryFit(lines, rows)
}

func (m *Model) libraryPreviewView(rows int) string {
	st := m.libStatus
	lines := []string{accent.Render(libraryTitle(m.libKind)), ""}
	if m.status != "" {
		lines = append(lines, statusSty.Render(m.status))
	}
	switch st.Phase {
	case "resolve":
		lines = append(lines, i18n.T("Reading the file."))
		if st.Total > 0 {
			lines = append(lines, i18n.Tf("Matching %d of %d", st.Done, st.Total))
		}
	case "commit":
		lines = append(lines, i18n.T("Writing…"))
	default:
		if st.Phase == "ready" || st.Phase == "error" {
			lines = append(lines, i18n.T("Nothing is written until you confirm."))
		}
	}
	if st.Phase == "ready" || st.Phase == "error" || st.Phase == "done" {
		lines = append(lines,
			i18n.Tf("Matched: %d", st.Matched),
			i18n.Tf("Not matched: %d", st.Unmatched),
		)
		if m.libKind == libRestore {
			lines = append(lines, i18n.Tf("Playlists: %d", len(st.Playlists)))
		}
		if st.Phase == "error" && st.Error == "failed" {
			lines = append(lines, "", i18n.T("What was already written stays. Retry continues from the item that failed."))
		}
		if m.libKind == libImport && st.Phase == "ready" && st.Matched == 0 {
			lines = append(lines, i18n.T("Nothing matched."))
		}
		for _, pl := range st.Playlists {
			lines = append(lines, i18n.Tf("%s (%d)", libraryPlaylistName(pl.Name), len(pl.Tracks)))
		}
		for _, ln := range st.Rows {
			lines = append(lines, libraryLineLabel(ln))
		}
		for _, ln := range st.Misses {
			lines = append(lines, libraryLineLabel(ln))
		}
	}
	lines = append(lines, "", dim.Render(m.libraryHint()))
	return libraryFit(lines, rows)
}

func (m *Model) libraryHint() string {
	st := m.libStatus
	var parts []string
	if libraryCanWrite(m.libKind, st) {
		word := i18n.T("Save")
		if m.libKind == libRestore {
			word = i18n.T("Restore")
		}
		parts = append(parts, "y "+word)
	}
	if libraryCanRetry(st) {
		parts = append(parts, "r "+i18n.T("Retry"))
	}
	parts = append(parts, "enter "+i18n.T("another file"), "esc "+i18n.T("Close"))
	return strings.Join(parts, " · ")
}

func libraryFit(lines []string, rows int) string {
	if rows > 0 && len(lines) > rows {
		lines = lines[:rows]
	}
	return strings.Join(lines, "\n")
}
