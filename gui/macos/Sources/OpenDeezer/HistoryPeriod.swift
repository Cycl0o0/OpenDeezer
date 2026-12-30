import SwiftUI
import UniformTypeIdentifiers

/// Above the listening stats: the period they cover, and the export of its plays.
struct HistoryPeriodBar: View {
    @EnvironmentObject var app: AppState

    var body: some View {
        HStack {
            Picker(L("Period"), selection: Binding(get: { app.historyDays },
                                                   set: { app.showHistoryStats(days: $0) })) {
                Text(L("Last 7 days")).tag(7)
                Text(L("Last 30 days")).tag(30)
                Text(L("All time")).tag(0)
            }
            .labelsHidden()
            .fixedSize()
            Spacer()
            Button(L("Export…")) { app.exportHistory() }
        }
    }
}

extension AppState {
    /// Other stats for the page that is already open; the list below them stays.
    func showHistoryStats(days: Int) {
        historyDays = days
        forListener({ Core.historyStats(sinceDays: days) }) { stats in
            if self.historyDays == days { self.historyStats = stats }
        }
    }

    /// Asks where to save the plays of the chosen period. The panel offers both formats.
    func exportHistory() {
        let days = historyDays, listener = listenerKey
        let panel = NSSavePanel()
        panel.allowedContentTypes = [.commaSeparatedText, .json]
        panel.showsContentTypes = true
        panel.nameFieldStringValue = "opendeezer-history-"
            + Date.now.formatted(Date.ISO8601FormatStyle(timeZone: .current).year().month().day())
        let save = { (answer: NSApplication.ModalResponse) in
            guard answer == .OK, let url = panel.url else { return }
            self.forListener({ Core.exportHistory(listener, to: url.path, sinceDays: days) }) { saved in
                if saved {
                    self.setDownloadStatus(Lf("Saved “%@”", url.lastPathComponent))
                } else {
                    self.showNotice(L("Export failed"), Lf("Couldn't save to %@", url.path))
                }
            }
        }
        if let window = NSApp.keyWindow {
            panel.beginSheetModal(for: window, completionHandler: save)
        } else {
            save(panel.runModal())
        }
    }
}
