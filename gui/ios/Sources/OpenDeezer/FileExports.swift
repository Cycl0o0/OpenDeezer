import Foundation
import Combine

struct ExportCommand: Encodable, Sendable {
    let action: String
    var scope, job: String?
    var offset: Int?
    var kind, id, directory, pattern: String?
    var quality: Int?
    var metadata, lyrics, replace: Bool?
    var revision: Int64?
}

struct ExportReply: Decodable, Sendable {
    let status: String
    let scope, job: String?
    let jobs: [FileJob]?
    let rows: [FileRow]?
}

struct FileJob: Decodable, Sendable {
    let job, kind, id, directory, state: String
    let quality, count, completed, failed: Int
    let code: String?
    var active: Bool { state == "queued" || state == "running" }
    var retryable: Bool { state == "failed" || state == "canceled" }
}

struct FileRow: Decodable, Sendable {
    let index: Int
    let id, title, state: String
    let bytes, total: Int64
    let path, code: String?
}

struct FileExportSheet: Identifiable {
    static let folder = URL.documentsDirectory.appending(path: "Downloads")

    let id = UUID()
    let listener: String
    let epoch: UUID
    let kind: String?
    let source, title: String
}

@MainActor
final class FileExportModel: ObservableObject {
    typealias Transport = (String, ExportCommand) async -> ExportReply?
    let draft: FileExportSheet
    private let send: Transport
    private let current: () -> Bool
    private var scope: String?
    private var generation = 0
    private var retired = false
    private(set) var submittedJob: String?

    @Published private(set) var jobs: [FileJob] = []
    @Published private(set) var rows: [FileRow] = []
    @Published private(set) var selected: String?
    @Published private(set) var offset = 0
    @Published private(set) var editing: Bool
    @Published private(set) var busy = false
    @Published private(set) var issue: String?
    @Published private(set) var ready = false

    init(_ draft: FileExportSheet, send: @escaping Transport, current: @escaping () -> Bool) {
        self.draft = draft
        self.send = send
        self.current = current
        editing = draft.kind != nil
    }

    func retire() {
        retired = true
        generation += 1
        scope = nil
        ready = false
        submittedJob = nil
        jobs = []
        rows = []
        selected = nil
        issue = "listener"
    }

    private func valid(_ token: Int) -> Bool {
        guard !retired, token == generation else { return false }
        guard current() else { retire(); return false }
        return true
    }

    func select(_ job: String?, offset: Int = 0) {
        guard !busy, offset >= 0 else { return }
        generation += 1
        selected = job
        self.offset = offset
        rows = []
    }

    // One polling loop per presentation. A page change or command invalidates
    // both reads, including a late list returned after a successful remove.
    func refresh() async {
        let token = generation
        guard valid(token), !busy else { return }
        let reply = await send(draft.listener, ExportCommand(action: "list", scope: scope))
        guard valid(token), !Task.isCancelled else { return }
        guard let reply, reply.status == "ok", let key = reply.scope, !key.isEmpty else {
            if reply?.status == "listener" { retire(); return }
            ready = false
            if issue == nil { issue = "read" }
            return
        }
        guard scope == nil || scope == key else { retire(); return }
        scope = key
        ready = true
        if issue == "read" { issue = nil }
        jobs = reply.jobs ?? []
        guard let selected else { return }
        guard let summary = jobs.first(where: { $0.job == selected }) else { select(nil); return }
        if summary.count < offset { select(selected); return }
        let detail = await send(draft.listener, ExportCommand(action: "rows", scope: key, job: selected, offset: offset))
        guard valid(token), !Task.isCancelled else { return }
        if detail?.status == "listener" { retire(); return }
        guard detail?.status == "ok", detail?.scope == key, detail?.jobs?.first?.job == selected else {
            rows = []
            issue = "read"
            return
        }
        rows = detail?.rows ?? []
    }

    func submit(_ input: ExportCommand, approval: DownloadApproval? = nil) {
        guard valid(generation), ready, !busy, let scope else { return }
        var cmd = input
        cmd.scope = scope
        if cmd.action == "enqueue" || cmd.action == "retry" {
            guard let approval, approval.listener == draft.listener else { return }
            cmd.revision = approval.revision
        }
        if cmd.action == "enqueue" {
            guard editing, cmd.kind == draft.kind, cmd.id == draft.source else { return }
        } else {
            guard let job = jobs.first(where: { $0.job == cmd.job }) else { return }
            switch cmd.action {
            case "retry": guard job.retryable else { return }
            case "cancel": guard job.active else { return }
            case "remove": guard !job.active else { return }
            default: return
            }
        }
        generation += 1
        let token = generation
        busy = true
        issue = nil
        let request = cmd
        Task {
            guard self.valid(token) else { return }
            let reply = await self.send(self.draft.listener, request)
            guard self.valid(token) else { return }
            self.busy = false
            if reply?.status == "listener" { self.retire(); return }
            let confirmed = reply?.status == "ok" && reply?.scope == scope && reply?.job?.isEmpty == false
            if confirmed {
                if request.action == "enqueue" { self.submittedJob = reply?.job }
                self.editing = false
                self.select(request.action == "remove" ? nil : reply?.job)
            } else if reply == nil || reply?.status == "ok" {
                self.editing = false
                self.issue = "unconfirmed"
            } else {
                self.issue = reply?.status
            }
            // Never replay an uncertain write. Reconcile from a fresh snapshot.
            self.ready = false
            await self.refresh()
        }
    }
}
