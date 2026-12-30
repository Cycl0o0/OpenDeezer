// Package testhome keeps tests away from the settings of the OpenDeezer that is
// installed on the same machine.
package testhome

import (
	"log"
	"os"
	"testing"
)

// Run runs the tests with an empty home folder. Call it from TestMain in every
// package whose tests can save a setting. What must be opened in that folder, before
// a test chooses another one for its settings, goes in first.
func Run(m *testing.M, first ...func()) {
	dir, err := os.MkdirTemp("", "opendeezer-test-home-")
	if err != nil {
		log.Fatal(err)
	}
	// What os.UserConfigDir, UserCacheDir and UserHomeDir read, on every system.
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "AppData", "LocalAppData", "USERPROFILE"} {
		if err := os.Setenv(name, dir); err != nil {
			_ = os.RemoveAll(dir)
			log.Fatal(err)
		}
	}
	defer func() { _ = os.RemoveAll(dir) }()
	for _, f := range first {
		f()
	}
	m.Run() // testing exits with its result once TestMain returns
}
