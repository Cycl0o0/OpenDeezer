package history

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Export formats.
const (
	CSV  = "csv"
	JSON = "json"
)

// SinceDays is the start of a period of n days that ends now, or the zero time
// (all history) when n is not positive.
func SinceDays(n int) time.Time {
	if n <= 0 {
		return time.Time{}
	}
	return time.Now().AddDate(0, 0, -n)
}

// Export returns the listener's plays since the given time (zero time = all
// history), oldest first. JSON has the shape of Entry, without the listener;
// CSV has local times and is meant for a spreadsheet.
func (s *Store) Export(format string, since time.Time) ([]byte, error) {
	return s.export(nil, format, since)
}

// ExportFor is Export for this listener. It fails when the store has gone over to
// somebody else, so that a request that had to wait does not get their plays.
func (s *Store) ExportFor(owner, format string, since time.Time) ([]byte, error) {
	return s.export(&owner, format, since)
}

func (s *Store) export(owner *string, format string, since time.Time) ([]byte, error) {
	if err := s.load(); err != nil {
		return nil, err
	}
	cut := sinceUnix(since)
	entries := []Entry{}
	s.mu.RLock()
	if owner != nil && (*owner == "" || !s.scoped || *owner != s.owner) {
		s.mu.RUnlock()
		return nil, errors.New("history: another listener is logged in")
	}
	for _, e := range s.entries {
		if s.visibleLocked(e) && e.StartedAt >= cut {
			entries = append(entries, e)
		}
	}
	s.mu.RUnlock()
	switch format {
	case CSV:
		return exportCSV(entries)
	case JSON:
		return json.MarshalIndent(PublicEntries(entries), "", "  ")
	}
	return nil, fmt.Errorf("history: unknown export format %q", format)
}

// ExportFile writes the export to path: JSON when it ends in .json, else CSV.
func (s *Store) ExportFile(path string, since time.Time) error {
	return s.exportFile(nil, path, since)
}

// ExportFileFor is ExportFile for this listener. When the store has gone over to
// somebody else it fails and leaves the file as it is.
func (s *Store) ExportFileFor(owner, path string, since time.Time) error {
	return s.exportFile(&owner, path, since)
}

func (s *Store) exportFile(owner *string, path string, since time.Time) error {
	format := CSV
	if strings.EqualFold(filepath.Ext(path), ".json") {
		format = JSON
	}
	b, err := s.export(owner, format, since)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

func exportCSV(entries []Entry) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString("\ufeff") // without it, Excel reads the accents wrong
	w := csv.NewWriter(&b)
	_ = w.Write([]string{"played_at", "title", "artist", "album", "kind", "seconds", "track_id"})
	for _, e := range entries {
		kind := e.Kind
		if kind == "" {
			kind = KindTrack
		}
		_ = w.Write([]string{
			time.Unix(e.StartedAt, 0).Format("2006-01-02 15:04:05"),
			plainCell(e.Title), plainCell(e.Artist), plainCell(e.Album), kind,
			strconv.FormatInt(e.DurationPlayedSec, 10), plainCell(e.TrackID),
		})
	}
	w.Flush()
	return b.Bytes(), w.Error()
}

// plainCell keeps a spreadsheet from running a title as a formula: anybody can
// publish a song called "=HYPERLINK(…)".
func plainCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}
