package impex

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/fetch"
)

// Row is one imported playlist line, before resolution against Deezer.
// ID, when set, is a Deezer track id from a file this app wrote. NoSearch
// marks a JSON row that must not be looked up by title.
type Row struct {
	ID       string
	Title    string
	Artist   string
	Album    string
	ISRC     string
	NoSearch bool
}

// maxImportBytes bounds an import file: far beyond any real playlist.
const maxImportBytes = 32 << 20

// ParseCSV reads a playlist from r. Two formats are accepted:
//
//   - CSV with an Exportify-style header (Track Name / Artist Name(s) /
//     Album Name / ISRC, with common aliases like Title/Artist/Album), in any
//     column order, extra columns ignored;
//   - a plain text fallback: one "Artist - Title" per line (comment lines
//     starting with '#' — e.g. an M3U's directives — and blank lines are
//     skipped; a line without " - " becomes a title-only row).
//
// Rows without a title are dropped. An input yielding no rows is an error.
func ParseCSV(r io.Reader) ([]Row, error) {
	data, err := fetch.ReadAll(r, maxImportBytes)
	if err != nil {
		return nil, err
	}
	if rows, ok := parseHeaderedCSV(data); ok {
		return rows, nil
	}
	rows := parsePlainLines(data)
	if len(rows) == 0 {
		return nil, fmt.Errorf("no tracks found in input")
	}
	return rows, nil
}

// header aliases, all matched lowercase/trimmed.
var (
	titleCols  = map[string]bool{"track name": true, "title": true, "name": true, "track": true, "song": true}
	artistCols = map[string]bool{"artist name(s)": true, "artist name": true, "artist": true, "artists": true, "artist(s)": true}
	albumCols  = map[string]bool{"album name": true, "album": true}
	isrcCols   = map[string]bool{"isrc": true}
)

// parseHeaderedCSV returns (rows, true) when data is a CSV whose first record
// contains a recognizable title column; (nil, false) otherwise so the caller
// can fall back to plain-text parsing.
func parseHeaderedCSV(data []byte) ([]Row, bool) {
	cr := csv.NewReader(strings.NewReader(string(data)))
	cr.FieldsPerRecord = -1 // tolerate ragged rows
	cr.LazyQuotes = true

	header, err := cr.Read()
	if err != nil {
		return nil, false
	}
	titleIdx, artistIdx, albumIdx, isrcIdx := -1, -1, -1, -1
	for i, h := range header {
		key := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(h, "\uFEFF")))
		switch {
		case titleCols[key] && titleIdx < 0:
			titleIdx = i
		case artistCols[key] && artistIdx < 0:
			artistIdx = i
		case albumCols[key] && albumIdx < 0:
			albumIdx = i
		case isrcCols[key] && isrcIdx < 0:
			isrcIdx = i
		}
	}
	if titleIdx < 0 {
		return nil, false
	}
	at := func(rec []string, i int) string {
		if i < 0 || i >= len(rec) {
			return ""
		}
		return fromCSVText(strings.TrimSpace(rec[i]))
	}
	var rows []Row
	for {
		rec, err := cr.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			continue // skip a malformed record rather than losing the rest
		}
		row := Row{
			Title:  at(rec, titleIdx),
			Artist: at(rec, artistIdx),
			Album:  at(rec, albumIdx),
			ISRC:   at(rec, isrcIdx),
		}
		if row.Title == "" {
			continue
		}
		rows = append(rows, row)
	}
	return rows, true
}

// parsePlainLines parses the "Artist - Title" text fallback.
func parsePlainLines(data []byte) []Row {
	var rows []Row
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		artist, title, found := strings.Cut(line, " - ")
		if !found {
			rows = append(rows, Row{Title: line})
			continue
		}
		artist, title = strings.TrimSpace(artist), strings.TrimSpace(title)
		if title == "" {
			title, artist = artist, ""
		}
		if title == "" {
			continue
		}
		rows = append(rows, Row{Title: title, Artist: artist})
	}
	return rows
}

// ParsePlaylist reads a playlist file. CSV and plain text match ParseCSV.
// A JSON playlist this app wrote keeps each track id and does not ask for a
// title search. An extended M3U keeps a Deezer track URL as an id. A library
// backup is refused so it is restored on the backup path instead.
func ParsePlaylist(r io.Reader) (name string, rows []Row, err error) {
	data, err := fetch.ReadAll(r, maxImportBytes)
	if err != nil {
		return "", nil, err
	}
	data = bytes.TrimPrefix(bytes.TrimSpace(data), []byte("\uFEFF"))
	if len(data) == 0 {
		return "", nil, fmt.Errorf("no tracks found in input")
	}
	if data[0] == '{' {
		return parseJSONPlaylist(data)
	}
	if bytes.HasPrefix(data, []byte("#EXTM3U")) {
		return parseM3U(data)
	}
	rows, err = ParseCSV(bytes.NewReader(data))
	return "", rows, err
}

func parseJSONPlaylist(data []byte) (string, []Row, error) {
	var doc struct {
		Name      string          `json:"name"`
		Tracks    json.RawMessage `json:"tracks"`
		Likes     json.RawMessage `json:"likes"`
		Playlists json.RawMessage `json:"playlists"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return "", nil, err
	}
	if len(bytes.TrimSpace(doc.Tracks)) == 0 && (len(doc.Likes) > 0 || len(doc.Playlists) > 0) {
		return "", nil, fmt.Errorf("that file is a library backup")
	}
	if len(bytes.TrimSpace(doc.Tracks)) == 0 || string(bytes.TrimSpace(doc.Tracks)) == "null" {
		return "", nil, fmt.Errorf("no tracks found in input")
	}
	var tracks []struct {
		ID      string   `json:"id"`
		Title   string   `json:"title"`
		Artists []string `json:"artists"`
		Album   string   `json:"album"`
	}
	if err := json.Unmarshal(doc.Tracks, &tracks); err != nil {
		return "", nil, err
	}
	rows := make([]Row, 0, len(tracks))
	for _, t := range tracks {
		if strings.TrimSpace(t.Title) == "" && strings.TrimSpace(t.ID) == "" {
			continue
		}
		rows = append(rows, Row{
			ID:       strings.TrimSpace(t.ID),
			Title:    t.Title,
			Artist:   strings.Join(t.Artists, ", "),
			Album:    t.Album,
			NoSearch: true,
		})
	}
	if len(rows) == 0 {
		return "", nil, fmt.Errorf("no tracks found in input")
	}
	return doc.Name, rows, nil
}

func parseM3U(data []byte) (string, []Row, error) {
	var name, label string
	var rows []Row
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#") {
			if rest, ok := strings.CutPrefix(line, "#PLAYLIST:"); ok {
				name = strings.TrimSpace(rest)
			} else if rest, ok := strings.CutPrefix(line, "#EXTINF:"); ok {
				_, label, _ = strings.Cut(rest, ",")
				label = strings.TrimSpace(label)
			}
			continue
		}
		artist, title := "", label
		if a, ti, ok := strings.Cut(label, " - "); ok {
			artist, title = strings.TrimSpace(a), strings.TrimSpace(ti)
		}
		label = ""
		if link, err := deezer.ParseLink(line); err == nil && link.Kind == "track" {
			rows = append(rows, Row{ID: link.ID, Title: title, Artist: artist})
			continue
		}
		if title == "" {
			title = line
		}
		if title == "" {
			continue
		}
		rows = append(rows, Row{Title: title, Artist: artist})
	}
	if len(rows) == 0 {
		return "", nil, fmt.Errorf("no tracks found in input")
	}
	return name, rows, nil
}
