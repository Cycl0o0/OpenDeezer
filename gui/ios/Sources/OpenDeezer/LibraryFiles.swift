import SwiftUI
import UniformTypeIdentifiers

/// Phone settings for liked songs and the library file.
///
/// The engine reads and writes a filesystem path. A document from Files is a
/// security-scoped URL, so the bytes pass through a cache file that is removed
/// afterwards. Export and backup read the account after the in-app confirm,
/// then Files places the finished copy. Canceling Files drops that copy.
/// Import and restore only preview. Save and Restore are the write. Closing
/// the preview does not write. A file that does not parse does not replace a
/// preview that is still on screen.
struct LibraryFilesSection: View {
    private enum Slot {
        case export, importFile, restoreFile
    }

    private enum ExportKind {
        case csv, m3u, json, backup

        var contentType: UTType {
            switch self {
            case .csv: return .commaSeparatedText
            case .m3u: return Self.m3uType
            case .json, .backup: return .json
            }
        }

        /// The stem Files should use. A type the system does not know keeps the
        /// extension in the name, so the saved file is still an m3u.
        var filename: String {
            switch self {
            case .backup: return "library"
            case .m3u:
                if contentType.preferredFilenameExtension == "m3u" { return "liked-songs" }
                return "liked-songs.m3u"
            default: return "liked-songs"
            }
        }

        private static let m3uType: UTType = {
            if let known = UTType(filenameExtension: "m3u", conformingTo: .data) { return known }
            if let known = UTType("public.m3u-playlist") { return known }
            return .plainText
        }()
    }

    private enum LibraryNote {
        case code(String)
        case exported(Int)
        case backedUp
    }

    @State private var busy = false
    @State private var busyKind: Slot = .export
    @State private var note: LibraryNote?
    @State private var showFormat = false
    @State private var showBackupConfirm = false
    @State private var showImporter = false
    @State private var importerRestore = false
    @State private var showExporter = false
    @State private var exportDoc: LibraryFileDocument?
    @State private var exportType: UTType = .json
    @State private var exportName = "liked-songs"
    @State private var exportKind: ExportKind = .json
    @State private var exportCount = 0
    @State private var showPreview = false
    @State private var active: Slot = .importFile

    @State private var importGen: Int64 = 0
    @State private var importStatus: ImpexStatus?
    @State private var importCode: String?
    @State private var restoreGen: Int64 = 0
    @State private var restoreStatus: ImpexStatus?
    @State private var restoreCode: String?

    private var locked: Bool { busy || showExporter }

    var body: some View {
        Section {
            Button {
                showFormat = true
            } label: {
                actionLabel("Export liked songs", "Save them as CSV, M3U, or JSON")
            }
            .disabled(locked)
            .confirmationDialog("Export format", isPresented: $showFormat, titleVisibility: .visible) {
                Button { launchExport("csv") } label: { Text(verbatim: "CSV") }
                Button { launchExport("m3u") } label: { Text(verbatim: "M3U") }
                Button { launchExport("json") } label: { Text(verbatim: "JSON") }
                Button("Cancel", role: .cancel) {}
            } message: {
                Text("Save them as CSV, M3U, or JSON")
            }

            Button {
                showBackupConfirm = true
            } label: {
                actionLabel("Back up the library", "Liked songs and playlists in one file")
            }
            .disabled(locked)
            .confirmationDialog("Back up the library", isPresented: $showBackupConfirm, titleVisibility: .visible) {
                Button("Back up the library") { launchExport(nil) }
                Button("Cancel", role: .cancel) {}
            } message: {
                Text("Liked songs and playlists in one file")
            }

            Button {
                guard !locked else { return }
                importerRestore = false
                showImporter = true
            } label: {
                actionLabel("Import a playlist", "Preview the file, then save it")
            }
            .disabled(locked)

            Button {
                guard !locked else { return }
                importerRestore = true
                showImporter = true
            } label: {
                actionLabel("Restore a backup", "Preview the file, then write it")
            }
            .disabled(locked)
        } header: {
            Text("Library files")
                .background { presenters }
        } footer: {
            if sectionSpin != nil || note != nil {
                VStack(alignment: .leading, spacing: 6) {
                    if let spin = sectionSpin {
                        HStack(spacing: 8) {
                            ProgressView()
                            Text(spin)
                        }
                    }
                    if let note {
                        Text(noteText(note))
                    }
                }
            }
        }
    }

    /// Presenters sit on the header so the section stays a section inside the
    /// settings list. A modifier on the section itself is one row.
    private var presenters: some View {
        Color.clear
            .fileImporter(isPresented: $showImporter, allowedContentTypes: importTypes, allowsMultipleSelection: false) { result in
                switch result {
                case .failure(let error):
                    if isCancel(error) { return }
                    applyStart(nil, restore: importerRestore)
                case .success(let urls):
                    guard let url = urls.first else {
                        applyStart(nil, restore: importerRestore)
                        return
                    }
                    openPicked(url, restore: importerRestore)
                }
            }
            .fileExporter(
                isPresented: $showExporter,
                document: exportDoc,
                contentType: exportType,
                defaultFilename: exportName
            ) { result in
                let kind = exportKind
                let count = exportCount
                exportDoc = nil
                switch result {
                case .success:
                    note = kind == .backup ? .backedUp : .exported(count)
                case .failure(let error):
                    if !isCancel(error) { note = .code("failed") }
                }
            }
            .sheet(isPresented: $showPreview, onDismiss: dropActive) {
                previewSheet
                    .interactiveDismissDisabled(busy)
                    .task(id: importGen) { await poll(importGen, restore: false) }
                    .task(id: restoreGen) { await poll(restoreGen, restore: true) }
            }
    }

    private var importTypes: [UTType] {
        var types: [UTType] = [.json, .commaSeparatedText, .plainText, .data]
        if let m3u = UTType(filenameExtension: "m3u", conformingTo: .data) {
            types.append(m3u)
        }
        return types
    }

    private func actionLabel(_ title: LocalizedStringKey, _ subtitle: LocalizedStringKey) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(title)
            Text(subtitle)
                .font(.caption)
                .foregroundStyle(.secondary)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private var sectionSpin: String? {
        if busy && busyKind == .export { return String(localized: "Writing…") }
        if busy && busyKind == .importFile && importGen == 0 { return String(localized: "Reading the file.") }
        if busy && busyKind == .restoreFile && restoreGen == 0 { return String(localized: "Reading the file.") }
        return nil
    }

    private func launchExport(_ format: String?) {
        guard !locked, let listener = SessionStore.shared.listenerOnScreen else { return }
        busy = true
        busyKind = .export
        note = nil
        Task { await beginExport(listener, format: format) }
    }

    private func beginExport(_ listener: String, format: String?) async {
        defer { busy = false }
        let kind: ExportKind
        let token: String
        switch format {
        case nil:
            kind = .backup
            token = ""
        case "m3u":
            kind = .m3u
            token = "m3u"
        case "json":
            kind = .json
            token = "json"
        default:
            kind = .csv
            token = "csv"
        }
        let ext = kind == .m3u ? "m3u" : (kind == .csv ? "csv" : "json")
        let dest: URL
        do {
            dest = try ImpexPaths.cacheFile(ext: ext)
        } catch {
            note = .code("failed")
            return
        }
        defer { try? FileManager.default.removeItem(at: dest) }
        let raw: String
        if kind == .backup {
            raw = await Engine.exportBackup(listener, path: dest.path)
        } else {
            raw = await Engine.exportLikes(listener, path: dest.path, format: token)
        }
        let file = ImpexJSON.file(raw)
        guard file.ok, let data = try? Data(contentsOf: dest) else {
            note = .code(file.ok ? "failed" : blankCode(file.error))
            return
        }
        exportCount = file.count
        exportKind = kind
        exportDoc = LibraryFileDocument(data: data)
        exportType = kind.contentType
        exportName = kind.filename
        showExporter = true
    }

    private func openPicked(_ url: URL, restore: Bool) {
        guard !busy else { return }
        busy = true
        busyKind = restore ? .restoreFile : .importFile
        note = nil
        Task {
            defer { busy = false }
            let started = await stage(url, restore: restore)
            // The importer is still dismissing on the turn it returns. Yielding
            // lets that sheet go before this preview is presented.
            await Task.yield()
            applyStart(started, restore: restore)
        }
    }

    private func stage(_ url: URL, restore: Bool) async -> ImpexStart? {
        let scoped = url.startAccessingSecurityScopedResource()
        defer { if scoped { url.stopAccessingSecurityScopedResource() } }
        let dest: URL
        do {
            dest = try ImpexPaths.cacheFile(ext: "bin")
        } catch {
            return nil
        }
        defer { try? FileManager.default.removeItem(at: dest) }
        do {
            try Data(contentsOf: url).write(to: dest, options: .atomic)
        } catch {
            return nil
        }
        let raw = await (restore
            ? Engine.restorePreview(path: dest.path)
            : Engine.importPreview(path: dest.path))
        return ImpexJSON.start(raw)
    }

    /// A bad file while a preview is open sets the sentence on that preview.
    /// It does not take a new generation.
    private func applyStart(_ started: ImpexStart?, restore: Bool) {
        let had = restore ? restoreGen != 0 : importGen != 0
        guard let started else {
            publishCode("bad_file", restore: restore, hadPreview: had)
            return
        }
        if started.gen == 0 {
            publishCode(blankCode(started.error), restore: restore, hadPreview: had)
            return
        }
        if restore {
            restoreCode = nil
            restoreStatus = nil
            restoreGen = started.gen
        } else {
            importCode = nil
            importStatus = nil
            importGen = started.gen
        }
        active = restore ? .restoreFile : .importFile
        showPreview = true
    }

    private func publishCode(_ code: String, restore: Bool, hadPreview: Bool) {
        if !hadPreview {
            note = .code(code)
            return
        }
        if restore {
            restoreCode = code
        } else {
            importCode = code
        }
        active = restore ? .restoreFile : .importFile
        showPreview = true
    }

    private func poll(_ gen: Int64, restore: Bool) async {
        guard gen != 0 else { return }
        while !Task.isCancelled {
            let raw = await (restore ? Engine.restoreStatus() : Engine.importStatus())
            if Task.isCancelled { return }
            switch ImpexJSON.reply(raw) {
            case .failed(let code):
                if restore {
                    restoreCode = blankCode(code)
                } else {
                    importCode = blankCode(code)
                }
                return
            case .state(let status):
                if status.gen == gen {
                    if restore {
                        restoreStatus = status
                    } else {
                        importStatus = status
                    }
                    if status.settled { return }
                }
            }
            do {
                try await Task.sleep(nanoseconds: 400_000_000)
            } catch {
                return
            }
        }
    }

    private func confirm() {
        switch active {
        case .importFile:
            let gen = importGen
            guard !busy, gen != 0 else { return }
            let trimmed = importStatus?.name.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            let title = trimmed.isEmpty ? String(localized: "Playlist") : trimmed
            busy = true
            busyKind = .importFile
            Task {
                defer { busy = false }
                let reply = ImpexJSON.reply(await Engine.importCommit(title: title, gen: gen))
                let applied = applyCommit(reply, gen: gen)
                if let status = applied.status { importStatus = status }
                importCode = applied.code
            }
        case .restoreFile:
            let gen = restoreGen
            guard !busy, gen != 0 else { return }
            busy = true
            busyKind = .restoreFile
            Task {
                defer { busy = false }
                let reply = ImpexJSON.reply(await Engine.restoreCommit(gen: gen))
                let applied = applyCommit(reply, gen: gen)
                if let status = applied.status { restoreStatus = status }
                restoreCode = applied.code
            }
        case .export:
            break
        }
    }

    private func applyCommit(_ reply: ImpexReply, gen: Int64) -> (status: ImpexStatus?, code: String?) {
        switch reply {
        case .failed(let code):
            return (nil, blankCode(code))
        case .state(let status):
            if status.gen != gen { return (nil, "not_ready") }
            return (status, status.error.isEmpty ? nil : status.error)
        }
    }

    /// Closing drops this screen's generation. The engine keeps the job until
    /// the next preview of that kind. Nothing is written.
    private func dropActive() {
        guard !busy else { return }
        switch active {
        case .importFile:
            importGen = 0
            importStatus = nil
            importCode = nil
        case .restoreFile:
            restoreGen = 0
            restoreStatus = nil
            restoreCode = nil
        case .export:
            break
        }
    }

    private var previewRestore: Bool { active == .restoreFile }

    private var previewStatus: ImpexStatus? {
        previewRestore ? restoreStatus : importStatus
    }

    private var previewCode: String? {
        previewRestore ? restoreCode : importCode
    }

    private var previewSheet: some View {
        let status = previewStatus
        let phase = status?.phase ?? ""
        let showList = status != nil && phase != "resolve" && phase != "idle" && phase != "commit"
        let done = phase == "done"
        let code = shownCode(status: status, extra: previewCode, restore: previewRestore)
        let retry = !busy && phase == "error" && status?.error == "failed"
        let canWrite = !busy && phase == "ready" && (previewRestore || (status?.matched ?? 0) > 0)
        let title = previewTitle(status)
        return NavigationStack {
            List {
                if let code, !done {
                    Section {
                        Text(sentence(code))
                    }
                }
                if done, let status {
                    Section {
                        Text(doneSentence(status, restore: previewRestore))
                    }
                } else if busy && phase == "ready" {
                    Section {
                        Text("Writing…")
                            .foregroundStyle(.secondary)
                    }
                } else if phase == "ready" && code == nil {
                    Section {
                        Text("Nothing is written until you confirm.")
                            .foregroundStyle(.secondary)
                    }
                }
                if retry {
                    Section {
                        Text("What was already written stays. Retry continues from the item that failed.")
                            .foregroundStyle(.secondary)
                    }
                }
                if !showList && code == nil {
                    Section {
                        HStack(spacing: 8) {
                            ProgressView()
                            if let status, status.total > 0 {
                                Text(matchingLine(status.done, status.total))
                            } else {
                                Text("Reading the file.")
                            }
                        }
                        .foregroundStyle(.secondary)
                    }
                }
                if showList, let status {
                    previewList(status, restore: previewRestore)
                }
            }
            .navigationTitle(title)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Close") { showPreview = false }
                        .disabled(busy)
                }
                ToolbarItem(placement: .confirmationAction) {
                    if canWrite && previewRestore {
                        Button("Restore", action: confirm)
                    } else if canWrite {
                        Button("Save", action: confirm)
                    } else if retry {
                        Button("Retry", action: confirm)
                    } else if busy {
                        ProgressView()
                    }
                }
            }
        }
    }

    private func previewList(_ status: ImpexStatus, restore: Bool) -> some View {
        Section {
            if restore {
                Text(countText(String(localized: "Liked songs: %lld"), status.rows.count))
                    .font(.subheadline.weight(.semibold))
                ForEach(Array(status.rows.enumerated()), id: \.offset) { _, line in
                    songRow(line)
                }
                Text(countText(String(localized: "Playlists: %lld"), status.playlists.count))
                    .font(.subheadline.weight(.semibold))
                ForEach(Array(status.playlists.enumerated()), id: \.offset) { _, list in
                    Text(listTitle(list))
                        .font(.subheadline.weight(.semibold))
                    ForEach(Array(list.tracks.enumerated()), id: \.offset) { _, line in
                        songRow(line)
                    }
                }
            } else {
                Text(countText(String(localized: "Matched: %lld"), status.matched))
                    .font(.subheadline.weight(.semibold))
                ForEach(Array(status.rows.enumerated()), id: \.offset) { _, line in
                    songRow(line)
                }
            }
            Text(countText(String(localized: "Not matched: %lld"), status.misses.count))
                .font(.subheadline.weight(.semibold))
            ForEach(Array(status.misses.enumerated()), id: \.offset) { _, line in
                songRow(line)
            }
        }
    }

    private func songRow(_ line: ImpexLine) -> some View {
        Text(lineLabel(line))
            .font(.subheadline)
            .foregroundStyle(.secondary)
    }

    private func lineLabel(_ line: ImpexLine) -> String {
        let title = line.title.trimmingCharacters(in: .whitespacesAndNewlines)
        let id = line.id.trimmingCharacters(in: .whitespacesAndNewlines)
        let name = title.isEmpty ? (id.isEmpty ? String(localized: "Unknown") : id) : title
        let rest = [line.artist, line.album]
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
        if rest.isEmpty { return name }
        return name + " · " + rest.joined(separator: " · ")
    }

    private func previewTitle(_ status: ImpexStatus?) -> String {
        let fallback = previewRestore
            ? String(localized: "Restore a backup")
            : String(localized: "Import a playlist")
        let name = status?.name.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        return name.isEmpty ? fallback : name
    }

    private func listTitle(_ list: ImpexList) -> String {
        let trimmed = list.name.trimmingCharacters(in: .whitespacesAndNewlines)
        let name = trimmed.isEmpty ? String(localized: "Playlist") : trimmed
        return String(format: String(localized: "%1$@ (%2$lld)"), locale: .current, name, Int64(list.tracks.count))
    }

    private func matchingLine(_ done: Int, _ total: Int) -> String {
        String(format: String(localized: "Matching %1$lld of %2$lld"), locale: .current, Int64(done), Int64(total))
    }

    private func countText(_ format: String, _ n: Int) -> String {
        String(format: format, locale: .current, Int64(n))
    }

    private func doneSentence(_ status: ImpexStatus, restore: Bool) -> String {
        if !restore { return String(localized: "Saved the playlist.") }
        if status.rows.isEmpty && status.playlists.isEmpty {
            return String(localized: "Nothing to write.")
        }
        return String(localized: "Restored liked songs and playlists.")
    }

    /// The code is never shown. Anything that is not one of these sentences,
    /// including a gateway message, uses the failed sentence.
    private func shownCode(status: ImpexStatus?, extra: String?, restore: Bool) -> String? {
        if let extra, !extra.isEmpty { return extra }
        if let err = status?.error, !err.isEmpty { return err }
        if !restore, status?.phase == "ready", (status?.matched ?? 0) == 0 { return "no_match" }
        return nil
    }

    private func noteText(_ note: LibraryNote) -> String {
        switch note {
        case .code(let code): return sentence(code)
        case .exported(let n):
            return String(format: String(localized: "Exported %lld liked songs."), locale: .current, Int64(n))
        case .backedUp:
            return String(localized: "Backed up liked songs and playlists.")
        }
    }

    private func sentence(_ code: String) -> String {
        switch code {
        case "bad_file": return String(localized: "That file could not be read.")
        case "bad_format": return String(localized: "That format is not CSV, M3U, or JSON.")
        case "no_match": return String(localized: "Nothing matched.")
        case "not_ready": return String(localized: "Not logged in.")
        case "profile": return String(localized: "The account changed. Nothing more was written.")
        case "canceled": return String(localized: "Canceled.")
        default: return String(localized: "That could not be written.")
        }
    }

    private func blankCode(_ code: String) -> String {
        code.isEmpty ? "failed" : code
    }

    private func isCancel(_ error: Error) -> Bool {
        if error is CancellationError { return true }
        if let cocoa = error as? CocoaError, cocoa.code == .userCancelled { return true }
        let ns = error as NSError
        return ns.domain == NSCocoaErrorDomain && ns.code == NSUserCancelledError
    }
}

private struct LibraryFileDocument: FileDocument {
    static var readableContentTypes: [UTType] { [.data] }
    var data: Data

    init(data: Data) { self.data = data }

    init(configuration: ReadConfiguration) throws {
        data = configuration.file.regularFileContents ?? Data()
    }

    func fileWrapper(configuration: WriteConfiguration) throws -> FileWrapper {
        FileWrapper(regularFileWithContents: data)
    }
}

private enum ImpexPaths {
    static func cacheFile(ext: String) throws -> URL {
        guard let base = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask).first else {
            throw CocoaError(.fileNoSuchFile)
        }
        let dir = base.appendingPathComponent("impex", isDirectory: true)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        return dir.appendingPathComponent("f-\(UUID().uuidString).\(ext)")
    }
}

struct ImpexLine {
    var id = ""
    var title = ""
    var artist = ""
    var album = ""
}

struct ImpexList {
    var name = ""
    var tracks: [ImpexLine] = []
}

struct ImpexStatus {
    var gen: Int64 = 0
    var kind = ""
    var phase = ""
    var name = ""
    var done = 0
    var total = 0
    var matched = 0
    var unmatched = 0
    var rows: [ImpexLine] = []
    var misses: [ImpexLine] = []
    var playlists: [ImpexList] = []
    var error = ""

    var settled: Bool { phase == "ready" || phase == "error" || phase == "done" }
}

struct ImpexFile {
    var ok = false
    var count = 0
    var error = "failed"
}

struct ImpexStart {
    var gen: Int64 = 0
    var error = "failed"
}

enum ImpexReply {
    case failed(String)
    case state(ImpexStatus)
}

enum ImpexJSON {
    static func file(_ raw: String) -> ImpexFile {
        guard let o = object(raw) else { return ImpexFile() }
        if truth(o["ok"]) { return ImpexFile(ok: true, count: int(o, "count"), error: "") }
        return ImpexFile(ok: false, count: 0, error: code(o))
    }

    static func start(_ raw: String) -> ImpexStart {
        guard let o = object(raw) else { return ImpexStart() }
        if o["gen"] != nil {
            let gen = int64(o, "gen")
            if gen > 0 { return ImpexStart(gen: gen, error: "") }
        }
        return ImpexStart(gen: 0, error: code(o))
    }

    static func reply(_ raw: String) -> ImpexReply {
        guard let o = object(raw) else { return .failed("failed") }
        guard o["phase"] != nil else { return .failed(code(o)) }
        return .state(ImpexStatus(
            gen: int64(o, "gen"),
            kind: str(o, "kind"),
            phase: str(o, "phase"),
            name: str(o, "name"),
            done: int(o, "done"),
            total: int(o, "total"),
            matched: int(o, "matched"),
            unmatched: int(o, "unmatched"),
            rows: lines(o, "rows"),
            misses: lines(o, "misses"),
            playlists: lists(o),
            error: str(o, "error")
        ))
    }

    private static func object(_ raw: String) -> [String: Any]? {
        guard let data = raw.data(using: .utf8),
              let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any] else { return nil }
        return obj
    }

    private static func code(_ o: [String: Any]) -> String {
        let s = str(o, "error")
        return s.isEmpty ? "failed" : s
    }

    private static func truth(_ value: Any?) -> Bool {
        if let b = value as? Bool { return b }
        if let n = value as? NSNumber { return n.boolValue }
        return false
    }

    private static func int64(_ o: [String: Any], _ key: String) -> Int64 {
        switch o[key] {
        case let n as NSNumber: return n.int64Value
        case let n as Int: return Int64(n)
        case let n as Int64: return n
        default: return 0
        }
    }

    private static func int(_ o: [String: Any], _ key: String) -> Int {
        switch o[key] {
        case let n as NSNumber: return n.intValue
        case let n as Int: return n
        default: return 0
        }
    }

    private static func str(_ o: [String: Any], _ key: String) -> String {
        o[key] as? String ?? ""
    }

    private static func lines(_ o: [String: Any], _ key: String) -> [ImpexLine] {
        guard let arr = o[key] as? [Any] else { return [] }
        return arr.compactMap { item in
            guard let row = item as? [String: Any] else { return nil }
            return ImpexLine(id: str(row, "id"), title: str(row, "title"), artist: str(row, "artist"), album: str(row, "album"))
        }
    }

    private static func lists(_ o: [String: Any]) -> [ImpexList] {
        guard let arr = o["playlists"] as? [Any] else { return [] }
        return arr.compactMap { item in
            guard let list = item as? [String: Any] else { return nil }
            return ImpexList(name: str(list, "name"), tracks: lines(list, "tracks"))
        }
    }
}
