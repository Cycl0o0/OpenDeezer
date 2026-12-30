package config

import (
	"os"
	"path/filepath"
)

// WriteFile atomically writes a file under Dir() that only the current user can
// read. It is for the small state files other internal packages own.
func WriteFile(name, contents string) error { return writeFile(name, contents) }

// credentialFiles hold a secret, or access to one. lastfm.json can carry the
// Last.fm API secret and lastfm-session.json is the Last.fm session key.
var credentialFiles = []string{"arl.txt", "control-token.txt", "peer-sessions.json", listenBrainzFile, lastfmFile, "lastfm-session.json"}

// listeningFiles record what someone played. They are not credentials, but they
// are private: another local account must not read them.
var listeningFiles = []string{"listening.json", "history.jsonl", "resume.json", "lastfm-queue.json", "listenbrainz-queue.json"}

// TightenPermissions restricts the config directory and the credentials in it to
// the current user. Clients before 4.0 left them readable by every local account.
// It only changes modes: nothing is opened or read. Best-effort, and without
// effect on Windows, where Go maps modes to the read-only flag alone.
func TightenPermissions() {
	for _, dir := range configDirs() {
		restrict(dir, 0o700, os.ModeDir)
		for _, name := range credentialFiles {
			restrict(filepath.Join(dir, name), 0o600, 0)
		}
		for _, name := range listeningFiles {
			restrict(filepath.Join(dir, name), 0o600, 0)
		}
		for _, pattern := range []string{"session-*.json", "podcasts-*.json"} {
			if matches, err := filepath.Glob(filepath.Join(dir, pattern)); err == nil {
				for _, p := range matches {
					restrict(p, 0o600, 0)
				}
			}
		}
		cache := filepath.Join(dir, "mediacache")
		restrict(cache, 0o700, os.ModeDir)
		if matches, err := filepath.Glob(filepath.Join(cache, "*")); err == nil {
			for _, p := range matches {
				restrict(p, 0o600, 0)
			}
		}
	}
}

// configDirs lists every directory a client may have left a credential in: Dir(),
// the ~/.config the KDE and macOS apps always use, and the pre-rename deezertui.
func configDirs() []string {
	var dirs []string
	if dir, err := Dir(); err == nil {
		dirs = append(dirs, dir)
	}
	baseDirMu.RLock()
	override := baseDirOverride
	baseDirMu.RUnlock()
	if home, err := os.UserHomeDir(); err == nil && override == "" {
		dirs = append(dirs, filepath.Join(home, ".config", "opendeezer"), filepath.Join(home, ".config", "deezertui"))
	}
	return dirs
}

// restrict removes access beyond perm from path if it is of the wanted type. A
// symlink is left alone: its target belongs to whoever set it up.
func restrict(path string, perm, typ os.FileMode) {
	fi, err := os.Lstat(path)
	if err != nil || fi.Mode().Type() != typ {
		return
	}
	if tight := fi.Mode().Perm() & perm; tight != fi.Mode().Perm() {
		_ = os.Chmod(path, tight)
	}
}
