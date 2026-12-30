package ui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
)

func TestSettingsStartWithTheirDefaults(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("AppData", t.TempDir())
	if LoadQuality() != 0 || LoadReplayGain() || !LoadGapless() || LoadCrossfadeMS() != 0 ||
		LoadAudioDevice() != "" || LoadLastPeer() != "" || LoadTheme() != "" {
		t.Errorf("defaults: %v %v %v %v %q %q %q", LoadQuality(), LoadReplayGain(), LoadGapless(),
			LoadCrossfadeMS(), LoadAudioDevice(), LoadLastPeer(), LoadTheme())
	}
	if err := SaveGapless(false); err != nil {
		t.Fatal(err)
	}
	if LoadGapless() {
		t.Error("gapless is still on")
	}
	if err := SaveCrossfadeMS(-5); err != nil || LoadCrossfadeMS() != 0 {
		t.Errorf("crossfade -5: %v, %d", err, LoadCrossfadeMS())
	}
	// The files keep the form earlier versions read.
	dir, err := config.Dir()
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveQuality(2); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "quality.txt")); err != nil || string(b) != "hifi\n" {
		t.Errorf("quality.txt = %q, %v", b, err)
	}
}
