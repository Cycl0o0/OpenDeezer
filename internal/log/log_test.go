package log

import (
	"bytes"
	"strings"
	"testing"
)

func TestLevelFiltering(t *testing.T) {
	var buf bytes.Buffer
	SetOutput(&buf)
	SetLevel(LevelWarn)
	t.Cleanup(func() { SetOutput(discardReset()); SetLevel(LevelInfo) })

	Debug("d")
	Info("i")
	Warn("w-%d", 1)
	Error("e")

	out := buf.String()
	if strings.Contains(out, "d") && strings.Contains(out, "[DEBUG]") {
		t.Error("debug should be filtered at LevelWarn")
	}
	if strings.Contains(out, "[INFO]") {
		t.Error("info should be filtered at LevelWarn")
	}
	if !strings.Contains(out, "[WARN] w-1") {
		t.Errorf("warn missing: %q", out)
	}
	if !strings.Contains(out, "[ERROR] e") {
		t.Errorf("error missing: %q", out)
	}
}

func TestParseLevel(t *testing.T) {
	cases := map[string]Level{
		"debug": LevelDebug, "INFO": LevelInfo, "warn": LevelWarn,
		"error": LevelError, "off": LevelOff, "bogus": LevelInfo,
		"Debug": LevelDebug, "Warn": LevelWarn, "WARNING": LevelWarn,
		"Off": LevelOff,
	}
	for in, want := range cases {
		if got := ParseLevel(in); got != want {
			t.Errorf("ParseLevel(%q) = %v, want %v", in, got, want)
		}
	}
	// Surrounding whitespace is trimmed (kept out of the map above so the
	// linter doesn't flag a whitespace-only-differing key).
	if got := ParseLevel(" info "); got != LevelInfo {
		t.Errorf("ParseLevel with surrounding spaces = %v, want %v", got, LevelInfo)
	}
}

func TestLevelOffSilencesAll(t *testing.T) {
	var buf bytes.Buffer
	SetOutput(&buf)
	SetLevel(LevelOff)
	t.Cleanup(func() { SetOutput(discardReset()); SetLevel(LevelInfo) })
	Error("should-not-appear")
	if buf.Len() != 0 {
		t.Errorf("LevelOff should silence everything, got %q", buf.String())
	}
}

// discardReset returns a throwaway writer to detach the test buffer.
func discardReset() *bytes.Buffer { return &bytes.Buffer{} }

func TestSecretsNeverReachTheLog(t *testing.T) {
	arl := strings.Repeat("0a", 96)
	for in, want := range map[string]string{
		`Post "https://x/gw?method=a&api_token=s3cr.et~x&cid=1": EOF`: `Post "https://x/gw?method=a&api_token=[redacted]&cid=1": EOF`,
		"cookie arl=abc; sid=def":                                     "cookie arl=[redacted]; sid=[redacted]",
		`{"license_token":"AAA","n":1}`:                               `{"license_token":"[redacted]","n":1}`,
		"GET /events?session=0123":                                    "GET /events?session=[redacted]",
		"X-OpenDeezer-Token: deadbeef01":                              "X-OpenDeezer-Token: [redacted]",
		"X-OpenDeezer-Session: cafebabe02":                            "X-OpenDeezer-Session: [redacted]",
		"Authorization: Bearer eyJsecret.tok":                         "Authorization: Bearer [redacted]",
		`{"token":"0123456789abcdef","id":"ab"}`:                      `{"token":"[redacted]","id":"ab"}`,
		"got " + arl:                                                  "got [redacted]",
		"track 3135556 at 10:42":                                      "track 3135556 at 10:42",
		"missing license or track token":                              "missing license or track token",
		"early start, inside=1":                                       "early start, inside=1",
	} {
		if got := Redact(in); got != want {
			t.Errorf("Redact(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestRedact: text that leaves the process outside the log gets the same masking
// as a log line.
func TestRedact(t *testing.T) {
	in := `Post "https://www.deezer.com/ajax/gw-light.php?method=song.getData&api_token=dummy-token-123": no such host`
	got := Redact(in)
	if strings.Contains(got, "dummy-token-123") {
		t.Errorf("Redact kept the token: %q", got)
	}
	if !strings.Contains(got, "method=song.getData") || !strings.Contains(got, "no such host") {
		t.Errorf("Redact dropped the rest of the message: %q", got)
	}
}
