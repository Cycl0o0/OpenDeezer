package main

import "C"

import "github.com/Cycl0o0/OpenDeezer/v4/internal/history"

// DZHistoryExport writes the listener's plays of the last sinceDays (<= 0 = all
// history) to a file the user chose: JSON when path ends in .json, else CSV.
// Returns 1 on success, 0 on failure.
//
//export DZHistoryExport
func DZHistoryExport(path *C.char, sinceDays C.int) C.int {
	st := historyStore()
	if st == nil {
		return 0
	}
	return ok(st.ExportFile(C.GoString(path), history.SinceDays(int(sinceDays))))
}

// DZHistoryExportFor is DZHistoryExport for the listener with this DZListenerKey,
// taken when they asked. Returns 0 and leaves the file as it is when somebody else
// is logged in by now.
//
//export DZHistoryExportFor
func DZHistoryExportFor(listener, path *C.char, sinceDays C.int) C.int {
	st := historyStore()
	if st == nil {
		return 0
	}
	return ok(st.ExportFileFor(C.GoString(listener), C.GoString(path), history.SinceDays(int(sinceDays))))
}
