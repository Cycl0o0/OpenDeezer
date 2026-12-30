package odmobile

import (
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/impex"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
)

// importJob and restoreJob are separate so confirming a restore does not
// cancel an import that is still on screen.
var (
	importJob  = impex.NewJob()
	restoreJob = impex.NewJob()
)

func impexBinder() impex.Binder {
	return impex.Binder{
		Import:  importJob,
		Restore: restoreJob,
		Client:  curClient,
		Token:   func(c *deezer.Client) string { return session.OwnerOf(c).Key() },
	}
}

// ExportLikes writes liked songs to path. format is csv, m3u, or json.
// An empty name is stored as Liked Songs. The result is {"ok":true,"count":n}
// or {"error":"<code>"}.
func ExportLikes(path, format, name string) string {
	return impexBinder().ExportLikes(path, format, name)
}

// ExportBackup writes liked songs and playlists to path. The result is
// {"ok":true} or {"error":"<code>"}. A failed page does not replace the file.
func ExportBackup(path string) string {
	return impexBinder().ExportBackup(path)
}

// ExportLikesFor is ExportLikes for the listener with this LibraryListener key,
// taken when they asked. Somebody else logged in by now: {"error":"profile"}, and
// the file stays as it is.
func ExportLikesFor(listener, path, format, name string) string {
	return impexBinder().ExportLikesFor(listener, path, format, name)
}

// ExportBackupFor is ExportBackup for that listener.
func ExportBackupFor(listener, path string) string {
	return impexBinder().ExportBackupFor(listener, path)
}

// ImportPreview starts resolving a playlist file. The result is {"gen":n} or
// {"error":"<code>"}. Poll ImportStatus with that generation.
func ImportPreview(path string) string {
	return impexBinder().ImportPreview(path)
}

// ImportStatus is the current import preview.
func ImportStatus() string { return impexBinder().ImportStatus() }

// ImportCommit creates the playlist for a ready generation. A wrong generation
// does not write.
func ImportCommit(title string, gen int64) string {
	return impexBinder().ImportCommit(title, gen)
}

// RestorePreview reads a library file and does not search. The result is
// {"gen":n} or {"error":"<code>"}.
func RestorePreview(path string) string {
	return impexBinder().RestorePreview(path)
}

// RestoreStatus is the current restore preview.
func RestoreStatus() string { return impexBinder().RestoreStatus() }

// RestoreCommit writes the plan for a ready generation. A failed item stays
// the next one a retry of the same generation writes.
func RestoreCommit(gen int64) string {
	return impexBinder().RestoreCommit(gen)
}
