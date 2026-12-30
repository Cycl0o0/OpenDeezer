package odmobile

import "github.com/Cycl0o0/OpenDeezer/v4/internal/history"

// HistoryExport returns the listener's plays of the last sinceDays (<= 0 = all
// history) as the text of a file: format is "csv" or "json". "" when it failed.
func HistoryExport(format string, sinceDays int) string {
	st := historyStore()
	if st == nil {
		return ""
	}
	b, err := st.Export(format, history.SinceDays(sinceDays))
	if err != nil {
		return ""
	}
	return string(b)
}

// HistoryExportFor is HistoryExport for the listener with this LibraryListener key,
// taken when they asked. "" when somebody else is logged in by now.
func HistoryExportFor(listener, format string, sinceDays int) string {
	st := historyStore()
	if st == nil {
		return ""
	}
	b, err := st.ExportFor(listener, format, history.SinceDays(sinceDays))
	if err != nil {
		return ""
	}
	return string(b)
}
