package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// lastfmFile holds the Last.fm settings. It can contain the API shared secret,
// so TightenPermissions treats it as a credential.
const lastfmFile = "lastfm.json"
const sharingStage = "listening-staging"

// Lastfm is the Last.fm scrobbling configuration (lastfm.json in the config
// dir), shared across every client like EQ and Media. Its zero value is the
// default: scrobbling off, nothing sent to Last.fm.
type Lastfm struct {
	// Enabled turns scrobbling on. Off by default.
	Enabled bool `json:"enabled"`
	// APIKey and APISecret are the user's own Last.fm API account
	// (https://www.last.fm/api/account/create). OpenDeezer ships none.
	APIKey    string `json:"apiKey"`
	APISecret string `json:"apiSecret"`
}

// HasKey reports whether both halves of the API account are set.
func (l Lastfm) HasKey() bool { return l.APIKey != "" && l.APISecret != "" }

// ErrLastfmConfig is returned when lastfm.json exists but cannot be parsed.
var ErrLastfmConfig = errors.New("lastfm.json is not valid JSON")

// LoadLastfm reads lastfm.json, then lets $OPENDEEZER_LASTFM ("1"/"0"),
// $OPENDEEZER_LASTFM_API_KEY and $OPENDEEZER_LASTFM_API_SECRET override it. A
// missing or unparseable file yields the zero value (scrobbling off).
func LoadLastfm() Lastfm {
	l, _ := loadLastfmFile()
	if v := strings.TrimSpace(os.Getenv("OPENDEEZER_LASTFM")); v != "" {
		l.Enabled = isOn(v)
	}
	if v := strings.TrimSpace(os.Getenv("OPENDEEZER_LASTFM_API_KEY")); v != "" {
		l.APIKey = v
	}
	if v := strings.TrimSpace(os.Getenv("OPENDEEZER_LASTFM_API_SECRET")); v != "" {
		l.APISecret = v
	}
	return l
}

// loadLastfmFile returns what lastfm.json alone says, ignoring the environment.
func loadLastfmFile() (Lastfm, error) {
	var l Lastfm
	s := readFile(lastfmFile)
	if s == "" {
		return l, nil
	}
	if err := json.Unmarshal([]byte(s), &l); err != nil {
		return Lastfm{}, ErrLastfmConfig
	}
	l.APIKey, l.APISecret = strings.TrimSpace(l.APIKey), strings.TrimSpace(l.APISecret)
	return l, nil
}

// SaveLastfmEnabled persists whether scrobbling is on, keeping the API key and
// secret already in lastfm.json. Values that came from the environment are not
// copied into the file. A file that does not parse is left untouched and
// reported, so a hand-edited key is never overwritten.
func SaveLastfmEnabled(on bool) error {
	l, err := loadLastfmFile()
	if err != nil {
		return err
	}
	l.Enabled = on
	return writeLastfm(l)
}

// CheckLastfmCredentials refuses to replace a broken file or an override.
func CheckLastfmCredentials() error {
	if _, err := loadLastfmFile(); err != nil {
		return err
	}
	for _, name := range []string{"OPENDEEZER_LASTFM", "OPENDEEZER_LASTFM_API_KEY", "OPENDEEZER_LASTFM_API_SECRET"} {
		if strings.TrimSpace(os.Getenv(name)) != "" {
			return errors.New("lastfm: settings managed by environment")
		}
	}
	return nil
}

// RemoveLastfmCredentials clears the API account from a private app directory.
func RemoveLastfmCredentials() error {
	if err := CheckLastfmCredentials(); err != nil {
		return err
	}
	dir, err := Dir()
	if err != nil {
		return err
	}
	// A previous process may have died before publishing its atomic rename.
	// Only the disconnect path calls this after its worker has stopped.
	for _, base := range []string{dir, filepath.Join(dir, sharingStage)} {
		entries, err := os.ReadDir(base)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if !entry.Type().IsRegular() {
				continue
			}
			// os.CreateTemp adds a decimal suffix. Leave similarly named
			// hand-edited files, directories and symlinks alone.
			for _, prefix := range []string{lastfmFile, "lastfm-session.json", "lastfm-queue.json"} {
				rest, ok := strings.CutPrefix(entry.Name(), prefix+".tmp")
				if !ok || rest == "" || strings.Trim(rest, "0123456789") != "" {
					continue
				}
				if err := os.Remove(filepath.Join(base, entry.Name())); err != nil && !os.IsNotExist(err) {
					return err
				}
			}
		}
	}
	err = os.Remove(filepath.Join(dir, lastfmFile))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// SaveLastfmCredentials stages the app key and shared secret disabled until a
// session and listener consent have also been saved.
func SaveLastfmCredentials(key, secret string) error {
	if err := CheckLastfmCredentials(); err != nil {
		return err
	}
	l := Lastfm{APIKey: strings.TrimSpace(key), APISecret: strings.TrimSpace(secret)}
	if !l.HasKey() {
		return ErrLastfmConfig
	}
	return writeLastfm(l)
}

func writeLastfm(l Lastfm) error {
	b, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(lastfmFile, string(b)+"\n")
}
