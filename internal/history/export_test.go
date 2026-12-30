package history

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func exportStore(t *testing.T) *Store {
	t.Helper()
	s := testStore(t)
	s.SetOwner("me")
	now := time.Now()
	for _, e := range []Entry{
		{TrackID: "1", Title: "Old", Artist: "A", StartedAt: now.AddDate(0, 0, -40).Unix(), DurationPlayedSec: 10},
		{TrackID: "2", Title: `=HYPERLINK("http://x")`, Artist: "Bé, C", Album: "+44", StartedAt: now.AddDate(0, 0, -10).Unix(), DurationPlayedSec: 20},
		{TrackID: "3", Title: "Talk", Artist: "Show", Kind: KindEpisode, StartedAt: now.Add(-time.Hour).Unix(), DurationPlayedSec: 30},
	} {
		if err := s.Record(e); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.RecordFor("someone else", Entry{TrackID: "9", Title: "Private", StartedAt: now.Unix()}); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestExportCSV(t *testing.T) {
	s := exportStore(t)
	b, err := s.Export(CSV, SinceDays(30))
	if err != nil {
		t.Fatal(err)
	}
	rest, ok := bytes.CutPrefix(b, []byte("\ufeff"))
	if !ok {
		t.Error("no byte order mark: Excel would read the accents wrong")
	}
	rows, err := csv.NewReader(bytes.NewReader(rest)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 {
		t.Fatalf("rows = %q, want the header and the two plays of the last 30 days", rows)
	}
	song, episode := rows[1], rows[2]
	if song[1] != `'=HYPERLINK("http://x")` || song[3] != "'+44" {
		t.Errorf("a title can run as a formula: %q", song)
	}
	if song[2] != "Bé, C" || song[4] != "track" || song[5] != "20" || song[6] != "2" {
		t.Errorf("song = %q", song)
	}
	if episode[4] != "episode" {
		t.Errorf("episode = %q", episode)
	}
	at, err := time.ParseInLocation("2006-01-02 15:04:05", episode[0], time.Local)
	if err != nil || time.Since(at) > 2*time.Hour || time.Since(at) < 0 {
		t.Errorf("played_at = %q (%v), want an hour ago in local time", episode[0], err)
	}
}

func TestExportJSON(t *testing.T) {
	b, err := exportStore(t).Export(JSON, SinceDays(0))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "owner") {
		t.Error("the listener's key left the store")
	}
	var es []Entry
	if err := json.Unmarshal(b, &es); err != nil {
		t.Fatal(err)
	}
	if len(es) != 3 || es[0].TrackID != "1" || es[1].Title != `=HYPERLINK("http://x")` {
		t.Fatalf("entries = %+v, want all three as they are, oldest first", es)
	}
	if b, _ := testStore(t).Export(JSON, time.Time{}); string(b) != "[]" {
		t.Errorf("empty history = %s, want []", b)
	}
}

func TestExportFile(t *testing.T) {
	s, dir := exportStore(t), t.TempDir()
	for name, start := range map[string]string{"h.csv": "\ufeffplayed_at,", "h.JSON": "[", "noext": "\ufeffplayed_at,"} {
		path := filepath.Join(dir, name)
		if err := s.ExportFile(path, time.Time{}); err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(path); !strings.HasPrefix(string(b), start) {
			t.Errorf("%s starts with %.20q, want %q", name, b, start)
		}
	}
	if err := s.ExportFile(filepath.Join(dir, "missing", "h.csv"), time.Time{}); err == nil {
		t.Error("a folder that does not exist must be an error")
	}
	if _, err := s.Export("xml", time.Time{}); err == nil {
		t.Error("an unknown format must be an error")
	}
}

// A request that had to wait until somebody else logged in does not get their plays,
// and leaves the file that is there.
func TestExportForItsListener(t *testing.T) {
	s := exportStore(t)
	path := filepath.Join(t.TempDir(), "history.json")
	if err := s.ExportFileFor("me", path, time.Time{}); err != nil {
		t.Fatal(err)
	}
	mine, err := os.ReadFile(path)
	if err != nil || !bytes.Contains(mine, []byte("Talk")) || bytes.Contains(mine, []byte("Private")) {
		t.Fatalf("own export: %s (%v)", mine, err)
	}
	s.SetOwner("someone else")
	for _, owner := range []string{"me", ""} {
		if b, err := s.ExportFor(owner, JSON, time.Time{}); err == nil {
			t.Errorf("%q got %s", owner, b)
		}
		if s.ExportFileFor(owner, path, time.Time{}) == nil {
			t.Errorf("%q got a file", owner)
		}
	}
	if now, _ := os.ReadFile(path); !bytes.Equal(now, mine) {
		t.Errorf("the file is now %s", now)
	}
	s.SetOwner("")
	if _, err := s.ExportFor("", JSON, time.Time{}); err == nil {
		t.Error("an export for nobody")
	}
}
