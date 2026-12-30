package ui

import (
	"strconv"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
)

// The settings of the terminal app, one small file each in the configuration
// directory all clients share.

// LoadQuality reads the persisted quality level: 0=Normal, 1=High, 2=HiFi.
func LoadQuality() int {
	switch config.ReadFile("quality.txt") {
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
	v := "normal"
	switch level {
	case 1:
		v = "high"
	case 2:
		v = "hifi"
	}
	return saveStringFile("quality.txt", v)
}

func saveBoolFile(name string, v bool) error {
	if v {
		return saveStringFile(name, "1")
	}
	return saveStringFile(name, "0")
}

func saveStringFile(name, v string) error { return config.WriteFile(name, v+"\n") }

// LoadReplayGain / SaveReplayGain persist the loudness-normalization toggle.
func LoadReplayGain() bool        { return config.ReadFile("replaygain.txt") == "1" }
func SaveReplayGain(v bool) error { return saveBoolFile("replaygain.txt", v) }

// LoadGapless / SaveGapless persist the gapless toggle (default: on).
func LoadGapless() bool        { return config.ReadFile("gapless.txt") != "0" }
func SaveGapless(v bool) error { return saveBoolFile("gapless.txt", v) }

// LoadCrossfadeMS / SaveCrossfadeMS persist the crossfade duration in ms.
func LoadCrossfadeMS() int {
	n, _ := strconv.Atoi(config.ReadFile("crossfade.txt"))
	return max(n, 0)
}
func SaveCrossfadeMS(ms int) error {
	return saveStringFile("crossfade.txt", strconv.Itoa(max(ms, 0)))
}

// ControlConfig holds the control-API settings (remote control + MCP).
type ControlConfig = config.Control

// LoadControl reads the control-API config every client shares.
func LoadControl() ControlConfig { return config.LoadControl() }

// isLoopbackAddr reports whether a host:port binds only the loopback interface.
func isLoopbackAddr(addr string) bool { return config.IsLoopbackAddr(addr) }

// LoadAudioDevice / SaveAudioDevice persist the selected output device id.
func LoadAudioDevice() string         { return config.ReadFile("device.txt") }
func SaveAudioDevice(id string) error { return saveStringFile("device.txt", id) }

// LoadLastPeer / SaveLastPeer remember the last remote-control peer address so
// the connect screen can prefill it.
func LoadLastPeer() string           { return config.ReadFile("remote-peer.txt") }
func SaveLastPeer(addr string) error { return saveStringFile("remote-peer.txt", addr) }

// LoadTheme / SaveTheme persist the theme name ("" if none).
func LoadTheme() string           { return config.ReadFile("theme.txt") }
func SaveTheme(name string) error { return saveStringFile("theme.txt", name) }
