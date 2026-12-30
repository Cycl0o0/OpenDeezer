import SwiftUI
import UniformTypeIdentifiers

enum HistoryPeriod {
    /// Name of a period given in days, 0 = everything.
    static func name(_ days: Int) -> String {
        switch days {
        case 7: String(localized: "Last 7 days")
        case 30: String(localized: "Last 30 days")
        default: String(localized: "All time")
        }
    }
}

/// Shares the plays of the chosen period as a file, or saves them to Files.
struct HistoryExportMenu: View {
    let days: Int
    @ObservedObject private var session = SessionStore.shared

    var body: some View {
        let listener = session.listenerOnScreen ?? ""
        Menu("Export", systemImage: "square.and.arrow.up") {
            ShareLink("Export as \("CSV")", item: HistoryCSV(listener: listener, days: days), preview: SharePreview(Text(verbatim: "CSV")))
            ShareLink("Export as \("JSON")", item: HistoryJSON(listener: listener, days: days), preview: SharePreview(Text(verbatim: "JSON")))
        }
    }
}

private struct HistoryCSV: Transferable {
    let listener: String
    let days: Int
    static var transferRepresentation: some TransferRepresentation {
        FileRepresentation(exportedContentType: .commaSeparatedText) { try await historyFile($0.listener, "csv", $0.days) }
    }
}

private struct HistoryJSON: Transferable {
    let listener: String
    let days: Int
    static var transferRepresentation: some TransferRepresentation {
        FileRepresentation(exportedContentType: .json) { try await historyFile($0.listener, "json", $0.days) }
    }
}

/// Written only once the share sheet asks for it.
private func historyFile(_ listener: String, _ format: String, _ days: Int) async throws -> SentTransferredFile {
    let text = await Engine.historyExport(listener, format, sinceDays: days)
    guard !text.isEmpty else { throw CocoaError(.fileReadUnknown) }
    let day = Date.now.formatted(Date.ISO8601FormatStyle(timeZone: .current).year().month().day())
    let url = URL.temporaryDirectory.appending(path: "opendeezer-history-\(day).\(format)")
    try Data(text.utf8).write(to: url, options: [.atomic, .completeFileProtection])
    return SentTransferredFile(url)
}
