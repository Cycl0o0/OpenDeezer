//go:build !(darwin && !ios) && !(linux && !android) && !windows

package secret

// osStore: Android and iOS keep credentials in the app's own private storage,
// and the remaining platforms have no store this package knows.
func osStore() Store { return unavailable{} }
