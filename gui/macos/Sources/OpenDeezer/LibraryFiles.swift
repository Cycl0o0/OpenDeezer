import AppKit
import SwiftUI
import UniformTypeIdentifiers

/// Settings for liked songs and the library file.
///
/// The save panel returns a path before anything is written. Export and backup
/// read the account only after that panel confirms, and the engine writes that
/// path. Canceling the panel does not read the account. Import and restore copy
/// the chosen file into a cache file, show it, and write only from Save or
/// Restore. Closing the preview does not write. A file that does not parse does
/// not replace a preview that is still on screen.
struct LibraryFilesCard: View {
    @EnvironmentObject private var app: AppState

    private enum Slot {
        case export, importFile, restoreFile
    }

    private enum LibraryNote {
        case code(String)
        case exported(Int)
        case backedUp
    }

    @State private var busy = false
    @State private var picking = false
    @State private var busyKind: Slot = .export
    @State private var note: LibraryNote?
    @State private var showFormat = false
    @State private var showPreview = false
    @State private var active: Slot = .importFile

    @State private var importGen: Int64 = 0
    @State private var importStatus: ImpexStatus?
    @State private var importCode: String?
    @State private var restoreGen: Int64 = 0
    @State private var restoreStatus: ImpexStatus?
    @State private var restoreCode: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            action(L("Export liked songs"), L("Save them as CSV, M3U, or JSON")) {
                showFormat = true
            }
            action(L("Back up the library"), L("Liked songs and playlists in one file")) {
                pickSave(format: nil)
            }
            action(L("Import a playlist"), L("Preview the file, then save it")) {
                pickOpen(restore: false)
            }
            action(L("Restore a backup"), L("Preview the file, then write it")) {
                pickOpen(restore: true)
            }
            if let spin = sectionSpin {
                HStack(spacing: 8) {
                    ProgressView().controlSize(.small)
                    Text(spin).font(.caption).foregroundStyle(DZ.textSec)
                }
            }
            if let note {
                Text(noteText(note))
                    .font(.caption).foregroundStyle(DZ.textSec)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .confirmationDialog(L("Export format"), isPresented: $showFormat, titleVisibility: .visible) {
            Button { chooseFormat("csv") } label: { Text(verbatim: "CSV") }
            Button { chooseFormat("m3u") } label: { Text(verbatim: "M3U") }
            Button { chooseFormat("json") } label: { Text(verbatim: "JSON") }
            Button(L("Cancel"), role: .cancel) {}
        } message: {
            Text(L("Save them as CSV, M3U, or JSON"))
        }
        .sheet(isPresented: $showPreview, onDismiss: dropActive) {
            previewSheet
                .interactiveDismissDisabled(busy)
                .task(id: importGen) { await poll(importGen, restore: false) }
                .task(id: restoreGen) { await poll(restoreGen, restore: true) }
        }
    }

    private func action(_ title: String, _ subtitle: String, _ go: @escaping () -> Void) -> some View {
        LabeledContent {
            Button(L("Choose…"), action: go)
                .disabled(busy || picking)
                .accessibilityLabel(title)
        } label: {
            Text(title)
            Text(subtitle)
        }
    }

    private var sectionSpin: String? {
        if busy && busyKind == .export { return L("Writing…") }
        if busy && busyKind == .importFile && importGen == 0 { return L("Reading the file.") }
        if busy && busyKind == .restoreFile && restoreGen == 0 { return L("Reading the file.") }
        return nil
    }

    /// The format dialog is still dismissing on the turn the button fires.
    /// Yielding lets it go before the save panel opens.
    private func chooseFormat(_ format: String) {
        guard !busy, !picking else { return }
        Task { @MainActor in
            await Task.yield()
            pickSave(format: format)
        }
    }

    private func pickSave(format: String?) {
        guard !busy, !picking else { return }
        picking = true
        defer { picking = false }
        let listener = app.listenerKey
        let panel = NSSavePanel()
        panel.canCreateDirectories = true
        panel.isExtensionHidden = false
        panel.allowsOtherFileTypes = true
        panel.prompt = L("Save")
        if format == nil {
            panel.title = L("Back up the library")
            panel.nameFieldStringValue = "library.json"
            panel.allowedContentTypes = [.json]
        } else if format == "m3u" {
            panel.title = L("Export liked songs")
            panel.nameFieldStringValue = "liked-songs.m3u"
            panel.allowedContentTypes = [m3uType]
        } else if format == "json" {
            panel.title = L("Export liked songs")
            panel.nameFieldStringValue = "liked-songs.json"
            panel.allowedContentTypes = [.json]
        } else {
            panel.title = L("Export liked songs")
            panel.nameFieldStringValue = "liked-songs.csv"
            panel.allowedContentTypes = [.commaSeparatedText]
        }
        guard panel.runModal() == .OK, let url = panel.url else { return }
        busy = true
        busyKind = .export
        note = nil
        Task {
            let file = await Task.detached {
                ImpexFiles.write(listener, url: url, format: format)
            }.value
            busy = false
            if file.ok {
                note = format == nil ? .backedUp : .exported(file.count)
            } else {
                note = .code(blankCode(file.error))
            }
        }
    }

    private func pickOpen(restore: Bool) {
        guard !busy, !picking else { return }
        picking = true
        defer { picking = false }
        let panel = NSOpenPanel()
        panel.canChooseFiles = true
        panel.canChooseDirectories = false
        panel.allowsMultipleSelection = false
        panel.allowsOtherFileTypes = true
        panel.allowedContentTypes = openTypes
        panel.prompt = L("Choose")
        panel.title = restore ? L("Restore a backup") : L("Import a playlist")
        guard panel.runModal() == .OK, let url = panel.url else { return }
        busy = true
        busyKind = restore ? .restoreFile : .importFile
        note = nil
        Task {
            let started = await Task.detached {
                ImpexFiles.stage(url: url, restore: restore)
            }.value
            busy = false
            applyStart(started, restore: restore)
        }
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
            let raw = await Task.detached {
                restore ? Core.restoreStatus() : Core.importStatus()
            }.value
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
                guard status.gen == gen else { break }
                if restore {
                    restoreStatus = status
                } else {
                    importStatus = status
                }
                if status.settled { return }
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
            let title = trimmed.isEmpty ? L("Playlist") : trimmed
            busy = true
            busyKind = .importFile
            Task {
                let reply = await Task.detached {
                    ImpexJSON.reply(Core.importCommit(title: title, gen: gen))
                }.value
                busy = false
                guard importGen == gen else { return }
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
                let reply = await Task.detached {
                    ImpexJSON.reply(Core.restoreCommit(gen: gen))
                }.value
                busy = false
                guard restoreGen == gen else { return }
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
        return VStack(alignment: .leading, spacing: 12) {
            Text(previewTitle(status))
                .font(.system(size: 18, weight: .bold)).foregroundStyle(DZ.textPri)
                .lineLimit(2)
            if let code, !done {
                Text(sentence(code))
                    .font(.system(size: 13)).foregroundStyle(DZ.textPri)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if done, let status {
                Text(doneSentence(status, restore: previewRestore))
                    .font(.system(size: 13)).foregroundStyle(DZ.textPri)
                    .fixedSize(horizontal: false, vertical: true)
            } else if busy && phase == "ready" {
                Text(L("Writing…")).font(.caption).foregroundStyle(DZ.textSec)
            } else if phase == "ready" && code == nil {
                Text(L("Nothing is written until you confirm."))
                    .font(.caption).foregroundStyle(DZ.textSec)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if retry {
                Text(L("What was already written stays. Retry continues from the item that failed."))
                    .font(.caption).foregroundStyle(DZ.textSec)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if !showList && code == nil {
                HStack(spacing: 8) {
                    ProgressView().controlSize(.small)
                    if let status, status.total > 0 {
                        Text(Lf("Matching %1$lld of %2$lld", Int64(status.done), Int64(status.total)))
                    } else {
                        Text(L("Reading the file."))
                    }
                }
                .font(.caption).foregroundStyle(DZ.textSec)
            }
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 4) {
                    if showList, let status {
                        previewList(status, restore: previewRestore)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            HStack {
                Button(L("Close")) { showPreview = false }
                    .buttonStyle(.glass)
                    .disabled(busy)
                Spacer()
                if canWrite && previewRestore {
                    Button(L("Restore"), action: confirm)
                        .buttonStyle(.glassProminent).tint(DZ.fill)
                } else if canWrite {
                    Button(L("Save"), action: confirm)
                        .buttonStyle(.glassProminent).tint(DZ.fill)
                } else if retry {
                    Button(L("Retry"), action: confirm)
                        .buttonStyle(.glassProminent).tint(DZ.fill)
                } else if busy {
                    ProgressView().controlSize(.small)
                }
            }
        }
        .padding(20)
        .frame(width: 440, height: 520)
        .background(DZ.windowBG)
    }

    @ViewBuilder
    private func previewList(_ status: ImpexStatus, restore: Bool) -> some View {
        if restore {
            countHead(Lf("Liked songs: %lld", Int64(status.rows.count)))
            ForEach(Array(status.rows.enumerated()), id: \.offset) { _, line in
                songRow(line)
            }
            countHead(Lf("Playlists: %lld", Int64(status.playlists.count)))
            ForEach(Array(status.playlists.enumerated()), id: \.offset) { _, list in
                countHead(listTitle(list))
                ForEach(Array(list.tracks.enumerated()), id: \.offset) { _, line in
                    songRow(line)
                }
            }
        } else {
            countHead(Lf("Matched: %lld", Int64(status.matched)))
            ForEach(Array(status.rows.enumerated()), id: \.offset) { _, line in
                songRow(line)
            }
        }
        countHead(Lf("Not matched: %lld", Int64(status.misses.count)))
        ForEach(Array(status.misses.enumerated()), id: \.offset) { _, line in
            songRow(line)
        }
    }

    private func countHead(_ text: String) -> some View {
        Text(text)
            .font(.system(size: 12, weight: .semibold)).foregroundStyle(DZ.textPri)
            .padding(.top, 6)
    }

    private func songRow(_ line: ImpexLine) -> some View {
        Text(lineLabel(line))
            .font(.caption).foregroundStyle(DZ.textSec)
            .frame(maxWidth: .infinity, alignment: .leading)
    }

    private func previewTitle(_ status: ImpexStatus?) -> String {
        let fallback = previewRestore ? L("Restore a backup") : L("Import a playlist")
        let name = status?.name.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        return name.isEmpty ? fallback : name
    }

    private func listTitle(_ list: ImpexList) -> String {
        let trimmed = list.name.trimmingCharacters(in: .whitespacesAndNewlines)
        let name = trimmed.isEmpty ? L("Playlist") : trimmed
        return Lf("%1$@ (%2$lld)", name, Int64(list.tracks.count))
    }

    private func lineLabel(_ line: ImpexLine) -> String {
        let title = line.title.trimmingCharacters(in: .whitespacesAndNewlines)
        let id = line.id.trimmingCharacters(in: .whitespacesAndNewlines)
        let name = title.isEmpty ? (id.isEmpty ? L("Unknown") : id) : title
        let rest = [line.artist, line.album]
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
        if rest.isEmpty { return name }
        return name + " · " + rest.joined(separator: " · ")
    }

    private func doneSentence(_ status: ImpexStatus, restore: Bool) -> String {
        if !restore { return L("Saved the playlist.") }
        if status.rows.isEmpty && status.playlists.isEmpty {
            return L("Nothing to write.")
        }
        return L("Restored liked songs and playlists.")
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
        case .exported(let n): return Lf("Exported %lld liked songs.", Int64(n))
        case .backedUp: return L("Backed up liked songs and playlists.")
        }
    }

    private func sentence(_ code: String) -> String {
        switch code {
        case "bad_file": return L("That file could not be read.")
        case "bad_format": return L("That format is not CSV, M3U, or JSON.")
        case "no_match": return L("Nothing matched.")
        case "not_ready": return L("Not logged in.")
        case "profile": return L("The account changed. Nothing more was written.")
        case "canceled": return L("Canceled.")
        default: return L("That could not be written.")
        }
    }

    private func blankCode(_ code: String) -> String {
        code.isEmpty ? "failed" : code
    }

    private var m3uType: UTType {
        UTType(filenameExtension: "m3u", conformingTo: .data) ?? .plainText
    }

    private var openTypes: [UTType] {
        [.json, .commaSeparatedText, .plainText, .text, .data, m3uType]
    }
}

private enum ImpexFiles {
    static func write(_ listener: String, url: URL, format: String?) -> ImpexFile {
        let fileScoped = url.startAccessingSecurityScopedResource()
        let parent = url.deletingLastPathComponent()
        let dirScoped = parent.startAccessingSecurityScopedResource()
        defer {
            if fileScoped { url.stopAccessingSecurityScopedResource() }
            if dirScoped { parent.stopAccessingSecurityScopedResource() }
        }
        let raw: String
        if let format {
            raw = Core.exportLikes(listener, path: url.path, format: format)
        } else {
            raw = Core.exportBackup(listener, path: url.path)
        }
        return ImpexJSON.file(raw)
    }

    static func stage(url: URL, restore: Bool) -> ImpexStart? {
        let scoped = url.startAccessingSecurityScopedResource()
        defer { if scoped { url.stopAccessingSecurityScopedResource() } }
        let dest: URL
        do {
            dest = try cacheFile()
            try FileManager.default.copyItem(at: url, to: dest)
        } catch {
            return nil
        }
        defer { try? FileManager.default.removeItem(at: dest) }
        let raw = restore
            ? Core.restorePreview(path: dest.path)
            : Core.importPreview(path: dest.path)
        return ImpexJSON.start(raw)
    }

    private static func cacheFile() throws -> URL {
        guard let base = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask).first else {
            throw CocoaError(.fileNoSuchFile)
        }
        let dir = base.appendingPathComponent("impex", isDirectory: true)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        return dir.appendingPathComponent("f-\(UUID().uuidString).bin")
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
