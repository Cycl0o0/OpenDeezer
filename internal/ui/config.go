package ui

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
)

// configDir is ~/.config/opendeezer.
func configDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "opendeezer"), nil
}

// LoadARL resolves the Deezer ARL from, in order: $DEEZER_ARL, then
// ~/.config/opendeezer/arl.txt. Returns "" if neither is set.
func LoadARL() string {
	if v := strings.TrimSpace(os.Getenv("DEEZER_ARL")); v != "" {
		return v
	}
	dir, err := configDir()
	if err != nil {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(dir, "arl.txt"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// SaveARL writes the ARL to ~/.config/opendeezer/arl.txt (0600).
func SaveARL(arl string) error {
	// Replaces the file, so one an older version left readable ends up private too.
	return config.WriteFile("arl.txt", strings.TrimSpace(arl)+"\n")
}

// LoadQuality reads the persisted quality level: 0=Normal, 1=High, 2=HiFi.
func LoadQuality() int {
	dir, err := configDir()
	if err != nil {
		return 0
	}
	b, err := os.ReadFile(filepath.Join(dir, "quality.txt"))
	if err != nil {
		return 0
	}
	switch strings.TrimSpace(string(b)) {
	case "high":
		return 1
	case "hifi", "flac", "lossless":
		return 2
	default:
		return 0
	}
}

// SaveQuality persists the quality level (0..2).
func SaveQuality(level int) error {
	dir, err := configDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	v := "normal"
	switch level {
	case 1:
		v = "high"
	case 2:
		v = "hifi"
	}
	return os.WriteFile(filepath.Join(dir, "quality.txt"), []byte(v+"\n"), 0600)
}

// boolFile reads a "1"/"0" toggle file (default false).
func boolFile(name string) bool {
	dir, err := configDir()
	if err != nil {
		return false
	}
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(b)) == "1"
}

func saveBoolFile(name string, v bool) error {
	dir, err := configDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	s := "0"
	if v {
		s = "1"
	}
	return os.WriteFile(filepath.Join(dir, name), []byte(s+"\n"), 0600)
}

// LoadReplayGain / SaveReplayGain persist the loudness-normalization toggle.
func LoadReplayGain() bool        { return boolFile("replaygain.txt") }
func SaveReplayGain(v bool) error { return saveBoolFile("replaygain.txt", v) }

// LoadGapless / SaveGapless persist the gapless toggle (default: on).
func LoadGapless() bool {
	dir, err := configDir()
	if err != nil {
		return true
	}
	b, err := os.ReadFile(filepath.Join(dir, "gapless.txt"))
	if err != nil {
		return true // default on
	}
	return strings.TrimSpace(string(b)) != "0"
}
func SaveGapless(v bool) error { return saveBoolFile("gapless.txt", v) }

// LoadCrossfadeMS / SaveCrossfadeMS persist the crossfade duration in ms.
func LoadCrossfadeMS() int {
	dir, err := configDir()
	if err != nil {
		return 0
	}
	b, err := os.ReadFile(filepath.Join(dir, "crossfade.txt"))
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	if n < 0 {
		n = 0
	}
	return n
}
func SaveCrossfadeMS(ms int) error {
	if ms < 0 {
		ms = 0
	}
	return saveStringFile("crossfade.txt", strconv.Itoa(ms))
}

func saveStringFile(name, v string) error {
	dir, err := configDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, name), []byte(v+"\n"), 0600)
}

// ControlConfig holds the control-API settings (remote control + MCP).
type ControlConfig = config.Control

// LoadControl reads the control-API config every client shares.
func LoadControl() ControlConfig { return config.LoadControl() }

// isLoopbackAddr reports whether a host:port binds only the loopback interface.
func isLoopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	switch host {
	case "", "0.0.0.0", "::":
		return false // wildcard = all interfaces
	case "localhost":
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

// LoadDiscordAppID returns the Discord application id for Rich Presence, from
// $OPENDEEZER_DISCORD_APP_ID or ~/.config/opendeezer/discord-app-id.txt. Empty
// disables the feature.
func LoadDiscordAppID() string {
	if v := strings.TrimSpace(os.Getenv("OPENDEEZER_DISCORD_APP_ID")); v != "" {
		return v
	}
	dir, err := configDir()
	if err != nil {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(dir, "discord-app-id.txt"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// LoadAudioDevice / SaveAudioDevice persist the selected output device id.
func LoadAudioDevice() string {
	dir, err := configDir()
	if err != nil {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(dir, "device.txt"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
func SaveAudioDevice(id string) error { return saveStringFile("device.txt", id) }

// LoadLastPeer / SaveLastPeer remember the last remote-control peer address so
// the connect screen can prefill it.
func LoadLastPeer() string {
	dir, err := configDir()
	if err != nil {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(dir, "remote-peer.txt"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
func SaveLastPeer(addr string) error { return saveStringFile("remote-peer.txt", addr) }

// LoadTheme returns the saved theme name ("" if none).
func LoadTheme() string {
	dir, err := configDir()
	if err != nil {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(dir, "theme.txt"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// SaveTheme persists the theme name.
func SaveTheme(name string) error {
	dir, err := configDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "theme.txt"), []byte(name+"\n"), 0600)
}
