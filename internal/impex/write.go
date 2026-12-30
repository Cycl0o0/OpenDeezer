package impex

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
)

// Exporter is one of the playlist writers. An unknown format is bad_format
// and does not open a file.
func Exporter(format string) (func(io.Writer, string, []deezer.Track) error, error) {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "csv":
		return ExportCSV, nil
	case "m3u":
		return ExportM3U, nil
	case "json":
		return ExportJSON, nil
	default:
		return nil, &Error{Code: "bad_format"}
	}
}

// WriteAtomic writes to a sibling temporary file and replaces path only after
// write and close succeed. A failure leaves an existing path as it was.
func WriteAtomic(path string, write func(io.Writer) error) error {
	if strings.TrimSpace(path) == "" {
		return &Error{Code: "bad_file"}
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".opendeezer-*")
	if err != nil {
		return &Error{Code: "failed"}
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }()
	err = write(f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		var coded *Error
		if errors.As(err, &coded) {
			return err
		}
		return &Error{Code: "failed"}
	}
	if err := os.Rename(tmp, path); err != nil {
		return &Error{Code: "failed"}
	}
	return nil
}
