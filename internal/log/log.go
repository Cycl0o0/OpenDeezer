// Package log is a tiny leveled logger for OpenDeezer. It writes to an
// io.Writer (a file in normal use) rather than stdout/stderr so it never
// corrupts the Bubble Tea TUI. Levels are filtered by SetLevel.
package log

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

// Level is a severity threshold.
type Level int

const (
	LevelDebug Level = iota
	LevelInfo
	LevelWarn
	LevelError
	LevelOff
)

func (l Level) String() string {
	switch l {
	case LevelDebug:
		return "DEBUG"
	case LevelInfo:
		return "INFO"
	case LevelWarn:
		return "WARN"
	case LevelError:
		return "ERROR"
	default:
		return "OFF"
	}
}

// ParseLevel maps a name (case-insensitive) to a Level; unknown => LevelInfo.
func ParseLevel(s string) Level {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "debug":
		return LevelDebug
	case "info":
		return LevelInfo
	case "warn", "warning":
		return LevelWarn
	case "error":
		return LevelError
	case "off", "none":
		return LevelOff
	default:
		return LevelInfo
	}
}

var (
	mu    sync.Mutex
	out   io.Writer = io.Discard
	level           = LevelInfo
)

// SetOutput directs log lines to w.
func SetOutput(w io.Writer) {
	mu.Lock()
	out = w
	mu.Unlock()
}

// SetLevel sets the minimum level that is emitted.
func SetLevel(l Level) {
	mu.Lock()
	level = l
	mu.Unlock()
}

// OpenFile points logging at <dir>/opendeezer.log (appended, 0600), honoring the
// OPENDEEZER_LOG env var ("debug"/"info"/...) for the level. Returns the file so
// the caller can Close it; logging is a no-op (discard) on failure.
func OpenFile(dir string) (*os.File, error) {
	if v := os.Getenv("OPENDEEZER_LOG"); v != "" {
		SetLevel(ParseLevel(v))
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "opendeezer.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return nil, err
	}
	SetOutput(f)
	return f, nil
}

// secrets matches credentials by the name they travel under. Go's network errors
// quote the whole request URL, so api_token reaches the log without anyone
// passing it on purpose. An ARL is also recognised bare, by its length.
var secrets = regexp.MustCompile(
	`(?i)\b((?:arl|sid|api_token|license_token|track_token|session|x-opendeezer-token|x-opendeezer-session|authorization|token)(?:=|"?\s*:\s*"?(?:Bearer\s+)?))[^&\s"';,}\])]+` +
		`|\b[0-9a-f]{128,}\b`)

// Redact returns s with the credentials in it masked. Everything logged goes through
// it. Use it for error text that leaves the process another way, such as the answer to
// a controller or a diagnostic shown in a settings screen.
func Redact(s string) string { return secrets.ReplaceAllString(s, "${1}[redacted]") }

func logf(l Level, format string, args ...any) {
	mu.Lock()
	defer mu.Unlock()
	if l < level || level == LevelOff {
		return
	}
	fmt.Fprintf(out, "[%s] %s\n", l, Redact(fmt.Sprintf(format, args...)))
}

// Debug / Info / Warn / Error emit at their level.
func Debug(format string, args ...any) { logf(LevelDebug, format, args...) }
func Info(format string, args ...any)  { logf(LevelInfo, format, args...) }
func Warn(format string, args ...any)  { logf(LevelWarn, format, args...) }
func Error(format string, args ...any) { logf(LevelError, format, args...) }
