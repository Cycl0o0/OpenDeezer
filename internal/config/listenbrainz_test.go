package config

import "testing"

func TestListenBrainzConsent(t *testing.T) {
	SetBaseDir(t.TempDir())
	defer SetBaseDir("")
	if ListenBrainzToken() != "" {
		t.Fatal("enabled without settings")
	}
	for _, input := range []string{`{"token":"abc"}`, `{"enabled":false,"token":"abc"}`, `{"enabled":true,"token":"a\nb"}`, `{"enabled":true,"token":"abc"`, `{"enabled":true}`} {
		if err := WriteFile(listenBrainzFile, input); err != nil {
			t.Fatal(err)
		}
		if ListenBrainzToken() != "" {
			t.Fatal("invalid or disabled settings accepted")
		}
	}
}
