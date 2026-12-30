package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

const listenBrainzFile = "listenbrainz.json"

// ListenBrainzToken fails closed on malformed settings or a missing opt-in.
// The token stays in the private configuration directory.
func ListenBrainzToken() string {
	var c struct {
		Enabled bool   `json:"enabled"`
		Token   string `json:"token"`
	}
	dir, err := Dir()
	if err != nil {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(dir, listenBrainzFile))
	if err != nil || json.Unmarshal(b, &c) != nil || !c.Enabled {
		return ""
	}
	return NormalizeListenBrainzToken(c.Token)
}

// NormalizeListenBrainzToken returns the credential as stored, or empty on invalid input.
func NormalizeListenBrainzToken(s string) string {
	token := strings.TrimSpace(s)
	if len(token) > 256 || strings.IndexFunc(token, func(r rune) bool { return r < 33 || r > 126 }) >= 0 {
		return ""
	}
	return token
}

// SaveListenBrainzToken writes a user-supplied token without logging it or
// including it in errors. Call only on explicit provider opt-in.
func SaveListenBrainzToken(input string) error {
	token := NormalizeListenBrainzToken(input)
	if token == "" {
		return errors.New("invalid ListenBrainz token")
	}
	b, err := json.Marshal(struct {
		Enabled bool   `json:"enabled"`
		Token   string `json:"token"`
	}{true, token})
	if err != nil {
		return err
	}
	return WriteFile(listenBrainzFile, string(b))
}
