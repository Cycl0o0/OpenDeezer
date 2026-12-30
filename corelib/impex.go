package main

/*
#include <stdlib.h>
*/
import "C"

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

// engineClient copies the session pointer and drops the lock before any
// network call.
func engineClient() *deezer.Client {
	mu.Lock()
	c := client
	mu.Unlock()
	return c
}

func impexBinder() impex.Binder {
	return impex.Binder{
		Import:  importJob,
		Restore: restoreJob,
		Client:  engineClient,
		Token:   func(c *deezer.Client) string { return session.OwnerOf(c).Key() },
	}
}

//export DZExportLikesJSON
func DZExportLikesJSON(path, format, name *C.char) *C.char {
	return C.CString(impexBinder().ExportLikes(C.GoString(path), C.GoString(format), C.GoString(name)))
}

//export DZExportBackupJSON
func DZExportBackupJSON(path *C.char) *C.char {
	return C.CString(impexBinder().ExportBackup(C.GoString(path)))
}

// DZExportLikesForJSON is DZExportLikesJSON for the listener with this
// DZListenerKey, taken when they asked. Somebody else logged in by now:
// {"error":"profile"}, and the file stays as it is.
//
//export DZExportLikesForJSON
func DZExportLikesForJSON(listener, path, format, name *C.char) *C.char {
	return C.CString(impexBinder().ExportLikesFor(C.GoString(listener), C.GoString(path), C.GoString(format), C.GoString(name)))
}

// DZExportBackupForJSON is DZExportBackupJSON for that listener.
//
//export DZExportBackupForJSON
func DZExportBackupForJSON(listener, path *C.char) *C.char {
	return C.CString(impexBinder().ExportBackupFor(C.GoString(listener), C.GoString(path)))
}

//export DZImportPreviewJSON
func DZImportPreviewJSON(path *C.char) *C.char {
	return C.CString(impexBinder().ImportPreview(C.GoString(path)))
}

//export DZImportStatusJSON
func DZImportStatusJSON() *C.char {
	return C.CString(impexBinder().ImportStatus())
}

//export DZImportCommitJSON
func DZImportCommitJSON(title *C.char, gen C.longlong) *C.char {
	return C.CString(impexBinder().ImportCommit(C.GoString(title), int64(gen)))
}

//export DZRestorePreviewJSON
func DZRestorePreviewJSON(path *C.char) *C.char {
	return C.CString(impexBinder().RestorePreview(C.GoString(path)))
}

//export DZRestoreStatusJSON
func DZRestoreStatusJSON() *C.char {
	return C.CString(impexBinder().RestoreStatus())
}

//export DZRestoreCommitJSON
func DZRestoreCommitJSON(gen C.longlong) *C.char {
	return C.CString(impexBinder().RestoreCommit(int64(gen)))
}
