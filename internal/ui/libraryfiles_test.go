package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/i18n"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/impex"
	tea "github.com/charmbracelet/bubbletea"
)

func selectLibraryAction(t *testing.T, m *Model, action menuAction) {
	t.Helper()
	items := m.menuRows()
	m.list.SetItems(items)
	for i, it := range items {
		if it.(row).action == action {
			m.list.Select(i)
			return
		}
	}
	t.Fatalf("menu is missing action %v", action)
}

func TestLibraryActionsSitOnTheHomeMenuOnly(t *testing.T) {
	m := interactionModel(screenMenu)
	selectLibraryAction(t, m, actExportLikes)
	items := m.list.Items()
	var sawPlaylists bool
	for _, it := range items {
		r := it.(row)
		if r.action == actPlaylists {
			sawPlaylists = true
		}
		if sawPlaylists && r.action == actExportLikes {
			break
		}
		if !sawPlaylists && (r.action == actExportLikes || r.action == actBackupLibrary || r.action == actImportPlaylist || r.action == actRestoreLibrary) {
			t.Fatalf("library action %v is before My Playlists", r.action)
		}
	}
	for _, action := range []menuAction{actExportLikes, actBackupLibrary, actImportPlaylist, actRestoreLibrary} {
		selectLibraryAction(t, m, action)
	}

	m.offline = true
	for _, it := range m.menuRows() {
		switch it.(row).action {
		case actExportLikes, actBackupLibrary, actImportPlaylist, actRestoreLibrary:
			t.Fatal("the offline home must not import or export")
		}
	}
}

func TestExportPathIsTheConfirmAndABadExtensionDoesNotRead(t *testing.T) {
	dir := t.TempDir()
	kept := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(kept, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	csvPath := filepath.Join(dir, "liked.csv")

	m := interactionModel(screenMenu)
	selectLibraryAction(t, m, actExportLikes)
	if _, cmd := m.activate(); cmd != nil || m.screen != screenLibraryPath {
		t.Fatalf("opening export should ask for a path, screen=%v cmd=%v", m.screen, cmd)
	}

	// Choosing the extension is not the confirm. Nothing is read yet.
	m.search.SetValue(csvPath)
	if _, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}}); cmd != nil {
		msg := cmd()
		if _, ok := msg.(libResultMsg); ok {
			t.Fatal("typing a path started the export")
		}
	}
	if m.screen != screenLibraryPath {
		t.Fatalf("typing left the prompt, screen=%v", m.screen)
	}
	if _, err := os.Stat(csvPath); !os.IsNotExist(err) {
		t.Fatal("the export file exists before enter")
	}

	if _, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyEsc}); cmd != nil || m.screen != screenMenu {
		t.Fatalf("esc should leave the prompt without a command, screen=%v", m.screen)
	}
	if _, err := os.Stat(csvPath); !os.IsNotExist(err) {
		t.Fatal("esc created an export file")
	}

	selectLibraryAction(t, m, actExportLikes)
	_, _ = m.activate()
	m.search.SetValue(kept)
	if _, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyEnter}); cmd != nil || m.screen != screenLibraryPath {
		t.Fatalf("an unknown extension must stay on the prompt, screen=%v", m.screen)
	}
	if m.status != i18n.T("That format is not CSV, M3U, or JSON.") {
		t.Fatalf("status %q", m.status)
	}
	body, err := os.ReadFile(kept)
	if err != nil || string(body) != "keep" {
		t.Fatalf("bad format rewrote the file: %q %v", body, err)
	}

	m.search.SetValue("")
	if _, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyEnter}); cmd != nil || m.status == "" {
		t.Fatal("an empty path must not start a read")
	}

	m.search.SetValue(csvPath)
	_, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil || m.screen != screenMenu {
		t.Fatalf("enter on a csv path should confirm, screen=%v cmd=%v", m.screen, cmd)
	}
	_, _ = m.Update(cmd())
	if m.status != i18n.T("Not logged in.") {
		t.Fatalf("status %q, want not logged in", m.status)
	}
	if _, err := os.Stat(csvPath); !os.IsNotExist(err) {
		t.Fatal("a logged-out export created a file")
	}
	if strings.Contains(m.status, "not_ready") {
		t.Fatal("the status shows the engine code")
	}
}

func TestBackupAcceptsAnyPathAndDoesNotWriteWhenLoggedOut(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "library.txt")
	m := interactionModel(screenMenu)
	selectLibraryAction(t, m, actBackupLibrary)
	_, _ = m.activate()
	m.search.SetValue(path)
	_, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("a backup path should confirm without a format check")
	}
	_, _ = m.Update(cmd())
	if m.status != i18n.T("Not logged in.") {
		t.Fatalf("status %q", m.status)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("a logged-out backup created a file")
	}
}

func TestImportPreviewWritesOnlyAfterConfirm(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.csv")
	backup := filepath.Join(dir, "library.json")
	if err := os.WriteFile(backup, []byte(`{"likes":[],"playlists":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	m := interactionModel(screenMenu)
	selectLibraryAction(t, m, actImportPlaylist)
	_, _ = m.activate()
	m.search.SetValue(missing)
	_, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("enter should read the path")
	}
	// Esc drops that read. A late result must not open a preview.
	if _, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyEsc}); cmd != nil || m.screen != screenMenu {
		t.Fatalf("esc screen=%v", m.screen)
	}
	_, _ = m.Update(cmd())
	if m.screen != screenMenu || m.status != "" || m.libGen != 0 {
		t.Fatalf("a canceled read stuck: screen=%v status=%q gen=%d", m.screen, m.status, m.libGen)
	}

	selectLibraryAction(t, m, actImportPlaylist)
	_, _ = m.activate()
	m.search.SetValue(backup)
	_, cmd = m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	_, _ = m.Update(cmd())
	if m.screen != screenLibraryPath || m.status != i18n.T("That file could not be read.") {
		t.Fatalf("a backup handed to import: screen=%v status=%q", m.screen, m.status)
	}
	if strings.Contains(m.libraryPathView(20), "bad_file") {
		t.Fatal("the path screen shows the engine code")
	}

	// A file that does not parse leaves the preview that is still on screen.
	m.libGen = 4
	m.libStatus = impex.Status{Gen: 4, Phase: "ready", Name: "Kept", Matched: 2, Kind: "import"}
	m.search.SetValue(missing)
	_, cmd = m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	_, _ = m.Update(cmd())
	if m.screen != screenLibraryPreview || m.libGen != 4 || m.libStatus.Name != "Kept" {
		t.Fatalf("bad file replaced the preview: screen=%v gen=%d name=%q", m.screen, m.libGen, m.libStatus.Name)
	}
	if m.status != i18n.T("That file could not be read.") {
		t.Fatalf("status %q", m.status)
	}
}

func TestRestorePreviewConfirmsAndEmptyStillOffersRestore(t *testing.T) {
	job := impex.NewJob()
	gen := job.BeginRestore(impex.RestorePlan{}, "acct")
	m := interactionModel(screenLibraryPreview)
	m.libJob = job
	m.libGen = gen
	m.libKind = libRestore
	m.libStatus = job.Status()

	view := m.libraryPreviewView(24)
	if !strings.Contains(view, "y "+i18n.T("Restore")) {
		t.Fatalf("an empty backup should offer restore:\n%s", view)
	}
	if strings.Contains(view, "y "+i18n.T("Save")) {
		t.Fatal("a restore offers save")
	}

	_, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if cmd == nil {
		t.Fatal("y should confirm the restore")
	}
	_, _ = m.Update(cmd())
	if job.Status().Phase != "ready" {
		t.Fatalf("confirm wrote with the wrong account: phase=%s", job.Status().Phase)
	}
	if m.libStatus.Phase != "ready" || m.status != i18n.T("The account changed. Nothing more was written.") {
		t.Fatalf("preview changed: phase=%s status=%q", m.libStatus.Phase, m.status)
	}

	if _, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyEnter}); cmd != nil || m.screen != screenLibraryPath || m.libGen != gen {
		t.Fatalf("another file should keep the preview, screen=%v gen=%d", m.screen, m.libGen)
	}
	if _, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyEsc}); cmd != nil || m.screen != screenLibraryPreview {
		t.Fatalf("esc from the path should return to the preview, screen=%v", m.screen)
	}
	if _, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyEsc}); cmd != nil || m.screen != screenMenu || m.libGen != 0 {
		t.Fatalf("closing the preview should drop it, screen=%v gen=%d", m.screen, m.libGen)
	}
	if job.Status().Phase != "ready" {
		t.Fatal("closing the preview wrote the backup")
	}
}

func TestImportPreviewHidesSaveWhenNothingMatches(t *testing.T) {
	job := impex.NewJob()
	gen := job.BeginImport([]impex.Row{{Title: "Nope", NoSearch: true}}, "Mix", "acct", nil)
	st := waitLibrary(t, job, gen)
	if st.Phase != "ready" || st.Matched != 0 {
		t.Fatalf("status %+v", st)
	}
	m := interactionModel(screenLibraryPreview)
	m.libJob = job
	m.libGen = gen
	m.libKind = libImport
	m.libStatus = st
	view := m.libraryPreviewView(24)
	if strings.Contains(view, "y "+i18n.T("Save")) {
		t.Fatalf("zero matches offered save:\n%s", view)
	}
	if !strings.Contains(view, i18n.T("Nothing matched.")) {
		t.Fatalf("view:\n%s", view)
	}
	if _, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}}); cmd != nil {
		t.Fatal("y must not write when nothing matched")
	}
	if job.Status().Phase != "ready" {
		t.Fatal("refused save wrote")
	}

	// A blank title uses the track id. An empty id uses Unknown.
	m.libStatus.Rows = []impex.Line{{ID: "123", Title: "  "}, {Title: ""}}
	m.libStatus.Matched = 1
	named := m.libraryPreviewView(24)
	if !strings.Contains(named, "123") || !strings.Contains(named, i18n.T("Unknown")) {
		t.Fatalf("labels:\n%s", named)
	}

	m.libStatus = impex.Status{
		Gen: gen, Phase: "ready", Kind: "restore", Matched: 1,
		Playlists: []impex.BackupPlaylist{{Name: "  ", Tracks: []impex.BackupTrack{{ID: "5", Title: "T"}}}},
	}
	m.libKind = libRestore
	i18n.SetLocale("fr")
	t.Cleanup(func() { i18n.SetLocale("en") })
	french := m.libraryPreviewView(24)
	if !strings.Contains(french, "Playlist (1)") {
		t.Fatalf("empty playlist name:\n%s", french)
	}
	i18n.SetLocale("es")
	spanish := m.libraryPreviewView(24)
	if !strings.Contains(spanish, "Playlist (1)") {
		t.Fatalf("spanish empty playlist name:\n%s", spanish)
	}
}

func TestLibraryCommitStoresTheTranslatedPlaylistName(t *testing.T) {
	i18n.SetLocale("zh")
	t.Cleanup(func() { i18n.SetLocale("en") })
	got := libraryPlaylistName("  ")
	if got == "" || got == "Playlist" {
		t.Fatalf("commit title %q", got)
	}
	if libraryPlaylistName(" Evening ") != " Evening " {
		t.Fatal("a named playlist was replaced")
	}
}

func TestLibraryRetryUsesTheSameGeneration(t *testing.T) {
	job := impex.NewJob()
	gen := job.BeginRestore(impex.RestorePlan{Likes: []impex.BackupTrack{{ID: "123", Title: "Song"}}}, "acct")
	m := interactionModel(screenLibraryPreview)
	m.libJob = job
	m.libGen = gen
	m.libKind = libRestore
	m.libStatus = impex.Status{Gen: gen, Phase: "error", Error: "canceled", Kind: "restore"}
	if _, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}}); cmd != nil {
		t.Fatal("retry is only for a failed write")
	}
	m.libStatus.Error = "failed"
	view := m.libraryPreviewView(24)
	if !strings.Contains(view, i18n.T("What was already written stays. Retry continues from the item that failed.")) {
		t.Fatalf("view:\n%s", view)
	}
	if strings.Contains(view, "bad_file") {
		t.Fatal("the preview shows an engine code")
	}
	_, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	if cmd == nil {
		t.Fatal("r should retry the same generation")
	}
	_, _ = m.Update(cmd())
	if job.Status().Phase != "ready" || job.Status().Gen != gen {
		t.Fatalf("retry wrote or replaced the generation: %+v", job.Status())
	}
}

func TestLibraryStatusWithoutAPhaseDoesNotReplaceThePreview(t *testing.T) {
	m := interactionModel(screenLibraryPreview)
	m.libGen = 9
	m.libKind = libImport
	m.libJob = impex.NewJob()
	m.libStatus = impex.Status{Gen: 9, Phase: "ready", Name: "Kept", Matched: 2, Kind: "import"}
	if m.takeLibraryStatus(impex.Status{}) {
		t.Fatal("an empty phase was accepted")
	}
	if m.libStatus.Name != "Kept" {
		t.Fatal("an empty phase replaced the preview")
	}
	_, _ = m.Update(libPollMsg{gen: 3})
	if m.libStatus.Name != "Kept" {
		t.Fatal("a poll for another generation replaced the preview")
	}
	_, _ = m.Update(libCommitMsg{gen: 9, err: &impex.Error{Code: "profile"}})
	if m.libStatus.Name != "Kept" || m.libStatus.Phase != "ready" {
		t.Fatalf("a commit that did not change the job replaced the preview: %+v", m.libStatus)
	}
	if m.status != i18n.T("The account changed. Nothing more was written.") {
		t.Fatalf("status %q", m.status)
	}

	if got := libraryDoneSentence(libRestore, impex.Status{Matched: 0}); got != i18n.T("Nothing to write.") {
		t.Fatalf("empty restore said %q", got)
	}
	if got := libraryDoneSentence(libRestore, impex.Status{Matched: 1}); got != i18n.T("Restored liked songs and playlists.") {
		t.Fatalf("restore said %q", got)
	}
}

func TestLibraryPollShowsAResolvedPreview(t *testing.T) {
	job := impex.NewJob()
	gen := job.BeginImport([]impex.Row{{ID: "123", Title: ""}}, "", "acct", nil)
	st := waitLibrary(t, job, gen)
	if st.Matched != 1 {
		t.Fatalf("matched %d", st.Matched)
	}
	m := interactionModel(screenLibraryPreview)
	m.libJob = job
	m.libGen = gen
	m.libKind = libImport
	m.loading = true
	_, cmd := m.Update(libPollMsg{gen: gen})
	if cmd != nil {
		t.Fatal("a finished preview should stop polling")
	}
	view := m.libraryPreviewView(24)
	if !strings.Contains(view, "123") || !strings.Contains(view, "y "+i18n.T("Save")) {
		t.Fatalf("view:\n%s", view)
	}
	if strings.Contains(view, i18n.T("Nothing matched.")) {
		t.Fatal("a match said nothing matched")
	}
}

func waitLibrary(t *testing.T, job *impex.Job, gen int64) impex.Status {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		st := job.Status()
		if st.Gen == gen && (st.Phase == "ready" || st.Phase == "error" || st.Phase == "done") {
			return st
		}
		if time.Now().After(deadline) {
			t.Fatalf("preview %d stayed %q", gen, st.Phase)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
